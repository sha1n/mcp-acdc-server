package app

import (
	"context"
	"errors"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/stretchr/testify/require"
)

func providerWithChunk(t *testing.T, id string) *resources.ResourceProvider {
	t.Helper()
	uri := "acdc://" + id
	doc := domain.Document{URI: uri, Name: id, MIMEType: "text/markdown", Content: "zebrafish", Fingerprint: id}
	chunk := domain.Chunk{ID: id, SourceID: id, SourceURI: uri, ChunkURI: uri + "#chunk", Content: "zebrafish"}
	provider, err := resources.NewResourceProvider([]domain.Document{doc}, []domain.Chunk{chunk})
	require.NoError(t, err)
	return provider
}

func searchChunkIDs(t *testing.T, searcher search.Searcher) []string {
	t.Helper()
	results, err := searcher.Search(context.Background(), "zebrafish", 10)
	require.NoError(t, err)
	ids := make([]string, 0, len(results))
	for _, result := range results {
		ids = append(ids, result.ChunkID)
	}
	return ids
}

func newIndexedService(t *testing.T, provider *resources.ResourceProvider) *search.Service {
	t.Helper()
	settings := config.SearchSettings{MaxResults: 10, InMemory: true, ContentBoost: config.DefaultContentBoost}
	service := search.NewService(settings)
	t.Cleanup(service.Close)
	require.NoError(t, IndexChunks(context.Background(), provider, service))
	return service
}

func TestStagedIndex_StageDoesNotPublishUntilPublish(t *testing.T) {
	service := newIndexedService(t, providerWithChunk(t, "old"))
	staged := &stagedIndex{searcher: service}

	require.NoError(t, staged.stage(context.Background(), providerWithChunk(t, "new")))
	require.Equal(t, []string{"old"}, searchChunkIDs(t, service))

	committed := false
	require.NoError(t, staged.publish(func() { committed = true }))
	require.True(t, committed, "publish must run commit")
	require.Equal(t, []string{"new"}, searchChunkIDs(t, service))
}

func TestStagedIndex_FailedStageLeavesNothingToPublish(t *testing.T) {
	service := newIndexedService(t, providerWithChunk(t, "old"))
	staged := &stagedIndex{searcher: service}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.Error(t, staged.stage(ctx, providerWithChunk(t, "new")))
	require.Nil(t, staged.prepared)
	require.Equal(t, []string{"old"}, searchChunkIDs(t, service))
}

func TestStagedIndex_PublishAfterCloseReportsClosed(t *testing.T) {
	service := newIndexedService(t, providerWithChunk(t, "old"))
	staged := &stagedIndex{searcher: service}
	require.NoError(t, staged.stage(context.Background(), providerWithChunk(t, "new")))
	service.Close()

	err := staged.publish(func() { t.Fatal("commit ran after Close") })

	require.ErrorIs(t, err, search.ErrClosed)
}

func TestStagedIndex_SearcherWithoutPrepareIndexesOnStage(t *testing.T) {
	searcher := &fakeSearcher{drain: true}
	staged := &stagedIndex{searcher: searcher}

	require.NoError(t, staged.stage(context.Background(), providerWithChunk(t, "new")))
	require.Len(t, searcher.indexed, 1)

	committed := false
	require.NoError(t, staged.publish(func() { committed = true }))
	require.True(t, committed)
}

func TestCatalogRefresher_Revalidate_PublishError_LeavesSnapshotAndDigestsUntouched(t *testing.T) {
	clock := newFakeClock()
	initial := mustProvider(t, nil)
	r, server := newTestRefresher(t, initial, clock)
	r.walkDigest = "digest-a"
	r.contentDigest = "content-a"

	discovery := resources.DiscoveryResult{Documents: []domain.Document{{URI: "acdc://a", Fingerprint: "f2"}}}
	r.fingerprint = func(context.Context) (string, error) { return "digest-b", nil }
	r.discover = func(context.Context) (resources.DiscoveryResult, error) { return discovery, nil }
	r.assemble = func(resources.DiscoveryResult) (*resources.ResourceProvider, error) {
		return mustProvider(t, discovery.Documents), nil
	}
	r.reindex = func(context.Context, *resources.ResourceProvider) error { return nil }
	r.publish = func(func()) error { return errors.New("publish boom") }

	r.Revalidate(context.Background())

	require.Equal(t, "digest-a", r.walkDigest)
	require.Equal(t, "content-a", r.contentDigest)
	require.Same(t, initial, r.holder.Current())
	require.Empty(t, listResourceURIs(t, server))
}

func TestCatalogRefresher_RevalidateNow_CancelledWhileWaiting_ReturnsWithoutRefreshing(t *testing.T) {
	g := newGatedRefresh(t)
	triggerDone := g.startRefresh(t)
	defer func() {
		close(g.release)
		<-triggerDone
	}()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	g.r.revalidateNow(ctx)

	require.Equal(t, int32(1), g.rebuilds.Load())
	require.Same(t, g.initial, g.r.holder.Current())
}

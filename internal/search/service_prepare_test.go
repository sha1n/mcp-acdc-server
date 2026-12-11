package search

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

func streamOf(chunks ...domain.Chunk) <-chan domain.Chunk {
	stream := make(chan domain.Chunk, len(chunks))
	for _, chunk := range chunks {
		stream <- chunk
	}
	close(stream)
	return stream
}

func diskService(t *testing.T) (*Service, string, func() []*closeTrackingIndex) {
	t.Helper()
	root, created := trackDiskIndexes(t)
	settings := testSettings()
	settings.InMemory = false
	service := NewService(settings)
	t.Cleanup(service.Close)
	require.NoError(t, service.Index(context.Background(), streamOf(rebuildChunk("widget", "the widget handbook"))))
	return service, root, created
}

func requireAllClosed(t *testing.T, indexes []*closeTrackingIndex) {
	t.Helper()
	for i, index := range indexes {
		require.True(t, index.closed.Load(), "index %d left open", i)
	}
}

func TestPrepareIndex_UnpublishedIndexIsNotSearched(t *testing.T) {
	service := NewService(testSettings())
	t.Cleanup(service.Close)
	require.NoError(t, service.Index(context.Background(), streamOf(rebuildChunk("widget", "the widget handbook"))))

	prepared, err := service.PrepareIndex(context.Background(), streamOf(rebuildChunk("gadget", "the gadget handbook")))
	require.NoError(t, err)
	t.Cleanup(prepared.Discard)

	require.Equal(t, []string{"widget"}, searchIDs(t, service, "handbook"))
}

func TestPreparedIndex_PublishSwapsIndexAndRunsCommit(t *testing.T) {
	service, root, created := diskService(t)

	prepared, err := service.PrepareIndex(context.Background(), streamOf(rebuildChunk("gadget", "the gadget handbook")))
	require.NoError(t, err)

	var commitSawNewIndex bool
	require.NoError(t, prepared.Publish(func() { commitSawNewIndex = service.index == prepared.index }))

	require.True(t, commitSawNewIndex, "commit must run once the new index is in place")
	require.Equal(t, []string{"gadget"}, searchIDs(t, service, "handbook"))
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 1, "the replaced index must be removed")
	requireAllClosed(t, created()[:1])

	require.ErrorIs(t, prepared.Publish(nil), ErrClosed, "a published index cannot be published again")
}

func TestPreparedIndex_DiscardRemovesIndex(t *testing.T) {
	service, root, created := diskService(t)

	prepared, err := service.PrepareIndex(context.Background(), streamOf(rebuildChunk("gadget", "the gadget handbook")))
	require.NoError(t, err)
	prepared.Discard()
	prepared.Discard()

	require.Equal(t, []string{"widget"}, searchIDs(t, service, "handbook"))
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	requireAllClosed(t, created()[1:])
	require.ErrorIs(t, prepared.Publish(func() { t.Fatal("commit ran for a discarded index") }), ErrClosed)
}

func TestClose_DiscardsUnpublishedPreparedIndex(t *testing.T) {
	service, root, created := diskService(t)

	prepared, err := service.PrepareIndex(context.Background(), streamOf(rebuildChunk("gadget", "the gadget handbook")))
	require.NoError(t, err)
	service.Close()

	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Empty(t, entries)
	requireAllClosed(t, created())
	require.ErrorIs(t, prepared.Publish(func() { t.Fatal("commit ran after Close") }), ErrClosed)
}

func TestPrepareIndex_AfterCloseLeavesNothingBehind(t *testing.T) {
	service, root, created := diskService(t)
	service.Close()

	_, err := service.PrepareIndex(context.Background(), streamOf(rebuildChunk("gadget", "the gadget handbook")))

	require.ErrorIs(t, err, ErrClosed)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Empty(t, entries)
	requireAllClosed(t, created())
}

func TestPrepareIndex_FailedBuildLeavesNothingBehind(t *testing.T) {
	service, root, created := diskService(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := service.PrepareIndex(ctx, make(chan domain.Chunk))

	require.True(t, errors.Is(err, context.Canceled))
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	requireAllClosed(t, created()[1:])
}

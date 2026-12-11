package search

import (
	"context"
	"errors"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// A rebuild in these tests is an Index call reading from an unbuffered stream
// the test holds open: it stays in progress, however long the test needs, until
// the test closes the stream. No assertion depends on how long a build takes.

// rebuildWaitLimit bounds a wait that must not depend on the rebuild. The
// rebuild under test never completes on its own, so a call that waits for it
// times out here rather than passing late.
const rebuildWaitLimit = 5 * time.Second

func rebuildChunk(id, content string) domain.Chunk {
	return domain.Chunk{
		ID:         id,
		SourceID:   id + "-source",
		SourceURI:  "acdc://" + id,
		ChunkURI:   "acdc://" + id + "#chunk",
		PathLabels: []string{"docs"},
		Content:    content,
	}
}

// openRebuild is an Index call in progress on a stream the test controls.
type openRebuild struct {
	stream    chan domain.Chunk
	closeOnce sync.Once
	returned  chan struct{}
	err       error
}

// startRebuild starts Index on an open stream and returns once Index has
// accepted first, so the build is under way.
func startRebuild(t *testing.T, service *Service, ctx context.Context, first domain.Chunk) *openRebuild {
	t.Helper()
	rebuild := beginRebuild(t, service, ctx)
	select {
	case rebuild.stream <- first:
	case <-time.After(rebuildWaitLimit):
		t.Fatal("timed out: Index did not start consuming its stream")
	}
	return rebuild
}

// beginRebuild starts Index on an open stream without waiting for it to read.
// Cleanup ends the stream and waits for Index, so a failed assertion never
// leaves the call running into the next test.
func beginRebuild(t *testing.T, service *Service, ctx context.Context) *openRebuild {
	t.Helper()
	rebuild := &openRebuild{stream: make(chan domain.Chunk), returned: make(chan struct{})}
	go func() {
		rebuild.err = service.Index(ctx, rebuild.stream)
		close(rebuild.returned)
	}()
	t.Cleanup(func() {
		rebuild.finish()
		select {
		case <-rebuild.returned:
		case <-time.After(rebuildWaitLimit):
		}
	})
	return rebuild
}

func (r *openRebuild) finish() {
	r.closeOnce.Do(func() { close(r.stream) })
}

func (r *openRebuild) send(t *testing.T, chunk domain.Chunk) {
	t.Helper()
	select {
	case r.stream <- chunk:
	case <-time.After(rebuildWaitLimit):
		t.Fatal("timed out: Index did not accept a chunk")
	}
}

func (r *openRebuild) await(t *testing.T) error {
	t.Helper()
	select {
	case <-r.returned:
		return r.err
	case <-time.After(rebuildWaitLimit):
		t.Fatal("timed out: Index did not return after its stream ended")
		return nil
	}
}

type searchOutcome struct {
	results []SearchResult
	err     error
}

func searchAsync(service *Service, ctx context.Context, query string) <-chan searchOutcome {
	outcome := make(chan searchOutcome, 1)
	go func() {
		results, err := service.Search(ctx, query, 10)
		outcome <- searchOutcome{results: results, err: err}
	}()
	return outcome
}

func awaitSearch(t *testing.T, outcome <-chan searchOutcome, msg string) searchOutcome {
	t.Helper()
	select {
	case got := <-outcome:
		return got
	case <-time.After(rebuildWaitLimit):
		t.Fatal("timed out: " + msg)
		return searchOutcome{}
	}
}

func sortedChunkIDs(results []SearchResult) []string {
	ids := make([]string, 0, len(results))
	for _, result := range results {
		ids = append(ids, result.ChunkID)
	}
	sort.Strings(ids)
	return ids
}

func searchIDs(t *testing.T, service *Service, query string) []string {
	t.Helper()
	results, err := service.Search(context.Background(), query, 10)
	require.NoError(t, err)
	return sortedChunkIDs(results)
}

func TestIndex_SearchDuringRebuildAnswersFromPreviousContent(t *testing.T) {
	service := NewService(testSettings())
	t.Cleanup(service.Close)
	indexChunks(t, service, []domain.Chunk{rebuildChunk("widget", "the widget handbook")})

	rebuild := startRebuild(t, service, context.Background(), rebuildChunk("gadget", "the gadget handbook"))

	got := awaitSearch(t, searchAsync(service, context.Background(), "handbook"),
		"a search issued during a rebuild waited for the rebuild")
	require.NoError(t, got.err)
	require.Equal(t, []string{"widget"}, sortedChunkIDs(got.results), "a search during a rebuild answers from the previous content")

	rebuild.finish()
	require.NoError(t, rebuild.await(t))
}

// firstSearchBlocks holds the first search until its context is done and
// passes every later search through, so one slow search can run alongside
// quick ones.
type firstSearchBlocks struct {
	searchIndex
	claimed atomic.Bool
	entered chan struct{}
}

func (i *firstSearchBlocks) SearchInContext(ctx context.Context, request *bleve.SearchRequest) (*bleve.SearchResult, error) {
	if i.claimed.CompareAndSwap(false, true) {
		close(i.entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return i.searchIndex.SearchInContext(ctx, request)
}

// awaitRebuildUnderWay returns once the rebuild has either accepted its first
// chunk or is queued for the service lock. Either way Index has been called
// and has not finished, which is all the stall test needs; which of the two
// holds depends on whether Index builds under the lock.
func awaitRebuildUnderWay(t *testing.T, service *Service, accepted <-chan struct{}) {
	t.Helper()
	deadline := time.Now().Add(rebuildWaitLimit)
	for {
		select {
		case <-accepted:
			return
		default:
		}
		if !service.mu.TryRLock() {
			return
		}
		service.mu.RUnlock()
		if time.Now().After(deadline) {
			t.Fatal("timed out: the rebuild neither started nor queued for the lock")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestIndex_QuickSearchDoesNotQueueBehindSlowSearchAndRebuild(t *testing.T) {
	service := NewService(testSettings())
	t.Cleanup(service.Close)
	indexChunks(t, service, []domain.Chunk{rebuildChunk("widget", "the widget handbook")})
	slowIndex := &firstSearchBlocks{searchIndex: service.index, entered: make(chan struct{})}
	service.index = slowIndex

	slowCtx, cancelSlow := context.WithCancel(context.Background())
	slow := searchAsync(service, slowCtx, "handbook")
	awaitSignal(t, slowIndex.entered, "the slow search did not reach the index")

	rebuild := beginRebuild(t, service, context.Background())
	accepted := make(chan struct{})
	senderDone := make(chan struct{})
	go func() {
		defer close(senderDone)
		select {
		case rebuild.stream <- rebuildChunk("gadget", "the gadget handbook"):
			close(accepted)
		case <-time.After(2 * rebuildWaitLimit):
		}
	}()
	// Registered after the rebuild's cleanup so it runs first: the slow search
	// must end before Index can take the lock under the current design, and the
	// pending chunk must be delivered before the stream closes. Once the body
	// has received the slow search's outcome, nothing is left to wait for.
	slowDrained := false
	t.Cleanup(func() {
		cancelSlow()
		if !slowDrained {
			select {
			case <-slow:
			case <-time.After(rebuildWaitLimit):
			}
		}
		<-senderDone
	})
	awaitRebuildUnderWay(t, service, accepted)

	got := awaitSearch(t, searchAsync(service, context.Background(), "widget"),
		"a quick search queued behind a slow search and a pending rebuild")
	require.NoError(t, got.err)
	require.Equal(t, []string{"widget"}, sortedChunkIDs(got.results))

	cancelSlow()
	slowGot := awaitSearch(t, slow, "the slow search did not end")
	slowDrained = true
	require.ErrorIs(t, slowGot.err, context.Canceled)
	rebuild.finish()
	require.NoError(t, rebuild.await(t))
}

func TestIndex_SearchAfterIndexReturnsReflectsNewContent(t *testing.T) {
	service := NewService(testSettings())
	t.Cleanup(service.Close)
	indexChunks(t, service, []domain.Chunk{rebuildChunk("widget", "the widget handbook")})

	rebuild := startRebuild(t, service, context.Background(), rebuildChunk("gadget", "the gadget handbook"))
	rebuild.finish()
	require.NoError(t, rebuild.await(t))

	require.Equal(t, []string{"gadget"}, searchIDs(t, service, "handbook"))
	require.Empty(t, searchIDs(t, service, "widget"))
}

func TestIndex_FailedRebuildKeepsPreviousContentSearchable(t *testing.T) {
	failures := []struct {
		name    string
		rebuild func(t *testing.T, service *Service) error
	}{
		{name: "cancelled mid-stream", rebuild: func(t *testing.T, service *Service) error {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			rebuild := startRebuild(t, service, ctx, rebuildChunk("gadget", "the gadget handbook"))
			cancel()
			return rebuild.await(t)
		}},
		{name: "index creation fails", rebuild: func(t *testing.T, service *Service) error {
			original := newMemoryIndex
			newMemoryIndex = func(mapping.IndexMapping) (bleve.Index, error) { return nil, errors.New("memory failure") }
			t.Cleanup(func() { newMemoryIndex = original })
			stream := make(chan domain.Chunk, 1)
			stream <- rebuildChunk("gadget", "the gadget handbook")
			close(stream)
			return service.Index(context.Background(), stream)
		}},
	}
	for _, failure := range failures {
		t.Run(failure.name, func(t *testing.T) {
			service := NewService(testSettings())
			t.Cleanup(service.Close)
			indexChunks(t, service, []domain.Chunk{rebuildChunk("widget", "the widget handbook")})

			require.Error(t, failure.rebuild(t, service))

			require.Equal(t, []string{"widget"}, searchIDs(t, service, "handbook"))
			count, err := service.ChunkCount()
			require.NoError(t, err)
			require.EqualValues(t, 1, count)
		})
	}
}

func TestIndex_ConcurrentRebuildsPublishOneCompleteInput(t *testing.T) {
	service := NewService(testSettings())
	t.Cleanup(service.Close)
	indexChunks(t, service, []domain.Chunk{rebuildChunk("widget", "the widget handbook")})

	first := startRebuild(t, service, context.Background(), rebuildChunk("alpha-1", "shared alpha"))

	second := make(chan error, 1)
	go func() {
		stream := make(chan domain.Chunk, 2)
		stream <- rebuildChunk("beta-1", "shared beta")
		stream <- rebuildChunk("beta-2", "shared beta")
		close(stream)
		second <- service.Index(context.Background(), stream)
	}()

	first.send(t, rebuildChunk("alpha-2", "shared alpha"))
	first.finish()
	require.NoError(t, first.await(t))
	select {
	case err := <-second:
		require.NoError(t, err)
	case <-time.After(rebuildWaitLimit):
		t.Fatal("timed out: the second Index did not return")
	}

	ids := searchIDs(t, service, "shared")
	require.Contains(t, [][]string{{"alpha-1", "alpha-2"}, {"beta-1", "beta-2"}}, ids,
		"the published index must be exactly one of the two inputs")
	require.Empty(t, searchIDs(t, service, "widget"))
	count, err := service.ChunkCount()
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
}

// bleveIndex names the embedded interface so its Index method stays promoted.
type bleveIndex = bleve.Index

// closeTrackingIndex records whether the index it wraps was closed.
type closeTrackingIndex struct {
	bleveIndex
	closed atomic.Bool
}

func (i *closeTrackingIndex) Close() error {
	i.closed.Store(true)
	return i.bleveIndex.Close()
}

// trackDiskIndexes roots every on-disk index under a test directory and
// records every index created, so a test can assert none is left open or on
// disk.
func trackDiskIndexes(t *testing.T) (root string, created func() []*closeTrackingIndex) {
	t.Helper()
	root = t.TempDir()
	var mu sync.Mutex
	var indexes []*closeTrackingIndex

	originalMakeTempDir, originalNewDiskIndex := makeTempDir, newDiskIndex
	makeTempDir = func(_, pattern string) (string, error) { return os.MkdirTemp(root, pattern) }
	newDiskIndex = func(path string, m mapping.IndexMapping) (bleve.Index, error) {
		index, err := originalNewDiskIndex(path, m)
		if err != nil {
			return nil, err
		}
		tracked := &closeTrackingIndex{bleveIndex: index}
		mu.Lock()
		indexes = append(indexes, tracked)
		mu.Unlock()
		return tracked, nil
	}
	t.Cleanup(func() {
		makeTempDir = originalMakeTempDir
		newDiskIndex = originalNewDiskIndex
	})
	return root, func() []*closeTrackingIndex {
		mu.Lock()
		defer mu.Unlock()
		return append([]*closeTrackingIndex(nil), indexes...)
	}
}

func TestClose_DuringRebuildLeavesNoIndexBehind(t *testing.T) {
	root, created := trackDiskIndexes(t)
	settings := testSettings()
	settings.InMemory = false
	service := NewService(settings)
	t.Cleanup(service.Close)
	indexChunks(t, service, []domain.Chunk{rebuildChunk("widget", "the widget handbook")})

	rebuild := startRebuild(t, service, context.Background(), rebuildChunk("gadget", "the gadget handbook"))

	closed := make(chan struct{})
	go func() {
		service.Close()
		close(closed)
	}()
	awaitSignal(t, closed, "Close waited for the in-progress rebuild")

	rebuild.finish()
	_ = rebuild.await(t)

	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Empty(t, entries, "no index directory may remain after Close")
	indexes := created()
	require.Len(t, indexes, 2)
	for i, index := range indexes {
		require.True(t, index.closed.Load(), "index %d left open after Close", i)
	}

	results, err := service.Search(context.Background(), "handbook", 10)
	require.NoError(t, err)
	require.Empty(t, results)
}

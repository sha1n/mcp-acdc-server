package search

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// countingSearchIndex records how many searches reach the index.
type countingSearchIndex struct {
	searchIndex
	searches atomic.Int32
}

func (i *countingSearchIndex) SearchInContext(ctx context.Context, request *bleve.SearchRequest) (*bleve.SearchResult, error) {
	i.searches.Add(1)
	return i.searchIndex.SearchInContext(ctx, request)
}

// blockingSearchIndex holds every search until its context is done, so a test
// controls exactly when an active search ends.
type blockingSearchIndex struct {
	searchIndex
	entered chan struct{}
}

func (i *blockingSearchIndex) SearchInContext(ctx context.Context, _ *bleve.SearchRequest) (*bleve.SearchResult, error) {
	close(i.entered)
	<-ctx.Done()
	return nil, ctx.Err()
}

func cancelTestChunks() []domain.Chunk {
	return []domain.Chunk{{
		ID:         "widget",
		SourceID:   "widget-source",
		SourceURI:  "acdc://widget",
		ChunkURI:   "acdc://widget#chunk",
		PathLabels: []string{"docs"},
		Content:    "the widget handbook",
	}}
}

func doneContexts() []struct {
	name string
	ctx  func(t *testing.T) context.Context
	want error
} {
	return []struct {
		name string
		ctx  func(t *testing.T) context.Context
		want error
	}{
		{name: "cancelled", want: context.Canceled, ctx: func(*testing.T) context.Context {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}},
		{name: "deadline exceeded", want: context.DeadlineExceeded, ctx: func(t *testing.T) context.Context {
			ctx, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
			t.Cleanup(cancel)
			return ctx
		}},
	}
}

func countingService(t *testing.T) (*Service, *countingSearchIndex) {
	t.Helper()
	service := NewService(testSettings())
	t.Cleanup(service.Close)
	indexChunks(t, service, cancelTestChunks())
	counting := &countingSearchIndex{searchIndex: service.index}
	service.index = counting
	return service, counting
}

func TestSearch_CancelledContext(t *testing.T) {
	for _, done := range doneContexts() {
		t.Run(done.name, func(t *testing.T) {
			service, counting := countingService(t)

			results, err := service.Search(done.ctx(t), "widget", 10)

			require.ErrorIs(t, err, done.want)
			require.Nil(t, results)
			require.Zero(t, counting.searches.Load(), "a done context must not reach the index")
		})
	}
}

func TestSearch_CancelledContextBeforeFirstIndex(t *testing.T) {
	for _, done := range doneContexts() {
		t.Run(done.name, func(t *testing.T) {
			service := NewService(testSettings())
			t.Cleanup(service.Close)

			results, err := service.Search(done.ctx(t), "widget", 10)

			require.ErrorIs(t, err, done.want, "a done context must surface as an error, never as empty results")
			require.Nil(t, results)
		})
	}
}

func TestLabelledSearch_CancelledContext(t *testing.T) {
	requests := []struct {
		name   string
		query  string
		labels []string
	}{
		{name: "text", query: "widget"},
		{name: "text and labels", query: "widget", labels: []string{"docs"}},
		{name: "labels only", labels: []string{"docs"}},
		{name: "blank", query: "   "},
		{name: "blank with blank labels", query: "   ", labels: []string{" ", ""}},
	}
	for _, done := range doneContexts() {
		for _, request := range requests {
			t.Run(done.name+"/"+request.name, func(t *testing.T) {
				service, counting := countingService(t)

				resultsPage, err := service.LabelledSearch(done.ctx(t), request.query, request.labels, 10)
				results := resultsPage.Hits

				require.ErrorIs(t, err, done.want)
				require.Nil(t, results)
				require.Zero(t, counting.searches.Load(), "a done context must not reach the index")
			})
		}
	}
}

func TestSearch_CancellingActiveSearchReleasesReadLock(t *testing.T) {
	service := NewService(testSettings())
	indexChunks(t, service, cancelTestChunks())
	blocking := &blockingSearchIndex{searchIndex: service.index, entered: make(chan struct{})}
	service.index = blocking

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	searchErr := make(chan error, 1)
	go func() {
		_, err := service.Search(ctx, "widget", 10)
		searchErr <- err
	}()
	// No cleanup on this timeout: a search stalled after taking the read lock
	// would block Close before the failure is reported.
	awaitSignal(t, blocking.entered, "the search did not reach the index")

	indexErr := make(chan error, 1)
	go func() {
		stream := make(chan domain.Chunk, 1)
		stream <- cancelTestChunks()[0]
		close(stream)
		indexErr <- service.Index(context.Background(), stream)
	}()
	awaitPendingWriter(t, service)

	cancel()

	// From here a leaked read lock would block Close, so it is called only
	// once the writer has finished.
	require.ErrorIs(t, awaitCancelTest(t, searchErr), context.Canceled)
	require.NoError(t, awaitCancelTest(t, indexErr), "Index must proceed once the cancelled search releases the read lock")
	t.Cleanup(service.Close)

	results, err := service.Search(context.Background(), "widget", 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
}

// awaitSignal bounds a wait on ch.
func awaitSignal(t *testing.T, ch <-chan struct{}, msg string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out: " + msg)
	}
}

// awaitPendingWriter returns once a writer is queued on the service lock. A
// sync.RWMutex refuses new readers while a writer waits, so TryRLock failing
// while the search holds the read lock means Index is blocked behind it.
func awaitPendingWriter(t *testing.T, service *Service) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if !service.mu.TryRLock() {
			return
		}
		service.mu.RUnlock()
		if time.Now().After(deadline) {
			t.Fatal("timed out: Index never queued on the service lock")
		}
		runtime.Gosched()
	}
}

// succeedingAfterCancelIndex runs the real search, then cancels the caller's
// context before returning that successful result, as Bleve may do when
// cancellation lands after collection has finished.
type succeedingAfterCancelIndex struct {
	searchIndex
	cancel context.CancelFunc
}

func (i *succeedingAfterCancelIndex) SearchInContext(ctx context.Context, request *bleve.SearchRequest) (*bleve.SearchResult, error) {
	result, err := i.searchIndex.SearchInContext(ctx, request)
	i.cancel()
	return result, err
}

func cancelAfterSearchService(t *testing.T) (*Service, context.Context) {
	t.Helper()
	service := NewService(testSettings())
	t.Cleanup(service.Close)
	indexChunks(t, service, cancelTestChunks())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	service.index = &succeedingAfterCancelIndex{searchIndex: service.index, cancel: cancel}
	return service, ctx
}

func TestSearch_CancelledDuringSuccessfulIndexSearchReturnsContextError(t *testing.T) {
	service, ctx := cancelAfterSearchService(t)

	results, err := service.Search(ctx, "widget", 10)

	require.ErrorIs(t, err, context.Canceled, "a search cancelled before it returned must not report success")
	require.Nil(t, results)
}

func TestLabelledSearch_CancelledDuringSuccessfulIndexSearchReturnsContextError(t *testing.T) {
	requests := []struct {
		name   string
		query  string
		labels []string
	}{
		{name: "text", query: "widget"},
		{name: "text and labels", query: "widget", labels: []string{"docs"}},
		{name: "labels only", labels: []string{"docs"}},
	}
	for _, request := range requests {
		t.Run(request.name, func(t *testing.T) {
			service, ctx := cancelAfterSearchService(t)

			resultsPage, err := service.LabelledSearch(ctx, request.query, request.labels, 10)
			results := resultsPage.Hits

			require.ErrorIs(t, err, context.Canceled, "a search cancelled before it returned must not report success")
			require.Nil(t, results)
		})
	}
}

func TestLabels_CancelledDuringSuccessfulIndexSearchReturnsContextError(t *testing.T) {
	for _, prefix := range []string{"", "do"} {
		t.Run("prefix "+prefix, func(t *testing.T) {
			service, ctx := cancelAfterSearchService(t)

			counts, err := service.Labels(ctx, prefix, 10)

			require.ErrorIs(t, err, context.Canceled, "a listing cancelled before it returned must not report success")
			require.Nil(t, counts)
		})
	}
}

// awaitCancelTest bounds a wait so a deadlock fails the test instead of
// hanging it; it is a failsafe, not synchronisation.
func awaitCancelTest(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("timed out: the operation did not complete")
		return errors.New("unreachable")
	}
}

// failingAfterCancelIndex cancels the caller's context and then fails with an
// unrelated error, as a backend may when cancellation races an independent
// failure. Cancellation must still win.
type failingAfterCancelIndex struct {
	searchIndex
	cancel context.CancelFunc
}

var errIndexUnavailable = errors.New("index unavailable")

func (i *failingAfterCancelIndex) SearchInContext(context.Context, *bleve.SearchRequest) (*bleve.SearchResult, error) {
	i.cancel()
	return nil, errIndexUnavailable
}

func cancelThenFailService(t *testing.T) (*Service, context.Context) {
	t.Helper()
	service := NewService(testSettings())
	t.Cleanup(service.Close)
	indexChunks(t, service, cancelTestChunks())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	service.index = &failingAfterCancelIndex{searchIndex: service.index, cancel: cancel}
	return service, ctx
}

func TestSearch_CancelledDuringFailingIndexSearchReturnsContextError(t *testing.T) {
	service, ctx := cancelThenFailService(t)

	results, err := service.Search(ctx, "widget", 10)

	require.ErrorIs(t, err, context.Canceled, "cancellation must win over a concurrent backend failure; got %v", err)
	require.Nil(t, results)
}

func TestLabelledSearch_CancelledDuringFailingIndexSearchReturnsContextError(t *testing.T) {
	requests := []struct {
		name   string
		query  string
		labels []string
	}{
		{name: "text", query: "widget"},
		{name: "text and labels", query: "widget", labels: []string{"docs"}},
		{name: "labels only", labels: []string{"docs"}},
	}
	for _, request := range requests {
		t.Run(request.name, func(t *testing.T) {
			service, ctx := cancelThenFailService(t)

			resultsPage, err := service.LabelledSearch(ctx, request.query, request.labels, 10)
			results := resultsPage.Hits

			require.ErrorIs(t, err, context.Canceled, "cancellation must win over a concurrent backend failure; got %v", err)
			require.Nil(t, results)
		})
	}
}

func TestLabels_CancelledDuringFailingIndexSearchReturnsContextError(t *testing.T) {
	for _, prefix := range []string{"", "do"} {
		t.Run("prefix "+prefix, func(t *testing.T) {
			service, ctx := cancelThenFailService(t)

			counts, err := service.Labels(ctx, prefix, 10)

			require.ErrorIs(t, err, context.Canceled, "cancellation must win over a concurrent backend failure; got %v", err)
			require.Nil(t, counts)
		})
	}
}

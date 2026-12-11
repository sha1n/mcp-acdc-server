package search

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// build runs one of the two ways to build an index, so a lifecycle contract
// can be checked against both. A prepared index that is returned is
// discarded at once: only the build's outcome matters here.
type build struct {
	name string
	run  func(ctx context.Context, service *Service, chunks <-chan domain.Chunk) error
}

var builds = []build{
	{name: "Index", run: func(ctx context.Context, service *Service, chunks <-chan domain.Chunk) error {
		return service.Index(ctx, chunks)
	}},
	{name: "PrepareIndex", run: func(ctx context.Context, service *Service, chunks <-chan domain.Chunk) error {
		prepared, err := service.PrepareIndex(ctx, chunks)
		if err != nil {
			return err
		}
		prepared.Discard()
		return nil
	}},
}

func requireNoIndexDirs(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Empty(t, entries, "no index directory may remain")
}

func TestClose_CancelsBuildOnStalledStream(t *testing.T) {
	for _, b := range builds {
		t.Run(b.name, func(t *testing.T) {
			service, root, created := diskService(t)
			// The stream never ends during the test: only Close can end the
			// build. Cleanup ends it so a build Close failed to cancel returns.
			stream := make(chan domain.Chunk)
			t.Cleanup(func() { close(stream) })
			var buildErr error
			returned := make(chan struct{})
			go func() {
				defer close(returned)
				buildErr = b.run(context.Background(), service, stream)
			}()
			select {
			case stream <- rebuildChunk("gadget", "the gadget handbook"):
			case <-time.After(rebuildWaitLimit):
				t.Fatal("timed out: the build did not start consuming its stream")
			}

			closed := make(chan struct{})
			go func() {
				service.Close()
				close(closed)
			}()
			awaitSignal(t, closed, "Close waited for the build on a stalled stream")
			select {
			case <-returned:
			case <-time.After(rebuildWaitLimit):
				t.Fatal("timed out: Close did not cancel the build on a stalled stream")
			}

			require.ErrorIs(t, buildErr, ErrClosed)
			requireNoIndexDirs(t, root)
			indexes := created()
			require.Len(t, indexes, 2)
			requireAllClosed(t, indexes)
		})
	}
}

func TestBuild_AfterCloseRejectsWithoutAllocatingOrConsuming(t *testing.T) {
	for _, b := range builds {
		t.Run(b.name, func(t *testing.T) {
			service, root, created := diskService(t)
			service.Close()
			stream := make(chan domain.Chunk, 1)
			stream <- rebuildChunk("gadget", "the gadget handbook")
			close(stream)

			err := b.run(context.Background(), service, stream)

			require.ErrorIs(t, err, ErrClosed)
			require.Len(t, stream, 1, "a closed service must not consume input")
			require.Len(t, created(), 1, "a closed service must not create an index")
			requireNoIndexDirs(t, root)
		})
	}
}

// flushHookIndex runs onBatch after each batch it indexes and records whether
// it was closed.
type flushHookIndex struct {
	bleveIndex
	onBatch func()
	closed  atomic.Bool
}

func (i *flushHookIndex) Batch(b *bleve.Batch) error {
	if err := i.bleveIndex.Batch(b); err != nil {
		return err
	}
	i.onBatch()
	return nil
}

func (i *flushHookIndex) Close() error {
	i.closed.Store(true)
	return i.bleveIndex.Close()
}

// hookNextMemoryIndexes wraps every in-memory index created from now on.
func hookNextMemoryIndexes(t *testing.T, wrap func(bleve.Index) bleve.Index) {
	t.Helper()
	original := newMemoryIndex
	newMemoryIndex = func(m mapping.IndexMapping) (bleve.Index, error) {
		index, err := original(m)
		if err != nil {
			return nil, err
		}
		return wrap(index), nil
	}
	t.Cleanup(func() { newMemoryIndex = original })
}

// The stream holds fewer chunks than a batch, so the only batch is the final
// flush, which runs once the stream has ended: cancelling there lands after
// the input is complete and before the build is published.
func TestBuild_CancelledAtFinalFlushIsNotPublished(t *testing.T) {
	for _, b := range builds {
		t.Run(b.name, func(t *testing.T) {
			service := NewService(testSettings())
			t.Cleanup(service.Close)
			indexChunks(t, service, []domain.Chunk{rebuildChunk("widget", "the widget handbook")})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var built *flushHookIndex
			hookNextMemoryIndexes(t, func(index bleve.Index) bleve.Index {
				built = &flushHookIndex{bleveIndex: index, onBatch: cancel}
				return built
			})

			err := b.run(ctx, service, streamOf(rebuildChunk("gadget", "the gadget handbook")))

			require.ErrorIs(t, err, context.Canceled)
			require.Equal(t, []string{"widget"}, searchIDs(t, service, "handbook"))
			require.NotNil(t, built)
			require.True(t, built.closed.Load(), "a cancelled build must be released")
		})
	}
}

// retireBlockingIndex blocks Close until release, so a test can act while the
// index is being retired.
type retireBlockingIndex struct {
	bleveIndex
	closing     chan struct{}
	release     chan struct{}
	closingOnce sync.Once
	releaseOnce sync.Once
}

func (i *retireBlockingIndex) Close() error {
	i.closingOnce.Do(func() { close(i.closing) })
	<-i.release
	return i.bleveIndex.Close()
}

func (i *retireBlockingIndex) unblock() { i.releaseOnce.Do(func() { close(i.release) }) }

func TestPublish_SearchWhileRetiringPreviousIndexAnswersPromptly(t *testing.T) {
	publications := []build{
		builds[0],
		{name: "PreparedIndex.Publish", run: func(ctx context.Context, service *Service, chunks <-chan domain.Chunk) error {
			prepared, err := service.PrepareIndex(ctx, chunks)
			if err != nil {
				return err
			}
			return prepared.Publish(nil)
		}},
	}
	for _, p := range publications {
		t.Run(p.name, func(t *testing.T) {
			service := NewService(testSettings())
			t.Cleanup(service.Close)
			var previous *retireBlockingIndex
			hookNextMemoryIndexes(t, func(index bleve.Index) bleve.Index {
				if previous != nil {
					return index
				}
				previous = &retireBlockingIndex{bleveIndex: index, closing: make(chan struct{}), release: make(chan struct{})}
				return previous
			})
			indexChunks(t, service, []domain.Chunk{rebuildChunk("widget", "the widget handbook")})
			t.Cleanup(previous.unblock)

			var publishErr error
			published := make(chan struct{})
			go func() {
				defer close(published)
				publishErr = p.run(context.Background(), service, streamOf(rebuildChunk("gadget", "the gadget handbook")))
			}()
			t.Cleanup(func() {
				previous.unblock()
				<-published
			})
			awaitSignal(t, previous.closing, "the previous index was never retired")

			got := awaitSearch(t, searchAsync(service, context.Background(), "handbook"),
				"a search waited while the previous index was retired")
			require.NoError(t, got.err)
			require.Equal(t, []string{"gadget"}, sortedChunkIDs(got.results))

			previous.unblock()
			awaitSignal(t, published, "the publication never returned")
			require.NoError(t, publishErr)
		})
	}
}

func TestPreparedIndex_PublishRunsCommitWhileSearchesAreExcluded(t *testing.T) {
	service := NewService(testSettings())
	t.Cleanup(service.Close)
	indexChunks(t, service, []domain.Chunk{rebuildChunk("widget", "the widget handbook")})
	prepared, err := service.PrepareIndex(context.Background(), streamOf(rebuildChunk("gadget", "the gadget handbook")))
	require.NoError(t, err)

	searchesExcluded := false
	require.NoError(t, prepared.Publish(func() {
		if service.mu.TryRLock() {
			service.mu.RUnlock()
			return
		}
		searchesExcluded = true
	}))

	require.True(t, searchesExcluded, "commit must run while no search can start, or a search pairs one index with the other's commit")
}

func TestPreparedIndex_PublishWithPanickingCommit_LeavesServiceUsable(t *testing.T) {
	service, root, created := diskService(t)
	prepared, err := service.PrepareIndex(context.Background(), streamOf(rebuildChunk("gadget", "the gadget handbook")))
	require.NoError(t, err)

	recovered := func() (value any) {
		defer func() { value = recover() }()
		_ = prepared.Publish(func() { panic("commit boom") })
		return nil
	}()
	require.Equal(t, "commit boom", recovered, "the commit panic must reach the caller")

	outcome := searchAsync(service, context.Background(), "handbook")
	select {
	case got := <-outcome:
		require.NoError(t, got.err)
	case <-time.After(rebuildWaitLimit):
		// The panicking Publish stranded the write lock; free it so the
		// pending search and the service's cleanup can finish.
		service.mu.Unlock()
		<-outcome
		t.Fatal("timed out: a search after a panicking commit never returned")
	}

	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 1, "the previous index directory must be removed")
	requireAllClosed(t, created()[:1])
}

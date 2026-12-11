package app

import (
	"context"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/sha1n/mcp-acdc-server/internal/search"
)

// indexPreparer builds a search index that is published separately, as
// *search.Service does.
type indexPreparer interface {
	PrepareIndex(ctx context.Context, chunks <-chan domain.Chunk) (*search.PreparedIndex, error)
}

// stagedIndex lets a content refresh build the search index for a new catalog
// and later publish that index and the catalog as one snapshot. Only the
// caller that claimed the refresh uses it, so it needs no lock of its own.
type stagedIndex struct {
	searcher search.Searcher
	prepared *search.PreparedIndex
}

// stage builds the index for provider without publishing it. A searcher that
// cannot prepare an index publishes it here instead; that only applies to
// test doubles, since the production searcher is *search.Service.
func (s *stagedIndex) stage(ctx context.Context, provider *resources.ResourceProvider) error {
	preparer, ok := s.searcher.(indexPreparer)
	if !ok {
		return IndexChunks(ctx, provider, s.searcher)
	}

	s.discard()
	err := streamChunksInto(ctx, provider, func(ctx context.Context, chunks <-chan domain.Chunk) error {
		prepared, err := preparer.PrepareIndex(ctx, chunks)
		if err != nil {
			return err
		}
		s.prepared = prepared
		return nil
	})
	if err != nil {
		// The index can be complete while the chunk stream still failed.
		s.discard()
		return err
	}
	return nil
}

// publish publishes the staged index, if any, and runs commit in the same
// critical section, so no search pairs the new index with the old catalog or
// the reverse.
func (s *stagedIndex) publish(commit func()) error {
	prepared := s.prepared
	s.prepared = nil
	if prepared == nil {
		commit()
		return nil
	}
	return prepared.Publish(commit)
}

func (s *stagedIndex) discard() {
	if s.prepared != nil {
		s.prepared.Discard()
		s.prepared = nil
	}
}

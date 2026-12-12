package app

import (
	"context"
	"errors"

	"github.com/sha1n/mcp-acdc-server/internal/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/sha1n/mcp-acdc-server/internal/webui"
)

// maxPinnedSearchAttempts bounds how often one Web UI search repeats a query
// that a refresh published past. Each publish follows a full index build, so
// more than one landing during a single query is already unusual.
const maxPinnedSearchAttempts = 3

var errContentRepublished = errors.New("content was republished during every search attempt")

type catalogSnapshotter interface {
	Snapshot() webui.DocumentSnapshot
}

type revalidatingSearchBackend struct {
	inner       uiSearcher
	catalog     *resources.CatalogHolder
	revalidator mcp.Revalidator
}

func newRevalidatingSearchBackend(inner uiSearcher, catalog *resources.CatalogHolder, revalidator mcp.Revalidator) webui.SearchBackend {
	return revalidatingSearchBackend{inner: inner, catalog: catalog, revalidator: revalidator}
}

// LabelledSearch pairs the hits with the catalog published with the index the
// query read. A publish swaps the index and the catalog in one critical
// section of the search write lock, and the query holds the read lock only
// while it runs, so a catalog that is current both before and after the query
// is the one published with the index it read. Otherwise a publish landed in
// between and the query is repeated against the new snapshot.
func (b revalidatingSearchBackend) LabelledSearch(ctx context.Context, query string, labels []string, limit int) (search.LabelledResults, webui.DocumentSnapshot, error) {
	b.revalidator.Revalidate(ctx)
	for range maxPinnedSearchAttempts {
		pinned := b.catalog.Current()
		results, err := b.inner.LabelledSearch(ctx, query, labels, limit)
		if err != nil {
			return search.LabelledResults{}, nil, err
		}
		if b.catalog.Current() == pinned {
			return results, catalogSnapshot{provider: pinned}, nil
		}
	}
	return search.LabelledResults{}, nil, errContentRepublished
}

func (b revalidatingSearchBackend) Labels(ctx context.Context, prefix string, limit int) ([]search.LabelCount, error) {
	b.revalidator.Revalidate(ctx)
	return b.inner.Labels(ctx, prefix, limit)
}

type revalidatingDocuments struct {
	inner       catalogSnapshotter
	revalidator mcp.Revalidator
}

func newRevalidatingDocuments(inner catalogSnapshotter, revalidator mcp.Revalidator) webui.DocumentReader {
	return revalidatingDocuments{inner: inner, revalidator: revalidator}
}

func (d revalidatingDocuments) Snapshot(ctx context.Context) webui.DocumentSnapshot {
	d.revalidator.Revalidate(ctx)
	return d.inner.Snapshot()
}

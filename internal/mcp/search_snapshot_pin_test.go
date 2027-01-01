package mcp

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var _ SnapshotSource = (*resources.CatalogHolder)(nil)

// publishingSearcher models an index that a refresh republishes while a
// query runs: each Search answers from the generation current when it
// starts, labelling every hit's snippet with that generation's name, and
// then lets publish swap in the next snapshot.
type publishingSearcher struct {
	holder  *resources.CatalogHolder
	names   map[*resources.ResourceProvider]string
	publish func(call int) *resources.ResourceProvider
	calls   int
}

func (s *publishingSearcher) Search(_ context.Context, _ string, _ int) ([]search.SearchResult, error) {
	s.calls++
	generation := s.names[s.holder.Current()]
	hits := entityHits()
	for i := range hits {
		hits[i].Snippet = []search.SnippetSpan{{Text: generation + " "}, {Text: "checkout", Hit: true}}
	}
	if next := s.publish(s.calls); next != nil {
		s.holder.Swap(next)
	}
	return hits, nil
}

func (s *publishingSearcher) Index(context.Context, <-chan domain.Chunk) error { return nil }

func (s *publishingSearcher) Close() {}

// countingSnapshots counts how often the handler reads the current snapshot.
type countingSnapshots struct {
	inner SnapshotSource
	calls atomic.Int32
}

func (c *countingSnapshots) Current() *resources.ResourceProvider {
	c.calls.Add(1)
	return c.inner.Current()
}

type twoGenerations struct {
	a, b *resources.ResourceProvider
}

// newTwoGenerations builds two catalog generations whose ontology graphs
// render different related sections for entityHits: generation B drops the
// ADR that governs checkout and pricing.
func newTwoGenerations(t *testing.T) twoGenerations {
	t.Helper()
	a, err := resources.NewResourceProvider(ontologyDocs(), nil)
	require.NoError(t, err)
	var docsB []domain.Document
	for _, doc := range ontologyDocs() {
		if doc.URI != adrURI {
			docsB = append(docsB, doc)
		}
	}
	b, err := resources.NewResourceProvider(docsB, nil)
	require.NoError(t, err)
	return twoGenerations{a: a, b: b}
}

func (g twoGenerations) names() map[*resources.ResourceProvider]string {
	return map[*resources.ResourceProvider]string{g.a: "generation-A", g.b: "generation-B"}
}

func pinningHandler(searcher search.Searcher, snapshots SnapshotSource) mcp.ToolHandlerFor[SearchToolArgument, *SearchToolOutput] {
	return NewSearchToolHandler(slog.New(slog.DiscardHandler), searcher, snapshots, noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences})
}

func relatedFor(provider *resources.ResourceProvider, depth int) string {
	return ontology.RenderRelatedContext(provider.Ontology(), sourceIDs(entityHits()), depth)
}

func TestSearchToolHandler_GraphDepthRendersFromTheHitsGeneration(t *testing.T) {
	gens := newTwoGenerations(t)
	require.NotEqual(t, relatedFor(gens.a, 1), relatedFor(gens.b, 1), "precondition: the generations must render different sections")
	holder := resources.NewCatalogHolder(gens.a)
	searcher := &publishingSearcher{holder: holder, names: gens.names(), publish: func(call int) *resources.ResourceProvider {
		if call == 1 {
			return gens.b
		}
		return nil
	}}

	result, out, err := pinningHandler(searcher, holder)(context.Background(), &mcp.CallToolRequest{}, SearchToolArgument{Query: "checkout", GraphDepth: 1})

	require.NoError(t, err)
	require.NotNil(t, out)
	require.NotEmpty(t, out.Results)
	for _, r := range out.Results {
		assert.Contains(t, r.Snippet, "generation-B", "hits must come from the repeated query against the new generation")
	}
	assert.Equal(t, relatedFor(gens.b, 1), out.RelatedOntology, "the section must come from the hits' generation")
	assert.Contains(t, toolText(t, result), relatedFor(gens.b, 1))
	assert.Equal(t, 2, searcher.calls)
}

func TestSearchToolHandler_GraphDepthSucceedsWhenThirdAttemptIsStable(t *testing.T) {
	gens := newTwoGenerations(t)
	holder := resources.NewCatalogHolder(gens.a)
	searcher := &publishingSearcher{holder: holder, names: gens.names(), publish: func(call int) *resources.ResourceProvider {
		switch call {
		case 1:
			return gens.b
		case 2:
			return gens.a
		default:
			return nil
		}
	}}

	_, out, err := pinningHandler(searcher, holder)(context.Background(), &mcp.CallToolRequest{}, SearchToolArgument{Query: "checkout", GraphDepth: 1})

	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Contains(t, out.Results[0].Snippet, "generation-A")
	assert.Equal(t, relatedFor(gens.a, 1), out.RelatedOntology)
	assert.Equal(t, 3, searcher.calls)
}

func TestSearchToolHandler_GraphDepthFailsAfterThreeRepublishedAttempts(t *testing.T) {
	gens := newTwoGenerations(t)
	holder := resources.NewCatalogHolder(gens.a)
	searcher := &publishingSearcher{holder: holder, names: gens.names(), publish: func(int) *resources.ResourceProvider {
		if holder.Current() == gens.a {
			return gens.b
		}
		return gens.a
	}}

	result, out, err := pinningHandler(searcher, holder)(context.Background(), &mcp.CallToolRequest{}, SearchToolArgument{Query: "checkout", GraphDepth: 1})

	require.Error(t, err)
	assert.Nil(t, result)
	assert.Nil(t, out)
	assert.Equal(t, 3, searcher.calls)
}

func TestSearchToolHandler_GraphDepthZeroDoesNotReadSnapshots(t *testing.T) {
	gens := newTwoGenerations(t)
	holder := resources.NewCatalogHolder(gens.a)
	snapshots := &countingSnapshots{inner: holder}
	searcher := &publishingSearcher{holder: holder, names: gens.names(), publish: func(int) *resources.ResourceProvider {
		if holder.Current() == gens.a {
			return gens.b
		}
		return gens.a
	}}

	_, out, err := pinningHandler(searcher, snapshots)(context.Background(), &mcp.CallToolRequest{}, SearchToolArgument{Query: "checkout"})

	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Empty(t, out.RelatedOntology)
	assert.Zero(t, snapshots.calls.Load(), "graph_depth 0 must not consult the snapshot source")
	assert.Equal(t, 1, searcher.calls, "graph_depth 0 must not repeat the query when content is republished")
}

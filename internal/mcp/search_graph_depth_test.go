package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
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

func graphSearchResult(sourceURI, fragment string, score float64) search.SearchResult {
	id := strings.TrimPrefix(sourceURI, "acdc://")
	return search.SearchResult{
		ChunkID:     id + "#" + fragment,
		SourceID:    id,
		SourceURI:   sourceURI,
		ChunkURI:    sourceURI + "#" + fragment,
		SourceTitle: "Title of " + sourceURI,
		SourcePath:  id + ".md",
		HeadingPath: []string{"Title of " + sourceURI},
		StartLine:   1,
		EndLine:     4,
		Score:       score,
		Snippet:     []search.SnippetSpan{{Text: "about "}, {Text: "checkout", Hit: true}},
		Content:     "body of " + sourceURI,
	}
}

// entityHits ranks a plain document first, repeats an entity, and holds four
// distinct entities so the top-3 cut is observable.
func entityHits() []search.SearchResult {
	return []search.SearchResult{
		graphSearchResult(plainURI, "intro", 3.0),
		graphSearchResult(checkoutURI, "overview", 2.9),
		graphSearchResult(checkoutURI, "design", 2.8),
		graphSearchResult(pricingURI, "document", 2.7),
		graphSearchResult(adrURI, "document", 2.6),
		graphSearchResult(cartURI, "document", 2.5),
	}
}

func sourceIDs(results []search.SearchResult) []ontology.NodeID {
	ids := make([]ontology.NodeID, 0, len(results))
	for _, r := range results {
		ids = append(ids, ontology.NodeID(r.SourceURI))
	}
	return ids
}

type searchCall struct {
	text       string
	structured map[string]any
	rawJSON    string
}

func runSearch(t *testing.T, handler mcp.ToolHandlerFor[SearchToolArgument, *SearchToolOutput], args SearchToolArgument) searchCall {
	t.Helper()
	result, out, err := handler(context.Background(), &mcp.CallToolRequest{}, args)
	require.NoError(t, err)
	structured := structuredSearchOutput(t, result, out)
	raw, err := json.Marshal(structured)
	require.NoError(t, err)
	return searchCall{text: toolText(t, result), structured: structured, rawJSON: string(raw)}
}

// baselineSearch is the output of today's handler, with graph_depth absent.
func baselineSearch(t *testing.T, results []search.SearchResult, mode config.SearchResultMode, query string) searchCall {
	t.Helper()
	handler := NewSearchToolHandler(slog.New(slog.DiscardHandler), &TestMockSearcher{results: results}, nil, noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: mode})
	return runSearch(t, handler, SearchToolArgument{Query: query})
}

func graphSearchHandler(results []search.SearchResult, snapshots SnapshotSource, mode config.SearchResultMode) mcp.ToolHandlerFor[SearchToolArgument, *SearchToolOutput] {
	return NewSearchToolHandler(slog.New(slog.DiscardHandler), &TestMockSearcher{results: results}, snapshots, noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: mode})
}

func snapshotsOf(t *testing.T, docs []domain.Document) *resources.CatalogHolder {
	t.Helper()
	provider, err := resources.NewResourceProvider(docs, nil)
	require.NoError(t, err)
	return resources.NewCatalogHolder(provider)
}

func fixtureSnapshots(t *testing.T) *resources.CatalogHolder {
	t.Helper()
	return snapshotsOf(t, ontologyDocs())
}

var searchModes = []config.SearchResultMode{config.SearchResultModeReferences, config.SearchResultModeContent}

func TestSearchToolHandler_GraphDepthAppendsRelatedOntologyContext(t *testing.T) {
	g := fixtureGraph(t)
	for _, mode := range searchModes {
		for _, depth := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/depth=%d", mode, depth), func(t *testing.T) {
				hits := entityHits()
				related := ontology.RenderRelatedContext(g, sourceIDs(hits), depth)
				require.True(t, strings.HasPrefix(related, "## Related Ontology Context"), "fixture must produce a section: %q", related)
				base := baselineSearch(t, hits, mode, "checkout")

				got := runSearch(t, graphSearchHandler(hits, fixtureSnapshots(t), mode), SearchToolArgument{Query: "checkout", GraphDepth: depth})

				assert.Equal(t, base.text+related, got.text, "depth %d", depth)
				assert.Equal(t, base.structured["query"], got.structured["query"])
				assert.Equal(t, base.structured["results"], got.structured["results"], "results must be unchanged")
				assert.Equal(t, related, got.structured["relatedOntology"], "depth %d", depth)
			})
		}
	}
}

func TestSearchToolHandler_GraphDepthWithoutEntityHitsAddsNothing(t *testing.T) {
	cases := map[string][]search.SearchResult{
		"plain hits only": {graphSearchResult(plainURI, "intro", 1.0)},
		"no results":      nil,
	}
	for name, hits := range cases {
		t.Run(name, func(t *testing.T) {
			want := baselineSearch(t, hits, config.SearchResultModeReferences, "checkout")

			got := runSearch(t, graphSearchHandler(hits, fixtureSnapshots(t), config.SearchResultModeReferences), SearchToolArgument{Query: "checkout", GraphDepth: 1})

			assert.Equal(t, want.text, got.text)
			assert.Equal(t, want.rawJSON, got.rawJSON)
			assert.NotContains(t, got.text, "Related Ontology Context")
		})
	}
}

func TestSearchToolHandler_GraphDepthWithoutGraphAddsNothing(t *testing.T) {
	for name, source := range map[string]SnapshotSource{
		"nil source":  nil,
		"empty graph": snapshotsOf(t, nil),
	} {
		t.Run(name, func(t *testing.T) {
			want := baselineSearch(t, entityHits(), config.SearchResultModeReferences, "checkout")

			got := runSearch(t, graphSearchHandler(entityHits(), source, config.SearchResultModeReferences), SearchToolArgument{Query: "checkout", GraphDepth: 2})

			assert.Equal(t, want.text, got.text)
			assert.Equal(t, want.rawJSON, got.rawJSON)
		})
	}
}

func TestSearchToolHandler_GraphDepthOutOfRangeIsError(t *testing.T) {
	source := fixtureSnapshots(t)
	for _, depth := range []int{-1, 3, 7} {
		handler := graphSearchHandler(entityHits(), source, config.SearchResultModeReferences)

		result, _, err := handler(context.Background(), &mcp.CallToolRequest{}, SearchToolArgument{Query: "checkout", GraphDepth: depth})

		require.Error(t, err, "graph_depth %d", depth)
		assert.Nil(t, result)
		assert.Contains(t, err.Error(), "graph_depth")
	}
}

func TestSearchTool_InputSchemaGraphDepthIsOptional(t *testing.T) {
	session, _ := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, nil)
	tools := listedTools(t, session)
	require.Contains(t, tools, ToolNameSearch)

	schema := schemaObject(t, tools[ToolNameSearch].InputSchema)

	assert.Equal(t, []string{"query"}, requiredFields(schema))
	prop := schemaProperty(t, schema, "graph_depth")
	assert.Equal(t, "integer", prop["type"])
	description, _ := prop["description"].(string)
	assert.Contains(t, description, "hop-2", "graph_depth description must explain depth 2")
	assert.Contains(t, description, "hop-1", "graph_depth description must explain that hop-2 nodes only fill in for missing hop-1 neighbors")
}

func TestSearchTool_OutputSchemaRelatedOntologyIsOptional(t *testing.T) {
	session, _ := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, nil)
	tools := listedTools(t, session)
	require.Contains(t, tools, ToolNameSearch)

	schema := schemaObject(t, tools[ToolNameSearch].OutputSchema)

	assert.Equal(t, "string", schemaProperty(t, schema, "relatedOntology")["type"])
	assert.NotContains(t, requiredFields(schema), "relatedOntology")
}

func TestCreateServer_SearchGraphDepthUsesCatalogGraph(t *testing.T) {
	session, provider := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, ontologyDocs())
	require.NotNil(t, provider.Ontology())

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      ToolNameSearch,
		Arguments: map[string]any{"query": "checkout", "graph_depth": 1},
	})

	// mockSearcher returns no hits, so the call succeeds without a section.
	require.NoError(t, err)
	require.False(t, res.IsError, "%v", res.Content)
	assert.NotContains(t, toolText(t, res), "Related Ontology Context")
}

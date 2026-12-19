package mcp

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/prompts"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The testdata/search_6024892_* files were produced by the search tool of base
// commit 6024892, before graph_depth existed, from frozenSearchCorpus: the
// text and the json.Marshal bytes of the structured output for query
// "checkout" in each result mode, and the search tool's listed input and
// output schemas.

// frozenSearchCorpus is the fixed hit list whose search output is frozen in
// testdata from base 6024892. It mixes two sections of one document, an empty
// heading path, multibyte text and an empty chunk body so both result modes
// exercise their grouping and escaping.
func frozenSearchCorpus() []search.SearchResult {
	return []search.SearchResult{
		{
			ChunkID: "services/checkout/README#overview", SourceID: "services/checkout/README",
			SourceURI: "acdc://services/checkout/README", ChunkURI: "acdc://services/checkout/README#overview",
			SourceTitle: "Checkout service", SourcePath: "services/checkout/README.md",
			HeadingPath: []string{"Checkout service", "Overview"}, StartLine: 1, EndLine: 9, Score: 3.25,
			Snippet: []search.SnippetSpan{{Text: "The "}, {Text: "checkout", Hit: true}, {Text: " flow <prices> & taxes"}},
			Content: "# Overview\n\nThe checkout flow prices & taxes.",
		},
		{
			ChunkID: "services/checkout/README#design", SourceID: "services/checkout/README",
			SourceURI: "acdc://services/checkout/README", ChunkURI: "acdc://services/checkout/README#design",
			SourceTitle: "Checkout service", SourcePath: "services/checkout/README.md",
			HeadingPath: []string{"Checkout service", "Design"}, StartLine: 10, EndLine: 20, Score: 2.5,
			Snippet: []search.SnippetSpan{{Text: "Design of "}, {Text: "checkout", Hit: true}},
			Content: "## Design\n\nCheckout calls pricing.",
		},
		{
			ChunkID: "guides/übersicht#top", SourceID: "guides/übersicht",
			SourceURI: "acdc://guides/übersicht", ChunkURI: "acdc://guides/übersicht#top",
			SourceTitle: "Übersicht \"quoted\"", SourcePath: "guides/übersicht.md",
			HeadingPath: nil, StartLine: 1, EndLine: 3, Score: 1,
			Snippet: []search.SnippetSpan{{Text: "Kasse ("}, {Text: "checkout", Hit: true}, {Text: ") – schnell"}},
			Content: "",
		},
	}
}

func readFrozen(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "search_6024892_"+name))
	require.NoError(t, err)
	return raw
}

func TestSearchToolHandler_GraphDepthZeroMatchesFrozenBaseline(t *testing.T) {
	for _, mode := range searchModes {
		t.Run(string(mode), func(t *testing.T) {
			handler := NewSearchToolHandler(slog.New(slog.DiscardHandler), &TestMockSearcher{results: frozenSearchCorpus()}, fixtureSnapshots(t), noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: mode})

			result, out, err := handler(context.Background(), &mcp.CallToolRequest{}, SearchToolArgument{Query: "checkout"})

			require.NoError(t, err)
			raw, err := json.Marshal(out)
			require.NoError(t, err)
			assert.Equal(t, string(readFrozen(t, string(mode)+".txt")), toolText(t, result))
			assert.Equal(t, string(readFrozen(t, string(mode)+".json")), string(raw))
		})
	}
}

func TestSearchTool_GraphDepthZeroOverMCPMatchesFrozenBaseline(t *testing.T) {
	for _, mode := range searchModes {
		for name, arguments := range map[string]map[string]any{
			"omitted":    {"query": "checkout"},
			"explicit 0": {"query": "checkout", "graph_depth": 0},
		} {
			t.Run(string(mode)+"/"+name, func(t *testing.T) {
				session := frozenCorpusServer(t, mode)

				res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: ToolNameSearch, Arguments: arguments})

				require.NoError(t, err)
				require.False(t, res.IsError, "%v", res.Content)
				assert.Equal(t, string(readFrozen(t, string(mode)+".txt")), toolText(t, res))
				raw, err := json.Marshal(res.StructuredContent)
				require.NoError(t, err)
				assert.JSONEq(t, string(readFrozen(t, string(mode)+".json")), string(raw))
			})
		}
	}
}

func TestSearchTool_SchemasExtendFrozenBaselineAdditively(t *testing.T) {
	session := frozenCorpusServer(t, config.SearchResultModeReferences)
	tools := listedTools(t, session)
	require.Contains(t, tools, ToolNameSearch)

	input := schemaObject(t, tools[ToolNameSearch].InputSchema)
	output := schemaObject(t, tools[ToolNameSearch].OutputSchema)
	delete(input["properties"].(map[string]any), "graph_depth")
	delete(output["properties"].(map[string]any), "relatedOntology")

	assert.Equal(t, frozenSchema(t, "input_schema.json"), input)
	assert.Equal(t, frozenSchema(t, "output_schema.json"), output)
}

func frozenSchema(t *testing.T, name string) map[string]any {
	t.Helper()
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(readFrozen(t, name), &decoded))
	return decoded
}

func frozenCorpusServer(t *testing.T, mode config.SearchResultMode) *mcp.ClientSession {
	t.Helper()
	holder := fixtureSnapshots(t)
	server, _ := CreateServer(slog.New(slog.DiscardHandler), domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, holder, prompts.NewPromptProvider(nil, nil), &TestMockSearcher{results: frozenSearchCorpus()}, config.SearchSettings{MaxResults: 10, ResultMode: mode}, nil)
	require.NotNil(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return connectClient(ctx, t, server, nil)
}

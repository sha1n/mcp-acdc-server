package mcp

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/stretchr/testify/require"
)

func structuredFixtureResults() []search.SearchResult {
	return []search.SearchResult{
		{
			ChunkID:     "guide#setup",
			SourceID:    "guide",
			SourceURI:   "acdc://guide",
			ChunkURI:    "acdc://guide#setup",
			SourceTitle: "Guide",
			SourcePath:  "guide.md",
			HeadingPath: []string{"Guide", "Setup"},
			StartLine:   3,
			EndLine:     9,
			Score:       1.25,
			Snippet: []search.SnippetSpan{
				{Text: "Use the "},
				{Text: "config", Hit: true},
				{Text: "\nflag"},
			},
			Content: "## Setup\n\nUse the config\nflag.",
		},
		{
			ChunkID:     "notes#document",
			SourceID:    "notes",
			SourceURI:   "acdc://notes",
			ChunkURI:    "acdc://notes#document",
			SourceTitle: "Notes",
			SourcePath:  "notes.md",
			StartLine:   1,
			EndLine:     2,
			Score:       0.5,
			Snippet:     []search.SnippetSpan{{Text: "plain "}, {Text: "config", Hit: true}},
			Content:     "plain config",
		},
	}
}

// structuredSearchOutput returns the structured search output as decoded JSON,
// whether the handler sets CallToolResult.StructuredContent or returns it as
// the typed output value that the SDK serializes into StructuredContent.
func structuredSearchOutput(t *testing.T, result *mcp.CallToolResult, out any) map[string]any {
	t.Helper()
	require.NotNil(t, result)
	value := result.StructuredContent
	if value == nil {
		value = out
	}
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	require.NotEqual(t, "null", string(raw), "search returned no structured content")

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	return decoded
}

func structuredResults(t *testing.T, output map[string]any) []map[string]any {
	t.Helper()
	raw, ok := output["results"]
	require.True(t, ok, "structured output has no results field: %v", output)
	list, ok := raw.([]any)
	require.True(t, ok, "results must be a JSON array, got %T (%v)", raw, raw)
	results := make([]map[string]any, 0, len(list))
	for _, item := range list {
		entry, ok := item.(map[string]any)
		require.True(t, ok, "result entry must be a JSON object, got %T", item)
		results = append(results, entry)
	}
	return results
}

// textSnippets returns the snippet line of each result entry in the text output.
func textSnippets(text string) []string {
	var snippets []string
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "- **") && i+2 < len(lines) {
			snippets = append(snippets, strings.TrimPrefix(lines[i+2], "  - "))
		}
	}
	return snippets
}

func TestSearchToolHandler_StructuredContentMatchesResults(t *testing.T) {
	tests := []struct {
		name        string
		mode        config.SearchResultMode
		wantContent bool
	}{
		{name: "references mode omits content", mode: config.SearchResultModeReferences, wantContent: false},
		{name: "content mode includes content", mode: config.SearchResultModeContent, wantContent: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := structuredFixtureResults()
			searcher := &TestMockSearcher{results: fixtures}
			handler := NewSearchToolHandler(slog.New(slog.DiscardHandler), searcher, nil, noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: tt.mode})

			result, out, err := handler(context.Background(), &mcp.CallToolRequest{}, SearchToolArgument{Query: "config"})
			require.NoError(t, err)

			output := structuredSearchOutput(t, result, out)
			require.Equal(t, "config", output["query"])
			results := structuredResults(t, output)
			require.Len(t, results, len(fixtures))

			wantSnippets := []string{"Use the <mark>config</mark> flag", "plain <mark>config</mark>"}
			wantHeadingPaths := []any{[]any{"Guide", "Setup"}, []any{}}
			for i, fixture := range fixtures {
				want := map[string]any{
					"uri":         fixture.ChunkURI,
					"sourceUri":   fixture.SourceURI,
					"sourceTitle": fixture.SourceTitle,
					"sourcePath":  fixture.SourcePath,
					"headingPath": wantHeadingPaths[i],
					"startLine":   float64(fixture.StartLine),
					"endLine":     float64(fixture.EndLine),
					"score":       fixture.Score,
					"snippet":     wantSnippets[i],
				}
				if tt.wantContent {
					want["content"] = fixture.Content
				}
				require.Equal(t, want, results[i], "result %d", i)
			}
		})
	}
}

func TestSearchToolHandler_StructuredSnippetEqualsTextSnippet(t *testing.T) {
	searcher := &TestMockSearcher{results: structuredFixtureResults()}
	handler := NewSearchToolHandler(slog.New(slog.DiscardHandler), searcher, nil, noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences})

	result, out, err := handler(context.Background(), &mcp.CallToolRequest{}, SearchToolArgument{Query: "config"})
	require.NoError(t, err)

	text := result.Content[0].(*mcp.TextContent).Text
	results := structuredResults(t, structuredSearchOutput(t, result, out))
	snippets := textSnippets(text)
	require.Len(t, results, len(snippets))
	for i, entry := range results {
		require.Equal(t, snippets[i], entry["snippet"], "result %d", i)
	}
}

func TestSearchToolHandler_StructuredContentEmptyResults(t *testing.T) {
	tests := []struct {
		name string
		mode config.SearchResultMode
	}{
		{name: "references mode", mode: config.SearchResultModeReferences},
		{name: "content mode", mode: config.SearchResultModeContent},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := NewSearchToolHandler(slog.New(slog.DiscardHandler), &TestMockSearcher{}, nil, noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: tt.mode})

			result, out, err := handler(context.Background(), &mcp.CallToolRequest{}, SearchToolArgument{Query: "nothing"})
			require.NoError(t, err)

			output := structuredSearchOutput(t, result, out)
			require.Equal(t, "nothing", output["query"])
			require.Equal(t, []any{}, output["results"], "empty results must be [] (never null or absent)")
		})
	}
}

func TestSearchToolHandler_TextOutputUnchanged(t *testing.T) {
	tests := []struct {
		name string
		mode config.SearchResultMode
		want string
	}{
		{
			name: "references mode",
			mode: config.SearchResultModeReferences,
			want: "Search results for 'config':\n\n" +
				"- **Guide** · [acdc://guide#setup](acdc://guide#setup)\n" +
				"  - guide.md > Guide > Setup · lines 3-9 · score 1.25\n" +
				"  - Use the <mark>config</mark> flag\n\n" +
				"- **Notes** · [acdc://notes#document](acdc://notes#document)\n" +
				"  - notes.md · lines 1-2 · score 0.50\n" +
				"  - plain <mark>config</mark>\n\n",
		},
		{
			name: "content mode",
			mode: config.SearchResultModeContent,
			want: "Search results for 'config':\n\n" +
				"- **Guide** · [acdc://guide#setup](acdc://guide#setup)\n" +
				"  - guide.md > Guide > Setup · lines 3-9 · score 1.25\n" +
				"  - Use the <mark>config</mark> flag\n" +
				"\n## Setup\n\nUse the config\nflag.\n\n" +
				"- **Notes** · [acdc://notes#document](acdc://notes#document)\n" +
				"  - notes.md · lines 1-2 · score 0.50\n" +
				"  - plain <mark>config</mark>\n" +
				"\nplain config\n\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			searcher := &TestMockSearcher{results: structuredFixtureResults()}
			handler := NewSearchToolHandler(slog.New(slog.DiscardHandler), searcher, nil, noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: tt.mode})

			result, _, err := handler(context.Background(), &mcp.CallToolRequest{}, SearchToolArgument{Query: "config"})
			require.NoError(t, err)
			require.Len(t, result.Content, 1)
			require.Equal(t, tt.want, result.Content[0].(*mcp.TextContent).Text)
		})
	}
}

package integration

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"testing"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/require"
)

// exactPhraseFixture holds documents that contain "double quotes" exactly,
// in another case or across punctuation, next to documents holding only a
// stemmed, reordered, non-adjacent or block-crossing variant of it. Titles
// and keywords avoid the phrase words so that only content decides.
func exactPhraseFixture() map[string]string {
	doc := func(name, keywords, body string) string {
		return "---\nname: " + name + "\ndescription: Fixture\n" + keywords + "---\n" + body + "\n"
	}
	labelled := "keywords:\n  - phrasebook\n"
	return map[string]string{
		"exact.md":     doc("Alpha", labelled, "Wrap every value in double quotes before saving it."),
		"upper.md":     doc("Bravo", "", "Strings use DOUBLE QUOTES in this format."),
		"punct.md":     doc("Charlie", "", "Some editors write double-quotes with a hyphen."),
		"stemmed.md":   doc("Delta", labelled, "A double quote ends the string."),
		"reordered.md": doc("Echo", "", "Quotes double as apostrophes here."),
		"apart.md":     doc("Foxtrot", labelled, "Double the count of quotes."),
		"bleed.md":     doc("Golf", "", "The last word of this paragraph is double\n\nQuotes open this second paragraph."),
		"mixed.md":     doc("Hotel", "", "Look here only for them."),
	}
}

var exactPhraseMatches = []string{"acdc://exact", "acdc://punct", "acdc://upper"}

func newExactPhraseClient(t *testing.T) *testkit.TestClient {
	t.Helper()
	return testkit.NewStdioTestClient(t, &testkit.ContentDirOptions{
		ResultMode: "references",
		Resources:  exactPhraseFixture(),
	})
}

// mcpSearchSources returns the sorted, distinct source URIs of an MCP search,
// after validating its structured content against the declared output schema.
func mcpSearchSources(t *testing.T, ctx context.Context, client *testkit.TestClient, query string) []string {
	t.Helper()
	result, err := client.CallTool(ctx, "search", map[string]any{"query": query})
	require.NoError(t, err)
	require.False(t, result.IsError, "query %q: %s", query, textOf(t, result))
	output := validatedStructuredContent(t, searchOutputSchema(t, ctx, client), result)
	require.Equal(t, query, output["query"], "the query is echoed unchanged")
	var uris []string
	for _, entry := range structuredEntries(t, output) {
		uris = append(uris, entry["sourceUri"].(string))
	}
	return distinctSorted(uris)
}

func distinctSorted(values []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

func TestSearchTool_ExactPhraseFiltersResults(t *testing.T) {
	client := newExactPhraseClient(t)
	defer client.Close()
	ctx := context.Background()

	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{name: "quoted phrase", query: `"double quotes"`, want: exactPhraseMatches},
		{name: "case is ignored", query: `"Double Quotes"`, want: exactPhraseMatches},
		{name: "curly quotes", query: "\u201cdouble quotes\u201d", want: exactPhraseMatches},
		{name: "phrase mixed with unquoted words", query: `look for "double quotes" and only them`, want: exactPhraseMatches},
		{name: "every phrase is required", query: `"double quotes" "before saving"`, want: []string{"acdc://exact"}},
		{name: "single quoted word is not stemmed", query: `"quotes"`, want: []string{
			"acdc://apart", "acdc://bleed", "acdc://exact", "acdc://punct", "acdc://reordered", "acdc://upper",
		}},
		{name: "single quoted word is a prefix", query: `"quote"`, want: []string{
			"acdc://apart", "acdc://bleed", "acdc://exact", "acdc://punct", "acdc://reordered", "acdc://stemmed", "acdc://upper",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, mcpSearchSources(t, ctx, client, tt.query))
		})
	}
}

func TestSearchTool_ExactPhraseUnterminatedQuoteIsUnquotedText(t *testing.T) {
	client := newExactPhraseClient(t)
	defer client.Close()

	got := mcpSearchSources(t, context.Background(), client, `look "double quotes`)
	require.Subset(t, got, []string{"acdc://exact", "acdc://stemmed", "acdc://mixed"},
		"the stray quote is ignored and the words stay unquoted (stemmed, any of them)")
}

func TestSearchTool_ExactPhraseWithNothingSearchableIsBlank(t *testing.T) {
	client := newExactPhraseClient(t)
	defer client.Close()
	ctx := context.Background()

	for _, query := range []string{`""`, `"   "`, `"?!"`, "\u201c\u201d", `"" "-"`} {
		result, err := client.CallTool(ctx, "search", map[string]any{"query": query})
		require.NoError(t, err)
		require.True(t, result.IsError, "query %q should be rejected like a blank query", query)
		require.Equal(t, "query must not be empty", textOf(t, result), "query %q", query)
	}
}

func TestSearchTool_ExactPhraseSnippetMarksOneSpan(t *testing.T) {
	client := newExactPhraseClient(t)
	defer client.Close()

	output := callTextTool(t, context.Background(), client, "search", map[string]any{"query": `"double quotes"`})
	results := searchSnippets(t, output)

	exact := snippetOf(t, results, "acdc://exact")
	require.Contains(t, exact, "<mark>double quotes</mark>", "the phrase is one span")
	require.NotContains(t, exact, "<mark>double</mark>")
	require.Contains(t, snippetOf(t, results, "acdc://upper"), "<mark>DOUBLE QUOTES</mark>")
	require.Contains(t, snippetOf(t, results, "acdc://punct"), "<mark>double-quotes</mark>",
		"punctuation inside the phrase is kept as-is inside the span")
}

func TestSearchTool_QueryDescriptionMentionsExactPhrase(t *testing.T) {
	client := newExactPhraseClient(t)
	defer client.Close()

	tools, err := client.ListTools(context.Background())
	require.NoError(t, err)
	for _, tool := range tools.Tools {
		if tool.Name != "search" {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		require.NoError(t, err)
		var schema map[string]any
		require.NoError(t, json.Unmarshal(raw, &schema))
		description, _ := schemaObject(t, schemaObject(t, schema, "properties"), "query")["description"].(string)
		require.Contains(t, description, "Use natural language or keywords.", "the existing text stays")
		require.Contains(t, description, "exact phrase")
		require.Contains(t, description, "double", "the description names double quotes")
		return
	}
	t.Fatal("search tool not listed")
}

func startExactPhraseWebUI(t *testing.T) string {
	t.Helper()
	baseURL, _ := testkit.StartSSE(t,
		&testkit.ContentDirOptions{Resources: exactPhraseFixture()},
		&testkit.FlagOptions{UIEnabled: true})
	return baseURL
}

func webUISources(resp webUISearchResponse) []string {
	var uris []string
	for _, r := range resp.Results {
		uris = append(uris, r.SourceURI)
	}
	return distinctSorted(uris)
}

func TestWebUIAPI_ExactPhrase(t *testing.T) {
	baseURL := startExactPhraseWebUI(t)

	t.Run("filters results", func(t *testing.T) {
		for _, q := range []string{`"double quotes"`, "\u201cDouble Quotes\u201d", `look for "double quotes" and only them`} {
			resp := webUISearch(t, baseURL, url.Values{"q": {q}})
			require.Equal(t, exactPhraseMatches, webUISources(resp), "q=%s", q)
		}
	})

	t.Run("combines with a label filter", func(t *testing.T) {
		resp := webUISearch(t, baseURL, url.Values{"q": {`"double quotes"`}, "label": {"phrasebook"}})
		require.Equal(t, []string{"acdc://exact"}, webUISources(resp))
	})

	t.Run("marks the phrase as one span", func(t *testing.T) {
		resp := webUISearch(t, baseURL, url.Values{"q": {`"double quotes"`}})
		snippets := map[string]string{}
		for _, r := range resp.Results {
			snippets[r.SourceURI] = r.Snippet
		}
		require.Contains(t, snippets["acdc://exact"], "<mark>double quotes</mark>")
		require.NotContains(t, snippets["acdc://exact"], "<mark>double</mark>")
		require.Contains(t, snippets["acdc://punct"], "<mark>double-quotes</mark>")
	})

	t.Run("nothing searchable is a blank query", func(t *testing.T) {
		for _, q := range []string{`""`, `"?!"`} {
			resp := webUISearch(t, baseURL, url.Values{"q": {q}})
			require.Empty(t, resp.Results, "q=%s", q)
			require.Zero(t, resp.Total, "q=%s", q)

			labelOnly := webUISearch(t, baseURL, url.Values{"label": {"phrasebook"}})
			require.NotEmpty(t, labelOnly.Results)
			withLabel := webUISearch(t, baseURL, url.Values{"q": {q}, "label": {"phrasebook"}})
			require.Equal(t, webUISources(labelOnly), webUISources(withLabel),
				"q=%s with a label is a label-only search", q)
		}
	})
}

// A discarded phrase next to punctuation leaves nothing searchable.
var nothingSearchableAroundPhrase = []string{`"" +`, `"..." -`, "\u201c\u201d ()"}

func TestSearchTool_ExactPhraseDiscardedWithPunctuationIsBlank(t *testing.T) {
	client := newExactPhraseClient(t)
	defer client.Close()
	ctx := context.Background()

	for _, query := range nothingSearchableAroundPhrase {
		result, err := client.CallTool(ctx, "search", map[string]any{"query": query})
		require.NoError(t, err)
		require.True(t, result.IsError, "query %q should be rejected like a blank query", query)
		require.Equal(t, "query must not be empty", textOf(t, result), "query %q", query)
	}
}

// Quote-free punctuation keeps the behaviour it had before exact phrases: a
// search, not a blank-query error.
func TestSearchTool_ExactPhraseQuoteFreePunctuationIsNotBlank(t *testing.T) {
	client := newExactPhraseClient(t)
	defer client.Close()
	ctx := context.Background()

	for _, query := range []string{"+", "-"} {
		require.Empty(t, mcpSearchSources(t, ctx, client, query), "query %q", query)
	}
}

func TestWebUIAPI_ExactPhraseDiscardedWithPunctuationIsBlank(t *testing.T) {
	baseURL := startExactPhraseWebUI(t)
	labelOnly := webUISearch(t, baseURL, url.Values{"label": {"phrasebook"}})
	require.NotEmpty(t, labelOnly.Results)

	for _, q := range nothingSearchableAroundPhrase {
		resp := webUISearch(t, baseURL, url.Values{"q": {q}})
		require.Empty(t, resp.Results, "q=%s", q)
		require.Zero(t, resp.Total, "q=%s", q)

		withLabel := webUISearch(t, baseURL, url.Values{"q": {q}, "label": {"phrasebook"}})
		require.Equal(t, webUISources(labelOnly), webUISources(withLabel),
			"q=%s with a label is a label-only search", q)
	}

	for _, q := range []string{"+", "-"} {
		withLabel := webUISearch(t, baseURL, url.Values{"q": {q}, "label": {"phrasebook"}})
		require.Empty(t, withLabel.Results, "quote-free q=%s stays a text search, not a label-only listing", q)
	}
}

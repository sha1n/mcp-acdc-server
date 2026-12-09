package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/stretchr/testify/require"
)

func TestSelectSearchResults_ReferencesOnePerSource(t *testing.T) {
	results := []search.SearchResult{
		{ChunkID: "a1", SourceID: "a", SourceURI: "acdc://a", ChunkURI: "acdc://a#one", Score: 5},
		{ChunkID: "a2", SourceID: "a", SourceURI: "acdc://a", ChunkURI: "acdc://a#two", Score: 4},
		{ChunkID: "b1", SourceID: "b", SourceURI: "acdc://b", ChunkURI: "acdc://b#one", Score: 3},
	}

	selected := selectSearchResults(results, config.SearchResultModeReferences, 10)

	require.Equal(t, []string{"a1", "b1"}, selectedIDs(selected))
}

func TestSelectSearchResults_ContentCapsPerSourceAndGlobalLimit(t *testing.T) {
	results := []search.SearchResult{
		{ChunkID: "a1", SourceID: "a"},
		{ChunkID: "a2", SourceID: "a"},
		{ChunkID: "a3", SourceID: "a"},
		{ChunkID: "b1", SourceID: "b"},
		{ChunkID: "c1", SourceID: "c"},
	}

	selected := selectSearchResults(results, config.SearchResultModeContent, 3)

	require.Equal(t, []string{"a1", "a2", "b1"}, selectedIDs(selected))
}

func TestSelectSearchResults_NonPositiveLimitReturnsNoResults(t *testing.T) {
	results := []search.SearchResult{{ChunkID: "a1", SourceID: "a"}}

	for _, limit := range []int{0, -1} {
		t.Run(fmt.Sprintf("limit=%d", limit), func(t *testing.T) {
			selected := selectSearchResults(results, config.SearchResultModeContent, limit)

			require.Empty(t, selected)
		})
	}
}

func TestFormatSearchResults_Provenance(t *testing.T) {
	result := search.SearchResult{
		SourceTitle: "Configuration",
		SourcePath:  "docs/reference/config.md",
		HeadingPath: []string{"Authentication", "API Keys"},
		ChunkURI:    "acdc://docs/reference/config#api-keys",
		StartLine:   84,
		EndLine:     112,
		Score:       3.5,
		Snippet:     []search.SnippetSpan{{Text: "rotate "}, {Text: "keys", Hit: true}},
		Content:     "Rotate keys safely.",
	}

	reference := formatSearchResults("keys", []search.SearchResult{result}, config.SearchResultModeReferences)
	require.Contains(t, reference, "docs/reference/config.md")
	require.Contains(t, reference, "Authentication > API Keys")
	require.Contains(t, reference, "lines 84-112")
	require.NotContains(t, reference, "Rotate keys safely.")
	require.Contains(t, reference, "\n  - rotate <mark>keys</mark>\n")

	content := formatSearchResults("keys", []search.SearchResult{result}, config.SearchResultModeContent)
	require.Contains(t, content, "Rotate keys safely.")
}

func TestFormatSearchResults_RendersSnippetSpans(t *testing.T) {
	tests := []struct {
		name  string
		spans []search.SnippetSpan
		want  string
	}{
		{
			name:  "hits are wrapped in mark",
			spans: []search.SnippetSpan{{Text: "rotate "}, {Text: "keys", Hit: true}, {Text: " and "}, {Text: "tokens", Hit: true}},
			want:  "rotate <mark>keys</mark> and <mark>tokens</mark>",
		},
		{
			name:  "text is not HTML-escaped",
			spans: []search.SnippetSpan{{Text: "a < b & c > d \"q\" "}, {Text: "R&D", Hit: true}},
			want:  "a < b & c > d \"q\" <mark>R&D</mark>",
		},
		{
			name:  "literal mark text in content passes through unhighlighted",
			spans: []search.SnippetSpan{{Text: "write <mark>x</mark> to "}, {Text: "highlight", Hit: true}},
			want:  "write <mark>x</mark> to <mark>highlight</mark>",
		},
		{
			name:  "ellipses at omissions are kept",
			spans: []search.SnippetSpan{{Text: "…before "}, {Text: "hit", Hit: true}, {Text: " after…"}},
			want:  "…before <mark>hit</mark> after…",
		},
		{
			name:  "line feed becomes a space",
			spans: []search.SnippetSpan{{Text: "one\ntwo "}, {Text: "x\ny", Hit: true}},
			want:  "one two <mark>x y</mark>",
		},
		{
			name:  "carriage return and line feed become one space",
			spans: []search.SnippetSpan{{Text: "one\r\ntwo "}, {Text: "x\r\ny", Hit: true}},
			want:  "one two <mark>x y</mark>",
		},
		{
			name:  "carriage return becomes a space",
			spans: []search.SnippetSpan{{Text: "one\rtwo "}, {Text: "x\ry", Hit: true}},
			want:  "one two <mark>x y</mark>",
		},
		{
			name:  "line separator becomes a space",
			spans: []search.SnippetSpan{{Text: "one\u2028two "}, {Text: "x\u2028y", Hit: true}},
			want:  "one two <mark>x y</mark>",
		},
		{
			name:  "paragraph separator becomes a space",
			spans: []search.SnippetSpan{{Text: "one\u2029two "}, {Text: "x\u2029y", Hit: true}},
			want:  "one two <mark>x y</mark>",
		},
		{
			name:  "vertical tab becomes a space",
			spans: []search.SnippetSpan{{Text: "one\u000btwo "}, {Text: "x\u000by", Hit: true}},
			want:  "one two <mark>x y</mark>",
		},
		{
			name:  "form feed becomes a space",
			spans: []search.SnippetSpan{{Text: "one\u000ctwo "}, {Text: "x\u000cy", Hit: true}},
			want:  "one two <mark>x y</mark>",
		},
		{
			name:  "next line becomes a space",
			spans: []search.SnippetSpan{{Text: "one\u0085two "}, {Text: "x\u0085y", Hit: true}},
			want:  "one two <mark>x y</mark>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := search.SearchResult{SourceTitle: "Doc", ChunkURI: "acdc://doc", Snippet: tt.spans}

			output := formatSearchResults("q", []search.SearchResult{result}, config.SearchResultModeReferences)

			require.Equal(t, tt.want, snippetLine(t, output))
		})
	}
}

// snippetLine returns the snippet line of the single result in output, the
// third line of its entry, without its list marker.
func snippetLine(t *testing.T, output string) string {
	t.Helper()
	lines := strings.Split(output, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "- **") {
			require.Greater(t, len(lines), i+3, "output %q is truncated", output)
			require.Empty(t, lines[i+3], "the snippet must be a single line in %q", output)
			snippet, ok := strings.CutPrefix(lines[i+2], "  - ")
			require.True(t, ok, "missing snippet line in %q", output)
			return snippet
		}
	}
	require.Fail(t, "no result entry", output)
	return ""
}

func selectedIDs(results []search.SearchResult) []string {
	ids := make([]string, 0, len(results))
	for _, result := range results {
		ids = append(ids, result.ChunkID)
	}
	return ids
}

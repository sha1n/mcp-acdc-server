package integration

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/require"
)

// TestSearchTool_SnippetsArePlainSingleLines pins the MCP search snippet
// contract (#270): each result's snippet is one line of plain text with no
// markdown link, destination or fence, at most 200 runes besides ellipses,
// with <mark> around visible hits only.
func TestSearchTool_SnippetsArePlainSingleLines(t *testing.T) {
	filler := strings.Repeat("Lorem ipsum dolor sit amet, consectetur adipiscing elit.\n\n", 12)
	client := testkit.NewStdioTestClient(t, &testkit.ContentDirOptions{
		CrossRef:   true,
		ResultMode: "references",
		Resources: map[string]string{
			"configuration.md": "---\nname: Configuration Reference\ndescription: Server settings\n---\n" +
				"# Flags\n\n" + filler + "Every configuration flag also has an environment variable.\n\n" +
				"```yaml\nsearch:\n  max_results: 10\n```\n",
			"guide.md": "---\nname: Guide\ndescription: Getting started\n---\n" +
				"# Setup\n\nSee [Configuration Reference](configuration.md) for every flag.\n\n" +
				"## Example\n\n```sh\nacdc-mcp --content-dir ./content\n```\n",
			"handbook.md": "---\nname: Configuration Handbook\ndescription: Operations\n---\n" +
				"# Operations\n\n" + filler,
			"linebreaks.md": "---\nname: Line Breaks\ndescription: Entities\n---\n" +
				"Set configuration&NewLine;next, configuration&#10;then configuration&#13;and " +
				"configuration\u2028or configuration\u2029done.\n",
		},
	})
	defer client.Close()

	output := callTextTool(t, context.Background(), client, "search", map[string]any{"query": "configuration"})

	results := searchSnippets(t, output)
	require.Len(t, results, 4, "every document matches the query:\n%s", output)
	for _, result := range results {
		uri, snippet := result.uri, result.snippet
		require.NotContains(t, snippet, "](", "%s snippet keeps link syntax: %q", uri, snippet)
		require.NotContains(t, snippet, "://", "%s snippet keeps a link destination: %q", uri, snippet)
		require.NotContains(t, snippet, "```", "%s snippet keeps a code fence: %q", uri, snippet)
		require.False(t, strings.ContainsAny(snippet, "\r\u2028\u2029"), "%s snippet holds a line break: %q", uri, snippet)
		visible := strings.NewReplacer("<mark>", "", "</mark>", "", "…", "").Replace(snippet)
		require.LessOrEqual(t, utf8.RuneCountInString(visible), 200, "%s snippet exceeds the bound: %q", uri, snippet)
	}
	require.Contains(t, snippetOf(t, results, "acdc://guide"), "<mark>Configuration</mark> Reference",
		"the hit in visible link text stays marked")
	handbook := snippetOf(t, results, "acdc://handbook")
	require.True(t, strings.HasSuffix(handbook, "…"),
		"a title-only match shows a bounded start of the body: %q", handbook)
	require.Contains(t, snippetOf(t, results, "acdc://linebreaks"), "<mark>configuration</mark>",
		"hits next to decoded line breaks stay marked")
}

type searchSnippet struct {
	uri, snippet string
}

// snippetOf returns the snippet of the single result whose chunk URI belongs
// to sourceURI.
func snippetOf(t *testing.T, results []searchSnippet, sourceURI string) string {
	t.Helper()
	var found []string
	for _, result := range results {
		if result.uri == sourceURI || strings.HasPrefix(result.uri, sourceURI+"#") {
			found = append(found, result.snippet)
		}
	}
	require.Len(t, found, 1, "expected one result from %s in %v", sourceURI, results)
	return found[0]
}

// searchSnippets lists each result's full chunk URI and snippet, the third
// line of the entry, in output order. An entry must hold exactly its three lines before the blank
// separator and the next entry, so a multi-line snippet fails.
func searchSnippets(t *testing.T, output string) []searchSnippet {
	t.Helper()
	var snippets []searchSnippet
	lines := strings.Split(output, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "- **") {
			continue
		}
		_, link, ok := strings.Cut(line, " · [")
		require.True(t, ok, "result line without a citation: %q", line)
		uri, _, _ := strings.Cut(link, "]")
		entry := entryLines(lines[i+1:])
		require.Len(t, entry, 2, "the %s entry must be citation, breadcrumb and one snippet line in:\n%s", uri, output)
		snippet, ok := strings.CutPrefix(entry[1], "  - ")
		require.True(t, ok, "missing snippet line for %s in:\n%s", uri, output)
		snippets = append(snippets, searchSnippet{uri: uri, snippet: snippet})
	}
	return snippets
}

// entryLines returns the non-blank lines up to the next result entry.
func entryLines(lines []string) []string {
	var entry []string
	for _, line := range lines {
		if strings.HasPrefix(line, "- **") {
			break
		}
		if strings.TrimSpace(line) != "" {
			entry = append(entry, line)
		}
	}
	return entry
}

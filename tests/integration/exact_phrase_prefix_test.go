package integration

import (
	"context"
	"net/url"
	"testing"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/require"
)

// prefixPhraseFixture holds documents where the last word of "environment
// variable" appears whole, extended, or only next to a variant of an earlier
// word. Titles avoid the phrase words so that only content decides.
func prefixPhraseFixture() map[string]string {
	doc := func(name, body string) string {
		return "---\nname: " + name + "\ndescription: Fixture\n---\n" + body + "\n"
	}
	return map[string]string{
		"plural.md":     doc("Alpha", "Set the environment variables before you start."),
		"singular.md":   doc("Bravo", "Set the environment variable once."),
		"earlier.md":    doc("Charlie", "Both environments variable here."),
		"apart.md":      doc("Delta", "The environment and variables differ."),
		"variance.md":   doc("Echo", "Report the variance."),
		"covariance.md": doc("Foxtrot", "Report the covariance."),
	}
}

func TestSearchTool_ExactPhraseLastWordIsPrefix(t *testing.T) {
	client := testkit.NewStdioTestClient(t, &testkit.ContentDirOptions{
		ResultMode: "references",
		Resources:  prefixPhraseFixture(),
	})
	defer client.Close()
	ctx := context.Background()

	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{name: "expanded last word", query: `"environment variable"`, want: []string{"acdc://plural", "acdc://singular"}},
		{name: "single short word", query: `"var"`, want: []string{
			"acdc://apart", "acdc://earlier", "acdc://plural", "acdc://singular", "acdc://variance",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, mcpSearchSources(t, ctx, client, tt.query))
		})
	}

	t.Run("snippet marks the expanded word", func(t *testing.T) {
		output := callTextTool(t, ctx, client, "search", map[string]any{"query": `"environment variable"`})
		results := searchSnippets(t, output)
		require.Contains(t, snippetOf(t, results, "acdc://plural"), "<mark>environment variables</mark>")
		require.Contains(t, snippetOf(t, results, "acdc://singular"), "<mark>environment variable</mark>")
	})
}

func TestWebUIAPI_ExactPhraseLastWordIsPrefix(t *testing.T) {
	baseURL, _ := testkit.StartSSE(t,
		&testkit.ContentDirOptions{Resources: prefixPhraseFixture()},
		&testkit.FlagOptions{UIEnabled: true})

	resp := webUISearch(t, baseURL, url.Values{"q": {`"environment variable"`}})
	require.Equal(t, []string{"acdc://plural", "acdc://singular"}, webUISources(resp))
	for _, r := range resp.Results {
		if r.SourceURI == "acdc://plural" {
			require.Contains(t, r.Snippet, "<mark>environment variables</mark>")
		}
	}
}

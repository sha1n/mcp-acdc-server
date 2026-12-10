package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/require"
)

// TestSearchTool_LinkDestinationsAreNotSearchable pins #272: with --cross-ref
// rewriting relative links to resource URIs, link destinations are not
// searchable content, link text still is, and content mode still returns the
// chunk body verbatim with its rewritten links.
func TestSearchTool_LinkDestinationsAreNotSearchable(t *testing.T) {
	client := testkit.NewStdioTestClient(t, &testkit.ContentDirOptions{
		CrossRef:   true,
		ResultMode: "content",
		Resources: map[string]string{
			"reference.md": "---\nname: Settings Reference\ndescription: Server settings\n---\n" +
				"# Flags\n\nEvery flag has an environment variable.\n",
			"guide.md": "---\nname: Guide\ndescription: Getting started\n---\n" +
				"# Setup\n\nInstall the widget first.\n\n" +
				"## See Also\n\n- [Settings Reference](reference.md)\n- [Release notes](notes/zeppelin/index.md)\n",
		},
	})
	defer client.Close()
	ctx := context.Background()
	schema := searchOutputSchema(t, ctx, client)

	t.Run("scheme only in rewritten link targets", func(t *testing.T) {
		result, err := client.CallTool(ctx, "search", map[string]any{"query": "acdc"})
		require.NoError(t, err)
		require.False(t, result.IsError)
		text := textOf(t, result)
		require.Contains(t, text, "No results found for 'acdc'", "link targets matched the URI scheme:\n%s", text)
		require.Equal(t, []any{}, validatedStructuredContent(t, schema, result)["results"])
	})

	t.Run("path segment only in a link target", func(t *testing.T) {
		text := callTextTool(t, ctx, client, "search", map[string]any{"query": "zeppelin"})
		require.Contains(t, text, "No results found for 'zeppelin'", "a link target path matched:\n%s", text)
	})

	t.Run("link text stays searchable and content stays raw", func(t *testing.T) {
		result, err := client.CallTool(ctx, "search", map[string]any{"query": "release"})
		require.NoError(t, err)
		require.False(t, result.IsError)
		text := textOf(t, result)
		entries := structuredEntries(t, validatedStructuredContent(t, schema, result))
		require.Len(t, entries, 1, "only the See Also chunk shows the link text:\n%s", text)

		entry := entries[0]
		require.True(t, strings.HasPrefix(entry["uri"].(string), "acdc://guide"), "unexpected hit %v", entry["uri"])
		snippet := entry["snippet"].(string)
		require.Contains(t, snippet, "<mark>Release</mark> notes", "link text stays marked")
		require.NotContains(t, snippet, "://", "snippet keeps a link destination: %q", snippet)

		content := entry["content"].(string)
		require.Contains(t, content, "[Settings Reference](acdc://reference)", "content mode keeps rewritten links verbatim")
		require.Contains(t, content, "[Release notes](notes/zeppelin/index.md)", "content mode keeps link destinations verbatim")
		require.Contains(t, text, content, "text output carries the raw chunk body")
	})
}

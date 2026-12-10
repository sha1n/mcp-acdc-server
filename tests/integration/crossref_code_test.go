package integration

import (
	"context"
	"testing"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/require"
)

// TestReadTool_CrossRefKeepsCodeLinksVerbatim pins #271: with cross-ref
// enabled, read rewrites prose links but leaves links inside fenced code
// blocks and code spans verbatim.
func TestReadTool_CrossRefKeepsCodeLinksVerbatim(t *testing.T) {
	client := testkit.NewStdioTestClient(t, &testkit.ContentDirOptions{
		CrossRef: true,
		Resources: map[string]string{
			"guides/authoring.md": "---\nname: Authoring\ndescription: Authoring guide\n---\n" +
				"# Cross-Referencing\n\n" +
				"See [Configuration Reference](../reference/configuration.md).\n\n" +
				"Write `[Inline](../reference/configuration.md)` in prose.\n\n" +
				"```markdown\n[Fenced](../reference/configuration.md)\n```\n",
			"reference/configuration.md": "---\nname: Configuration\ndescription: Settings\n---\n# Configuration\n",
		},
	})
	defer client.Close()

	readText := callTextTool(t, context.Background(), client, "read", map[string]any{"uri": "acdc://guides/authoring"})

	require.Contains(t, readText, "See [Configuration Reference](acdc://reference/configuration).")
	require.Contains(t, readText, "`[Inline](../reference/configuration.md)`")
	require.Contains(t, readText, "```markdown\n[Fenced](../reference/configuration.md)\n```")
}

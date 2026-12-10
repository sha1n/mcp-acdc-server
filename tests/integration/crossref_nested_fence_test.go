package integration

import (
	"context"
	"testing"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/require"
)

// TestReadTool_CrossRefFragmentKeepsNestedFenceLinks pins that a fragment read
// returns the same section bytes as a full read when an outer fence wraps a
// nested fence, and that a link inside the outer fence stays relative in both.
func TestReadTool_CrossRefFragmentKeepsNestedFenceLinks(t *testing.T) {
	const section = "````markdown\n```sh\nacdc-mcp\n```\n\nSee [Other](other.md).\n````\n"
	client := testkit.NewStdioTestClient(t, &testkit.ContentDirOptions{
		CrossRef: true,
		Resources: map[string]string{
			"guide.md": "---\nname: Guide\ndescription: Guide\n---\n" + section + "\n# Next\n\nText.\n",
			"other.md": "---\nname: Other\ndescription: Other\n---\n# Other\n",
		},
	})
	defer client.Close()
	ctx := context.Background()

	full := callTextTool(t, ctx, client, "read", map[string]any{"uri": "acdc://guide"})
	fragment := callTextTool(t, ctx, client, "read", map[string]any{"uri": "acdc://guide#document"})

	require.Contains(t, full, section)
	require.Contains(t, fragment, "See [Other](other.md).")
	require.Equal(t, section, fragment)
}

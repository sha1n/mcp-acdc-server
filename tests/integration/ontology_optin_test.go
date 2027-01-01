package integration

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const optInManifest = `server:
  name: test
  version: "1.0"
  instructions: test instructions
index:
  include:
    - docs/**/*.md
`

const optInEntityDoc = "---\nname: Checkout\nontology:\n  id: checkout\n  type: module\n---\n# Checkout\n\nThe checkout module.\n"

func listToolsByName(t *testing.T, client *testkit.TestClient) map[string]*mcp.Tool {
	t.Helper()
	result, err := client.ListTools(context.Background())
	require.NoError(t, err)
	tools := map[string]*mcp.Tool{}
	for _, tool := range result.Tools {
		tools[tool.Name] = tool
	}
	return tools
}

func toolNamesOf(tools map[string]*mcp.Tool) []string {
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	return names
}

func TestOntologyOptIn_StdioToolsList(t *testing.T) {
	cases := []struct {
		name          string
		manifest      string
		want          []string
		hasGraphDepth bool
	}{
		{name: "disabled by default", manifest: optInManifest, want: []string{"search", "read"}},
		{
			name:          "enabled in manifest",
			manifest:      optInManifest + "ontology:\n  enabled: true\n",
			want:          []string{"search", "read", "get_entity_subgraph", "get_blast_radius", "check_boundary"},
			hasGraphDepth: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testkit.NewStdioTestClient(t, &testkit.ContentDirOptions{
				Metadata: tc.manifest,
				Files:    map[string]string{"docs/checkout.md": optInEntityDoc},
			})
			defer client.Close()

			tools := listToolsByName(t, client)

			assert.ElementsMatch(t, tc.want, toolNamesOf(tools))
			require.Contains(t, tools, "search")
			props := schemaProperties(t, tools["search"])
			if tc.hasGraphDepth {
				assert.Contains(t, props, "graph_depth")
				assert.Contains(t, tools["search"].Description, "ONTOLOGY CONTEXT")
			} else {
				assert.NotContains(t, props, "graph_depth")
				assert.NotContains(t, tools["search"].Description, "ONTOLOGY CONTEXT")
			}
		})
	}
}

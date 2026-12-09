package integration

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/require"
)

// TestSearchTool_StructuredContent pins the structured search contract (#276):
// search declares an outputSchema and returns structuredContent that validates
// against it and mirrors the unchanged text output.
func TestSearchTool_StructuredContent(t *testing.T) {
	tests := []struct {
		name        string
		mode        string
		wantContent bool
	}{
		{name: "references mode", mode: "references", wantContent: false},
		{name: "content mode", mode: "content", wantContent: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testkit.NewStdioTestClient(t, &testkit.ContentDirOptions{
				ResultMode: tt.mode,
				Resources: map[string]string{
					"guide.md": "---\nname: Guide\ndescription: Getting started\n---\n" +
						"# Setup\n\nInstall the widget before anything else.\n\n" +
						"## Tuning\n\nTune the widget with flags.\n",
					"notes.md": "---\nname: Notes\ndescription: Field notes\n---\n" +
						"Widget notes from the field.\n",
				},
			})
			defer client.Close()
			ctx := context.Background()

			schema := searchOutputSchema(t, ctx, client)

			result, err := client.CallTool(ctx, "search", map[string]any{"query": "widget"})
			require.NoError(t, err)
			require.False(t, result.IsError)
			require.Len(t, result.Content, 1, "text content stays a single item")
			text := textOf(t, result)
			output := validatedStructuredContent(t, schema, result)

			require.Equal(t, "widget", output["query"])
			results := structuredEntries(t, output)
			textResults := citedSnippets(t, text)
			require.NotEmpty(t, textResults)
			require.Len(t, results, len(textResults), "structured and text results differ:\n%s", text)
			for i, entry := range results {
				require.Equal(t, textResults[i].uri, entry["uri"], "result %d", i)
				require.Equal(t, textResults[i].snippet, entry["snippet"], "result %d", i)
				for _, field := range []string{"sourceUri", "sourceTitle", "sourcePath", "headingPath", "startLine", "endLine", "score"} {
					require.Contains(t, entry, field, "result %d", i)
				}
				require.Contains(t, text, "**"+entry["sourceTitle"].(string)+"**")
				if tt.wantContent {
					content, ok := entry["content"].(string)
					require.True(t, ok, "content mode result %d lacks content: %v", i, entry)
					require.NotEmpty(t, content)
					require.Contains(t, text, content)
				} else {
					require.NotContains(t, entry, "content", "references mode result %d carries content", i)
				}
			}

			empty, err := client.CallTool(ctx, "search", map[string]any{"query": "zzqqxxnomatch"})
			require.NoError(t, err)
			require.Contains(t, textOf(t, empty), "No results found for 'zzqqxxnomatch'")
			emptyOutput := validatedStructuredContent(t, schema, empty)
			require.Equal(t, "zzqqxxnomatch", emptyOutput["query"])
			require.Equal(t, []any{}, emptyOutput["results"], "empty results must be [] (never null or absent)")
		})
	}
}

func searchOutputSchema(t *testing.T, ctx context.Context, client *testkit.TestClient) *jsonschema.Resolved {
	t.Helper()
	return resolveSchema(t, searchOutputSchemaJSON(t, ctx, client))
}

func validatedStructuredContent(t *testing.T, schema *jsonschema.Resolved, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	require.NotNil(t, result.StructuredContent, "search returned no structuredContent")
	raw, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	var instance any
	require.NoError(t, json.Unmarshal(raw, &instance))
	require.NoError(t, schema.Validate(instance), "structuredContent violates the outputSchema: %s", raw)
	output, ok := instance.(map[string]any)
	require.True(t, ok, "structuredContent must be a JSON object: %s", raw)
	return output
}

func structuredEntries(t *testing.T, output map[string]any) []map[string]any {
	t.Helper()
	list, ok := output["results"].([]any)
	require.True(t, ok, "results must be a JSON array: %v", output["results"])
	entries := make([]map[string]any, 0, len(list))
	for _, item := range list {
		entry, ok := item.(map[string]any)
		require.True(t, ok, "result entry must be a JSON object: %v", item)
		entries = append(entries, entry)
	}
	return entries
}

// citedSnippets lists each result's chunk URI and snippet line in output order.
// Unlike searchSnippets it tolerates the chunk body that content mode appends
// after the snippet line.
func citedSnippets(t *testing.T, output string) []searchSnippet {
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
		require.Less(t, i+2, len(lines), "truncated %s entry in:\n%s", uri, output)
		snippet, ok := strings.CutPrefix(lines[i+2], "  - ")
		require.True(t, ok, "missing snippet line for %s in:\n%s", uri, output)
		snippets = append(snippets, searchSnippet{uri: uri, snippet: snippet})
	}
	return snippets
}

func textOf(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	for _, item := range result.Content {
		if content, ok := item.(*mcp.TextContent); ok {
			return content.Text
		}
	}
	t.Fatal("tool result did not contain text content")
	return ""
}

// TestSearchTool_OutputSchemaPinned pins the advertised outputSchema so it
// cannot be widened (nullable arrays, optional fields, non-integer lines)
// without failing, which validating emitted successes alone cannot detect.
func TestSearchTool_OutputSchemaPinned(t *testing.T) {
	client := testkit.NewStdioTestClient(t, &testkit.ContentDirOptions{
		Resources: map[string]string{"guide.md": "---\nname: Guide\ndescription: Guide\n---\n# Setup\n\nWidget.\n"},
	})
	defer client.Close()
	ctx := context.Background()

	raw := searchOutputSchemaJSON(t, ctx, client)
	require.Equal(t, "object", raw["type"], "root type")
	require.ElementsMatch(t, []any{"query", "results"}, raw["required"], "root required")

	properties := schemaObject(t, raw, "properties")
	require.Equal(t, "string", schemaObject(t, properties, "query")["type"], "query type")
	results := schemaObject(t, properties, "results")
	require.Equal(t, "array", results["type"], "results type must be a non-nullable array")

	item := schemaObject(t, results, "items")
	require.Equal(t, "object", item["type"], "result item type")
	require.ElementsMatch(t, []any{
		"uri", "sourceUri", "sourceTitle", "sourcePath", "headingPath",
		"startLine", "endLine", "score", "snippet",
	}, item["required"], "result required fields (content is optional)")

	fields := schemaObject(t, item, "properties")
	wantTypes := map[string]string{
		"uri": "string", "sourceUri": "string", "sourceTitle": "string", "sourcePath": "string",
		"headingPath": "array", "startLine": "integer", "endLine": "integer",
		"score": "number", "snippet": "string", "content": "string",
	}
	require.Len(t, fields, len(wantTypes), "result properties")
	for field, want := range wantTypes {
		require.Equal(t, want, schemaObject(t, fields, field)["type"], "%s type", field)
	}
	require.Equal(t, "string", schemaObject(t, schemaObject(t, fields, "headingPath"), "items")["type"], "headingPath item type")

	schema := resolveSchema(t, raw)
	valid := func() map[string]any {
		return map[string]any{
			"uri": "acdc://guide#setup", "sourceUri": "acdc://guide", "sourceTitle": "Guide",
			"sourcePath": "guide.md", "headingPath": []any{"Setup"}, "startLine": 1, "endLine": 2,
			"score": 0.5, "snippet": "<mark>Widget</mark>",
		}
	}
	require.NoError(t, schema.Validate(map[string]any{"query": "q", "results": []any{valid()}}), "baseline instance")

	withContent := valid()
	withContent["content"] = "Widget."
	require.NoError(t, schema.Validate(map[string]any{"query": "q", "results": []any{withContent}}), "content mode instance")

	invalid := []struct {
		name   string
		mutate func(root map[string]any, result map[string]any)
	}{
		{name: "null results", mutate: func(root, _ map[string]any) { root["results"] = nil }},
		{name: "missing results", mutate: func(root, _ map[string]any) { delete(root, "results") }},
		{name: "missing query", mutate: func(root, _ map[string]any) { delete(root, "query") }},
		{name: "null headingPath", mutate: func(_, result map[string]any) { result["headingPath"] = nil }},
		{name: "missing uri", mutate: func(_, result map[string]any) { delete(result, "uri") }},
		{name: "missing snippet", mutate: func(_, result map[string]any) { delete(result, "snippet") }},
		{name: "non-integer startLine", mutate: func(_, result map[string]any) { result["startLine"] = 1.5 }},
		{name: "non-integer endLine", mutate: func(_, result map[string]any) { result["endLine"] = 2.5 }},
		{name: "null content", mutate: func(_, result map[string]any) { result["content"] = nil }},
		{name: "string score", mutate: func(_, result map[string]any) { result["score"] = "high" }},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			result := valid()
			root := map[string]any{"query": "q", "results": []any{result}}
			tt.mutate(root, result)
			require.Error(t, schema.Validate(root), "schema accepts an instance with %s", tt.name)
		})
	}
}

func searchOutputSchemaJSON(t *testing.T, ctx context.Context, client *testkit.TestClient) map[string]any {
	t.Helper()
	tools, err := client.ListTools(ctx)
	require.NoError(t, err)
	for _, tool := range tools.Tools {
		if tool.Name != "search" {
			continue
		}
		require.NotNil(t, tool.OutputSchema, "search declares no outputSchema")
		raw, err := json.Marshal(tool.OutputSchema)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(raw, &decoded))
		return decoded
	}
	t.Fatal("search tool not listed")
	return nil
}

func resolveSchema(t *testing.T, raw map[string]any) *jsonschema.Resolved {
	t.Helper()
	encoded, err := json.Marshal(raw)
	require.NoError(t, err)
	var schema jsonschema.Schema
	require.NoError(t, json.Unmarshal(encoded, &schema))
	resolved, err := schema.Resolve(nil)
	require.NoError(t, err)
	return resolved
}

func schemaObject(t *testing.T, parent map[string]any, key string) map[string]any {
	t.Helper()
	child, ok := parent[key].(map[string]any)
	require.True(t, ok, "schema %q is not an object: %v", key, parent[key])
	return child
}

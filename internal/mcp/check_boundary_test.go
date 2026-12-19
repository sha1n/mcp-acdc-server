package mcp

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/sha1n/mcp-acdc-server/internal/ontology/guard"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The check_boundary text is "<allow|deny>\n<message>" and the structured
// message is <message>. Deny messages are guard's steering text. Allow
// messages name why, with the normalized path and entity labels:
//   - unowned:            "<path> is not owned by any module or contract."
//   - own module:         "<path> is owned by module <active>."
//   - implemented contract: "<path> is part of contract <C>, which <active> implements."

// countingRevalidator counts Revalidate calls.
type countingRevalidator struct{ calls atomic.Int32 }

func (r *countingRevalidator) Revalidate(context.Context) { r.calls.Add(1) }

func callCheckBoundary(t *testing.T, graphs GraphSource, args CheckBoundaryArgument) (*mcp.CallToolResult, *CheckBoundaryOutput, error) {
	t.Helper()
	handler := NewCheckBoundaryToolHandler(slog.New(slog.DiscardHandler), graphs, noopRevalidator{})
	return handler(context.Background(), &mcp.CallToolRequest{}, args)
}

// boundaryOutput decodes the structured output whether the handler sets
// CallToolResult.StructuredContent or returns the typed output value.
func boundaryOutput(t *testing.T, result *mcp.CallToolResult, out *CheckBoundaryOutput) map[string]any {
	t.Helper()
	require.NotNil(t, result)
	var value any = out
	if result.StructuredContent != nil {
		value = result.StructuredContent
	}
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	require.NotEqual(t, "null", string(raw), "check_boundary returned no structured content")
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	return decoded
}

func assertBoundaryResult(t *testing.T, result *mcp.CallToolResult, out *CheckBoundaryOutput, allowed bool, message string) {
	t.Helper()
	require.NotNil(t, result)
	assert.False(t, result.IsError, "a decision is a normal result")
	verdict := "deny"
	if allowed {
		verdict = "allow"
	}
	assert.Equal(t, verdict+"\n"+message, toolText(t, result))
	assert.Equal(t, map[string]any{"allowed": allowed, "message": message}, boundaryOutput(t, result, out))
}

func expectedDeny(t *testing.T, g *ontology.Graph, active, path string) string {
	t.Helper()
	d, err := guard.NewChecker(g).Check(active, path)
	require.NoError(t, err)
	require.False(t, d.Allowed)
	require.NotEmpty(t, d.Message)
	return d.Message
}

func TestCheckBoundaryTool_AllowsOwnPath(t *testing.T) {
	result, out, err := callCheckBoundary(t, &countingGraphSource{graph: fixtureGraph(t)},
		CheckBoundaryArgument{ActiveModule: "checkout", Path: "services/checkout/cart.go"})

	require.NoError(t, err)
	assertBoundaryResult(t, result, out, true, "services/checkout/cart.go is owned by module checkout.")
}

func TestCheckBoundaryTool_AllowsImplementedContractPath(t *testing.T) {
	result, out, err := callCheckBoundary(t, &countingGraphSource{graph: fixtureGraph(t)},
		CheckBoundaryArgument{ActiveModule: "checkout", Path: "services/checkout/api/v1.proto"})

	require.NoError(t, err)
	assertBoundaryResult(t, result, out, true, "services/checkout/api/v1.proto is part of contract checkout-api, which checkout implements.")
}

func TestCheckBoundaryTool_AllowsUnownedPath(t *testing.T) {
	result, out, err := callCheckBoundary(t, &countingGraphSource{graph: fixtureGraph(t)},
		CheckBoundaryArgument{ActiveModule: "cart", Path: "docs/notes.md"})

	require.NoError(t, err)
	assertBoundaryResult(t, result, out, true, "docs/notes.md is not owned by any module or contract.")
}

func TestCheckBoundaryTool_AllowReasonUsesNormalizedPath(t *testing.T) {
	result, out, err := callCheckBoundary(t, &countingGraphSource{graph: fixtureGraph(t)},
		CheckBoundaryArgument{ActiveModule: "checkout", Path: "./services/checkout/../checkout/cart.go"})

	require.NoError(t, err)
	assertBoundaryResult(t, result, out, true, "services/checkout/cart.go is owned by module checkout.")
}

func TestCheckBoundaryTool_DeniesOtherModulePath(t *testing.T) {
	g := fixtureGraph(t)
	want := expectedDeny(t, g, "cart", "services/checkout/cart.go")
	require.Equal(t, "services/checkout/cart.go is owned by module checkout. Do not edit it from cart; use its public contracts: checkout-api.", want)

	result, out, err := callCheckBoundary(t, &countingGraphSource{graph: g},
		CheckBoundaryArgument{ActiveModule: "cart", Path: "services/checkout/cart.go"})

	require.NoError(t, err, "deny is not a tool error")
	assertBoundaryResult(t, result, out, false, want)
}

func TestCheckBoundaryTool_DeniesContractNotImplemented(t *testing.T) {
	g := fixtureGraph(t)
	want := expectedDeny(t, g, "cart", "services/checkout/api/v1.proto")
	require.Equal(t, "services/checkout/api/v1.proto is part of contract checkout-api, implemented by checkout. Do not edit it from cart; depend on checkout-api instead.", want)

	result, out, err := callCheckBoundary(t, &countingGraphSource{graph: g},
		CheckBoundaryArgument{ActiveModule: "cart", Path: "services/checkout/api/v1.proto"})

	require.NoError(t, err, "deny is not a tool error")
	assertBoundaryResult(t, result, out, false, want)
}

func TestCheckBoundaryTool_InvalidArgumentsAreErrors(t *testing.T) {
	cases := []struct {
		name string
		args CheckBoundaryArgument
		want string
	}{
		{name: "unknown module", args: CheckBoundaryArgument{ActiveModule: "nope", Path: "services/checkout/x.go"}, want: `"nope"`},
		{name: "non-module", args: CheckBoundaryArgument{ActiveModule: "checkout-api", Path: "services/checkout/x.go"}, want: "not a module"},
		{name: "empty module", args: CheckBoundaryArgument{ActiveModule: "", Path: "services/checkout/x.go"}, want: "active module"},
		{name: "absolute path", args: CheckBoundaryArgument{ActiveModule: "checkout", Path: "/etc/passwd"}, want: "relative"},
		{name: "escaping path", args: CheckBoundaryArgument{ActiveModule: "checkout", Path: "../other/x.go"}, want: "escapes"},
		{name: "escaping after clean", args: CheckBoundaryArgument{ActiveModule: "checkout", Path: "services/../../x.go"}, want: "escapes"},
		{name: "empty path", args: CheckBoundaryArgument{ActiveModule: "checkout", Path: ""}, want: "path"},
		{name: "dot path", args: CheckBoundaryArgument{ActiveModule: "checkout", Path: "."}, want: `"."`},
		{name: "path cleaning to root", args: CheckBoundaryArgument{ActiveModule: "checkout", Path: "dir/.."}, want: `"dir/.."`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, _, err := callCheckBoundary(t, &countingGraphSource{graph: fixtureGraph(t)}, tc.args)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.Nil(t, result)
		})
	}
}

// With no indexed entities there is no verdict: the handler fails with the
// no-entities text and returns no structured output.
func TestCheckBoundaryTool_NoEntitiesIndexed(t *testing.T) {
	empty, _ := ontology.Build(nil)
	sources := map[string]GraphSource{
		"nil source":  nil,
		"nil graph":   &countingGraphSource{},
		"empty graph": &countingGraphSource{graph: empty},
	}
	for name, source := range sources {
		t.Run(name, func(t *testing.T) {
			result, out, err := callCheckBoundary(t, source, CheckBoundaryArgument{ActiveModule: "checkout", Path: "services/checkout/x.go"})

			assert.Nil(t, out, "no verdict without entities")
			if err != nil {
				assert.Equal(t, noEntitiesText, err.Error())
				assert.Nil(t, result)
				return
			}
			require.NotNil(t, result)
			assert.True(t, result.IsError)
			assert.Nil(t, result.StructuredContent)
			assert.Equal(t, noEntitiesText, toolText(t, result))
		})
	}
}

func TestCreateServer_CheckBoundaryWithoutEntitiesIsAToolErrorOverSession(t *testing.T) {
	session, _ := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, nil)

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      ToolNameCheckBoundary,
		Arguments: map[string]any{"active_module": "checkout", "path": "services/checkout/x.go"},
	})

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.True(t, result.IsError)
	assert.Equal(t, noEntitiesText, toolText(t, result))
	assert.Nil(t, result.StructuredContent, "no structured verdict without entities")
}

func TestCreateServer_CheckBoundaryRejectsEmptyOrRootPathOverSession(t *testing.T) {
	session, _ := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, ontologyDocs())

	for _, p := range []string{"", ".", "dir/.."} {
		t.Run(p, func(t *testing.T) {
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      ToolNameCheckBoundary,
				Arguments: map[string]any{"active_module": "checkout", "path": p},
			})

			require.NoError(t, err)
			require.NotNil(t, result)
			assert.True(t, result.IsError, "path %q is a tool error", p)
			assert.Nil(t, result.StructuredContent)
		})
	}
}

func TestCreateServer_CheckBoundaryNormalizesInteriorParentOverSession(t *testing.T) {
	session, _ := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, ontologyDocs())

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      ToolNameCheckBoundary,
		Arguments: map[string]any{"active_module": "checkout", "path": "a/../b/x.go"},
	})

	require.NoError(t, err)
	assertBoundaryResult(t, result, nil, true, "b/x.go is not owned by any module or contract.")
}

func TestCheckBoundaryTool_RevalidatesAndLoadsGraphOncePerCall(t *testing.T) {
	source := &countingGraphSource{graph: fixtureGraph(t)}
	revalidator := &countingRevalidator{}
	handler := NewCheckBoundaryToolHandler(slog.New(slog.DiscardHandler), source, revalidator)

	_, _, err := handler(context.Background(), &mcp.CallToolRequest{}, CheckBoundaryArgument{ActiveModule: "cart", Path: "services/checkout/x.go"})

	require.NoError(t, err)
	assert.Equal(t, int32(1), source.calls.Load())
	assert.Equal(t, int32(1), revalidator.calls.Load())
}

func TestDefaultToolMetadata_CheckBoundaryDescription(t *testing.T) {
	meta, ok := domain.DefaultToolMetadata[ToolNameCheckBoundary]
	require.True(t, ok, "no default metadata for %s", ToolNameCheckBoundary)
	assert.Equal(t, ToolNameCheckBoundary, meta.Name)
	description := strings.ToLower(meta.Description)
	assert.Contains(t, description, "repo-relative")
	assert.Contains(t, description, "content dir")
	assert.Contains(t, description, "advisory")
}

func TestCreateServer_ListsExactlyFiveTools(t *testing.T) {
	session, _ := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, nil)

	tools := listedTools(t, session)

	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	assert.ElementsMatch(t, []string{ToolNameSearch, ToolNameRead, ToolNameEntitySubgraph, ToolNameBlastRadius, ToolNameCheckBoundary}, names)
}

func TestCheckBoundaryTool_Schemas(t *testing.T) {
	session, _ := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, nil)
	tools := listedTools(t, session)
	require.Contains(t, tools, ToolNameCheckBoundary)
	tool := tools[ToolNameCheckBoundary]

	input := schemaObject(t, tool.InputSchema)
	assert.ElementsMatch(t, []string{"active_module", "path"}, requiredFields(input))
	for _, name := range []string{"active_module", "path"} {
		assert.Equal(t, "string", schemaProperty(t, input, name)["type"], name)
		assert.NotEmpty(t, schemaProperty(t, input, name)["description"], name)
	}

	require.NotNil(t, tool.OutputSchema, "check_boundary declares no outputSchema")
	output := schemaObject(t, tool.OutputSchema)
	assert.Equal(t, "object", output["type"])
	assert.ElementsMatch(t, []string{"allowed", "message"}, requiredFields(output))
	props, ok := output["properties"].(map[string]any)
	require.True(t, ok)
	assert.Len(t, props, 2, "structured output is exactly {allowed, message}")
	assert.Equal(t, "boolean", schemaProperty(t, output, "allowed")["type"])
	assert.Equal(t, "string", schemaProperty(t, output, "message")["type"])
}

func TestCreateServer_CheckBoundaryDescriptionOverridable(t *testing.T) {
	metadata := domain.Manifest{
		Server: domain.ManifestServer{Name: "s", Version: "1"},
		Tools:  []domain.ManifestTool{{Name: ToolNameCheckBoundary, Description: "custom boundary"}},
	}
	session, _ := ontologyTestServer(t, metadata, nil)

	tools := listedTools(t, session)

	require.Contains(t, tools, ToolNameCheckBoundary)
	assert.Equal(t, "custom boundary", tools[ToolNameCheckBoundary].Description)
}

func TestCreateServer_CheckBoundaryOverSession(t *testing.T) {
	session, provider := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, ontologyDocs())
	ctx := context.Background()

	deny, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      ToolNameCheckBoundary,
		Arguments: map[string]any{"active_module": "cart", "path": "services/checkout/cart.go"},
	})
	require.NoError(t, err)
	want := expectedDeny(t, provider.Ontology(), "cart", "services/checkout/cart.go")
	assertBoundaryResult(t, deny, nil, false, want)

	allow, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      ToolNameCheckBoundary,
		Arguments: map[string]any{"active_module": "checkout", "path": "services/checkout/cart.go"},
	})
	require.NoError(t, err)
	assertBoundaryResult(t, allow, nil, true, "services/checkout/cart.go is owned by module checkout.")

	escape, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      ToolNameCheckBoundary,
		Arguments: map[string]any{"active_module": "checkout", "path": "../x.go"},
	})
	require.NoError(t, err)
	require.NotNil(t, escape)
	assert.True(t, escape.IsError, "a path escaping the root is a tool error")
}

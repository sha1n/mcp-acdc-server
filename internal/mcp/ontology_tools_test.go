package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/sha1n/mcp-acdc-server/internal/prompts"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	checkoutURI    = "acdc://services/checkout/README"
	checkoutAPIURI = "acdc://services/checkout/api/CONTRACT"
	pricingURI     = "acdc://services/pricing/README"
	loggerURI      = "acdc://libs/logger/README"
	cartURI        = "acdc://services/cart/README"
	adrURI         = "acdc://docs/adr/0001"
	plainURI       = "acdc://docs/guide"
)

const noEntitiesText = "No ontology entities are indexed."

type ontologyRels = map[domain.RelationType][]string

func ontologyEntity(uri string, spec domain.OntologySpec) domain.Document {
	return domain.Document{
		URI:          uri,
		Name:         "Title of " + uri,
		Description:  "Description of " + uri,
		RelativePath: strings.TrimPrefix(uri, "acdc://") + ".md",
		Fingerprint:  "hash-" + uri,
		Ontology:     &spec,
	}
}

// ontologyDocs is a small monorepo: cart → checkout → pricing → logger (hub),
// checkout implements checkout-api, an ADR governs checkout, plus one plain
// document without an ontology block.
func ontologyDocs() []domain.Document {
	return []domain.Document{
		ontologyEntity(checkoutURI, domain.OntologySpec{
			ID: "checkout", Type: domain.EntityModule,
			Owns: []string{"services/checkout/**"},
			Relations: ontologyRels{
				domain.RelationDependsOn:  {"logger", "pricing"},
				domain.RelationImplements: {"checkout-api"},
			},
		}),
		ontologyEntity(checkoutAPIURI, domain.OntologySpec{
			ID: "checkout-api", Type: domain.EntityContract,
			Owns: []string{"services/checkout/api/**"},
		}),
		ontologyEntity(pricingURI, domain.OntologySpec{
			ID: "pricing", Type: domain.EntityModule,
			Relations: ontologyRels{domain.RelationDependsOn: {"logger"}},
		}),
		ontologyEntity(loggerURI, domain.OntologySpec{
			ID: "logger", Type: domain.EntityModule, UtilityHub: true,
		}),
		ontologyEntity(cartURI, domain.OntologySpec{
			ID: "cart", Type: domain.EntityModule,
			Relations: ontologyRels{domain.RelationDependsOn: {"checkout-api"}},
		}),
		ontologyEntity(adrURI, domain.OntologySpec{
			Type:      domain.EntityADR,
			Relations: ontologyRels{domain.RelationGoverns: {"checkout", "pricing"}},
		}),
		{URI: plainURI, Name: "Guide", RelativePath: "docs/guide.md"},
	}
}

func fixtureGraph(t *testing.T) *ontology.Graph {
	t.Helper()
	g, _ := ontology.Build(ontologyDocs())
	require.NotNil(t, g)
	return g
}

// countingGraphSource counts snapshot loads so tests can assert a handler
// reads the graph exactly once per call.
type countingGraphSource struct {
	graph *ontology.Graph
	calls atomic.Int32
}

func (s *countingGraphSource) Ontology() *ontology.Graph {
	s.calls.Add(1)
	return s.graph
}

func intPtr(v int) *int { return &v }

func toolText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	require.NotNil(t, result)
	require.Len(t, result.Content, 1)
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok, "content must be text, got %T", result.Content[0])
	return text.Text
}

func callSubgraph(t *testing.T, graphs GraphSource, args EntitySubgraphArgument) (*mcp.CallToolResult, error) {
	t.Helper()
	handler := NewEntitySubgraphToolHandler(slog.New(slog.DiscardHandler), graphs, noopRevalidator{})
	result, _, err := handler(context.Background(), &mcp.CallToolRequest{}, args)
	return result, err
}

func callBlastRadius(t *testing.T, graphs GraphSource, args BlastRadiusArgument) (*mcp.CallToolResult, error) {
	t.Helper()
	handler := NewBlastRadiusToolHandler(slog.New(slog.DiscardHandler), graphs, noopRevalidator{})
	result, _, err := handler(context.Background(), &mcp.CallToolRequest{}, args)
	return result, err
}

func TestEntitySubgraphTool_DefaultDepthIsOne(t *testing.T) {
	g := fixtureGraph(t)
	want := ontology.RenderSubgraph(g, checkoutURI, 1)
	require.NotEmpty(t, want)

	result, err := callSubgraph(t, &countingGraphSource{graph: g}, EntitySubgraphArgument{Entity: "checkout"})

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.False(t, result.IsError)
	assert.Equal(t, want, toolText(t, result))
}

func TestEntitySubgraphTool_ResolvesEveryAcceptedForm(t *testing.T) {
	g := fixtureGraph(t)
	for _, depth := range []int{1, 2} {
		want := ontology.RenderSubgraph(g, checkoutURI, depth)
		require.NotEmpty(t, want)
		for _, ref := range []string{checkoutURI, checkoutURI + "#overview", "checkout"} {
			t.Run(fmt.Sprintf("%s/depth=%d", ref, depth), func(t *testing.T) {
				result, err := callSubgraph(t, &countingGraphSource{graph: g}, EntitySubgraphArgument{Entity: ref, Depth: &depth})

				require.NoError(t, err)
				assert.Equal(t, want, toolText(t, result))
			})
		}
	}
}

func TestEntitySubgraphTool_DepthOutOfRangeIsError(t *testing.T) {
	g := fixtureGraph(t)
	for _, depth := range []int{-1, 3, 10} {
		result, err := callSubgraph(t, &countingGraphSource{graph: g}, EntitySubgraphArgument{Entity: "checkout", Depth: &depth})

		require.Error(t, err, "depth %d", depth)
		assert.Nil(t, result)
		assert.Contains(t, err.Error(), "depth")
	}
}

func TestEntitySubgraphTool_UnknownEntityNamesAcceptedForms(t *testing.T) {
	result, err := callSubgraph(t, &countingGraphSource{graph: fixtureGraph(t)}, EntitySubgraphArgument{Entity: "nope"})

	require.Error(t, err)
	assert.Nil(t, result)
	assertNamesAcceptedForms(t, err, "nope")
}

func assertNamesAcceptedForms(t *testing.T, err error, ref string) {
	t.Helper()
	msg := err.Error()
	assert.Contains(t, msg, ref)
	lower := strings.ToLower(msg)
	assert.Contains(t, lower, "uri")
	assert.Contains(t, lower, "fragment")
	assert.Contains(t, lower, "alias")
}

func TestEntitySubgraphTool_NoEntitiesIndexed(t *testing.T) {
	empty, _ := ontology.Build([]domain.Document{{URI: plainURI, Name: "Guide"}})
	for name, source := range map[string]GraphSource{
		"empty graph": &countingGraphSource{graph: empty},
		"nil graph":   &countingGraphSource{},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := callSubgraph(t, source, EntitySubgraphArgument{Entity: "checkout"})

			require.NoError(t, err)
			require.NotNil(t, result)
			assert.False(t, result.IsError)
			assert.Equal(t, noEntitiesText, toolText(t, result))
		})
	}
}

func TestEntitySubgraphTool_LoadsGraphOncePerCall(t *testing.T) {
	source := &countingGraphSource{graph: fixtureGraph(t)}

	_, err := callSubgraph(t, source, EntitySubgraphArgument{Entity: "checkout", Depth: intPtr(2)})

	require.NoError(t, err)
	assert.Equal(t, int32(1), source.calls.Load())
}

func TestBlastRadiusTool_DefaultMaxDepthIsThree(t *testing.T) {
	g := fixtureGraph(t)
	want := ontology.RenderBlastRadius(g, loggerURI, 3)
	require.NotEmpty(t, want)

	result, err := callBlastRadius(t, &countingGraphSource{graph: g}, BlastRadiusArgument{Entity: "logger"})

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.False(t, result.IsError)
	assert.Equal(t, want, toolText(t, result))
}

func TestBlastRadiusTool_ResolvesEveryAcceptedFormAtEachDepth(t *testing.T) {
	g := fixtureGraph(t)
	for maxDepth := 1; maxDepth <= 5; maxDepth++ {
		want := ontology.RenderBlastRadius(g, checkoutAPIURI, maxDepth)
		require.NotEmpty(t, want)
		for _, ref := range []string{checkoutAPIURI, checkoutAPIURI + "#versioning", "checkout-api"} {
			result, err := callBlastRadius(t, &countingGraphSource{graph: g}, BlastRadiusArgument{Entity: ref, MaxDepth: &maxDepth})

			require.NoError(t, err, "max_depth %d, entity %s", maxDepth, ref)
			assert.Equal(t, want, toolText(t, result), "max_depth %d, entity %s", maxDepth, ref)
		}
	}
}

func TestBlastRadiusTool_MaxDepthOutOfRangeIsError(t *testing.T) {
	g := fixtureGraph(t)
	for _, maxDepth := range []int{-1, 6, 100} {
		result, err := callBlastRadius(t, &countingGraphSource{graph: g}, BlastRadiusArgument{Entity: "logger", MaxDepth: &maxDepth})

		require.Error(t, err, "max_depth %d", maxDepth)
		assert.Nil(t, result)
		assert.Contains(t, err.Error(), "max_depth")
	}
}

func TestBlastRadiusTool_UnknownEntityNamesAcceptedForms(t *testing.T) {
	result, err := callBlastRadius(t, &countingGraphSource{graph: fixtureGraph(t)}, BlastRadiusArgument{Entity: "acdc://missing"})

	require.Error(t, err)
	assert.Nil(t, result)
	assertNamesAcceptedForms(t, err, "acdc://missing")
}

func TestBlastRadiusTool_NoEntitiesIndexed(t *testing.T) {
	empty, _ := ontology.Build(nil)
	for name, source := range map[string]GraphSource{
		"empty graph": &countingGraphSource{graph: empty},
		"nil graph":   &countingGraphSource{},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := callBlastRadius(t, source, BlastRadiusArgument{Entity: "logger"})

			require.NoError(t, err)
			require.NotNil(t, result)
			assert.False(t, result.IsError)
			assert.Equal(t, noEntitiesText, toolText(t, result))
		})
	}
}

func TestBlastRadiusTool_LoadsGraphOncePerCall(t *testing.T) {
	source := &countingGraphSource{graph: fixtureGraph(t)}

	_, err := callBlastRadius(t, source, BlastRadiusArgument{Entity: "logger", MaxDepth: intPtr(5)})

	require.NoError(t, err)
	assert.Equal(t, int32(1), source.calls.Load())
}

func TestDefaultToolMetadata_DescribesOntologyTools(t *testing.T) {
	for _, name := range []string{ToolNameEntitySubgraph, ToolNameBlastRadius, ToolNameCheckBoundary} {
		meta, ok := domain.DefaultToolMetadata[name]
		require.True(t, ok, "no default metadata for %s", name)
		assert.Equal(t, name, meta.Name)
		assert.NotEmpty(t, strings.TrimSpace(meta.Description), "empty default description for %s", name)
	}
}

// ontologyTestServer creates a server over a catalog built from docs and
// connects a client to it.
func ontologyTestServer(t *testing.T, metadata domain.Manifest, docs []domain.Document) (*mcp.ClientSession, *resources.ResourceProvider) {
	t.Helper()
	provider, err := resources.NewResourceProvider(docs, nil)
	require.NoError(t, err)
	promptProvider := prompts.NewPromptProvider(nil, nil)
	server, _ := CreateServer(slog.New(slog.DiscardHandler), metadata, provider, promptProvider, &mockSearcher{}, config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences}, nil)
	require.NotNil(t, server)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return connectClient(ctx, t, server, nil), provider
}

func listedTools(t *testing.T, session *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	res, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	tools := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		tools[tool.Name] = tool
	}
	return tools
}

func schemaObject(t *testing.T, schema any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(schema)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	return decoded
}

func schemaProperty(t *testing.T, schema map[string]any, name string) map[string]any {
	t.Helper()
	props, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "schema has no properties: %v", schema)
	prop, ok := props[name].(map[string]any)
	require.True(t, ok, "schema has no %q property: %v", name, props)
	return prop
}

func requiredFields(schema map[string]any) []string {
	var fields []string
	if list, ok := schema["required"].([]any); ok {
		for _, f := range list {
			fields = append(fields, f.(string))
		}
	}
	return fields
}

func TestCreateServer_RegistersOntologyToolsWithDefaultMetadata(t *testing.T) {
	session, _ := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, nil)

	tools := listedTools(t, session)

	for _, name := range []string{ToolNameEntitySubgraph, ToolNameBlastRadius, ToolNameCheckBoundary} {
		tool, ok := tools[name]
		require.True(t, ok, "tool %s not registered (no entities indexed must not hide it)", name)
		assert.NotEmpty(t, tool.Description)
		assert.Equal(t, domain.DefaultToolMetadata[name].Description, tool.Description)
	}
}

func TestCreateServer_OntologyToolDescriptionsOverridable(t *testing.T) {
	metadata := domain.Manifest{
		Server: domain.ManifestServer{Name: "s", Version: "1"},
		Tools: []domain.ManifestTool{
			{Name: ToolNameEntitySubgraph, Description: "custom subgraph"},
			{Name: ToolNameBlastRadius, Description: "custom blast"},
		},
	}
	session, _ := ontologyTestServer(t, metadata, nil)

	tools := listedTools(t, session)

	require.Contains(t, tools, ToolNameEntitySubgraph)
	require.Contains(t, tools, ToolNameBlastRadius)
	assert.Equal(t, "custom subgraph", tools[ToolNameEntitySubgraph].Description)
	assert.Equal(t, "custom blast", tools[ToolNameBlastRadius].Description)
}

func TestOntologyTools_InputSchemas(t *testing.T) {
	session, _ := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, nil)
	tools := listedTools(t, session)

	cases := []struct {
		tool  string
		depth string
	}{
		{tool: ToolNameEntitySubgraph, depth: "depth"},
		{tool: ToolNameBlastRadius, depth: "max_depth"},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			require.Contains(t, tools, tc.tool)
			schema := schemaObject(t, tools[tc.tool].InputSchema)

			assert.Equal(t, []string{"entity"}, requiredFields(schema))
			assert.Equal(t, "string", schemaProperty(t, schema, "entity")["type"])
			assert.NotEmpty(t, schemaProperty(t, schema, "entity")["description"])
			assert.Equal(t, "integer", schemaProperty(t, schema, tc.depth)["type"])
			assert.NotEmpty(t, schemaProperty(t, schema, tc.depth)["description"])
		})
	}
}

func TestCreateServer_OntologyToolsServeCatalogGraph(t *testing.T) {
	session, provider := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, ontologyDocs())
	ctx := context.Background()

	subgraph, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      ToolNameEntitySubgraph,
		Arguments: map[string]any{"entity": "checkout", "depth": 2},
	})
	require.NoError(t, err)
	require.False(t, subgraph.IsError, "%v", subgraph.Content)
	assert.Equal(t, ontology.RenderSubgraph(provider.Ontology(), checkoutURI, 2), toolText(t, subgraph))

	blast, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      ToolNameBlastRadius,
		Arguments: map[string]any{"entity": "logger"},
	})
	require.NoError(t, err)
	require.False(t, blast.IsError, "%v", blast.Content)
	assert.Equal(t, ontology.RenderBlastRadius(provider.Ontology(), loggerURI, 3), toolText(t, blast))
}

func TestCreateServer_OntologyToolOutOfRangeIsRejected(t *testing.T) {
	session, _ := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, ontologyDocs())
	ctx := context.Background()
	tools := listedTools(t, session)
	require.Contains(t, tools, ToolNameEntitySubgraph)
	require.Contains(t, tools, ToolNameBlastRadius)

	calls := []*mcp.CallToolParams{
		{Name: ToolNameEntitySubgraph, Arguments: map[string]any{"entity": "checkout", "depth": 3}},
		{Name: ToolNameBlastRadius, Arguments: map[string]any{"entity": "logger", "max_depth": 6}},
	}
	for _, params := range calls {
		res, err := session.CallTool(ctx, params)
		// Either a protocol-level invalid-params error or a tool error result.
		if err == nil {
			require.NotNil(t, res)
			assert.True(t, res.IsError, "%s %v must be rejected", params.Name, params.Arguments)
		}
	}
}

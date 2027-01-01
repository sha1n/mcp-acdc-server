package integration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	checkoutURI     = "acdc://services/checkout/README"
	checkoutAPIURI  = "acdc://services/checkout/api/CONTRACT"
	pricingURI      = "acdc://services/pricing/README"
	pricingAPIURI   = "acdc://services/pricing/api/CONTRACT"
	promotionsURI   = "acdc://services/promotions/README"
	promotionsAPI   = "acdc://services/promotions/api/CONTRACT"
	loggerURI       = "acdc://libs/logger/README"
	integerCentsURI = "acdc://docs/invariants/price-is-integer-cents"
	adr0001URI      = "acdc://docs/adr/0001-split-pricing-from-checkout"
	adr0002URI      = "acdc://docs/adr/0002-price-rounding-at-checkout"

	relatedContextHeading = "## Related Ontology Context"
)

func TestOntology_ToolsListIncludesOntologyTools(t *testing.T) {
	client := testkit.NewStdioTestClientForDir(t, ontologyFixtureDir)
	defer client.Close()

	result, err := client.ListTools(context.Background())
	require.NoError(t, err)

	tools := map[string]*mcp.Tool{}
	for _, tool := range result.Tools {
		tools[tool.Name] = tool
	}
	assert.Len(t, tools, 5, "search, read and three ontology tools")
	for _, name := range []string{"get_entity_subgraph", "get_blast_radius"} {
		tool, ok := tools[name]
		require.True(t, ok, "tools/list must contain %s", name)
		assert.NotEmpty(t, tool.Description, "%s description", name)
		assert.Contains(t, schemaProperties(t, tool), "entity", "%s input schema", name)
	}
	require.Contains(t, tools, "check_boundary")
	assert.NotEmpty(t, tools["check_boundary"].Description)
	assert.Contains(t, schemaProperties(t, tools["check_boundary"]), "active_module")
	assert.Contains(t, schemaProperties(t, tools["check_boundary"]), "path")
	assert.Contains(t, schemaProperties(t, tools["get_entity_subgraph"]), "depth")
	assert.Contains(t, schemaProperties(t, tools["get_blast_radius"]), "max_depth")
	assert.Contains(t, schemaProperties(t, tools["search"]), "graph_depth")
}

func TestOntology_EntitySubgraphCitesCheckoutRelations(t *testing.T) {
	client := testkit.NewStdioTestClientForDir(t, ontologyFixtureDir)
	defer client.Close()

	for _, entity := range []string{"checkout", checkoutURI, checkoutURI + "#checkout-service"} {
		t.Run(entity, func(t *testing.T) {
			text := callOntologyTool(t, client, "get_entity_subgraph", map[string]any{"entity": entity})

			assert.Contains(t, text, "- URI: "+checkoutURI)
			assert.Contains(t, text, "- Alias: checkout")
			for _, line := range []string{
				"implements → [Checkout API](" + checkoutAPIURI + ")",
				"depends_on → [Pricing Service](" + pricingURI + ")",
				"depends_on → [Promotions API](" + promotionsAPI + ")",
				"depends_on → [Logger Library](" + loggerURI + ")",
				"governs ← [ADR 0001: Split Pricing from Checkout](" + adr0001URI + ")",
				"governs ← [ADR 0002: Price Rounding at Checkout](" + adr0002URI + ")",
				"constrains ← [Prices Are Integer Cents](" + integerCentsURI + ")",
			} {
				assert.Contains(t, text, line)
			}
		})
	}
}

func TestOntology_BlastRadiusOfPricingAPIReachesConsumers(t *testing.T) {
	client := testkit.NewStdioTestClientForDir(t, ontologyFixtureDir)
	defer client.Close()

	text := callOntologyTool(t, client, "get_blast_radius", map[string]any{"entity": "pricing-api"})

	depth1, depth2 := splitBlastDepths(t, text)
	assert.Contains(t, depth1, "("+pricingURI+")")
	assert.Contains(t, depth1, "("+promotionsURI+")")
	assert.NotContains(t, depth1, "("+checkoutURI+")")
	assert.Contains(t, depth2, "("+checkoutURI+")")
}

func TestOntology_CheckBoundaryDeniesEditingAnotherModule(t *testing.T) {
	client := testkit.NewStdioTestClientForDir(t, ontologyFixtureDir)
	defer client.Close()

	text := callOntologyTool(t, client, "check_boundary", map[string]any{"active_module": "promotions", "path": "services/pricing/x.go"})

	verdict, message, _ := strings.Cut(text, "\n")
	assert.Equal(t, "deny", verdict)
	assert.True(t, strings.HasPrefix(message, "services/pricing/x.go is owned by module pricing. Do not edit it from promotions;"), message)
	assert.Contains(t, message, "pricing-api")
}

func TestOntology_SearchGraphDepthAppendsRelatedContext(t *testing.T) {
	client := testkit.NewStdioTestClientForDir(t, ontologyFixtureDir)
	defer client.Close()

	plain := callOntologyTool(t, client, "search", map[string]any{"query": "checkout"})
	depthZero := callOntologyTool(t, client, "search", map[string]any{"query": "checkout", "graph_depth": 0})
	related := callOntologyTool(t, client, "search", map[string]any{"query": "checkout", "graph_depth": 1})

	assert.NotContains(t, plain, relatedContextHeading)
	assert.Equal(t, plain, depthZero, "graph_depth 0 must not change search output")

	require.Contains(t, related, relatedContextHeading)
	assert.True(t, strings.HasPrefix(related, strings.TrimRight(plain, "\n")),
		"the related section must be appended after the unchanged results")
	section := related[strings.Index(related, relatedContextHeading):]
	assert.Contains(t, section, "["+"Checkout Service"+"]("+checkoutURI+")")
}

func TestOntology_RefreshedRelationReachesEntitySubgraph(t *testing.T) {
	contentDir := copyOntologyFixture(t)
	client := testkit.NewStdioTestClientForDir(t, contentDir)
	defer client.Close()

	const pricingAPIDependency = "depends_on → [Pricing API](" + pricingAPIURI + ")"
	const promotionsAPIDependency = "depends_on → [Promotions API](" + promotionsAPI + ")"
	before := callOntologyTool(t, client, "get_entity_subgraph", map[string]any{"entity": "checkout"})
	require.Contains(t, before, promotionsAPIDependency)
	require.NotContains(t, before, pricingAPIDependency)

	readme := filepath.Join(contentDir, "services", "checkout", "README.md")
	original, err := os.ReadFile(readme)
	require.NoError(t, err)
	edited := strings.Replace(string(original),
		"depends_on: [pricing, promotions-api, logger]", "depends_on: [pricing, pricing-api, logger]", 1)
	require.NotEqual(t, string(original), edited, "the fixture relation to edit must exist")
	require.NoError(t, os.WriteFile(readme, []byte(edited), 0o644))

	var after string
	require.Eventually(t, func() bool {
		after = callOntologyTool(t, client, "get_entity_subgraph", map[string]any{"entity": "checkout"})
		return strings.Contains(after, pricingAPIDependency)
	}, refreshTimeout, refreshTick, "expected the edited relation to reach get_entity_subgraph after refresh")
	assert.NotContains(t, after, promotionsAPIDependency)
}

// callOntologyTool calls a tool that must succeed and returns its text.
func callOntologyTool(t *testing.T, client *testkit.TestClient, name string, args map[string]any) string {
	t.Helper()
	result, err := client.CallTool(context.Background(), name, args)
	require.NoError(t, err)
	text := firstTextContentOrEmpty(result)
	require.False(t, result.IsError, "%s(%v) failed: %s", name, args, text)
	require.NotEmpty(t, text, "%s(%v) returned no text", name, args)
	return text
}

func schemaProperties(t *testing.T, tool *mcp.Tool) map[string]any {
	t.Helper()
	schema, ok := tool.InputSchema.(map[string]any)
	require.True(t, ok, "%s input schema is %T", tool.Name, tool.InputSchema)
	properties, _ := schema["properties"].(map[string]any)
	return properties
}

// splitBlastDepths returns the "## Depth 1" and "## Depth 2" sections.
func splitBlastDepths(t *testing.T, text string) (string, string) {
	t.Helper()
	_, rest, ok := strings.Cut(text, "## Depth 1\n")
	require.True(t, ok, "no depth 1 section in:\n%s", text)
	depth1, rest, ok := strings.Cut(rest, "## Depth 2\n")
	require.True(t, ok, "no depth 2 section in:\n%s", text)
	depth2, _, _ := strings.Cut(rest, "## Depth 3\n")
	return depth1, depth2
}

func copyOntologyFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS(ontologyFixtureDir)))
	return dir
}

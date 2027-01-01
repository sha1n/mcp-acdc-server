package ontology_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const shopSubgraphHeader = `# Checkout

- URI: acdc://services/checkout/README
- Type: module
- Alias: checkout
- Owns: ` + "`services/checkout/**`" + `
- Unresolved: depends_on ghost

Checkout service.
`

func TestRenderSubgraph_GoldenDepthOne(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := ontology.RenderSubgraph(g, shopCheckout, 1)

	assert.Equal(t, shopSubgraphHeader+`
## Outgoing

- depends_on → [Pricing](acdc://services/pricing/README) (module) score 1.00
- depends_on → [Logger](acdc://libs/logger/README) (module) [utility hub] score 0.71
- implements → [Checkout API](acdc://services/checkout/api/CONTRACT) (contract) score 0.71

## Incoming

- governs ← [ADR 1: Split pricing](acdc://docs/adr/0001) (adr) score 0.80
`, got)
}

func TestRenderSubgraph_GoldenDepthTwoNestsUnderHopOneParent(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := ontology.RenderSubgraph(g, shopCheckout, 2)

	// web is reached over an incoming edge of checkout-api but stays in the
	// section of its hop-1 parent.
	assert.Equal(t, shopSubgraphHeader+`
## Outgoing

- depends_on → [Pricing](acdc://services/pricing/README) (module) score 1.00
  - implements → [Pricing API](acdc://services/pricing/api/CONTRACT) (contract) score 1.00
- depends_on → [Logger](acdc://libs/logger/README) (module) [utility hub] score 0.71
- implements → [Checkout API](acdc://services/checkout/api/CONTRACT) (contract) score 0.71
  - depends_on ← [Web](acdc://apps/web/README) (module) score 1.00

## Incoming

- governs ← [ADR 1: Split pricing](acdc://docs/adr/0001) (adr) score 0.80
`, got)
}

func TestRenderSubgraph_GoldenHubWithoutNeighborsInOneDirection(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := ontology.RenderSubgraph(g, shopLogger, 1)

	assert.Equal(t, `# Logger

- URI: acdc://libs/logger/README
- Type: module
- Alias: logger
- Utility hub: yes

Logging library.

## Outgoing

_None._

## Incoming

- depends_on ← [Checkout](acdc://services/checkout/README) (module) score 1.00
- depends_on ← [Pricing](acdc://services/pricing/README) (module) score 1.00
`, got)
}

func TestRenderSubgraph_UnknownEntityYieldsEmpty(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	assert.Empty(t, ontology.RenderSubgraph(g, "acdc://missing", 1))
}

// fanInDocs: center is depended on by n modules "acdc://m000".."acdc://m<n-1>".
func fanInDocs(n int, title func(i int) string) []domain.Document {
	docs := []domain.Document{titled("acdc://center", "Center", "Center module.", domain.OntologySpec{Type: domain.EntityModule})}
	for i := range n {
		docs = append(docs, titled(fmt.Sprintf("acdc://m%03d", i), title(i), "Module.", domain.OntologySpec{
			Type: domain.EntityModule, Relations: rels{domain.RelationDependsOn: {"acdc://center"}},
		}))
	}
	return docs
}

func sectionLines(t *testing.T, out, heading string) []string {
	t.Helper()
	_, rest, found := strings.Cut(out, "## "+heading+"\n\n")
	require.True(t, found, "missing section %q in:\n%s", heading, out)
	section, _, _ := strings.Cut(rest, "\n## ")
	return strings.Split(strings.TrimRight(section, "\n"), "\n")
}

func TestRenderSubgraph_CapsEachDirectionAtTwentyFiveLines(t *testing.T) {
	g := buildGraph(t, fanInDocs(200, func(i int) string { return fmt.Sprintf("M%03d", i) })...)

	got := ontology.RenderSubgraph(g, "acdc://center", 1)

	assert.LessOrEqual(t, utf8.RuneCountInString(got), 6000)
	assert.Equal(t, []string{"_None._"}, sectionLines(t, got, "Outgoing"))
	lines := sectionLines(t, got, "Incoming")
	require.Len(t, lines, 26)
	assert.Equal(t, "- depends_on ← [M000](acdc://m000) (module) score 1.00", lines[0])
	assert.Equal(t, "- depends_on ← [M024](acdc://m024) (module) score 1.00", lines[24])
	assert.Equal(t, "… 175 more omitted", lines[25])
}

func TestRenderSubgraph_HopTwoNeverEvictsHopOne(t *testing.T) {
	// root depends_on h00..h29; each hXX depends_on kXX.
	docs := []domain.Document{entity("acdc://root", domain.OntologySpec{Type: domain.EntityModule})}
	var targets []string
	for i := range 30 {
		h, k := fmt.Sprintf("acdc://h%02d", i), fmt.Sprintf("acdc://k%02d", i)
		targets = append(targets, h)
		docs = append(docs,
			entity(h, domain.OntologySpec{Type: domain.EntityModule, Relations: rels{domain.RelationDependsOn: {k}}}),
			entity(k, domain.OntologySpec{Type: domain.EntityModule}))
	}
	docs[0].Ontology.Relations = rels{domain.RelationDependsOn: targets}
	g := buildGraph(t, docs...)

	got := ontology.RenderSubgraph(g, "acdc://root", 2)

	lines := sectionLines(t, got, "Outgoing")
	require.Len(t, lines, 26)
	for _, line := range lines[:25] {
		assert.True(t, strings.HasPrefix(line, "- depends_on → "), "unexpected line %q", line)
	}
	assert.Contains(t, lines[24], "(acdc://h24)")
	assert.Equal(t, "… 35 more omitted", lines[25])
}

func TestRenderSubgraph_RuneBudgets(t *testing.T) {
	long := strings.Repeat("ü", 300)
	docs := fanInDocs(200, func(i int) string { return fmt.Sprintf("%03d %s", i, long) })
	var owns, outs []string
	for i := range 30 {
		owns = append(owns, fmt.Sprintf("services/area%02d/%s/**", i, strings.Repeat("x", 40)))
	}
	for i := range 200 {
		uri := fmt.Sprintf("acdc://out%03d", i)
		outs = append(outs, uri)
		docs = append(docs, titled(uri, long, "Out.", domain.OntologySpec{Type: domain.EntityContract}))
	}
	docs[0].Description = strings.Repeat("d", 5000)
	docs[0].Ontology.Owns = owns
	docs[0].Ontology.Relations = rels{domain.RelationImplements: outs}
	g := buildGraph(t, docs...)

	got := ontology.RenderSubgraph(g, "acdc://center", 1)

	assert.LessOrEqual(t, utf8.RuneCountInString(got), 6000)
	head, _, found := strings.Cut(got, "## Outgoing")
	require.True(t, found)
	assert.LessOrEqual(t, utf8.RuneCountInString(head), 1200, "0-hop summary budget")
	assert.NotContains(t, head, "area20", "at most 20 owns globs")
	for _, heading := range []string{"Outgoing", "Incoming"} {
		lines := sectionLines(t, got, heading)
		assert.LessOrEqual(t, len(lines), 26)
		assert.Contains(t, lines[len(lines)-1], "more omitted")
		for _, line := range lines {
			assert.LessOrEqual(t, utf8.RuneCountInString(line), 160, "line %q", line)
		}
	}
}

func TestRenderSubgraph_Deterministic(t *testing.T) {
	want := ontology.RenderSubgraph(buildGraph(t, shopDocs()...), shopCheckout, 2)
	require.NotEmpty(t, want)

	for range 5 {
		assert.Equal(t, want, ontology.RenderSubgraph(buildGraph(t, shopDocs()...), shopCheckout, 2))
	}
}

func TestRenderBlastRadius_GoldenContract(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := ontology.RenderBlastRadius(g, shopPricingAPI, 3)

	assert.Equal(t, `# Blast radius of Pricing API

- URI: acdc://services/pricing/api/CONTRACT
- Max depth: 3

## Depth 1

- [Pricing](acdc://services/pricing/README) (module) via pricing-api ← pricing

## Depth 2

- [Checkout](acdc://services/checkout/README) (module) via pricing-api ← pricing ← checkout
`, got)
}

func TestRenderBlastRadius_GoldenModuleNamesImplementedContracts(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := ontology.RenderBlastRadius(g, shopPricing, 3)

	assert.Equal(t, `# Blast radius of Pricing

- URI: acdc://services/pricing/README
- Max depth: 3

## Depth 1

- [Checkout](acdc://services/checkout/README) (module) via pricing ← checkout

Implements: pricing-api; run get_blast_radius on a contract to see its consumers.
`, got)
}

func TestRenderBlastRadius_GoldenNoImpactUsesURIWithoutAlias(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := ontology.RenderBlastRadius(g, shopADR, 2)

	assert.Equal(t, `# Blast radius of ADR 1: Split pricing

- URI: acdc://docs/adr/0001
- Max depth: 2

No entities depend on or implement acdc://docs/adr/0001.
`, got)
}

func TestRenderBlastRadius_CapsAtFiftyEntities(t *testing.T) {
	g := buildGraph(t, fanInDocs(60, func(i int) string { return fmt.Sprintf("M%03d", i) })...)

	got := ontology.RenderBlastRadius(g, "acdc://center", 3)

	lines := sectionLines(t, got, "Depth 1")
	require.Len(t, lines, 51)
	assert.Equal(t, "- [M049](acdc://m049) (module) via acdc://center ← acdc://m049", lines[49])
	assert.Equal(t, "… 10 more", lines[50])
}

func TestRenderBlastRadius_UnknownEntityYieldsEmpty(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	assert.Empty(t, ontology.RenderBlastRadius(g, "acdc://missing", 3))
}

func TestRenderRelatedContext_GoldenSkipsHubsDedupesAndIgnoresUnknown(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := ontology.RenderRelatedContext(g, []ontology.NodeID{shopCheckout, "acdc://missing", shopCheckout, shopPricingAPI}, 1)

	assert.Equal(t, `## Related Ontology Context

### [Checkout](acdc://services/checkout/README) (module)

- depends_on → [Pricing](acdc://services/pricing/README) (module)
- governs ← [ADR 1: Split pricing](acdc://docs/adr/0001) (adr)
- implements → [Checkout API](acdc://services/checkout/api/CONTRACT) (contract)

### [Pricing API](acdc://services/pricing/api/CONTRACT) (contract)

- implements ← [Pricing](acdc://services/pricing/README) (module)
`, got)
}

func TestRenderRelatedContext_GoldenDepthTwoNamesParent(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := ontology.RenderRelatedContext(g, []ontology.NodeID{shopCheckout}, 2)

	assert.Equal(t, `## Related Ontology Context

### [Checkout](acdc://services/checkout/README) (module)

- depends_on → [Pricing](acdc://services/pricing/README) (module)
- governs ← [ADR 1: Split pricing](acdc://docs/adr/0001) (adr)
- implements → [Checkout API](acdc://services/checkout/api/CONTRACT) (contract)
- depends_on ← [Web](acdc://apps/web/README) (module) via checkout-api
- implements → [Pricing API](acdc://services/pricing/api/CONTRACT) (contract) via pricing
`, got)
}

func TestRenderRelatedContext_OnlyFirstThreeEntitiesAndFiveNeighborsEach(t *testing.T) {
	docs := fanInDocs(20, func(i int) string { return fmt.Sprintf("M%03d", i) })
	g := buildGraph(t, docs...)
	ids := []ontology.NodeID{"acdc://center", "acdc://m000", "acdc://m001", "acdc://m002"}

	got := ontology.RenderRelatedContext(g, ids, 1)

	assert.Equal(t, 3, strings.Count(got, "\n### "))
	assert.NotContains(t, got, "### [M002]")
	centerBlock, _, _ := strings.Cut(sectionAfter(got, "### [Center]"), "\n### ")
	assert.Equal(t, 5, strings.Count(centerBlock, "\n- "))
}

func sectionAfter(out, marker string) string {
	_, rest, _ := strings.Cut(out, marker)
	return rest
}

func TestRenderRelatedContext_RuneBudget(t *testing.T) {
	long := strings.Repeat("ü", 300)
	docs := fanInDocs(20, func(i int) string { return fmt.Sprintf("%03d %s", i, long) })
	g := buildGraph(t, docs...)
	ids := []ontology.NodeID{"acdc://center", "acdc://m000", "acdc://m001"}

	got := ontology.RenderRelatedContext(g, ids, 1)

	require.True(t, strings.HasPrefix(got, "## Related Ontology Context\n"), got)
	assert.LessOrEqual(t, utf8.RuneCountInString(got), 1500)
}

func TestRenderRelatedContext_NoNeighborsOrNoEntitiesYieldsEmpty(t *testing.T) {
	g := buildGraph(t,
		entity("acdc://lonely", domain.OntologySpec{Type: domain.EntityModule}),
		entity("acdc://hub", domain.OntologySpec{Type: domain.EntityModule, UtilityHub: true}),
		entity("acdc://user", domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"acdc://hub"}}}),
	)

	assert.Empty(t, ontology.RenderRelatedContext(g, nil, 1))
	assert.Empty(t, ontology.RenderRelatedContext(g, []ontology.NodeID{"acdc://missing"}, 1))
	assert.Empty(t, ontology.RenderRelatedContext(g, []ontology.NodeID{"acdc://lonely", "acdc://user"}, 1),
		"user's only neighbor is a utility hub")
}

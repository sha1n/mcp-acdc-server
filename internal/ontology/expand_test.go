package ontology_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// titled is an entity document with an explicit title and description.
func titled(uri, title, description string, spec domain.OntologySpec) domain.Document {
	doc := entity(uri, spec)
	doc.Name = title
	doc.Description = description
	return doc
}

func buildGraph(t *testing.T, docs ...domain.Document) *ontology.Graph {
	t.Helper()
	g, _ := ontology.Build(docs)
	require.NotNil(t, g)
	return g
}

// Shop graph, used by the expansion and rendering goldens.
const (
	shopCheckout    = "acdc://services/checkout/README"
	shopCheckoutAPI = "acdc://services/checkout/api/CONTRACT"
	shopPricing     = "acdc://services/pricing/README"
	shopPricingAPI  = "acdc://services/pricing/api/CONTRACT"
	shopLogger      = "acdc://libs/logger/README"
	shopADR         = "acdc://docs/adr/0001"
	shopWeb         = "acdc://apps/web/README"
)

// shopDocs: in-degrees are checkout 0, checkout-api 2, pricing 1,
// pricing-api 1, logger 2 (utility hub), adr 0, web 0.
func shopDocs() []domain.Document {
	return []domain.Document{
		titled(shopCheckout, "Checkout", "Checkout service.", domain.OntologySpec{
			ID: "checkout", Type: domain.EntityModule,
			Owns: []string{"services/checkout/**"},
			Relations: rels{
				domain.RelationDependsOn:  {"ghost", "logger", "pricing"},
				domain.RelationImplements: {"checkout-api"},
			},
		}),
		titled(shopCheckoutAPI, "Checkout API", "Checkout contract.", domain.OntologySpec{
			ID: "checkout-api", Type: domain.EntityContract,
		}),
		titled(shopPricing, "Pricing", "Pricing service.", domain.OntologySpec{
			ID: "pricing", Type: domain.EntityModule,
			Relations: rels{
				domain.RelationDependsOn:  {"logger"},
				domain.RelationImplements: {"pricing-api"},
			},
		}),
		titled(shopPricingAPI, "Pricing API", "Pricing contract.", domain.OntologySpec{
			ID: "pricing-api", Type: domain.EntityContract,
		}),
		titled(shopLogger, "Logger", "Logging library.", domain.OntologySpec{
			ID: "logger", Type: domain.EntityModule, UtilityHub: true,
		}),
		titled(shopADR, "ADR 1: Split pricing", "Split pricing from checkout.", domain.OntologySpec{
			Type:      domain.EntityADR,
			Relations: rels{domain.RelationGoverns: {"checkout"}},
		}),
		titled(shopWeb, "Web", "Web front end.", domain.OntologySpec{
			ID: "web", Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"checkout-api"}},
		}),
	}
}

type neighborView struct {
	ID        ontology.NodeID
	Hops      int
	Direction ontology.Direction
	Score     string
}

func viewNeighbors(ns []ontology.Neighbor) []neighborView {
	views := make([]neighborView, 0, len(ns))
	for _, n := range ns {
		views = append(views, neighborView{n.Node.ID, n.Hops, n.Direction, fmt.Sprintf("%.2f", n.Score)})
	}
	return views
}

func neighborIDs(ns []ontology.Neighbor) []ontology.NodeID {
	ids := make([]ontology.NodeID, 0, len(ns))
	for _, n := range ns {
		ids = append(ids, n.Node.ID)
	}
	return ids
}

func TestNeighborhood_ShopDepthTwoRankingAndScores(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := g.Neighborhood(shopCheckout, ontology.ExpandOptions{Depth: 2})

	assert.Equal(t, []neighborView{
		{shopPricing, 1, ontology.Outgoing, "1.00"},
		{shopADR, 1, ontology.Incoming, "0.80"},
		// Equal scores (1/sqrt(2)): ID ascending.
		{shopLogger, 1, ontology.Outgoing, "0.71"},
		{shopCheckoutAPI, 1, ontology.Outgoing, "0.71"},
		{shopWeb, 2, ontology.Incoming, "1.00"},
		{shopPricingAPI, 2, ontology.Outgoing, "1.00"},
	}, viewNeighbors(got))
}

func TestNeighborhood_ScoreIsWeightProductOverSqrtInDegree(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := g.Neighborhood(shopCheckout, ontology.ExpandOptions{Depth: 2})
	scores := map[ontology.NodeID]float64{}
	for _, n := range got {
		scores[n.Node.ID] = n.Score
	}

	assert.InDelta(t, 1.0, scores[shopPricing], 1e-9)
	assert.InDelta(t, 0.8, scores[shopADR], 1e-9)
	assert.InDelta(t, 1/math.Sqrt2, scores[shopLogger], 1e-9)
	assert.InDelta(t, 1/math.Sqrt2, scores[shopCheckoutAPI], 1e-9)
}

func TestNeighborhood_ViaDirectionAndPath(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := g.Neighborhood(shopCheckout, ontology.ExpandOptions{Depth: 2})
	byID := map[ontology.NodeID]ontology.Neighbor{}
	for _, n := range got {
		byID[n.Node.ID] = n
	}

	pricingAPI := byID[shopPricingAPI]
	assert.Equal(t, ontology.Edge{From: shopPricing, To: shopPricingAPI, Type: domain.RelationImplements}, pricingAPI.Via)
	assert.Equal(t, ontology.Outgoing, pricingAPI.Direction)
	assert.Equal(t, []ontology.NodeID{shopCheckout, shopPricing, shopPricingAPI}, pricingAPI.Path)

	web := byID[shopWeb]
	assert.Equal(t, ontology.Edge{From: shopWeb, To: shopCheckoutAPI, Type: domain.RelationDependsOn}, web.Via)
	assert.Equal(t, ontology.Incoming, web.Direction)
	assert.Equal(t, []ontology.NodeID{shopCheckout, shopCheckoutAPI, shopWeb}, web.Path)

	adr := byID[shopADR]
	assert.Equal(t, ontology.Edge{From: shopADR, To: shopCheckout, Type: domain.RelationGoverns}, adr.Via)
	assert.Equal(t, []ontology.NodeID{shopCheckout, shopADR}, adr.Path)
}

func TestNeighborhood_DepthOneHasOnlyAdjacentNodes(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := g.Neighborhood(shopCheckout, ontology.ExpandOptions{Depth: 1})

	assert.Equal(t, []ontology.NodeID{shopPricing, shopADR, shopLogger, shopCheckoutAPI}, neighborIDs(got))
}

// hubDocs: x depends_on l (in-degree 5) and p (in-degree 1); y1..y4 also
// depend on l and have in-degree 0.
func hubDocs() []domain.Document {
	docs := []domain.Document{
		entity("acdc://x", domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"acdc://l", "acdc://p"}}}),
		entity("acdc://l", domain.OntologySpec{Type: domain.EntityModule}),
		entity("acdc://p", domain.OntologySpec{Type: domain.EntityModule}),
	}
	for i := 1; i <= 4; i++ {
		docs = append(docs, entity(fmt.Sprintf("acdc://y%d", i), domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"acdc://l"}}}))
	}
	return docs
}

func TestNeighborhood_HubDampeningRanksLowInDegreeFirst(t *testing.T) {
	g := buildGraph(t, hubDocs()...)

	got := g.Neighborhood("acdc://x", ontology.ExpandOptions{Depth: 1})

	// "acdc://l" sorts before "acdc://p" by ID, so only the score puts p first.
	assert.Equal(t, []neighborView{
		{"acdc://p", 1, ontology.Outgoing, "1.00"},
		{"acdc://l", 1, ontology.Outgoing, "0.45"},
	}, viewNeighbors(got))
}

func TestNeighborhood_HopOneAlwaysBeforeHopTwo(t *testing.T) {
	g := buildGraph(t, hubDocs()...)

	got := g.Neighborhood("acdc://x", ontology.ExpandOptions{Depth: 2})

	// y1..y4 score 1.00, above l (0.45), yet come after every hop-1 node.
	assert.Equal(t, []ontology.NodeID{
		"acdc://p", "acdc://l", "acdc://y1", "acdc://y2", "acdc://y3", "acdc://y4",
	}, neighborIDs(got))
}

// utilityHubDocs: x depends_on h (utility hub) and p; p depends_on h and q;
// z depends_on h.
func utilityHubDocs() []domain.Document {
	return []domain.Document{
		entity("acdc://x", domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"acdc://h", "acdc://p"}}}),
		entity("acdc://h", domain.OntologySpec{Type: domain.EntityModule, UtilityHub: true}),
		entity("acdc://p", domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"acdc://h", "acdc://q"}}}),
		entity("acdc://q", domain.OntologySpec{Type: domain.EntityModule}),
		entity("acdc://z", domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"acdc://h"}}}),
	}
}

func TestNeighborhood_SkipUtilityHubDropsHubsAtEveryHop(t *testing.T) {
	g := buildGraph(t, utilityHubDocs()...)

	got := g.Neighborhood("acdc://x", ontology.ExpandOptions{Depth: 2, SkipUtilityHub: true})

	assert.Equal(t, []ontology.NodeID{"acdc://p", "acdc://q"}, neighborIDs(got))
}

func TestNeighborhood_ExplicitModeListsHubsButDoesNotExpandThem(t *testing.T) {
	g := buildGraph(t, utilityHubDocs()...)

	got := g.Neighborhood("acdc://x", ontology.ExpandOptions{Depth: 2})

	ids := neighborIDs(got)
	assert.Contains(t, ids, ontology.NodeID("acdc://h"))
	assert.Contains(t, ids, ontology.NodeID("acdc://q"))
	assert.NotContains(t, ids, ontology.NodeID("acdc://z"), "z is reachable only through the hub")
}

func cycleDocs() []domain.Document {
	return []domain.Document{
		entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"acdc://b"}}}),
		entity("acdc://b", domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"acdc://a", "acdc://c"}}}),
		entity("acdc://c", domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"acdc://a"}}}),
	}
}

func TestNeighborhood_CyclesTerminateAndListEachNodeOnce(t *testing.T) {
	g := buildGraph(t, cycleDocs()...)

	got := g.Neighborhood("acdc://a", ontology.ExpandOptions{Depth: 2})

	// b and c are both adjacent to a; the root is never a neighbor.
	assert.ElementsMatch(t, []ontology.NodeID{"acdc://b", "acdc://c"}, neighborIDs(got))
	for _, n := range got {
		assert.Equal(t, 1, n.Hops)
	}
}

func TestNeighborhood_UnknownIDOrZeroDepthYieldsNothing(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	assert.Empty(t, g.Neighborhood("acdc://missing", ontology.ExpandOptions{Depth: 2}))
	assert.Empty(t, g.Neighborhood(shopCheckout, ontology.ExpandOptions{Depth: 0}))
}

func TestNeighborhood_DeterministicAcrossInputOrder(t *testing.T) {
	docs := shopDocs()
	reversed := make([]domain.Document, len(docs))
	for i, d := range docs {
		reversed[len(docs)-1-i] = d
	}
	want := g2view(buildGraph(t, docs...))
	require.NotEmpty(t, want)

	for range 5 {
		assert.Equal(t, want, g2view(buildGraph(t, reversed...)))
		assert.Equal(t, want, g2view(buildGraph(t, docs...)))
	}
}

func g2view(g *ontology.Graph) []neighborView {
	return viewNeighbors(g.Neighborhood(shopCheckout, ontology.ExpandOptions{Depth: 2}))
}

type impactView struct {
	ID    ontology.NodeID
	Depth int
	Path  []ontology.NodeID // node IDs from the root outward
}

func viewImpacts(impacts []ontology.Impact) []impactView {
	views := make([]impactView, 0, len(impacts))
	for _, im := range impacts {
		var path []ontology.NodeID
		for i, e := range im.Path {
			if i == 0 {
				path = append(path, e.To)
			}
			path = append(path, e.From)
		}
		views = append(views, impactView{im.Node.ID, im.Depth, path})
	}
	return views
}

func TestBlastRadius_FollowsOnlyDependsOnAndImplements(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := g.BlastRadius(shopPricingAPI, 3)

	// adr governs checkout, which is not a dependency: excluded.
	assert.Equal(t, []impactView{
		{shopPricing, 1, []ontology.NodeID{shopPricingAPI, shopPricing}},
		{shopCheckout, 2, []ontology.NodeID{shopPricingAPI, shopPricing, shopCheckout}},
	}, viewImpacts(got))
}

func TestBlastRadius_PathEdgesAreChainedFromRoot(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := g.BlastRadius(shopPricingAPI, 3)

	require.Len(t, got, 2)
	assert.Equal(t, []ontology.Edge{
		{From: shopPricing, To: shopPricingAPI, Type: domain.RelationImplements},
		{From: shopCheckout, To: shopPricing, Type: domain.RelationDependsOn},
	}, got[1].Path)
}

func TestBlastRadius_DoesNotSkipUtilityHubs(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	got := g.BlastRadius(shopLogger, 3)

	assert.Equal(t, []impactView{
		{shopCheckout, 1, []ontology.NodeID{shopLogger, shopCheckout}},
		{shopPricing, 1, []ontology.NodeID{shopLogger, shopPricing}},
	}, viewImpacts(got))
}

func TestBlastRadius_PicksLexicographicallyLeastShortestPath(t *testing.T) {
	// a implements r and b depends_on r: In(r) lists b first (relation rank),
	// yet the path to c must go through a, the least node ID.
	g := buildGraph(t,
		entity("acdc://r", domain.OntologySpec{Type: domain.EntityContract}),
		entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationImplements: {"acdc://r"}}}),
		entity("acdc://b", domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"acdc://r"}}}),
		entity("acdc://c", domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {"acdc://a", "acdc://b"}}}),
	)

	got := g.BlastRadius("acdc://r", 3)

	assert.Equal(t, []impactView{
		{"acdc://a", 1, []ontology.NodeID{"acdc://r", "acdc://a"}},
		{"acdc://b", 1, []ontology.NodeID{"acdc://r", "acdc://b"}},
		{"acdc://c", 2, []ontology.NodeID{"acdc://r", "acdc://a", "acdc://c"}},
	}, viewImpacts(got))
}

func chainDocs() []domain.Document {
	docs := []domain.Document{entity("acdc://n0", domain.OntologySpec{Type: domain.EntityModule})}
	for i := 1; i <= 4; i++ {
		docs = append(docs, entity(fmt.Sprintf("acdc://n%d", i), domain.OntologySpec{Type: domain.EntityModule,
			Relations: rels{domain.RelationDependsOn: {fmt.Sprintf("acdc://n%d", i-1)}}}))
	}
	return docs
}

func TestBlastRadius_StopsAtMaxDepth(t *testing.T) {
	g := buildGraph(t, chainDocs()...)

	got := g.BlastRadius("acdc://n0", 2)

	assert.Equal(t, []impactView{
		{"acdc://n1", 1, []ontology.NodeID{"acdc://n0", "acdc://n1"}},
		{"acdc://n2", 2, []ontology.NodeID{"acdc://n0", "acdc://n1", "acdc://n2"}},
	}, viewImpacts(got))
}

func TestBlastRadius_CyclesTerminate(t *testing.T) {
	g := buildGraph(t, cycleDocs()...)

	got := g.BlastRadius("acdc://a", 5)

	// b and c depend on a; a depends on b but the root is never an impact.
	assert.Equal(t, []impactView{
		{"acdc://b", 1, []ontology.NodeID{"acdc://a", "acdc://b"}},
		{"acdc://c", 1, []ontology.NodeID{"acdc://a", "acdc://c"}},
	}, viewImpacts(got))
}

func TestBlastRadius_UnknownIDOrZeroDepthYieldsNothing(t *testing.T) {
	g := buildGraph(t, shopDocs()...)

	assert.Empty(t, g.BlastRadius("acdc://missing", 3))
	assert.Empty(t, g.BlastRadius(shopPricingAPI, 0))
}

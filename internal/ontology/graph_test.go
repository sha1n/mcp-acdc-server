package ontology_test

import (
	"math/rand"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func nodeIDs(nodes []*ontology.Node) []ontology.NodeID {
	ids := make([]ontology.NodeID, 0, len(nodes))
	for _, n := range nodes {
		ids = append(ids, n.ID)
	}
	return ids
}

func TestBuild_OnlyDocumentsWithOntologyAreNodes(t *testing.T) {
	g, _ := ontology.Build(monorepoDocs())

	assert.Equal(t, []ontology.NodeID{
		adr1ID, adr2ID, centsID, loggerID, checkoutID, checkoutAPIID, pricingID,
	}, nodeIDs(g.Nodes()))

	_, ok := g.Node("acdc://docs/guide")
	assert.False(t, ok)
}

func TestBuild_NodeCarriesDocumentFields(t *testing.T) {
	g, _ := ontology.Build(monorepoDocs())

	n, ok := g.Node(loggerID)
	require.True(t, ok)
	assert.Equal(t, &ontology.Node{
		ID:          loggerID,
		Alias:       "logger",
		Type:        domain.EntityModule,
		Title:       "Title of " + loggerID,
		Description: "Description of " + loggerID,
		Path:        "libs/logger/README.md",
		Owns:        []string{"libs/logger/**"},
		UtilityHub:  true,
		Hash:        "hash-" + loggerID,
	}, n)
}

func TestBuild_NodeIDStripsFragment(t *testing.T) {
	g, _ := ontology.Build([]domain.Document{
		entity("acdc://a#frag", domain.OntologySpec{Type: domain.EntityModule}),
	})

	_, ok := g.Node("acdc://a")
	assert.True(t, ok)
	assert.Equal(t, []ontology.NodeID{"acdc://a"}, nodeIDs(g.Nodes()))
}

func TestBuild_OutgoingEdgesSortedByRankThenTarget(t *testing.T) {
	g, _ := ontology.Build(monorepoDocs())

	assert.Equal(t, []ontology.Edge{
		{From: checkoutID, To: loggerID, Type: domain.RelationDependsOn},
		{From: checkoutID, To: pricingID, Type: domain.RelationDependsOn},
		{From: checkoutID, To: checkoutAPIID, Type: domain.RelationImplements},
	}, g.Out(checkoutID))
}

func TestBuild_IncomingEdgesSortedByRankThenSource(t *testing.T) {
	g, _ := ontology.Build(monorepoDocs())

	assert.Equal(t, []ontology.Edge{
		{From: checkoutID, To: pricingID, Type: domain.RelationDependsOn},
		{From: adr1ID, To: pricingID, Type: domain.RelationGoverns},
		{From: centsID, To: pricingID, Type: domain.RelationConstrains},
	}, g.In(pricingID))
}

func TestBuild_ForwardAndReverseEdgesAreSymmetric(t *testing.T) {
	g, _ := ontology.Build(monorepoDocs())

	total := 0
	for _, n := range g.Nodes() {
		for _, e := range g.Out(n.ID) {
			assert.Equal(t, n.ID, e.From)
			assert.Contains(t, g.In(e.To), e)
			total++
		}
		for _, e := range g.In(n.ID) {
			assert.Equal(t, n.ID, e.To)
			assert.Contains(t, g.Out(e.From), e)
		}
	}
	assert.Equal(t, 10, total)
}

func TestBuild_InDegreeCountsIncomingDependsOnAndImplementsOnly(t *testing.T) {
	g, _ := ontology.Build(monorepoDocs())

	assert.Equal(t, 3, g.InDegree(loggerID))
	assert.Equal(t, 1, g.InDegree(pricingID))
	assert.Equal(t, 0, g.InDegree(checkoutID))
	assert.Equal(t, 1, g.InDegree(checkoutAPIID))
	assert.Equal(t, 0, g.InDegree(adr1ID))
	assert.Len(t, g.In(checkoutID), 2, "In still lists governs and constrains edges")
	assert.Equal(t, 0, g.InDegree(adr2ID))
	assert.Equal(t, 0, g.InDegree("acdc://missing"))
}

func TestBuild_FragmentTargetResolvesToDocumentNode(t *testing.T) {
	g, _ := ontology.Build(monorepoDocs())

	assert.Equal(t, []ontology.Edge{
		{From: adr2ID, To: adr1ID, Type: domain.RelationSupersedes},
	}, g.Out(adr2ID))
}

func TestBuild_TargetsResolvingToSameNodeYieldOneEdge(t *testing.T) {
	g, _ := ontology.Build([]domain.Document{
		entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule, Relations: rels{
			domain.RelationDependsOn: {"acdc://b", "acdc://b#x", "bee"},
		}}),
		entity("acdc://b", domain.OntologySpec{ID: "bee", Type: domain.EntityModule}),
	})

	assert.Equal(t, []ontology.Edge{
		{From: "acdc://a", To: "acdc://b", Type: domain.RelationDependsOn},
	}, g.Out("acdc://a"))
	assert.Equal(t, 1, g.InDegree("acdc://b"))
}

func TestBuild_DanglingTargetsAreRecordedAndExcludedFromEdges(t *testing.T) {
	g, diags := ontology.Build([]domain.Document{
		entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule, Relations: rels{
			domain.RelationDependsOn:  {"acdc://b", "acdc://plain", "ghost"},
			domain.RelationImplements: {"acdc://nowhere"},
		}}),
		entity("acdc://b", domain.OntologySpec{Type: domain.EntityModule}),
		plainDoc("acdc://plain"),
	})

	want := []ontology.Unresolved{
		{From: "acdc://a", Type: domain.RelationDependsOn, Target: "acdc://plain", Reason: ontology.ReasonNotAnEntity},
		{From: "acdc://a", Type: domain.RelationDependsOn, Target: "ghost", Reason: ontology.ReasonUnknownTarget},
		{From: "acdc://a", Type: domain.RelationImplements, Target: "acdc://nowhere", Reason: ontology.ReasonUnknownTarget},
	}
	assert.Equal(t, want, g.Dangling())
	assert.Equal(t, want, diags.Dangling)
	assert.Equal(t, []ontology.Edge{
		{From: "acdc://a", To: "acdc://b", Type: domain.RelationDependsOn},
	}, g.Out("acdc://a"))
	assert.Empty(t, g.In("acdc://plain"))
}

func TestBuild_SelfEdgesAreDropped(t *testing.T) {
	g, diags := ontology.Build([]domain.Document{
		entity("acdc://a", domain.OntologySpec{ID: "a", Type: domain.EntityModule, Relations: rels{
			domain.RelationDependsOn: {"a", "acdc://a#frag", "acdc://b"},
		}}),
		entity("acdc://b", domain.OntologySpec{Type: domain.EntityModule}),
	})

	assert.Equal(t, []ontology.Edge{
		{From: "acdc://a", To: "acdc://b", Type: domain.RelationDependsOn},
	}, g.Out("acdc://a"))
	assert.Empty(t, g.In("acdc://a"))
	assert.Equal(t, 0, g.InDegree("acdc://a"))
	assert.Empty(t, g.Dangling())
	assert.Empty(t, diags.Dangling)
}

func TestBuild_CyclesAreAllowed(t *testing.T) {
	g, diags := ontology.Build([]domain.Document{
		entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule, Relations: rels{
			domain.RelationDependsOn: {"acdc://b"},
		}}),
		entity("acdc://b", domain.OntologySpec{Type: domain.EntityModule, Relations: rels{
			domain.RelationDependsOn: {"acdc://c"},
		}}),
		entity("acdc://c", domain.OntologySpec{Type: domain.EntityModule, Relations: rels{
			domain.RelationDependsOn: {"acdc://a"},
		}}),
	})

	assert.Len(t, g.Nodes(), 3)
	for _, id := range []ontology.NodeID{"acdc://a", "acdc://b", "acdc://c"} {
		assert.Len(t, g.Out(id), 1, id)
		assert.Equal(t, 1, g.InDegree(id), id)
	}
	assertNoDiagnostics(t, diags)
}

func TestBuild_DuplicateAliasFirstInSortedURIOrderWins(t *testing.T) {
	g, diags := ontology.Build([]domain.Document{
		entity("acdc://z", domain.OntologySpec{ID: "dup", Type: domain.EntityModule}),
		entity("acdc://a", domain.OntologySpec{ID: "dup", Type: domain.EntityModule}),
		entity("acdc://user", domain.OntologySpec{Type: domain.EntityModule, Relations: rels{
			domain.RelationDependsOn: {"dup"},
		}}),
	})

	id, ok := g.Resolve("dup")
	require.True(t, ok)
	assert.Equal(t, ontology.NodeID("acdc://a"), id)
	assert.Equal(t, []string{"dup: kept acdc://a, ignored acdc://z"}, diags.DuplicateAlias)
	assert.Equal(t, []ontology.Edge{
		{From: "acdc://user", To: "acdc://a", Type: domain.RelationDependsOn},
	}, g.Out("acdc://user"))
	assert.Equal(t, 0, g.InDegree("acdc://z"))
}

func TestBuild_EmptyInputYieldsEmptyGraph(t *testing.T) {
	g, diags := ontology.Build(nil)

	require.NotNil(t, g)
	assert.Empty(t, g.Nodes())
	assert.Empty(t, g.Dangling())
	assertNoDiagnostics(t, diags)
	_, ok := g.OwnerOf("any/path.go")
	assert.False(t, ok)
}

func assertNoDiagnostics(t *testing.T, diags ontology.Diagnostics) {
	t.Helper()
	assert.Empty(t, diags.Dangling)
	assert.Empty(t, diags.DuplicateAlias)
	assert.Empty(t, diags.OwnsConflicts)
}

type graphView struct {
	Nodes    []*ontology.Node
	Out, In  map[ontology.NodeID][]ontology.Edge
	InDegree map[ontology.NodeID]int
	Dangling []ontology.Unresolved
	Owners   map[string]ontology.NodeID
	Diags    ontology.Diagnostics
}

func viewOf(g *ontology.Graph, diags ontology.Diagnostics, paths []string) graphView {
	v := graphView{
		Nodes:    g.Nodes(),
		Out:      map[ontology.NodeID][]ontology.Edge{},
		In:       map[ontology.NodeID][]ontology.Edge{},
		InDegree: map[ontology.NodeID]int{},
		Dangling: g.Dangling(),
		Owners:   map[string]ontology.NodeID{},
		Diags:    diags,
	}
	for _, n := range v.Nodes {
		v.Out[n.ID] = g.Out(n.ID)
		v.In[n.ID] = g.In(n.ID)
		v.InDegree[n.ID] = g.InDegree(n.ID)
	}
	for _, p := range paths {
		if id, ok := g.OwnerOf(p); ok {
			v.Owners[p] = id
		}
	}
	return v
}

func TestBuild_IsDeterministicAcrossInputOrder(t *testing.T) {
	docs := append(monorepoDocs(),
		entity("acdc://dup/one", domain.OntologySpec{ID: "dup", Type: domain.EntityModule, Owns: []string{"shared/**"}}),
		entity("acdc://dup/two", domain.OntologySpec{ID: "dup", Type: domain.EntityContract, Owns: []string{"shared/**"}}),
		entity("acdc://broken", domain.OntologySpec{Type: domain.EntityModule, Relations: rels{
			domain.RelationDependsOn: {"ghost", "dup", "acdc://docs/guide"},
		}}),
	)
	paths := []string{
		"services/checkout/api/x.go", "services/checkout/main.go",
		"services/pricing/p.go", "libs/logger/l.go", "shared/s.go", "docs/x.md",
	}

	g1, d1 := ontology.Build(docs)
	want := viewOf(g1, d1, paths)
	require.NotEmpty(t, want.Nodes)
	require.NotEmpty(t, want.Diags.DuplicateAlias)
	require.NotEmpty(t, want.Diags.OwnsConflicts)

	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 10; i++ {
		shuffled := append([]domain.Document(nil), docs...)
		rng.Shuffle(len(shuffled), func(a, b int) { shuffled[a], shuffled[b] = shuffled[b], shuffled[a] })
		g2, d2 := ontology.Build(shuffled)
		assert.Equal(t, want, viewOf(g2, d2, paths), "shuffle %d", i)
	}
}

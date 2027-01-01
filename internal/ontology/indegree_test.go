package ontology_test

import (
	"fmt"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	synthModules = 200
	synthTarget  = "acdc://mod/m050"
	synthQuiet   = "acdc://mod/z-quiet"
	synthPopular = "acdc://mod/a-popular"
	synthRoot    = "acdc://mod/m100"
)

func synthModule(i int) string { return fmt.Sprintf("acdc://mod/m%03d", i) }

// syntheticDocs is a ~200-module graph: each module mI depends_on m(I+1) and
// m(I+7) and every tenth implements a contract; ADRs govern every fifth
// module. a-popular has 13 dependents (m000..m011 and m100), z-quiet one
// (m100).
func syntheticDocs() []domain.Document {
	var docs []domain.Document
	for i := range synthModules {
		deps := []string{synthModule((i + 1) % synthModules), synthModule((i + 7) % synthModules)}
		if i < 12 {
			deps = append(deps, synthPopular)
		}
		if synthModule(i) == synthRoot {
			deps = append(deps, synthQuiet, synthPopular)
		}
		r := rels{domain.RelationDependsOn: deps}
		if i%10 == 0 {
			r[domain.RelationImplements] = []string{fmt.Sprintf("acdc://api/c%03d", i)}
			docs = append(docs, entity(fmt.Sprintf("acdc://api/c%03d", i), domain.OntologySpec{Type: domain.EntityContract}))
		}
		docs = append(docs, entity(synthModule(i), domain.OntologySpec{Type: domain.EntityModule, Relations: r}))
		if i%5 == 0 {
			docs = append(docs, entity(fmt.Sprintf("acdc://adr/base%03d", i), domain.OntologySpec{
				Type: domain.EntityADR, Relations: rels{domain.RelationGoverns: {synthModule(i)}},
			}))
		}
	}
	return append(docs,
		entity(synthPopular, domain.OntologySpec{Type: domain.EntityModule}),
		entity(synthQuiet, domain.OntologySpec{Type: domain.EntityModule}),
	)
}

// governingDocs returns n ADRs that govern target and n invariants that constrain it.
func governingDocs(prefix, target string, n int) []domain.Document {
	var docs []domain.Document
	for i := range n {
		docs = append(docs,
			entity(fmt.Sprintf("acdc://%s/adr%03d", prefix, i), domain.OntologySpec{
				Type: domain.EntityADR, Relations: rels{domain.RelationGoverns: {target}},
			}),
			entity(fmt.Sprintf("acdc://%s/inv%03d", prefix, i), domain.OntologySpec{
				Type: domain.EntityInvariant, Relations: rels{domain.RelationConstrains: {target}},
			}),
		)
	}
	return docs
}

func rankOf(ns []ontology.Neighbor, id ontology.NodeID) (int, float64, bool) {
	for i, n := range ns {
		if n.Node.ID == id {
			return i, n.Score, true
		}
	}
	return -1, 0, false
}

func TestInDegree_GovernsAndConstrainsLeaveScoreAndRankUnchanged(t *testing.T) {
	base := buildGraph(t, syntheticDocs()...)
	added := buildGraph(t, append(syntheticDocs(), governingDocs("extra", synthTarget, 25)...)...)

	assert.Equal(t, base.InDegree(synthTarget), added.InDegree(synthTarget))

	checked := 0
	for _, root := range base.Nodes() {
		for _, depth := range []int{1, 2} {
			opts := ontology.ExpandOptions{Depth: depth}
			wantRank, wantScore, ok := rankOf(base.Neighborhood(root.ID, opts), synthTarget)
			gotRank, gotScore, gotOK := rankOf(added.Neighborhood(root.ID, opts), synthTarget)
			require.Equal(t, ok, gotOK, "root %s depth %d", root.ID, depth)
			if !ok {
				continue
			}
			checked++
			assert.Equal(t, wantRank, gotRank, "rank: root %s depth %d", root.ID, depth)
			assert.InDelta(t, wantScore, gotScore, 1e-12, "score: root %s depth %d", root.ID, depth)
		}
	}
	require.Greater(t, checked, 10, "target must appear in several neighborhoods")
}

func TestInDegree_FewDependentsManyADRsOutranksManyDependents(t *testing.T) {
	g := buildGraph(t, append(syntheticDocs(), governingDocs("quiet", synthQuiet, 15)...)...)

	got := g.Neighborhood(synthRoot, ontology.ExpandOptions{Depth: 1})

	quiet, _, ok := rankOf(got, synthQuiet)
	require.True(t, ok)
	popular, _, ok := rankOf(got, synthPopular)
	require.True(t, ok)
	// a-popular sorts first by ID, so only the score can put z-quiet ahead.
	assert.Less(t, quiet, popular)
	assert.Equal(t, 1, g.InDegree(synthQuiet))
	assert.Equal(t, 13, g.InDegree(synthPopular))
}

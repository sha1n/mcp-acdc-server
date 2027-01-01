package ontology_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderBlastRadius_ImplementsHintListsOnlyContracts(t *testing.T) {
	g := buildGraph(t,
		titled("acdc://alpha", "Alpha", "", domain.OntologySpec{
			ID: "alpha", Type: domain.EntityModule,
			Relations: rels{domain.RelationImplements: {"alpha-api", "beta", "hub"}},
		}),
		titled("acdc://alpha-api", "Alpha API", "", domain.OntologySpec{ID: "alpha-api", Type: domain.EntityContract}),
		titled("acdc://beta", "Beta", "", domain.OntologySpec{ID: "beta", Type: domain.EntityModule}),
		titled("acdc://hub", "Hub", "", domain.OntologySpec{ID: "hub", Type: domain.EntityModule, UtilityHub: true}),
	)

	got := ontology.RenderBlastRadius(g, "acdc://alpha", 2)

	assert.True(t,
		strings.HasSuffix(got, "\nImplements: alpha-api; run get_blast_radius on a contract to see its consumers.\n"),
		"got:\n%s", got)
}

func TestRenderSubgraph_DuplicateAliasLoserSummaryHasNoAlias(t *testing.T) {
	g := buildGraph(t,
		titled("acdc://a-dup", "Winner", "", domain.OntologySpec{ID: "dup", Type: domain.EntityModule}),
		titled("acdc://b-dup", "Loser", "", domain.OntologySpec{ID: "dup", Type: domain.EntityModule}),
	)

	winner := ontology.RenderSubgraph(g, "acdc://a-dup", 1)
	loser := ontology.RenderSubgraph(g, "acdc://b-dup", 1)

	assert.Contains(t, winner, "\n- Alias: dup\n")
	assert.Contains(t, loser, "\n- URI: acdc://b-dup\n")
	assert.NotContains(t, loser, "Alias")
}

var citationLink = regexp.MustCompile(`\[[^\]]*\]\(([^)]*)\)`)

func TestRenderSubgraph_CitationLongerThanLineBudgetIsOmittedAndCounted(t *testing.T) {
	// a-long and z-long have URIs that alone exceed the 160-rune line budget.
	longOut := "acdc://a-long-" + strings.Repeat("ü", 170)
	longIn := "acdc://z-long-" + strings.Repeat("ß", 170)
	g := buildGraph(t,
		titled("acdc://root", "Root", "", domain.OntologySpec{
			Type: domain.EntityModule, Relations: rels{domain.RelationDependsOn: {longOut, "acdc://b-short"}},
		}),
		titled(longOut, "Long", "", domain.OntologySpec{
			Type: domain.EntityModule, Relations: rels{domain.RelationDependsOn: {"acdc://c-child"}},
		}),
		titled("acdc://c-child", "Child of long", "", domain.OntologySpec{Type: domain.EntityModule}),
		titled("acdc://b-short", "Short", "", domain.OntologySpec{
			Type: domain.EntityModule, Relations: rels{domain.RelationDependsOn: {"acdc://d-kid"}},
		}),
		titled("acdc://d-kid", "Kid", "", domain.OntologySpec{Type: domain.EntityModule}),
		titled(longIn, "Long incoming", "", domain.OntologySpec{
			Type: domain.EntityModule, Relations: rels{domain.RelationDependsOn: {"acdc://root"}},
		}),
	)

	got := ontology.RenderSubgraph(g, "acdc://root", 2)

	for _, line := range strings.Split(got, "\n") {
		assert.LessOrEqual(t, utf8.RuneCountInString(line), 160, "line %q", line)
	}
	known := map[string]bool{"acdc://b-short": true, "acdc://d-kid": true}
	for _, m := range citationLink.FindAllStringSubmatch(got, -1) {
		assert.True(t, known[m[1]], "unexpected or broken link %q", m[1])
	}

	out := sectionLines(t, got, "Outgoing")
	require.Len(t, out, 3, "got:\n%s", got)
	assert.Contains(t, out[0], "[Short](acdc://b-short)")
	assert.True(t, strings.HasPrefix(out[1], "  - depends_on → [Kid](acdc://d-kid)"), "line %q", out[1])
	assert.Equal(t, "… 2 more omitted", out[2], "long neighbor and its nested child")

	assert.Equal(t, []string{"… 1 more omitted"}, sectionLines(t, got, "Incoming"))
}

func TestRenderRelatedContext_CapCountsOnlyRenderedNeighbors(t *testing.T) {
	// The a-long-* URIs alone exceed the 160-rune line budget and rank before
	// the z-short-* neighbors (equal score, ID order).
	var targets []string
	docs := []domain.Document{}
	for i := 1; i <= 5; i++ {
		uri := fmt.Sprintf("acdc://a-long-%d-%s", i, strings.Repeat("ü", 170))
		targets = append(targets, uri)
		docs = append(docs, titled(uri, "Long", "", domain.OntologySpec{Type: domain.EntityModule}))
	}
	for i := 1; i <= 6; i++ {
		uri := fmt.Sprintf("acdc://z-short-%d", i)
		targets = append(targets, uri)
		docs = append(docs, titled(uri, fmt.Sprintf("Short %d", i), "", domain.OntologySpec{Type: domain.EntityModule}))
	}
	docs = append(docs, titled("acdc://root", "Root", "", domain.OntologySpec{
		Type: domain.EntityModule, Relations: rels{domain.RelationDependsOn: targets},
	}))
	g := buildGraph(t, docs...)

	got := ontology.RenderRelatedContext(g, []ontology.NodeID{"acdc://root"}, 1)

	require.NotEmpty(t, got)
	var links []string
	for _, m := range citationLink.FindAllStringSubmatch(sectionAfter(got, "### [Root]"), -1) {
		links = append(links, m[1])
	}
	assert.Equal(t, []string{
		"acdc://z-short-1", "acdc://z-short-2", "acdc://z-short-3", "acdc://z-short-4", "acdc://z-short-5",
	}, links)
}

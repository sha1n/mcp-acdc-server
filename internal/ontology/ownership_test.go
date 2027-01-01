package ontology_test

import (
	"fmt"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/stretchr/testify/assert"
)

func TestOwnerOf_MonorepoPaths(t *testing.T) {
	g, diags := ontology.Build(monorepoDocs())

	tests := []struct {
		path   string
		want   ontology.NodeID
		wantOK bool
	}{
		{"services/checkout/api/x.go", checkoutAPIID, true},
		{"services/checkout/api/v1/handler.go", checkoutAPIID, true},
		{"services/checkout/main.go", checkoutID, true},
		{"services/checkout/internal/cart/cart.go", checkoutID, true},
		{"services/pricing/p.go", pricingID, true},
		{"libs/logger/log.go", loggerID, true},
		// docs/** is declared by an invariant, which may not own.
		{"docs/x.md", "", false},
		{"services/other/x.go", "", false},
		{"Services/checkout/main.go", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got, ok := g.OwnerOf(tt.path)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
	assert.Empty(t, diags.OwnsConflicts)
}

func TestOwnerOf_OnlyModulesAndContractsOwn(t *testing.T) {
	g, _ := ontology.Build([]domain.Document{
		entity("acdc://inv", domain.OntologySpec{Type: domain.EntityInvariant, Owns: []string{"a/b/**"}}),
		entity("acdc://adr", domain.OntologySpec{Type: domain.EntityADR, Owns: []string{"a/b/c/**"}}),
		entity("acdc://contract", domain.OntologySpec{Type: domain.EntityContract, Owns: []string{"a/**"}}),
	})

	got, ok := g.OwnerOf("a/b/c/x.go")
	assert.True(t, ok)
	assert.Equal(t, ontology.NodeID("acdc://contract"), got)
}

func TestOwnerOf_MoreLiteralBaseSegmentsWin(t *testing.T) {
	g, diags := ontology.Build([]domain.Document{
		entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"x/**/deep/file.go"}}),
		entity("acdc://z", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"x/y/**"}}),
	})

	got, ok := g.OwnerOf("x/y/deep/file.go")
	assert.True(t, ok)
	assert.Equal(t, ontology.NodeID("acdc://z"), got)
	assert.Empty(t, diags.OwnsConflicts)
}

func TestOwnerOf_FewerWildcardsWinOnEqualLiteralSegments(t *testing.T) {
	g, diags := ontology.Build([]domain.Document{
		entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"a/*/*.go"}}),
		entity("acdc://z", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"a/*/c.go"}}),
	})

	got, ok := g.OwnerOf("a/b/c.go")
	assert.True(t, ok)
	assert.Equal(t, ontology.NodeID("acdc://z"), got)
	assert.Empty(t, diags.OwnsConflicts)
}

func TestOwnerOf_EqualSpecificityLongerPatternWinsAndIsReported(t *testing.T) {
	g, diags := ontology.Build([]domain.Document{
		entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"docs/*.md"}}),
		entity("acdc://z", domain.OntologySpec{Type: domain.EntityContract, Owns: []string{"docs/x*.md"}}),
	})

	got, ok := g.OwnerOf("docs/x1.md")
	assert.True(t, ok)
	assert.Equal(t, ontology.NodeID("acdc://z"), got)
	assert.Equal(t, []string{
		`owns conflict on base "docs" with 1 wildcard(s): acdc://z (docs/x*.md) has the highest priority over 1 node(s): acdc://a; all globs stay active`,
	}, diags.OwnsConflicts)
}

func TestOwnerOf_IdenticalPatternsLowestIDWinsAndIsReported(t *testing.T) {
	g, diags := ontology.Build([]domain.Document{
		entity("acdc://z", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"shared/**"}}),
		entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"shared/**"}}),
	})

	got, ok := g.OwnerOf("shared/s.go")
	assert.True(t, ok)
	assert.Equal(t, ontology.NodeID("acdc://a"), got)
	assert.Equal(t, []string{
		`owns conflict on base "shared" with 1 wildcard(s): acdc://a (shared/**) has the highest priority over 1 node(s): acdc://z; all globs stay active`,
	}, diags.OwnsConflicts)
}

func TestOwnerOf_SameNodeEqualSpecificityIsNotAConflict(t *testing.T) {
	g, diags := ontology.Build([]domain.Document{
		entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"src/**", "lib/**"}}),
	})

	got, ok := g.OwnerOf("lib/x.go")
	assert.True(t, ok)
	assert.Equal(t, ontology.NodeID("acdc://a"), got)
	assert.Empty(t, diags.OwnsConflicts)
}

func TestOwnerOf_DoubleStarSpansZeroSegments(t *testing.T) {
	g, _ := ontology.Build([]domain.Document{
		entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"svc/**/main.go"}}),
	})

	got, ok := g.OwnerOf("svc/main.go")
	assert.True(t, ok)
	assert.Equal(t, ontology.NodeID("acdc://a"), got)
}

// Owns conflicts are bucketed by (literal base, wildcard count). Each bucket
// with more than one node yields one entry naming the winner (the first rule
// in precedence order) and the other nodes in ID order, each listed once and
// capped at 5 with a "(+N more)" suffix. Entries are sorted by base, then
// wildcard count.
func TestBuild_OwnsConflictsOneEntryPerBucketWithCappedLosers(t *testing.T) {
	docs := []domain.Document{
		// b declares two patterns in the bucket and is still listed once.
		entity("acdc://b", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"shared/**", "shared/*"}}),
	}
	for _, id := range []string{"acdc://a", "acdc://c", "acdc://d", "acdc://e", "acdc://f", "acdc://g", "acdc://h"} {
		docs = append(docs, entity(id, domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"shared/**"}}))
	}
	docs = append(docs,
		entity("acdc://x", domain.OntologySpec{Type: domain.EntityContract, Owns: []string{"api/*.proto"}}),
		entity("acdc://y", domain.OntologySpec{Type: domain.EntityContract, Owns: []string{"api/*.proto"}}),
	)

	_, diags := ontology.Build(docs)

	assert.Equal(t, []string{
		`owns conflict on base "api" with 1 wildcard(s): acdc://x (api/*.proto) has the highest priority over 1 node(s): acdc://y; all globs stay active`,
		`owns conflict on base "shared" with 1 wildcard(s): acdc://a (shared/**) has the highest priority over 7 node(s): ` +
			`acdc://b, acdc://c, acdc://d, acdc://e, acdc://f (+2 more); all globs stay active`,
	}, diags.OwnsConflicts)
}

func TestBuild_OwnsConflictsRequireSameBaseAndWildcardCount(t *testing.T) {
	tests := []struct {
		name   string
		a, b   string
		report bool
	}{
		{"sibling bases", "a/**", "b/**", false},
		{"nested bases", "a/**", "a/b/**", false},
		{"same base, different wildcard count", "a/*/*.go", "a/*/c.go", false},
		{"same base and wildcard count", "a/*.go", "a/x*.go", true},
		{"root base", "**", "*.go", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diags := ontology.Build([]domain.Document{
				entity("acdc://a", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{tt.a}}),
				entity("acdc://b", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{tt.b}}),
			})
			if tt.report {
				assert.Len(t, diags.OwnsConflicts, 1)
			} else {
				assert.Empty(t, diags.OwnsConflicts)
			}
		})
	}
}

func BenchmarkBuild_OwnsConflicts(b *testing.B) {
	const modules = 5000
	cases := []struct {
		name      string
		pattern   func(i int) string
		conflicts int
	}{
		{"disjoint_bases", func(i int) string { return fmt.Sprintf("svc/m%04d/**", i) }, 0},
		{"shared_base", func(int) string { return "shared/**" }, 1},
	}
	for _, c := range cases {
		docs := make([]domain.Document, 0, modules)
		for i := range modules {
			docs = append(docs, entity(fmt.Sprintf("acdc://m%04d", i), domain.OntologySpec{
				Type: domain.EntityModule, Owns: []string{c.pattern(i)},
			}))
		}
		b.Run(c.name, func(b *testing.B) {
			if _, diags := ontology.Build(docs); len(diags.OwnsConflicts) != c.conflicts {
				b.Fatalf("got %d owns conflicts, want %d", len(diags.OwnsConflicts), c.conflicts)
			}
			b.ReportAllocs()
			for b.Loop() {
				ontology.Build(docs)
			}
		})
	}
}

// A character class counts as one wildcard whatever it contains, so it ties
// with a plain star and the longer pattern wins in the same conflict bucket.
func TestOwnerOf_CharacterClassCountsAsOneWildcard(t *testing.T) {
	for _, class := range []string{`svc/[a*].go`, `svc/[!b*].go`, `svc/[^b*].go`, `svc/[]*a].go`} {
		t.Run(class, func(t *testing.T) {
			g, diags := ontology.Build([]domain.Document{
				entity("acdc://x", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{class}}),
				entity("acdc://y", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"svc/*.go"}}),
			})

			got, ok := g.OwnerOf("svc/a.go")
			assert.True(t, ok)
			assert.Equal(t, ontology.NodeID("acdc://x"), got)
			assert.Equal(t, []string{
				fmt.Sprintf(`owns conflict on base "svc" with 1 wildcard(s): acdc://x (%s) has the highest priority over 1 node(s): acdc://y; all globs stay active`, class),
			}, diags.OwnsConflicts)
		})
	}
}

// An escaped meta character is a literal, so the pattern has no wildcards and
// does not share a conflict bucket with a one-wildcard pattern.
func TestOwnerOf_EscapedStarCountsAsNoWildcard(t *testing.T) {
	g, diags := ontology.Build([]domain.Document{
		entity("acdc://e", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{`svc/\*.go`}}),
		entity("acdc://s", domain.OntologySpec{Type: domain.EntityModule, Owns: []string{"svc/*.go"}}),
	})

	got, ok := g.OwnerOf("svc/*.go")
	assert.True(t, ok)
	assert.Equal(t, ontology.NodeID("acdc://e"), got)
	assert.Empty(t, diags.OwnsConflicts)
}

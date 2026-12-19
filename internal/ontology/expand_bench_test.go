package ontology_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
)

// scaledMonorepoDocs replicates monorepoDocs n times under distinct URI
// prefixes and aliases, chaining each replica's checkout to the next pricing.
func scaledMonorepoDocs(n int) []domain.Document {
	var docs []domain.Document
	for k := range n {
		for _, d := range monorepoDocs() {
			docs = append(docs, replicate(d, k, n))
		}
	}
	return docs
}

func replicate(d domain.Document, k, n int) domain.Document {
	prefix := fmt.Sprintf("acdc://r%02d/", k)
	d.URI = strings.Replace(d.URI, "acdc://", prefix, 1)
	if d.Ontology == nil {
		return d
	}
	spec := *d.Ontology
	if spec.ID != "" {
		spec.ID = fmt.Sprintf("%s-%02d", spec.ID, k)
	}
	spec.Relations = rels{}
	for t, targets := range d.Ontology.Relations {
		for _, target := range targets {
			if strings.Contains(target, "://") {
				target = strings.Replace(target, "acdc://", prefix, 1)
			} else {
				target = fmt.Sprintf("%s-%02d", target, k)
			}
			spec.Relations[t] = append(spec.Relations[t], target)
		}
	}
	if spec.ID == fmt.Sprintf("checkout-%02d", k) {
		next := fmt.Sprintf("pricing-%02d", (k+1)%n)
		spec.Relations[domain.RelationDependsOn] = append(spec.Relations[domain.RelationDependsOn], next)
	}
	d.Ontology = &spec
	return d
}

func BenchmarkNeighborhood(b *testing.B) {
	g, _ := ontology.Build(scaledMonorepoDocs(50))
	root := ontology.NodeID("acdc://r00/services/checkout/README")
	opts := ontology.ExpandOptions{Depth: 2}
	if len(g.Neighborhood(root, opts)) == 0 {
		b.Fatal("empty neighborhood")
	}
	b.ReportAllocs()
	for b.Loop() {
		g.Neighborhood(root, opts)
	}
}

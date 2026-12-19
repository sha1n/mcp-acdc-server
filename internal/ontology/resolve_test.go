package ontology_test

import (
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/stretchr/testify/assert"
)

func TestResolve_References(t *testing.T) {
	g, _ := ontology.Build(monorepoDocs())

	tests := []struct {
		name   string
		ref    string
		want   ontology.NodeID
		wantOK bool
	}{
		{"exact URI", checkoutID, checkoutID, true},
		{"URI with fragment", checkoutID + "#public-api", checkoutID, true},
		{"alias", "checkout-api", checkoutAPIID, true},
		{"entity without alias by URI", centsID, centsID, true},
		{"document without ontology", "acdc://docs/guide", "", false},
		{"unknown URI", "acdc://nope", "", false},
		{"unknown alias", "nope", "", false},
		{"empty", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := g.Resolve(tt.ref)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

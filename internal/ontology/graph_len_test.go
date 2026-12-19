package ontology_test

import (
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/stretchr/testify/assert"
)

func TestGraph_LenCountsEntities(t *testing.T) {
	g, _ := ontology.Build(monorepoDocs())

	assert.Equal(t, len(g.Nodes()), g.Len())
	assert.Equal(t, 7, g.Len())
}

func TestGraph_LenOfEmptyGraphIsZero(t *testing.T) {
	g, _ := ontology.Build([]domain.Document{plainDoc("acdc://docs/guide")})

	assert.Equal(t, 0, g.Len())
}

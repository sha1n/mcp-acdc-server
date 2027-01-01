package integration

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const ontologyFixtureDir = "../../examples/monorepo-ontology"

// ontologyFixtureEntities maps every fixture document to its ontology alias.
var ontologyFixtureEntities = map[string]string{
	"services/checkout/README.md":                  "checkout",
	"services/checkout/api/CONTRACT.md":            "checkout-api",
	"services/pricing/README.md":                   "pricing",
	"services/pricing/api/CONTRACT.md":             "pricing-api",
	"services/promotions/README.md":                "promotions",
	"services/promotions/api/CONTRACT.md":          "promotions-api",
	"libs/logger/README.md":                        "logger",
	"docs/invariants/price-is-integer-cents.md":    "price-is-integer-cents",
	"docs/adr/0001-split-pricing-from-checkout.md": "adr-0001",
	"docs/adr/0002-price-rounding-at-checkout.md":  "adr-0002",
}

func TestOntologyFixture_LoadsWithoutDiagnostics(t *testing.T) {
	cp := content.NewContentProvider(ontologyFixtureDir)
	raw, err := os.ReadFile(cp.ConfigFile)
	require.NoError(t, err)
	var manifest domain.Manifest
	require.NoError(t, yaml.Unmarshal(raw, &manifest))
	require.NotNil(t, manifest.Index)

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	discovered, err := resources.Discover(context.Background(), logger, cp, manifest.Index, "acdc")
	require.NoError(t, err)
	assert.Empty(t, logs.String(), "discovering the fixture must log no warnings")

	aliases := map[string]string{}
	for _, doc := range discovered.Documents {
		require.NotNil(t, doc.Ontology, "%s must carry a valid ontology block", doc.RelativePath)
		aliases[doc.RelativePath] = doc.Ontology.ID
	}
	assert.Equal(t, ontologyFixtureEntities, aliases)

	provider, err := resources.NewResourceProvider(discovered.Documents, discovered.Chunks)
	require.NoError(t, err)
	assert.Equal(t, ontology.Diagnostics{}, provider.OntologyDiagnostics())
}

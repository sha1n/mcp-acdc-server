package resources

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestDiscover_AttachesValidOntology(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "services/checkout/README.md", "---\n"+
		"ontology:\n  id: checkout\n  type: module\n  owns: [services/checkout/**]\n"+
		"  relations:\n    depends_on: [pricing, logger, pricing]\n"+
		"---\n\n# Checkout\n")
	writeFile(t, root, "docs/plain.md", "# Plain\n")

	result, _ := discoverOntologyFixture(t, root)

	checkout := requireDocument(t, result, "services/checkout/README.md")
	require.Equal(t, &domain.OntologySpec{
		ID:        "checkout",
		Type:      domain.EntityModule,
		Owns:      []string{"services/checkout/**"},
		Relations: map[domain.RelationType][]string{domain.RelationDependsOn: {"logger", "pricing"}},
	}, checkout.Ontology)
	require.Nil(t, requireDocument(t, result, "docs/plain.md").Ontology)
}

func TestDiscover_InvalidOntologyKeepsDocumentAndWarnsOnce(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "services/checkout/README.md", "---\nname: Checkout\n"+
		"ontology:\n  type: service\n"+
		"---\n\n# Checkout\n\nBody text.\n")

	result, records := discoverOntologyFixture(t, root)

	doc := requireDocument(t, result, "services/checkout/README.md")
	require.Nil(t, doc.Ontology)
	require.Equal(t, "Checkout", doc.Name)
	require.NotEmpty(t, result.Chunks)
	require.Len(t, warningsFor(records, "services/checkout/README.md"), 1)
}

func TestDiscover_OntologyWarningsNameTheFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "services/checkout/README.md", "---\n"+
		"ontology:\n  type: module\n  colour: blue\n"+
		"---\n\n# Checkout\n")

	result, records := discoverOntologyFixture(t, root)

	doc := requireDocument(t, result, "services/checkout/README.md")
	require.NotNil(t, doc.Ontology)
	require.Equal(t, domain.EntityModule, doc.Ontology.Type)
	require.NotEmpty(t, warningsFor(records, "services/checkout/README.md"))
}

func TestDiscover_OntologyAbsentLogsNoWarning(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/decision.md", "---\ntype: decision\nstatus: accepted\n---\n\n# Decision\n")

	result, records := discoverOntologyFixture(t, root)

	require.Nil(t, requireDocument(t, result, "docs/decision.md").Ontology)
	require.Empty(t, warningsFor(records, "docs/decision.md"))
}

func discoverOntologyFixture(t *testing.T, root string) (DiscoveryResult, []map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	result, err := Discover(context.Background(), logger, content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"**/*.md"},
	}, "acdc")
	require.NoError(t, err)

	var records []map[string]any
	decoder := json.NewDecoder(&buf)
	for decoder.More() {
		record := map[string]any{}
		require.NoError(t, decoder.Decode(&record))
		records = append(records, record)
	}
	return result, records
}

func requireDocument(t *testing.T, result DiscoveryResult, relativePath string) domain.Document {
	t.Helper()
	for _, doc := range result.Documents {
		if doc.RelativePath == relativePath {
			return doc
		}
	}
	require.Failf(t, "document not discovered", "%s not in %v", relativePath, sourceURIs(result.Documents))
	return domain.Document{}
}

func warningsFor(records []map[string]any, relativePath string) []map[string]any {
	var matched []map[string]any
	for _, record := range records {
		if record["level"] == slog.LevelWarn.String() && record["file"] == relativePath {
			matched = append(matched, record)
		}
	}
	return matched
}

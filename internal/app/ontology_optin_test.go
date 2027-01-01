package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	ontologyHintMsg   = "Ontology blocks found but the ontology is disabled"
	ontologyHintValue = "set ontology.enabled: true in .acdc/config.yaml"
)

// Messages that only appear while ontology blocks are parsed or a graph is built.
var ontologyBuildMsgs = []string{
	"Ontology block warning",
	"Ignoring invalid ontology block",
	ontologySummaryMsg,
	ontologyIssueMsg,
}

const plainManifestYAML = "server:\n  name: s\n  version: \"1\"\n  instructions: i\nindex:\n  include:\n    - docs/**/*.md\n"

// moduleWithDanglingDep declares a valid entity whose relation target does not
// exist, so an enabled ontology logs graph diagnostics for it.
const moduleWithDanglingDep = "---\nname: Checkout\nontology:\n  id: checkout\n  type: module\n  relations:\n    depends_on: [missing-module]\n---\n# Checkout\n"

// invalidOntologyBlock carries an ontology key whose block cannot be parsed.
const invalidOntologyBlock = "---\nname: Broken\nontology:\n  type: not-a-type\n---\n# Broken\n"

const plainDoc = "---\nname: Plain\n---\n# Plain\n"

func writeOntologyContent(t *testing.T, manifest string, docs map[string]string) string {
	t.Helper()
	contentDir := t.TempDir()
	cp := content.NewContentProvider(contentDir)
	if manifest != "" {
		require.NoError(t, os.MkdirAll(cp.ConfigDir, 0o755))
		require.NoError(t, os.WriteFile(cp.ConfigFile, []byte(manifest), 0o644))
	}
	for rel, body := range docs {
		path := filepath.Join(contentDir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	}
	return contentDir
}

func startOntologyServer(t *testing.T, contentDir string, logs *capturedLogs) Components {
	t.Helper()
	components, err := CreateServer(context.Background(), logs.logger(), appTestSettings(contentDir), "test")
	require.NoError(t, err)
	t.Cleanup(components.Cleanup)
	return components
}

func serverToolNames(t *testing.T, server *mcpsdk.Server) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	serverTransport, clientTransport := mcpsdk.NewInMemoryTransports()
	_, err := server.Connect(ctx, serverTransport, nil)
	require.NoError(t, err)
	session, err := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test-client", Version: "1.0.0"}, nil).Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	res, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	names := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func requireNoOntologyBuildLogs(t *testing.T, records []map[string]any) {
	t.Helper()
	for _, msg := range ontologyBuildMsgs {
		assert.Empty(t, withMsg(records, msg), "unexpected %q log while the ontology is disabled", msg)
	}
}

var (
	disabledTools = []string{"search", "read"}
	enabledTools  = []string{"search", "read", "get_entity_subgraph", "get_blast_radius", "check_boundary"}
)

func TestCreateServer_OntologyManifestKeySelectsToolSet(t *testing.T) {
	docs := map[string]string{"docs/checkout.md": moduleWithDanglingDep, "README.md": plainDoc}
	cases := []struct {
		name     string
		manifest string
		want     []string
	}{
		{name: "absent manifest", manifest: "", want: disabledTools},
		{name: "absent ontology block", manifest: plainManifestYAML, want: disabledTools},
		{name: "enabled false", manifest: plainManifestYAML + "ontology:\n  enabled: false\n", want: disabledTools},
		{name: "enabled true", manifest: plainManifestYAML + "ontology:\n  enabled: true\n", want: enabledTools},
		{name: "enabled true flow form", manifest: plainManifestYAML + "ontology: {enabled: true}\n", want: enabledTools},
		{name: "unknown keys ignored", manifest: plainManifestYAML + "ontology:\n  enabled: true\n  future: 1\n", want: enabledTools},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			components := startOntologyServer(t, writeOntologyContent(t, tc.manifest, docs), &capturedLogs{})

			assert.ElementsMatch(t, tc.want, serverToolNames(t, components.MCP))
		})
	}
}

func TestCreateServer_OntologyEnabledNonBooleanFailsManifestParse(t *testing.T) {
	// yaml.v3 decodes "yes"/"no"/"on"/"off" into a bool, so those are not malformed.
	for _, value := range []string{`"maybe"`, `[true]`, `{on: true}`} {
		t.Run(value, func(t *testing.T) {
			contentDir := writeOntologyContent(t, plainManifestYAML+"ontology:\n  enabled: "+value+"\n", map[string]string{"docs/plain.md": plainDoc})

			_, err := CreateServer(context.Background(), (&capturedLogs{}).logger(), appTestSettings(contentDir), "test")

			require.Error(t, err)
			assert.Contains(t, err.Error(), "failed to parse metadata")
		})
	}
}

func TestCreateServer_OntologyDisabled_LogsHintOnceAndNoOntologyDiagnostics(t *testing.T) {
	contentDir := writeOntologyContent(t, plainManifestYAML, map[string]string{
		"docs/checkout.md": moduleWithDanglingDep,
		"docs/broken.md":   invalidOntologyBlock,
		"docs/plain.md":    plainDoc,
	})
	logs := &capturedLogs{}

	components := startOntologyServer(t, contentDir, logs)

	records := logs.records(t)
	requireNoOntologyBuildLogs(t, records)
	hints := withMsg(records, ontologyHintMsg)
	require.Len(t, hints, 1)
	assert.Equal(t, "INFO", hints[0]["level"])
	assert.EqualValues(t, 2, hints[0]["documents"])
	assert.Equal(t, ontologyHintValue, hints[0]["hint"])

	// A refresh that picks up more ontology documents, one of them malformed,
	// neither repeats the hint nor parses the new blocks.
	require.NoError(t, os.WriteFile(filepath.Join(contentDir, "docs", "pricing.md"),
		[]byte("---\nname: Pricing\nontology:\n  id: pricing\n  type: module\n  relations:\n    depends_on: [also-missing]\n---\n# Pricing\n\nzanzibarquota tiers.\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(contentDir, "docs", "refunds.md"),
		[]byte("---\nname: Refunds\nontology:\n  type: not-a-type\n---\n# Refunds\n"), 0o644))
	components.RevalidateNow(context.Background())

	republished := withMsg(logs.records(t), "Content refresh republished catalog")
	require.Len(t, republished, 1, "the refresh must run and publish")
	assert.EqualValues(t, 5, republished[0]["sources"])
	res, err := connectClient(t, components.MCP).CallTool(context.Background(),
		&mcpsdk.CallToolParams{Name: "read", Arguments: map[string]any{"uri": "acdc://docs/pricing"}})
	require.NoError(t, err)
	require.False(t, res.IsError, "%v", res.Content)
	require.Len(t, res.Content, 1)
	assert.Contains(t, res.Content[0].(*mcpsdk.TextContent).Text, "zanzibarquota", "the document added on refresh must be readable")

	records = logs.records(t)
	requireNoOntologyBuildLogs(t, records)
	assert.Len(t, withMsg(records, ontologyHintMsg), 1, "content refresh must not repeat the hint")
}

func TestCreateServer_OntologyDisabled_NoHintWithoutOntologyBlocks(t *testing.T) {
	contentDir := writeOntologyContent(t, plainManifestYAML, map[string]string{"docs/plain.md": plainDoc})
	logs := &capturedLogs{}

	startOntologyServer(t, contentDir, logs)

	assert.Empty(t, withMsg(logs.records(t), ontologyHintMsg))
}

func TestCreateServer_OntologyEnabled_LogsDiagnosticsAndNoHint(t *testing.T) {
	contentDir := writeOntologyContent(t, plainManifestYAML+"ontology:\n  enabled: true\n", map[string]string{
		"docs/checkout.md": moduleWithDanglingDep,
		"docs/broken.md":   invalidOntologyBlock,
	})
	logs := &capturedLogs{}

	startOntologyServer(t, contentDir, logs)

	records := logs.records(t)
	assert.Len(t, withMsg(records, "Ignoring invalid ontology block"), 1)
	require.Len(t, withMsg(records, ontologySummaryMsg), 1)
	assert.EqualValues(t, 1, withMsg(records, ontologySummaryMsg)[0]["dangling"])
	assert.Empty(t, withMsg(records, ontologyHintMsg))
}

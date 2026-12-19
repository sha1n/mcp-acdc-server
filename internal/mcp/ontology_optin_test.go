package mcp

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/prompts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// manifestFromYAML decodes a manifest the way .acdc/config.yaml is decoded,
// so the tests pin the ontology switch as an operator writes it.
func manifestFromYAML(t *testing.T, raw string, tools ...domain.ManifestTool) domain.Manifest {
	t.Helper()
	var m domain.Manifest
	require.NoError(t, yaml.Unmarshal([]byte("server:\n  name: s\n  version: \"1\"\n"+raw), &m))
	m.Tools = tools
	return m
}

// ontologyManifest is a manifest with the ontology enabled.
func ontologyManifest(t *testing.T, tools ...domain.ManifestTool) domain.Manifest {
	t.Helper()
	return manifestFromYAML(t, "ontology:\n  enabled: true\n", tools...)
}

// plainManifest is a manifest without an ontology block: the ontology is disabled.
func plainManifest(t *testing.T, tools ...domain.ManifestTool) domain.Manifest {
	t.Helper()
	return manifestFromYAML(t, "", tools...)
}

func toolNames(tools map[string]*mcp.Tool) []string {
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	return names
}

func readV0110SearchDescription(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "search_v0.11.0_description.txt"))
	require.NoError(t, err)
	return string(raw)
}

func TestCreateServer_OntologyDisabled_ListsOnlySearchAndRead(t *testing.T) {
	cases := map[string]domain.Manifest{
		"no ontology block": plainManifest(t),
		"enabled false":     manifestFromYAML(t, "ontology:\n  enabled: false\n"),
		"empty block":       manifestFromYAML(t, "ontology: {}\n"),
	}
	for name, metadata := range cases {
		t.Run(name, func(t *testing.T) {
			session, _ := ontologyTestServer(t, metadata, ontologyDocs())

			assert.ElementsMatch(t, []string{ToolNameSearch, ToolNameRead}, toolNames(listedTools(t, session)))
		})
	}
}

func TestCreateServer_OntologyDisabled_IgnoresOntologyToolOverrides(t *testing.T) {
	metadata := plainManifest(t,
		domain.ManifestTool{Name: ToolNameEntitySubgraph, Description: "custom subgraph"},
		domain.ManifestTool{Name: ToolNameBlastRadius, Description: "custom blast"},
		domain.ManifestTool{Name: ToolNameCheckBoundary, Description: "custom boundary"},
	)
	session, _ := ontologyTestServer(t, metadata, nil)

	assert.ElementsMatch(t, []string{ToolNameSearch, ToolNameRead}, toolNames(listedTools(t, session)))
}

func TestCreateServer_OntologyDisabled_SearchSchemasMatchV0110(t *testing.T) {
	session, _ := ontologyTestServer(t, plainManifest(t), nil)
	tools := listedTools(t, session)
	require.Contains(t, tools, ToolNameSearch)

	assert.Equal(t, frozenSchema(t, "input_schema.json"), schemaObject(t, tools[ToolNameSearch].InputSchema))
	assert.Equal(t, frozenSchema(t, "output_schema.json"), schemaObject(t, tools[ToolNameSearch].OutputSchema))
}

func TestCreateServer_OntologyDisabled_SearchDescriptionMatchesV0110(t *testing.T) {
	session, _ := ontologyTestServer(t, plainManifest(t), nil)
	tools := listedTools(t, session)
	require.Contains(t, tools, ToolNameSearch)

	assert.Equal(t, readV0110SearchDescription(t), tools[ToolNameSearch].Description)
	assert.NotContains(t, tools[ToolNameSearch].Description, "ONTOLOGY CONTEXT")
}

func TestCreateServer_OntologyEnabled_SearchDescriptionHasOntologyContext(t *testing.T) {
	session, _ := ontologyTestServer(t, ontologyManifest(t), nil)
	tools := listedTools(t, session)
	require.Contains(t, tools, ToolNameSearch)

	assert.Equal(t, domain.DefaultToolMetadata[ToolNameSearch].Description, tools[ToolNameSearch].Description)
	assert.Contains(t, tools[ToolNameSearch].Description, "ONTOLOGY CONTEXT")
}

func TestCreateServer_OntologyDisabled_SearchMatchesFrozenBaseline(t *testing.T) {
	for _, mode := range searchModes {
		t.Run(string(mode), func(t *testing.T) {
			session := frozenCorpusServerWith(t, mode, plainManifest(t))

			res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: ToolNameSearch, Arguments: map[string]any{"query": "checkout"}})

			require.NoError(t, err)
			require.False(t, res.IsError, "%v", res.Content)
			assert.Equal(t, string(readFrozen(t, string(mode)+".txt")), toolText(t, res))
		})
	}
}

// With the ontology disabled, graph_depth is not part of the search schema,
// so the SDK rejects a call that passes it as an additional property.
func TestCreateServer_OntologyDisabled_GraphDepthIsAnUnknownArgument(t *testing.T) {
	session := frozenCorpusServerWith(t, config.SearchResultModeReferences, plainManifest(t))
	search := func(arguments map[string]any) *mcp.CallToolResult {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: ToolNameSearch, Arguments: arguments})
		require.NoError(t, err)
		return res
	}

	rejected := search(map[string]any{"query": "checkout", "graph_depth": 1})
	require.True(t, rejected.IsError, "graph_depth must be rejected while the ontology is disabled")
	assert.Contains(t, toolText(t, rejected), `unexpected additional properties ["graph_depth"]`)

	accepted := search(map[string]any{"query": "checkout"})
	require.False(t, accepted.IsError, "%v", accepted.Content)
	assert.NotContains(t, toolText(t, accepted), "No results found")
	assert.Contains(t, toolText(t, accepted), "acdc://")
}

func frozenCorpusServerWith(t *testing.T, mode config.SearchResultMode, metadata domain.Manifest) *mcp.ClientSession {
	t.Helper()
	holder := fixtureSnapshots(t)
	server, _ := CreateServer(slog.New(slog.DiscardHandler), metadata, holder, prompts.NewPromptProvider(nil, nil), &TestMockSearcher{results: frozenSearchCorpus()}, config.SearchSettings{MaxResults: 10, ResultMode: mode}, nil)
	require.NotNil(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return connectClient(ctx, t, server, nil)
}

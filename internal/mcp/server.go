package mcp

import (
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/prompts"
	"github.com/sha1n/mcp-acdc-server/internal/search"
)

const (
	// ToolNameSearch is the name of the search tool
	ToolNameSearch = "search"
	// ToolNameRead is the name of the read tool
	ToolNameRead = "read"
	// ToolNameEntitySubgraph is the name of the ontology subgraph tool
	ToolNameEntitySubgraph = "get_entity_subgraph"
	// ToolNameBlastRadius is the name of the ontology blast radius tool
	ToolNameBlastRadius = "get_blast_radius"
	// ToolNameCheckBoundary is the name of the ontology boundary check tool
	ToolNameCheckBoundary = "check_boundary"
)

// CreateServer creates and configures the MCP server. The returned
// *ResourceRegistrar has already performed the initial resource
// registration from catalog; a caller that refreshes the catalog later
// drives further registration changes through it.
//
// A nil revalidator is normalized to a no-op, so callers that never refresh
// the catalog (e.g. tests) can omit it.
func CreateServer(
	logger *slog.Logger,
	metadata domain.Manifest,
	catalog CatalogSource,
	promptProvider *prompts.PromptProvider,
	searchService search.Searcher,
	searchSettings config.SearchSettings,
	revalidator Revalidator,
) (*mcp.Server, *ResourceRegistrar) {
	if revalidator == nil {
		revalidator = noopRevalidator{}
	}

	// Create server with official SDK
	s := mcp.NewServer(&mcp.Implementation{
		Name:    metadata.Server.Name,
		Version: metadata.Server.Version,
	}, &mcp.ServerOptions{
		Instructions: metadata.Server.Instructions,
		// The tool set is fixed for the life of the process, so the SDK default
		// tools.listChanged=true would promise notifications that never come.
		// Setting Capabilities replaces the SDK's logging-only default, so logging
		// is restated; prompts and resources stay unset so the SDK still derives
		// them from what is registered.
		Capabilities: &mcp.ServerCapabilities{
			Logging: &mcp.LoggingCapabilities{}, //nolint:staticcheck // still advertised by the SDK default; deprecated by SEP-2577
			Tools:   &mcp.ToolCapabilities{ListChanged: false},
		},
	})

	registrar := NewResourceRegistrar(logger, s, catalog, revalidator)
	registrar.Sync(catalog)

	// Register Prompts
	for _, p := range promptProvider.ListPrompts() {
		// Capture name for closure
		name := p.Name

		s.AddPrompt(&mcp.Prompt{
			Name:        name,
			Description: p.Description,
			Arguments:   p.Arguments,
		}, makePromptHandler(logger, promptProvider, name))

		logger.Info("Registered prompt", "name", name)
	}

	registerTools(logger, s, metadata, catalog, searchService, searchSettings, revalidator)

	return s, registrar
}

// registerTools registers search and read, plus the ontology tools when the
// manifest enables the ontology. Without it, manifest overrides of ontology
// tools are ignored.
func registerTools(logger *slog.Logger, s *mcp.Server, metadata domain.Manifest, catalog CatalogSource, searchService search.Searcher, searchSettings config.SearchSettings, revalidator Revalidator) {
	if metadata.OntologyEnabled() {
		RegisterSearchTool(logger, s, searchService, catalog, revalidator, searchSettings, metadata.SearchToolMetadata())
	} else {
		registerPlainSearchTool(logger, s, searchService, revalidator, searchSettings, metadata.SearchToolMetadata())
	}
	logger.Info("Registered tool", "name", ToolNameSearch)

	RegisterReadTool(logger, s, catalog, revalidator, metadata.GetToolMetadata(ToolNameRead))
	logger.Info("Registered tool", "name", ToolNameRead)

	if !metadata.OntologyEnabled() {
		return
	}
	RegisterEntitySubgraphTool(logger, s, catalog, revalidator, metadata.GetToolMetadata(ToolNameEntitySubgraph))
	RegisterBlastRadiusTool(logger, s, catalog, revalidator, metadata.GetToolMetadata(ToolNameBlastRadius))
	RegisterCheckBoundaryTool(logger, s, catalog, revalidator, metadata.GetToolMetadata(ToolNameCheckBoundary))
}

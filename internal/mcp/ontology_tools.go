package mcp

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
)

// Depth bounds of the ontology tools (D14, D15).
const (
	defaultSubgraphDepth = 1
	maxSubgraphDepth     = 2
	defaultBlastDepth    = 3
	maxBlastDepth        = 5
)

const noOntologyEntitiesText = "No ontology entities are indexed."

// GraphSource yields the ontology graph of the current catalog snapshot.
// Handlers call Ontology once per request so a whole response comes from a
// single snapshot. *resources.CatalogHolder and *resources.ResourceProvider
// satisfy it.
type GraphSource interface {
	Ontology() *ontology.Graph
}

// CatalogSource is the catalog CreateServer serves: resources plus the
// ontology graph of the same snapshot, and the snapshot itself so search can
// pin it.
type CatalogSource interface {
	resources.Catalog
	GraphSource
	SnapshotSource
}

// EntitySubgraphArgument represents arguments for the get_entity_subgraph tool.
type EntitySubgraphArgument struct {
	Entity string `json:"entity" jsonschema:"The entity to describe: its document URI (e.g. 'acdc://services/checkout/README'), that URI with a '#fragment' suffix as returned by search, or its ontology alias (e.g. 'checkout')"`
	Depth  *int   `json:"depth,omitempty" jsonschema:"Neighborhood depth: 1 (default) lists direct neighbors; 2 also lists hop-2 neighbors nested under their hop-1 parent. Utility hubs are listed but never expanded through."`
}

// BlastRadiusArgument represents arguments for the get_blast_radius tool.
type BlastRadiusArgument struct {
	Entity   string `json:"entity" jsonschema:"The entity whose dependents to list: its document URI, that URI with a '#fragment' suffix as returned by search, or its ontology alias"`
	MaxDepth *int   `json:"max_depth,omitempty" jsonschema:"How many reverse hops to follow over depends_on and implements edges: 1 to 5, default 3"`
}

// RegisterEntitySubgraphTool registers the get_entity_subgraph tool.
func RegisterEntitySubgraphTool(logger *slog.Logger, s *mcp.Server, graphs GraphSource, revalidator Revalidator, metadata domain.ManifestTool) {
	mcp.AddTool(s,
		&mcp.Tool{Name: metadata.Name, Description: metadata.Description, InputSchema: optionalIntegerSchema[EntitySubgraphArgument]("depth")},
		NewEntitySubgraphToolHandler(logger, graphs, revalidator),
	)
}

// RegisterBlastRadiusTool registers the get_blast_radius tool.
func RegisterBlastRadiusTool(logger *slog.Logger, s *mcp.Server, graphs GraphSource, revalidator Revalidator, metadata domain.ManifestTool) {
	mcp.AddTool(s,
		&mcp.Tool{Name: metadata.Name, Description: metadata.Description, InputSchema: optionalIntegerSchema[BlastRadiusArgument]("max_depth")},
		NewBlastRadiusToolHandler(logger, graphs, revalidator),
	)
}

// NewEntitySubgraphToolHandler creates the handler for get_entity_subgraph.
func NewEntitySubgraphToolHandler(logger *slog.Logger, graphs GraphSource, revalidator Revalidator) mcp.ToolHandlerFor[EntitySubgraphArgument, any] {
	return func(ctx context.Context, req *mcp.CallToolRequest, args EntitySubgraphArgument) (*mcp.CallToolResult, any, error) {
		depth, err := boundedDepth("depth", args.Depth, defaultSubgraphDepth, maxSubgraphDepth)
		if err != nil {
			return nil, nil, err
		}
		logger.InfoContext(ctx, "Entity subgraph request", append(boundedArgLogAttrs("entity", args.Entity), "depth", depth)...)
		return renderEntityTool(ctx, graphs, revalidator, args.Entity, func(g *ontology.Graph, id ontology.NodeID) string {
			return ontology.RenderSubgraph(g, id, depth)
		})
	}
}

// NewBlastRadiusToolHandler creates the handler for get_blast_radius.
func NewBlastRadiusToolHandler(logger *slog.Logger, graphs GraphSource, revalidator Revalidator) mcp.ToolHandlerFor[BlastRadiusArgument, any] {
	return func(ctx context.Context, req *mcp.CallToolRequest, args BlastRadiusArgument) (*mcp.CallToolResult, any, error) {
		maxDepth, err := boundedDepth("max_depth", args.MaxDepth, defaultBlastDepth, maxBlastDepth)
		if err != nil {
			return nil, nil, err
		}
		logger.InfoContext(ctx, "Blast radius request", append(boundedArgLogAttrs("entity", args.Entity), "max_depth", maxDepth)...)
		return renderEntityTool(ctx, graphs, revalidator, args.Entity, func(g *ontology.Graph, id ontology.NodeID) string {
			return ontology.RenderBlastRadius(g, id, maxDepth)
		})
	}
}

// optionalIntegerSchema returns the input schema inferred from T with the
// optional *int property name typed "integer". Inference admits null for
// pointers, but the pointer only distinguishes omission from zero; an explicit
// null is not a valid depth.
func optionalIntegerSchema[T any](name string) *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		// T is a fixed type, so this is a programming error; mcp.AddTool
		// panics on the same condition for inferred schemas.
		panic(fmt.Sprintf("%s input schema: %v", name, err))
	}
	property := schema.Properties[name]
	property.Types, property.Type = nil, "integer"
	return schema
}

// boundedDepth maps an omitted value to def and rejects values outside
// 1..maxDepth, naming the parameter.
func boundedDepth(name string, value *int, def, maxDepth int) (int, error) {
	if value == nil {
		return def, nil
	}
	if *value < 1 || *value > maxDepth {
		return 0, fmt.Errorf("%s must be between 1 and %d, got %d", name, maxDepth, *value)
	}
	return *value, nil
}

// renderEntityTool loads the graph snapshot once, resolves ref against it and
// renders the result as the tool's text content.
func renderEntityTool(ctx context.Context, graphs GraphSource, revalidator Revalidator, ref string, render func(*ontology.Graph, ontology.NodeID) string) (*mcp.CallToolResult, any, error) {
	revalidator.Revalidate(ctx)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	g := loadGraph(graphs)
	if g == nil {
		return textResult(noOntologyEntitiesText), nil, nil
	}
	id, ok := g.Resolve(ref)
	if !ok {
		return nil, nil, fmt.Errorf("unknown entity %q: pass an entity's document URI, that URI with a #fragment, or its ontology alias", ref)
	}
	return textResult(render(g, id)), nil, nil
}

// loadGraph reads the snapshot once and yields nil when no entity is indexed.
func loadGraph(graphs GraphSource) *ontology.Graph {
	if graphs == nil {
		return nil
	}
	g := graphs.Ontology()
	if g == nil || g.Len() == 0 {
		return nil
	}
	return g
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

package mcp

import (
	"context"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology/guard"
)

// CheckBoundaryArgument represents arguments for the check_boundary tool.
type CheckBoundaryArgument struct {
	ActiveModule string `json:"active_module" jsonschema:"The module the agent is working in: its document URI or ontology alias (e.g. 'checkout')"`
	Path         string `json:"path" jsonschema:"The file to edit, relative to the repository root (the server's content dir), e.g. 'services/checkout/cart.go'"`
}

// CheckBoundaryOutput is the structured output of the check_boundary tool.
type CheckBoundaryOutput struct {
	Allowed bool   `json:"allowed" jsonschema:"Whether the active module may edit the path"`
	Message string `json:"message" jsonschema:"Why the edit is allowed, or steering text when it is denied"`
}

// RegisterCheckBoundaryTool registers the check_boundary tool.
func RegisterCheckBoundaryTool(logger *slog.Logger, s *mcp.Server, graphs GraphSource, revalidator Revalidator, metadata domain.ManifestTool) {
	mcp.AddTool(s,
		&mcp.Tool{Name: metadata.Name, Description: metadata.Description},
		NewCheckBoundaryToolHandler(logger, graphs, revalidator),
	)
}

// NewCheckBoundaryToolHandler creates the handler for check_boundary. A deny
// is a normal result; invalid arguments and an empty graph are tool errors.
func NewCheckBoundaryToolHandler(logger *slog.Logger, graphs GraphSource, revalidator Revalidator) mcp.ToolHandlerFor[CheckBoundaryArgument, *CheckBoundaryOutput] {
	return func(ctx context.Context, req *mcp.CallToolRequest, args CheckBoundaryArgument) (*mcp.CallToolResult, *CheckBoundaryOutput, error) {
		logger.InfoContext(ctx, "Check boundary request", append(boundedArgLogAttrs("active_module", args.ActiveModule), boundedArgLogAttrs("path", args.Path)...)...)
		revalidator.Revalidate(ctx)
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		g := loadGraph(graphs)
		if g == nil {
			result := textResult(noOntologyEntitiesText)
			result.IsError = true
			return result, nil, nil
		}
		d, err := guard.NewChecker(g).Check(args.ActiveModule, args.Path)
		if err != nil {
			return nil, nil, err
		}
		verdict := "deny"
		if d.Allowed {
			verdict = "allow"
		}
		return textResult(verdict + "\n" + d.Message), &CheckBoundaryOutput{Allowed: d.Allowed, Message: d.Message}, nil
	}
}

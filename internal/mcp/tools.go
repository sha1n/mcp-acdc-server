package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/sha1n/mcp-acdc-server/internal/search"
)

// SearchToolArgument represents arguments for search tool
type SearchToolArgument struct {
	Query string `json:"query" jsonschema:"The search query: natural language or keywords. Without an exact phrase, a chunk is returned when it matches any one unquoted word (common words such as \"the\" are ignored), and matching more words generally ranks it higher; with one, unquoted words only rank the results. Unquoted words match by English stem (\"run\" matches \"running\"); there is no typo tolerance or prefix matching. Text between double quotes is an exact phrase that every result must contain: words in order and adjacent, case ignored, no stemming, punctuation separating words. The last word of a phrase also matches longer words that start with it, so \"environment variable\" matches \"environment variables\". Must not be blank or longer than 16384 bytes."`
}

// ReadToolArgument represents arguments for read tool
type ReadToolArgument struct {
	URI string `json:"uri" jsonschema:"The resource URI, exactly as returned by search or a resource listing (e.g. acdc://guides/setup#install)"`
}

// SearchToolOutput is the structured output of the search tool. It mirrors the
// text output: same results, same order, same snippet text.
type SearchToolOutput struct {
	Query   string               `json:"query" jsonschema:"The query the results answer"`
	Results []SearchResultOutput `json:"results" jsonschema:"Matching chunks in rank order; empty when nothing matched"`
}

// SearchResultOutput is one search result in the structured output.
type SearchResultOutput struct {
	URI         string   `json:"uri" jsonschema:"Chunk URI; pass it to read to fetch the chunk"`
	SourceURI   string   `json:"sourceUri" jsonschema:"URI of the source document"`
	SourceTitle string   `json:"sourceTitle" jsonschema:"Title of the source document"`
	SourcePath  string   `json:"sourcePath" jsonschema:"Path of the source document relative to its content location"`
	HeadingPath []string `json:"headingPath" jsonschema:"Headings enclosing the chunk, outermost first"`
	StartLine   int      `json:"startLine" jsonschema:"First line of the chunk in the source document"`
	EndLine     int      `json:"endLine" jsonschema:"Last line of the chunk in the source document"`
	Score       float64  `json:"score" jsonschema:"Relevance score"`
	Snippet     string   `json:"snippet" jsonschema:"Single-line excerpt with hits wrapped in <mark> tags"`
	// Content is a pointer so content mode reports an empty chunk body as ""
	// rather than dropping the field, which is reserved for references mode.
	Content *string `json:"content,omitempty" jsonschema:"Chunk body; present only in content result mode"`
}

// searchOutputSchema returns the schema inferred from SearchToolOutput,
// tightened to what the handler emits, because clients validate
// structuredContent against it. Inference from the handler's *SearchToolOutput
// would make the root nullable, and inference admits null for slices and
// pointers; the handler always emits an object whose results and headingPath
// are arrays and whose content, when present, is a string.
func searchOutputSchema() *jsonschema.Schema {
	schema, err := jsonschema.For[SearchToolOutput](nil)
	if err != nil {
		// SearchToolOutput is a fixed type, so this is a programming error;
		// mcp.AddTool panics on the same condition for inferred schemas.
		panic(fmt.Sprintf("search output schema: %v", err))
	}
	results := schema.Properties["results"]
	results.Types, results.Type = nil, "array"
	item := results.Items.Properties
	item["headingPath"].Types, item["headingPath"].Type = nil, "array"
	item["content"].Types, item["content"].Type = nil, "string"
	return schema
}

var errEmptyQuery = errors.New("query must not be empty")

// RegisterSearchTool registers the search tool with the server
func RegisterSearchTool(logger *slog.Logger, s *mcp.Server, searchService search.Searcher, revalidator Revalidator, settings config.SearchSettings, metadata domain.ManifestTool) {
	mcp.AddTool(s,
		&mcp.Tool{
			Name:        metadata.Name,
			Description: metadata.Description,
			// InputSchema auto-generated from SearchToolArgument
			OutputSchema: searchOutputSchema(),
		},
		NewSearchToolHandler(logger, searchService, revalidator, settings),
	)
}

// RegisterReadTool registers the read tool with the server
func RegisterReadTool(logger *slog.Logger, s *mcp.Server, catalog resources.Catalog, revalidator Revalidator, metadata domain.ManifestTool) {
	mcp.AddTool(s,
		&mcp.Tool{
			Name:        metadata.Name,
			Description: metadata.Description,
			// InputSchema auto-generated from ReadToolArgument
		},
		NewReadToolHandler(logger, catalog, revalidator),
	)
}

// NewSearchToolHandler creates the handler for the search tool
func NewSearchToolHandler(logger *slog.Logger, searchService search.Searcher, revalidator Revalidator, settings config.SearchSettings) mcp.ToolHandlerFor[SearchToolArgument, *SearchToolOutput] {
	return func(ctx context.Context, req *mcp.CallToolRequest, args SearchToolArgument) (*mcp.CallToolResult, *SearchToolOutput, error) {
		blank, err := search.ValidateQuery(ctx, args.Query)
		if err != nil {
			return nil, nil, err
		}
		revalidator.Revalidate(ctx)
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		// Args are already validated and unmarshaled by SDK via jsonschema tags
		logger.InfoContext(ctx, "Search request", queryLogAttrs(args.Query)...)
		if blank {
			return nil, nil, search.ContextErrOr(ctx, errEmptyQuery)
		}

		selected, err := fillSearchPage(ctx, searchService, args.Query, settings.ResultMode, settings.MaxResults)
		if err != nil {
			logSearchError(ctx, logger, args.Query, err)
			return nil, nil, search.ContextErrOr(ctx, err)
		}

		result := &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: formatSearchResults(args.Query, selected, settings.ResultMode)},
			},
		}
		structured := structuredSearchResults(args.Query, selected, settings.ResultMode)
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		return result, structured, nil
	}
}

func logSearchError(ctx context.Context, logger *slog.Logger, query string, err error) {
	if ctx.Err() != nil {
		logger.InfoContext(ctx, "Search cancelled", append(queryLogAttrs(query), "error", err)...)
		return
	}
	logger.ErrorContext(ctx, "Search failed", append(queryLogAttrs(query), "error", err)...)
}

// NewReadToolHandler creates the handler for the read tool
func NewReadToolHandler(logger *slog.Logger, catalog resources.Catalog, revalidator Revalidator) mcp.ToolHandlerFor[ReadToolArgument, any] {
	return func(ctx context.Context, req *mcp.CallToolRequest, args ReadToolArgument) (*mcp.CallToolResult, any, error) {
		revalidator.Revalidate(ctx)
		// Args are already validated and unmarshaled by SDK via jsonschema tags
		logger.InfoContext(ctx, "Get resource request", "uri", args.URI)

		content, err := catalog.ReadResource(args.URI)
		if err != nil {
			logger.ErrorContext(ctx, "Get resource failed", "uri", args.URI, "error", err)
			return nil, nil, err
		}

		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: content},
			},
		}, nil, nil
	}
}

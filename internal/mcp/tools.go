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
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/sha1n/mcp-acdc-server/internal/search"
)

// SearchToolArgument represents arguments for search tool
type SearchToolArgument struct {
	Query      string `json:"query" jsonschema:"The search query: natural language or keywords. Without an exact phrase, a chunk is returned when it matches any one unquoted word (common words such as \"the\" are ignored), and matching more words generally ranks it higher; with one, unquoted words only rank the results. Unquoted words match by English stem (\"run\" matches \"running\"); there is no typo tolerance or prefix matching. Text between double quotes is an exact phrase that every result must contain: words in order and adjacent, case ignored, no stemming, punctuation separating words. The last word of a phrase also matches longer words that start with it, so \"environment variable\" matches \"environment variables\". Must not be blank or longer than 16384 bytes."`
	GraphDepth int    `json:"graph_depth,omitempty" jsonschema:"Ontology expansion after the results: 0 (default) adds nothing; 1 appends a Related Ontology Context section listing hop-1 neighbors of the top 3 entity documents among the results (at most 5 each, utility hubs skipped), only when at least one eligible neighbor fits; 2 also adds hop-2 nodes, but only when an entity has fewer than 5 listed hop-1 neighbors. Results themselves are unchanged."`
}

// plainSearchToolArgument is the search tool argument when the ontology is
// disabled; it is the v0.11.0 interface.
type plainSearchToolArgument struct {
	Query string `json:"query" jsonschema:"The search query: natural language or keywords. Without an exact phrase, a chunk is returned when it matches any one unquoted word (common words such as \"the\" are ignored), and matching more words generally ranks it higher; with one, unquoted words only rank the results. Unquoted words match by English stem (\"run\" matches \"running\"); there is no typo tolerance or prefix matching. Text between double quotes is an exact phrase that every result must contain: words in order and adjacent, case ignored, no stemming, punctuation separating words. The last word of a phrase also matches longer words that start with it, so \"environment variable\" matches \"environment variables\". Must not be blank or longer than 16384 bytes."`
}

// ReadToolArgument represents arguments for read tool
type ReadToolArgument struct {
	URI string `json:"uri" jsonschema:"The resource URI, exactly as returned by search or a resource listing (e.g. acdc://guides/setup#install)"`
}

// SearchToolOutput is the structured output of the search tool. It mirrors the
// text output: same results, same order, same snippet text.
type SearchToolOutput struct {
	Query           string               `json:"query" jsonschema:"The query the results answer"`
	Results         []SearchResultOutput `json:"results" jsonschema:"Matching chunks in rank order; empty when nothing matched"`
	RelatedOntology string               `json:"relatedOntology,omitempty" jsonschema:"The Related Ontology Context section appended to the text output; present only when graph_depth is 1 or 2, a result is an ontology entity, and at least one eligible neighbor fits"`
}

// plainSearchToolOutput is the structured output of the search tool when the
// ontology is disabled; it is the v0.11.0 interface.
type plainSearchToolOutput struct {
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

// searchOutputSchema returns the schema inferred from a search output type,
// tightened to what the handler emits, because clients validate
// structuredContent against it. Inference from the handler's pointer output
// would make the root nullable, and inference admits null for slices and
// pointers; the handler always emits an object whose results and headingPath
// are arrays and whose content, when present, is a string.
func searchOutputSchema[T SearchToolOutput | plainSearchToolOutput]() *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		// T is a fixed type, so this is a programming error;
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

// SnapshotSource publishes catalog snapshots. The search tool pins the
// snapshot current around its index query so graph_depth expansion renders
// from the generation the hits came from. *resources.CatalogHolder
// satisfies it.
type SnapshotSource interface {
	Current() *resources.ResourceProvider
}

// RegisterSearchTool registers the search tool with the server
func RegisterSearchTool(logger *slog.Logger, s *mcp.Server, searchService search.Searcher, snapshots SnapshotSource, revalidator Revalidator, settings config.SearchSettings, metadata domain.ManifestTool) {
	mcp.AddTool(s,
		&mcp.Tool{
			Name:        metadata.Name,
			Description: metadata.Description,
			// InputSchema auto-generated from SearchToolArgument
			OutputSchema: searchOutputSchema[SearchToolOutput](),
		},
		NewSearchToolHandler(logger, searchService, snapshots, revalidator, settings),
	)
}

// registerPlainSearchTool registers the search tool with its v0.11.0
// interface, without graph_depth or relatedOntology.
func registerPlainSearchTool(logger *slog.Logger, s *mcp.Server, searchService search.Searcher, revalidator Revalidator, settings config.SearchSettings, metadata domain.ManifestTool) {
	mcp.AddTool(s,
		&mcp.Tool{
			Name:        metadata.Name,
			Description: metadata.Description,
			// InputSchema auto-generated from plainSearchToolArgument
			OutputSchema: searchOutputSchema[plainSearchToolOutput](),
		},
		newPlainSearchToolHandler(logger, searchService, revalidator, settings),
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

// NewSearchToolHandler creates the handler for the search tool with
// graph_depth expansion over the ontology graph of the catalog snapshot that
// snapshots publishes. A nil snapshots disables the expansion.
func NewSearchToolHandler(logger *slog.Logger, searchService search.Searcher, snapshots SnapshotSource, revalidator Revalidator, settings config.SearchSettings) mcp.ToolHandlerFor[SearchToolArgument, *SearchToolOutput] {
	return func(ctx context.Context, req *mcp.CallToolRequest, args SearchToolArgument) (*mcp.CallToolResult, *SearchToolOutput, error) {
		if args.GraphDepth < 0 || args.GraphDepth > maxSubgraphDepth {
			return nil, nil, fmt.Errorf("graph_depth must be between 0 and %d, got %d", maxSubgraphDepth, args.GraphDepth)
		}
		return runSearchTool(ctx, logger, searchService, snapshots, revalidator, settings, args)
	}
}

// newPlainSearchToolHandler creates the handler for the search tool without
// graph_depth expansion.
func newPlainSearchToolHandler(logger *slog.Logger, searchService search.Searcher, revalidator Revalidator, settings config.SearchSettings) mcp.ToolHandlerFor[plainSearchToolArgument, *plainSearchToolOutput] {
	return func(ctx context.Context, req *mcp.CallToolRequest, args plainSearchToolArgument) (*mcp.CallToolResult, *plainSearchToolOutput, error) {
		result, structured, err := runSearchTool(ctx, logger, searchService, nil, revalidator, settings, SearchToolArgument{Query: args.Query})
		if err != nil {
			return nil, nil, err
		}
		return result, &plainSearchToolOutput{Query: structured.Query, Results: structured.Results}, nil
	}
}

// runSearchTool runs a search with validated arguments and builds both outputs.
func runSearchTool(ctx context.Context, logger *slog.Logger, searchService search.Searcher, snapshots SnapshotSource, revalidator Revalidator, settings config.SearchSettings, args SearchToolArgument) (*mcp.CallToolResult, *SearchToolOutput, error) {
	selected, pinned, err := searchPage(ctx, logger, searchService, snapshots, revalidator, settings, args)
	if err != nil {
		return nil, nil, err
	}
	text := formatSearchResults(args.Query, selected, settings.ResultMode)
	structured := structuredSearchResults(args.Query, selected, settings.ResultMode)
	if args.GraphDepth > 0 {
		structured.RelatedOntology = relatedOntology(pinned, selected, args.GraphDepth)
		text += structured.RelatedOntology
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, structured, nil
}

// prepareSearchQuery validates the query and revalidates the catalog.
func prepareSearchQuery(ctx context.Context, logger *slog.Logger, revalidator Revalidator, query string) error {
	blank, err := search.ValidateQuery(ctx, query)
	if err != nil {
		return err
	}
	revalidator.Revalidate(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	// Args are already validated and unmarshaled by SDK via jsonschema tags
	logger.InfoContext(ctx, "Search request", queryLogAttrs(query)...)
	if blank {
		return search.ContextErrOr(ctx, errEmptyQuery)
	}
	return nil
}

// runSearchQuery fills one page of results for a prepared query.
func runSearchQuery(ctx context.Context, logger *slog.Logger, searchService search.Searcher, settings config.SearchSettings, query string) ([]search.SearchResult, error) {
	selected, err := fillSearchPage(ctx, searchService, query, settings.ResultMode, settings.MaxResults)
	if err != nil {
		logSearchError(ctx, logger, query, err)
		return nil, search.ContextErrOr(ctx, err)
	}
	return selected, nil
}

// maxPinnedSearchAttempts bounds how often one search with graph_depth
// repeats a query that a refresh published past. Each publish follows a full
// index build, so more than one landing during a single query is already
// unusual.
const maxPinnedSearchAttempts = 3

var errContentRepublished = errors.New("content was republished during every search attempt; retry the search")

// searchPage fills one page of results. With graph_depth > 0 it also returns
// the catalog snapshot published with the index the query read, or nil when
// snapshots is nil; without it, snapshots is not consulted.
func searchPage(ctx context.Context, logger *slog.Logger, searchService search.Searcher, snapshots SnapshotSource, revalidator Revalidator, settings config.SearchSettings, args SearchToolArgument) ([]search.SearchResult, GraphSource, error) {
	if err := prepareSearchQuery(ctx, logger, revalidator, args.Query); err != nil {
		return nil, nil, err
	}
	if args.GraphDepth == 0 || snapshots == nil {
		selected, err := runSearchQuery(ctx, logger, searchService, settings, args.Query)
		return selected, nil, err
	}
	return pinnedSearchQuery(ctx, logger, searchService, snapshots, settings, args.Query)
}

// pinnedSearchQuery pairs the hits with the snapshot published with the index
// the query read. A publish swaps the index and the catalog together, so a
// snapshot that is current both before and after the query is the one the
// hits came from; otherwise a publish landed in between and the query is
// repeated against the new snapshot.
func pinnedSearchQuery(ctx context.Context, logger *slog.Logger, searchService search.Searcher, snapshots SnapshotSource, settings config.SearchSettings, query string) ([]search.SearchResult, GraphSource, error) {
	for range maxPinnedSearchAttempts {
		pinned := snapshots.Current()
		selected, err := runSearchQuery(ctx, logger, searchService, settings, query)
		if err != nil {
			return nil, nil, err
		}
		if snapshots.Current() == pinned {
			// A nil provider must not become a non-nil GraphSource.
			if pinned == nil {
				return selected, nil, nil
			}
			return selected, pinned, nil
		}
	}
	return nil, nil, errContentRepublished
}

// relatedOntology renders the Related Ontology Context section for the
// source documents of results, in rank order, or "" when none applies.
func relatedOntology(graphs GraphSource, results []search.SearchResult, depth int) string {
	g := loadGraph(graphs)
	if g == nil {
		return ""
	}
	ids := make([]ontology.NodeID, 0, len(results))
	for _, r := range results {
		ids = append(ids, ontology.NodeID(r.SourceURI))
	}
	return ontology.RenderRelatedContext(g, ids, depth)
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

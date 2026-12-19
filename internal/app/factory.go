package app

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/sha1n/mcp-acdc-server/internal/prompts"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/sha1n/mcp-acdc-server/internal/search"
)

type uiSearcher interface {
	search.Searcher
	LabelledSearch(ctx context.Context, query string, labels []string, limit int) (search.LabelledResults, error)
	Labels(ctx context.Context, prefix string, limit int) ([]search.LabelCount, error)
}

type factoryDeps struct {
	discover  func(context.Context, *slog.Logger, *content.ContentProvider, *domain.ManifestIndex, string, ...resources.DiscoverOption) (resources.DiscoveryResult, error)
	newSearch func(config.SearchSettings) uiSearcher
}

func defaultFactoryDeps() factoryDeps {
	return factoryDeps{
		discover: resources.Discover,
		newSearch: func(settings config.SearchSettings) uiSearcher {
			return search.NewService(settings)
		},
	}
}

// Components are the long-lived server parts produced by CreateServer.
type Components struct {
	MCP        *mcpsdk.Server
	SSEOptions []SSEOption
	Cleanup    func()
	// RevalidateNow re-checks content without the refresh debounce, for a
	// caller that must observe current content before proceeding.
	RevalidateNow func(context.Context)
}

// CreateServer initializes the core server components.
func CreateServer(ctx context.Context, logger *slog.Logger, settings *config.Settings, version string) (Components, error) {
	return createServer(ctx, logger, settings, version, defaultFactoryDeps())
}

func createServer(ctx context.Context, logger *slog.Logger, settings *config.Settings, version string, deps factoryDeps) (Components, error) {
	// Initialize content provider
	cp := content.NewContentProvider(settings.ContentDir)

	if err := rejectLegacyContentLayout(cp); err != nil {
		return Components{}, err
	}

	resolved, err := resolveMetadata(logger, cp, version)
	if err != nil {
		return Components{}, err
	}
	metadata := resolved.metadata

	var discoverOpts []resources.DiscoverOption
	if resolved.defaulted {
		discoverOpts = append(discoverOpts, resources.WithLenientIndex())
	}
	if !metadata.OntologyEnabled() {
		discoverOpts = append(discoverOpts, resources.WithoutOntology())
	}

	// Fingerprint before discovery so a file that changes between the two
	// calls is seen as pending work by the first refresh check rather than
	// silently folded into the seed digest. A fingerprint failure here is not
	// fatal: a server that indexes fine must not refuse to start because a
	// refresh gate could not be primed, so an empty digest is seeded instead
	// and the first Revalidate call treats the content directory as changed.
	seedWalkDigest, err := resources.Fingerprint(ctx, cp, metadata.Index, discoverOpts...)
	if err != nil {
		logger.Warn("failed to fingerprint content directory at startup; content refresh will re-discover on first check",
			"error", err)
		seedWalkDigest = ""
	}

	// Discover resources
	discovery, err := deps.discover(ctx, logger, cp, metadata.Index, settings.Scheme, discoverOpts...)
	if err != nil {
		return Components{}, fmt.Errorf("failed to discover resources: %w", err)
	}

	warnIfLegacyLayoutIgnored(logger, cp, resolved.defaulted, discovery)
	hintIfOntologyDisabled(logger, discovery)

	resourceProvider, err := assembleResourceProvider(logger, discovery, settings.CrossRef, settings.Scheme)
	if err != nil {
		return Components{}, fmt.Errorf("failed to create resource provider: %w", err)
	}

	// Discover prompts
	promptDefinitions, err := prompts.DiscoverPrompts(logger, cp)
	if err != nil {
		return Components{}, fmt.Errorf("failed to discover prompts: %w", err)
	}

	promptProvider := prompts.NewPromptProvider(promptDefinitions, cp)

	// Initialize search service
	searchService := deps.newSearch(settings.Search)

	// Index resources
	if err := IndexChunks(ctx, resourceProvider, searchService); err != nil {
		searchService.Close()
		return Components{}, err
	}

	holder := resources.NewCatalogHolder(resourceProvider)

	// The refresher closes over the metadata and discover options resolved
	// once above, so a mid-session refresh applies the same zero-config
	// leniency decision as startup rather than re-deciding it.
	refresher := &catalogRefresher{
		logger:   logger,
		holder:   holder,
		searcher: searchService,
		fingerprint: func(ctx context.Context) (string, error) {
			return resources.Fingerprint(ctx, cp, metadata.Index, discoverOpts...)
		},
		discover: func(ctx context.Context) (resources.DiscoveryResult, error) {
			return deps.discover(ctx, logger, cp, metadata.Index, settings.Scheme, discoverOpts...)
		},
		assemble: func(discovery resources.DiscoveryResult) (*resources.ResourceProvider, error) {
			return assembleResourceProvider(logger, discovery, settings.CrossRef, settings.Scheme)
		},
		now:           time.Now,
		interval:      refreshInterval,
		walkDigest:    seedWalkDigest,
		contentDigest: computeContentDigest(discovery.Documents),
	}
	staged := &stagedIndex{searcher: searchService}
	refresher.reindex = staged.stage
	refresher.publish = staged.publish

	// Create MCP server. mcp.CreateServer needs the refresher to build the
	// registrar it returns, so the registrar is bound onto the refresher only
	// after this call — the narrow window Revalidate's nil-registrar guard
	// covers.
	mcpServer, registrar := mcp.CreateServer(logger, metadata, holder, promptProvider, searchService, settings.Search, refresher)
	refresher.bindRegistrar(registrar)

	return Components{
		MCP: mcpServer,
		SSEOptions: []SSEOption{WithWebUI(
			newRevalidatingSearchBackend(searchService, holder, refresher),
			newRevalidatingDocuments(newCatalogDocuments(holder), refresher),
		)},
		Cleanup:       searchService.Close,
		RevalidateNow: refresher.revalidateNow,
	}, nil
}

// assembleResourceProvider builds the resource catalog from a discovery
// result exactly the same way at startup and on every later refresh,
// cross-ref transformer included, so a future change to provider options
// cannot apply to only one of those call sites.
func assembleResourceProvider(logger *slog.Logger, discovery resources.DiscoveryResult, crossRef bool, scheme string) (*resources.ResourceProvider, error) {
	var opts []resources.Option
	if crossRef {
		opts = append(opts, resources.WithTransformer(
			resources.NewCrossRefTransformer(discovery.Documents, scheme),
		))
	}
	provider, err := resources.NewResourceProvider(discovery.Documents, discovery.Chunks, opts...)
	if err != nil {
		return nil, err
	}
	logOntologyDiagnostics(logger, provider.OntologyDiagnostics())
	return provider, nil
}

// hintIfOntologyDisabled tells an operator whose documents declare ontology
// blocks that the manifest has not enabled the ontology. It runs at startup
// only, so content refreshes do not repeat it.
func hintIfOntologyDisabled(logger *slog.Logger, discovery resources.DiscoveryResult) {
	if discovery.UnparsedOntologyBlocks == 0 {
		return
	}
	logger.Info("Ontology blocks found but the ontology is disabled",
		"documents", discovery.UnparsedOntologyBlocks,
		"hint", "set ontology.enabled: true in .acdc/config.yaml")
}

const maxOntologyDiagnosticLogs = 20

// logOntologyDiagnostics reports graph build problems: one summary Warn and
// at most maxOntologyDiagnosticLogs per-issue Warns.
func logOntologyDiagnostics(logger *slog.Logger, diags ontology.Diagnostics) {
	total := len(diags.Dangling) + len(diags.DuplicateAlias) + len(diags.OwnsConflicts)
	if total == 0 {
		return
	}
	logger.Warn("ontology graph has diagnostics",
		"dangling", len(diags.Dangling),
		"duplicate_alias", len(diags.DuplicateAlias),
		"owns_conflicts", len(diags.OwnsConflicts),
		"omitted", max(0, total-maxOntologyDiagnosticLogs),
	)
	logged := 0
	logIssue := func(kind, detail string) {
		if logged < maxOntologyDiagnosticLogs {
			logger.Warn("ontology diagnostic", "kind", kind, "detail", detail)
			logged++
		}
	}
	for _, d := range diags.Dangling {
		logIssue("dangling", fmt.Sprintf("%s %s %q: %s", d.From, d.Type, d.Target, d.Reason))
	}
	for _, detail := range diags.DuplicateAlias {
		logIssue("duplicate_alias", detail)
	}
	for _, detail := range diags.OwnsConflicts {
		logIssue("owns_conflict", detail)
	}
}

// warnIfLegacyLayoutIgnored flags the likely cause of a silently empty
// zero-config server: a manifest-less content directory laid out for legacy
// .acdc/resources discovery. Zero-config defaults always set a non-nil Index,
// which routes discovery to the configured-index path (README.md and
// docs/**) rather than the legacy .acdc/resources scan, so a .acdc/resources/
// directory goes unindexed without any error. This is diagnostic only; it
// does not change which discovery mode is selected or whether startup
// succeeds.
func warnIfLegacyLayoutIgnored(logger *slog.Logger, cp *content.ContentProvider, defaulted bool, discovery resources.DiscoveryResult) {
	if !shouldWarnLegacyLayoutIgnored(cp, defaulted, discovery) {
		return
	}
	logger.Warn("Found .acdc/resources/ directory but no .acdc/config.yaml manifest; "+
		"zero-config mode indexes only README.md and docs/**, so .acdc/resources/ is not indexed",
		"resources_dir", cp.ResourcesDir,
		"manifest_path", cp.ConfigFile)
}

// shouldWarnLegacyLayoutIgnored reports whether defaulted metadata produced
// zero discovered sources while a .acdc/resources/ directory sits unindexed
// at the content directory.
func shouldWarnLegacyLayoutIgnored(cp *content.ContentProvider, defaulted bool, discovery resources.DiscoveryResult) bool {
	if !defaulted || len(discovery.Documents) > 0 {
		return false
	}
	info, err := os.Stat(cp.ResourcesDir)
	if err != nil || !info.IsDir() {
		return false
	}
	return true
}

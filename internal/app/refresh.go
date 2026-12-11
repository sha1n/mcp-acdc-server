package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/sha1n/mcp-acdc-server/internal/search"
)

// refreshInterval bounds how often a request may pay for a filesystem walk. It
// collapses a burst of calls into one revalidation while keeping the staleness
// window far below the latency of a person editing a document and then asking
// about it.
const refreshInterval = 2 * time.Second

// catalogRefresher implements mcp.Revalidator by re-walking the content directory
// on a debounced schedule and republishing the catalog and search index only
// when something the walk found actually changed. Its filesystem and indexing
// collaborators are injected as function fields so tests can drive the
// debounce and change-detection logic without a real content directory.
//
// mu guards only the claim of a refresh: the claiming caller runs the refresh
// without it, so other callers keep answering from the published catalog and
// index meanwhile. The digests are read and written only by the claiming
// caller.
type catalogRefresher struct {
	mu sync.Mutex

	logger *slog.Logger

	holder    *resources.CatalogHolder
	searcher  search.Searcher
	registrar *mcp.ResourceRegistrar

	fingerprint func(context.Context) (string, error)
	discover    func(context.Context) (resources.DiscoveryResult, error)
	assemble    func(resources.DiscoveryResult) (*resources.ResourceProvider, error)
	// reindex builds the index for a new catalog; publish publishes it and
	// runs commit, which publishes the catalog, as one snapshot. A nil
	// publish means reindex already published the index.
	reindex func(context.Context, *resources.ResourceProvider) error
	publish func(commit func()) error

	now      func() time.Time
	interval time.Duration

	lastCheck time.Time
	// refreshing is non-nil while a caller holds the claim, and is closed
	// when that caller's refresh ends.
	refreshing    chan struct{}
	walkDigest    string
	contentDigest string
}

var _ mcp.Revalidator = (*catalogRefresher)(nil)

// bindRegistrar binds the registrar built alongside this refresher.
// mcp.CreateServer needs a Revalidator to construct the ResourceRegistrar it
// returns, so registrar cannot be set at construction time; it is bound here,
// under mu, once CreateServer returns it. A refresh is claimed only after
// registrar is bound, so the claiming caller reads it without mu.
func (r *catalogRefresher) bindRegistrar(registrar *mcp.ResourceRegistrar) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.registrar = registrar
}

// Revalidate re-walks the content directory at most once per interval and
// republishes the catalog and search index only when the walk finds a
// genuine content change. The caller that claims the refresh waits for it;
// a caller arriving while a refresh is in progress returns at once and is
// answered from the previously published catalog and index. It returns
// immediately while registrar is nil, which covers only the narrow window
// during server construction: mcp.CreateServer needs a Revalidator to build
// the registrar it returns, so the registrar cannot be bound to this
// refresher until after that call, and no request reaches the server before
// that binding completes.
func (r *catalogRefresher) Revalidate(ctx context.Context) {
	if !r.claimDebounced() {
		return
	}
	r.refresh(ctx)
}

func (r *catalogRefresher) claimDebounced() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.registrar == nil || r.refreshing != nil {
		return false
	}
	now := r.now()
	if !r.lastCheck.IsZero() && now.Sub(r.lastCheck) < r.interval {
		return false
	}
	r.lastCheck = now
	r.refreshing = make(chan struct{})
	return true
}

// revalidateNow bypasses the debounce for the shared server's attach
// revalidation. It waits for a refresh in progress and then checks again, so
// it observes the content as of the attach. It leaves lastCheck untouched so
// the request-triggered schedule Revalidate keeps is exactly what it would be
// without attaches.
func (r *catalogRefresher) revalidateNow(ctx context.Context) {
	for {
		claimed, inProgress := r.claimNow()
		if claimed {
			r.refresh(ctx)
			return
		}
		if inProgress == nil {
			return
		}
		select {
		case <-inProgress:
		case <-ctx.Done():
			return
		}
	}
}

// claimNow claims a refresh, or returns the in-progress refresh to wait for.
// It claims nothing and returns no refresh while registrar is nil.
func (r *catalogRefresher) claimNow() (claimed bool, inProgress <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.registrar == nil {
		return false, nil
	}
	if r.refreshing != nil {
		return false, r.refreshing
	}
	r.refreshing = make(chan struct{})
	return true, nil
}

// refresh runs a claimed refresh and releases the claim.
func (r *catalogRefresher) refresh(ctx context.Context) {
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		close(r.refreshing)
		r.refreshing = nil
	}()
	r.rebuild(ctx)
}

func (r *catalogRefresher) rebuild(ctx context.Context) {
	walkDigest, err := r.fingerprint(ctx)
	if err != nil {
		r.logger.Warn("Content refresh failed to fingerprint content directory, retrying next interval", "error", err)
		return
	}
	if walkDigest == r.walkDigest {
		// Idle path: the file set's paths, sizes and mtimes are unchanged, so
		// there is nothing to discover, index or republish.
		return
	}

	// A mid-session discovery, assembly or indexing failure must never take
	// down a live server: the previously published catalog and index stay in
	// place, the stored digests are left untouched, and the next interval's
	// walk retries from scratch.
	discovery, err := r.discover(ctx)
	if err != nil {
		r.logger.Warn("Content refresh discovery failed, retrying next interval", "error", err)
		return
	}

	newContentDigest := computeContentDigest(discovery.Documents)
	if newContentDigest == r.contentDigest {
		// Pure touch: the walk saw different paths, sizes or mtimes, but
		// every source's content fingerprint is unchanged, so there is
		// nothing to re-index or republish. The walk digest still advances
		// so an unchanged repeat of this same touch is quiet next time.
		r.walkDigest = walkDigest
		return
	}

	provider, err := r.assemble(discovery)
	if err != nil {
		r.logger.Warn("Content refresh failed to assemble resource provider, retrying next interval", "error", err)
		return
	}
	if err := r.reindex(ctx, provider); err != nil {
		r.logger.Warn("Content refresh failed to reindex content, retrying next interval", "error", err)
		return
	}
	if err := r.publishSnapshot(provider); err != nil {
		r.logger.Warn("Content refresh failed to publish the new index, retrying next interval", "error", err)
		return
	}

	// The registrar is synced after the snapshot is published. Only
	// resources/list can observe the gap: the SDK serves it without a handler
	// to hook, so it is the one surface that is not gated by Revalidate and
	// can reflect an older listing until the next call that does trigger it.
	r.registrar.Sync(provider)

	r.walkDigest = walkDigest
	r.contentDigest = newContentDigest
	r.logger.Info("Content refresh republished catalog", "sources", len(discovery.Documents))
}

// publishSnapshot publishes the index reindex built together with provider,
// so a search never returns a chunk the published catalog cannot read.
func (r *catalogRefresher) publishSnapshot(provider *resources.ResourceProvider) error {
	commit := func() { r.holder.Swap(provider) }
	if r.publish == nil {
		commit()
		return nil
	}
	return r.publish(commit)
}

// computeContentDigest digests the selected source set's content fingerprints
// in discovery order: a SHA-256 over, per source, its URI, a NUL separator,
// its Fingerprint, and a newline. Unlike Fingerprint (which detects that the
// file set may have changed at all), this detects whether it actually did.
func computeContentDigest(sources []domain.Document) string {
	hasher := sha256.New()
	for _, source := range sources {
		// hash.Hash.Write never returns an error (per the io.Writer contract
		// it documents), so the write's result is deliberately discarded.
		_, _ = fmt.Fprintf(hasher, "%s\x00%s\n", source.URI, source.Fingerprint)
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/stretchr/testify/require"
)

const markerURI = "acdc://docs/marker"

var (
	markerGeneration = regexp.MustCompile(`gen-(\d+)`)
	resultGeneration = regexp.MustCompile(`/g(\d+)\b`)
	resultChunkURI   = regexp.MustCompile(`\]\((acdc://[^)\s]+)\)`)
)

// hookedSearcher is the real search service with gates on the paths a
// content refresh drives. Embedding keeps every other method of the service,
// present or added later, reachable unchanged.
type hookedSearcher struct {
	*search.Service
	// afterBuild runs once a build has succeeded and before the refresh can
	// publish it.
	afterBuild atomic.Pointer[func()]
	// duringBuild runs once a prepared build has taken its first chunk, while
	// the build is still in progress; an error it returns fails the build.
	duringBuild atomic.Pointer[func() error]
	// inSearch runs inside the next search while it reads the published
	// index, so that index stays in use until inSearch returns.
	inSearch atomic.Pointer[func()]
	// beforeLabelledSearch and afterLabelledSearch run around the next Web
	// UI search, outside the index read lock, so a refresh can publish while
	// either blocks.
	beforeLabelledSearch atomic.Pointer[func()]
	afterLabelledSearch  atomic.Pointer[func()]
}

func (s *hookedSearcher) Index(ctx context.Context, chunks <-chan domain.Chunk) error {
	if err := s.Service.Index(ctx, chunks); err != nil {
		return err
	}
	if hook := s.afterBuild.Load(); hook != nil {
		(*hook)()
	}
	return nil
}

func (s *hookedSearcher) PrepareIndex(ctx context.Context, chunks <-chan domain.Chunk) (*search.PreparedIndex, error) {
	prepared, err := s.prepare(ctx, chunks)
	if err != nil {
		return nil, err
	}
	if hook := s.afterBuild.Load(); hook != nil {
		(*hook)()
	}
	return prepared, nil
}

func (s *hookedSearcher) prepare(ctx context.Context, chunks <-chan domain.Chunk) (*search.PreparedIndex, error) {
	hook := s.duringBuild.Load()
	if hook == nil {
		return s.Service.PrepareIndex(ctx, chunks)
	}
	relay := make(chan domain.Chunk)
	var hookErr error
	go func() {
		defer close(relay)
		ran := false
		for chunk := range chunks {
			select {
			case relay <- chunk:
			case <-ctx.Done():
				return
			}
			if !ran {
				ran = true
				if hookErr = (*hook)(); hookErr != nil {
					return
				}
			}
		}
	}()
	prepared, err := s.Service.PrepareIndex(ctx, relay)
	if err != nil {
		return nil, err
	}
	// The build succeeded, so relay is closed and hookErr is final.
	if hookErr != nil {
		prepared.Discard()
		return nil, hookErr
	}
	return prepared, nil
}

// Search passes a bleve query-start callback for an armed search: bleve runs
// it from inside the index search, which the service runs under its read
// lock, so nothing can be published while the callback blocks.
func (s *hookedSearcher) Search(ctx context.Context, query string, candidateLimit int) ([]search.SearchResult, error) {
	if hook := s.inSearch.Swap(nil); hook != nil {
		var once sync.Once
		inIndex := bleve.SearchQueryStartCallbackFn(func(uint64) error {
			once.Do(*hook)
			return nil
		})
		ctx = context.WithValue(ctx, bleve.SearchQueryStartCallbackKey, inIndex)
	}
	return s.Service.Search(ctx, query, candidateLimit)
}

// generationContent serves a real server whose content moves through numbered
// generations. Generation i holds docs/marker.md, whose text names i, and
// docs/g<i>.md, the only document that matches the query "zebrafish", so each
// refresh both adds and removes a document. Discovery reads the published
// generation's own directory, so a refresh never sees a half-written
// generation; the served content directory only changes to move the
// fingerprint.
type generationContent struct {
	t              *testing.T
	contentDir     string
	generation     atomic.Int64
	beforeDiscover atomic.Pointer[func() error]
	searcher       *hookedSearcher
	components     Components
	contentClient
}

// contentClient calls the server's tools over one client session.
type contentClient struct {
	session *mcpsdk.ClientSession
}

func newGenerationContent(t *testing.T) *generationContent {
	t.Helper()
	return newGenerationContentWith(t, writeGeneration)
}

// newGenerationContentWith is newGenerationContent with write laying out each
// generation's content.
func newGenerationContentWith(t *testing.T, write func(*testing.T, string, int)) *generationContent {
	t.Helper()
	g := &generationContent{t: t, contentDir: t.TempDir()}
	write(t, g.contentDir, 0)

	deps := defaultFactoryDeps()
	deps.discover = func(ctx context.Context, logger *slog.Logger, _ *content.ContentProvider, index *domain.ManifestIndex, scheme string, opts ...resources.DiscoverOption) (resources.DiscoveryResult, error) {
		if hook := g.beforeDiscover.Load(); hook != nil {
			if err := (*hook)(); err != nil {
				return resources.DiscoveryResult{}, err
			}
		}
		dir := t.TempDir()
		write(t, dir, int(g.generation.Load()))
		return resources.Discover(ctx, logger, content.NewContentProvider(dir), index, scheme, opts...)
	}
	deps.newSearch = func(settings config.SearchSettings) uiSearcher {
		g.searcher = &hookedSearcher{Service: search.NewService(settings)}
		return g.searcher
	}

	settings := appTestSettings(g.contentDir)
	settings.Search.ContentBoost = config.DefaultContentBoost
	components, err := createServer(context.Background(), slog.New(slog.DiscardHandler), settings, "test", deps)
	require.NoError(t, err)
	t.Cleanup(components.Cleanup)
	g.components = components
	g.contentClient = g.connect(t)
	return g
}

// connect opens another client session on the server.
func (g *generationContent) connect(t *testing.T) contentClient {
	t.Helper()
	return contentClient{session: connectClient(t, g.components.MCP)}
}

func writeGeneration(t *testing.T, dir string, generation int) {
	t.Helper()
	docs := filepath.Join(dir, "docs")
	require.NoError(t, os.MkdirAll(docs, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(docs, "marker.md"), []byte(fmt.Sprintf("# Marker\n\ngen-%d\n", generation)), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(docs, fmt.Sprintf("g%d.md", generation)), []byte(fmt.Sprintf("# G%d\n\nzebrafish\n", generation)), 0o644))
}

func connectClient(t *testing.T, server *mcpsdk.Server) *mcpsdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverTransport, clientTransport := mcpsdk.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// publish makes generation the content on disk; the next refresh picks it up.
func (g *generationContent) publish(generation int) {
	g.generation.Store(int64(generation))
	tick := filepath.Join(g.contentDir, "docs", "tick.md")
	require.NoError(g.t, os.WriteFile(tick, []byte(strings.Repeat("x", generation)), 0o644))
}

func (c contentClient) callTool(ctx context.Context, name string, args map[string]any) (string, error) {
	result, err := c.session.CallTool(ctx, &mcpsdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", err
	}
	var text strings.Builder
	for _, c := range result.Content {
		if tc, ok := c.(*mcpsdk.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	if result.IsError {
		return "", fmt.Errorf("%s tool error: %s", name, text.String())
	}
	return text.String(), nil
}

// readGeneration reads the marker through the read tool and returns the
// generation of the catalog it was read from.
func (c contentClient) readGeneration(ctx context.Context) (int, error) {
	text, err := c.callTool(ctx, "read", map[string]any{"uri": markerURI})
	if err != nil {
		return 0, err
	}
	m := markerGeneration.FindStringSubmatch(text)
	if m == nil {
		return 0, fmt.Errorf("marker has no generation: %q", text)
	}
	return strconv.Atoi(m[1])
}

// searchGenerations searches through the search tool and returns the
// distinct generations of the documents it returned, in order.
func (c contentClient) searchGenerations(ctx context.Context) ([]int, error) {
	text, err := c.callTool(ctx, "search", map[string]any{"query": "zebrafish"})
	if err != nil {
		return nil, err
	}
	var generations []int
	for _, m := range resultGeneration.FindAllStringSubmatch(text, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return nil, err
		}
		if !slices.Contains(generations, n) {
			generations = append(generations, n)
		}
	}
	if len(generations) == 0 {
		return nil, fmt.Errorf("search returned no document: %q", text)
	}
	return generations, nil
}

// searchChunkURIs searches through the search tool and returns the chunk URIs
// it returned, sorted.
func (c contentClient) searchChunkURIs(ctx context.Context) ([]string, error) {
	text, err := c.callTool(ctx, "search", map[string]any{"query": "zebrafish"})
	if err != nil {
		return nil, err
	}
	var uris []string
	for _, m := range resultChunkURI.FindAllStringSubmatch(text, -1) {
		uris = append(uris, m[1])
	}
	if len(uris) == 0 {
		return nil, fmt.Errorf("search returned no chunk: %q", text)
	}
	slices.Sort(uris)
	return uris, nil
}

func (c contentClient) read(ctx context.Context, uri string) error {
	_, err := c.callTool(ctx, "read", map[string]any{"uri": uri})
	return err
}

// requireSnapshot requires the published catalog and index to both be
// generation: the marker reads as generation, and every chunk a search
// returns belongs to generation and reads from the catalog. It returns those
// chunk URIs.
func requireSnapshot(t *testing.T, ctx context.Context, c contentClient, generation int) []string {
	t.Helper()
	marker, err := c.readGeneration(ctx)
	require.NoError(t, err)
	require.Equal(t, generation, marker, "the published catalog is not generation %d", generation)
	uris, err := c.searchChunkURIs(ctx)
	require.NoError(t, err)
	for _, uri := range uris {
		require.Contains(t, uri, fmt.Sprintf("/g%d", generation), "the published index is not generation %d", generation)
		require.NoError(t, c.read(ctx, uri), "a searched chunk must read from the published catalog")
	}
	return uris
}

func TestContentRefresh_SearchDuringRefresh_AnswersPromptlyFromPublishedContent(t *testing.T) {
	tests := []struct {
		name           string
		buildErr       error
		wantGeneration int
	}{
		{name: "refresh succeeds", wantGeneration: 1},
		{name: "refresh fails", buildErr: errors.New("build boom"), wantGeneration: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newGenerationContent(t)
			other := g.connect(t)
			ctx := context.Background()

			entered, release := make(chan struct{}), make(chan struct{})
			var builds atomic.Int32
			// Only the first build is held; every build keeps the outcome, so
			// a refresh the searches themselves trigger cannot change it.
			hook := func() error {
				if builds.Add(1) == 1 {
					close(entered)
					<-release
				}
				return tt.buildErr
			}
			g.searcher.duringBuild.Store(&hook)
			g.publish(1)
			refreshDone := runAsync(func() { g.components.RevalidateNow(ctx) })
			waitFor(t, entered, "the refresh never started building the index")
			released := false
			defer func() {
				if !released {
					close(release)
				}
				<-refreshDone
			}()

			var during []int
			var searchErr error
			searchDone := runAsync(func() { during, searchErr = other.searchGenerations(ctx) })
			waitFor(t, searchDone, "a search from another session waited for the index build")
			require.NoError(t, searchErr)
			require.Equal(t, []int{0}, during, "a search during the build must answer from the published content")

			close(release)
			released = true
			waitFor(t, refreshDone, "the refresh never completed")

			after, err := other.searchGenerations(ctx)
			require.NoError(t, err)
			require.Equal(t, []int{tt.wantGeneration}, after)
			generation, err := other.readGeneration(ctx)
			require.NoError(t, err)
			require.Equal(t, tt.wantGeneration, generation)
		})
	}
}

// snapshotGates holds a refresh after its index is built and a reader's
// search inside the published index. release frees whatever is still held,
// so a failed assertion never leaves the refresh blocked.
type snapshotGates struct {
	built, resume       chan struct{}
	inIndex, leave      chan struct{}
	resumeOnce, leaveOn sync.Once
}

func newSnapshotGates() *snapshotGates {
	return &snapshotGates{
		built: make(chan struct{}), resume: make(chan struct{}),
		inIndex: make(chan struct{}), leave: make(chan struct{}),
	}
}

func (s *snapshotGates) resumeRefresh() { s.resumeOnce.Do(func() { close(s.resume) }) }
func (s *snapshotGates) leaveIndex()    { s.leaveOn.Do(func() { close(s.leave) }) }

func (s *snapshotGates) release() {
	s.leaveIndex()
	s.resumeRefresh()
}

// TestContentRefresh_SearchResultsAlwaysReadableFromPublishedCatalog checks
// that search and read answer from one published snapshot across the
// publication of a refresh. The refresh is held once its index is built: both
// must still answer from generation 0, which an index published while it is
// built breaks. A reader's search then holds the generation-0 index open while
// the refresh goes on to publish: the catalog must stay at generation 0 until
// the search is done, which a catalog published before its index breaks. Once
// the refresh returns, both must answer from generation 1.
func TestContentRefresh_SearchResultsAlwaysReadableFromPublishedCatalog(t *testing.T) {
	g := newGenerationContent(t)
	reader := g.connect(t)
	ctx := context.Background()
	oldURIs := requireSnapshot(t, ctx, g.contentClient, 0)

	gates := newSnapshotGates()
	var builds atomic.Int32
	afterBuild := func() {
		if builds.Add(1) == 1 {
			close(gates.built)
			<-gates.resume
		}
	}
	g.searcher.afterBuild.Store(&afterBuild)
	inSearch := func() {
		close(gates.inIndex)
		<-gates.leave
	}
	g.publish(1)
	refreshDone := runAsync(func() { g.components.RevalidateNow(ctx) })
	defer func() {
		gates.release()
		<-refreshDone
	}()
	waitFor(t, gates.built, "the refresh never built its index")

	require.Equal(t, oldURIs, requireSnapshot(t, ctx, g.contentClient, 0),
		"a built index must not be searched before its catalog is published")

	g.searcher.inSearch.Store(&inSearch)
	var held []string
	var heldErr error
	heldDone := runAsync(func() { held, heldErr = reader.searchChunkURIs(ctx) })
	waitFor(t, gates.inIndex, "the reader's search never reached the index")
	gates.resumeRefresh()
	awaitPublicationAttempt(t)

	for _, uri := range oldURIs {
		require.NoError(t, g.read(ctx, uri), "the catalog was published while a search still read the previous index")
	}
	marker, err := g.readGeneration(ctx)
	require.NoError(t, err)
	require.Equal(t, 0, marker, "the catalog was published while a search still read the previous index")

	gates.leaveIndex()
	waitFor(t, heldDone, "the reader's search never returned")
	require.NoError(t, heldErr)
	require.Equal(t, oldURIs, held)
	waitFor(t, refreshDone, "the refresh never completed")

	requireSnapshot(t, ctx, reader, 1)
	for _, uri := range oldURIs {
		require.Error(t, g.read(ctx, uri), "generation 0 must be gone once generation 1 is published")
	}
}

// awaitPublicationAttempt returns once a goroutine is in
// search.(*PreparedIndex).Publish waiting for the search write lock. The
// service offers no other signal outside its package, and only the
// goroutine dump shows the attempt: a refresh that published its catalog
// first has done so by the time it waits there.
func awaitPublicationAttempt(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(stallTimeout)
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		for _, stack := range strings.Split(string(buf[:n]), "\n\n") {
			if strings.Contains(stack, "sync.(*RWMutex).Lock(") && strings.Contains(stack, "search.(*PreparedIndex).Publish(") {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out: the refresh never attempted to publish its index")
		}
		runtime.Gosched()
	}
}

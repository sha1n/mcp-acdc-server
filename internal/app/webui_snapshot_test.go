package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/sha1n/mcp-acdc-server/internal/webui/render"
	"github.com/stretchr/testify/require"
)

func (s *hookedSearcher) LabelledSearch(ctx context.Context, query string, labels []string, limit int) ([]search.LabelledResult, error) {
	if hook := s.beforeLabelledSearch.Swap(nil); hook != nil {
		(*hook)()
	}
	results, err := s.Service.LabelledSearch(ctx, query, labels, limit)
	if hook := s.afterLabelledSearch.Swap(nil); hook != nil {
		(*hook)()
	}
	return results, err
}

// writeLinkedGeneration is writeGeneration with each generation's searchable
// document linking to itself, so a rendered hit shows whether the catalog it
// was rendered against holds the document the hit came from: the link
// resolves to the document's page only in that hit's own generation.
func writeLinkedGeneration(t *testing.T, dir string, generation int) {
	t.Helper()
	docs := filepath.Join(dir, "docs")
	require.NoError(t, os.MkdirAll(docs, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(docs, "marker.md"), []byte(fmt.Sprintf("# Marker\n\ngen-%d\n", generation)), 0o644))
	name := fmt.Sprintf("g%d.md", generation)
	body := fmt.Sprintf("# G%d\n\nzebrafish, see [this document](%s).\n", generation, name)
	require.NoError(t, os.WriteFile(filepath.Join(docs, name), []byte(body), 0o644))
}

type uiSearchHit struct {
	SourceURI   string `json:"source_uri"`
	ContentHTML string `json:"content_html"`
}

type uiSearchBody struct {
	Results []uiSearchHit `json:"results"`
}

func uiSearch(t *testing.T, handler http.Handler) (int, uiSearchBody, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/search?q=zebrafish", nil))
	var body uiSearchBody
	if recorder.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	}
	return recorder.Code, body, recorder.Body.String()
}

// requireSingleSnapshot requires every hit of one Web UI search response to
// render against the catalog of the snapshot it was found in, which then
// holds the hit's document and resolves its self-link.
func requireSingleSnapshot(t *testing.T, status int, body uiSearchBody, raw string) {
	t.Helper()
	require.Equal(t, http.StatusOK, status, raw)
	require.NotEmpty(t, body.Results, raw)
	generations := map[string]bool{}
	for _, hit := range body.Results {
		generations[resultGeneration.FindString(hit.SourceURI)] = true
		require.Contains(t, hit.ContentHTML, `href="`+render.DocumentURL(hit.SourceURI, "")+`"`,
			"hit %s was rendered against a catalog without its document: the response mixes snapshots\n%s", hit.SourceURI, raw)
	}
	require.Len(t, generations, 1, "the hits come from more than one generation\n%s", raw)
}

// heldRefresh is a refresh of generation 0 to 1 held after building its index
// and before publishing it.
type heldRefresh struct {
	built, resume chan struct{}
	resumeOnce    sync.Once
	done          <-chan struct{}
	// published is closed once the hook publishWhileHeld returns has run.
	published chan struct{}
}

func holdRefresh(t *testing.T, g *generationContent) *heldRefresh {
	t.Helper()
	h := &heldRefresh{built: make(chan struct{}), resume: make(chan struct{}), published: make(chan struct{})}
	var once sync.Once
	afterBuild := func() {
		once.Do(func() {
			close(h.built)
			<-h.resume
		})
	}
	g.searcher.afterBuild.Store(&afterBuild)
	g.publish(1)
	h.done = runAsync(func() { g.components.RevalidateNow(context.Background()) })
	t.Cleanup(func() {
		h.release()
		<-h.done
	})
	waitFor(t, h.built, "the refresh never built its index")
	return h
}

func (h *heldRefresh) release() { h.resumeOnce.Do(func() { close(h.resume) }) }

// publishWhileHeld returns a search hook that publishes the held refresh
// while the Web UI search waits in it.
func (h *heldRefresh) publishWhileHeld(t *testing.T) *func() {
	hook := func() {
		h.release()
		waitFor(t, h.done, "the refresh never published")
		close(h.published)
	}
	return &hook
}

// requirePublishedByHook requires the refresh to have been published from
// inside the request, so the request cannot pass by never meeting the
// publish and leaving it to cleanup.
func (h *heldRefresh) requirePublishedByHook(t *testing.T) {
	t.Helper()
	select {
	case <-h.published:
	default:
		t.Fatal("the request never reached the search hook that publishes the refresh")
	}
}

// TestWebUISearch_RefreshPublishesDuringRequest_RendersHitsFromOneSnapshot
// holds a refresh that removes the only matching document and replaces it
// with another, and publishes it at a fixed point of one Web UI search
// request: before the query runs, or after the query and before the hits are
// rendered. Every hit must render against the catalog of the snapshot it came
// from.
func TestWebUISearch_RefreshPublishesDuringRequest_RendersHitsFromOneSnapshot(t *testing.T) {
	tests := []struct {
		name string
		arm  func(*hookedSearcher, *func())
	}{
		{"publish before the query", func(s *hookedSearcher, hook *func()) { s.beforeLabelledSearch.Store(hook) }},
		{"publish between the query and the catalog read", func(s *hookedSearcher, hook *func()) { s.afterLabelledSearch.Store(hook) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newGenerationContentWith(t, writeLinkedGeneration)
			handler, err := newWebUIHandler(slog.New(slog.DiscardHandler), g.components.SSEOptions, 10, nil)
			require.NoError(t, err)
			status, before, raw := uiSearch(t, handler)
			requireSingleSnapshot(t, status, before, raw)
			require.Contains(t, raw, "/g0", "the baseline must answer from generation 0\n%s", raw)

			held := holdRefresh(t, g)
			tt.arm(g.searcher, held.publishWhileHeld(t))

			status, body, raw := uiSearch(t, handler)
			requireSingleSnapshot(t, status, body, raw)
			held.requirePublishedByHook(t)

			status, after, raw := uiSearch(t, handler)
			requireSingleSnapshot(t, status, after, raw)
			require.Contains(t, raw, "/g1", "a request after the publish must answer from generation 1\n%s", raw)
		})
	}
}

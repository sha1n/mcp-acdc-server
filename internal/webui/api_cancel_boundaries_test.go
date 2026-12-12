package webui_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/sha1n/mcp-acdc-server/internal/testutil/slogtext"
	"github.com/sha1n/mcp-acdc-server/internal/webui"
)

// cancelThenSucceedBackend cancels the request context and then reports
// success, as a backend does when cancellation lands after its last check.
type cancelThenSucceedBackend struct {
	cancel  context.CancelFunc
	results []search.LabelledResult
	counts  []search.LabelCount
}

func (b *cancelThenSucceedBackend) LabelledSearch(context.Context, string, []string, int) (search.LabelledResults, webui.DocumentSnapshot, error) {
	b.cancel()
	return search.LabelledResults{Hits: b.results, Total: len(b.results)}, nil, nil
}

func (b *cancelThenSucceedBackend) Labels(context.Context, string, int) ([]search.LabelCount, error) {
	b.cancel()
	return b.counts, nil
}

// cancellingSnapshotReader cancels the request context while the search
// handler presents results: when the snapshot is taken, or when a document is
// read from it.
type cancellingSnapshotReader struct {
	*fakeReader
	cancel     context.CancelFunc
	onDocument bool
}

func (r *cancellingSnapshotReader) Snapshot(ctx context.Context) webui.DocumentSnapshot {
	snapshot := r.fakeReader.Snapshot(ctx)
	if !r.onDocument {
		r.cancel()
		return snapshot
	}
	return cancellingSnapshot{DocumentSnapshot: snapshot, cancel: r.cancel}
}

type cancellingSnapshot struct {
	webui.DocumentSnapshot
	cancel context.CancelFunc
}

func (s cancellingSnapshot) Document(uri string) (webui.Document, error) {
	s.cancel()
	return s.DocumentSnapshot.Document(uri)
}

func serveLoggedWithReader(t *testing.T, backend webui.SearchBackend, reader webui.DocumentReader, req *http.Request) (*httptest.ResponseRecorder, []slogtext.Record) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	mux := http.NewServeMux()
	webui.Mount(logger, mux, backend, reader, config.UISettings{Enabled: true, MaxResults: testMaxResults})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	records, err := slogtext.Parse(logs.Bytes())
	require.NoError(t, err)
	return rec, records
}

func requireCancelledAPIResponse(t *testing.T, rec *httptest.ResponseRecorder, records []slogtext.Record) {
	t.Helper()
	assertAPIError(t, rec, http.StatusInternalServerError, "internal server error")
	require.Empty(t, slogtext.Filter(records, slogtext.Record{"level": "ERROR"}))
	require.Len(t, slogtext.Filter(records, slogtext.Record{"level": "INFO", "msg": "Web UI API request cancelled"}), 1)
}

var widgetHit = search.LabelledResult{
	ChunkID:     "widget",
	SourceURI:   "acdc://widget",
	ChunkURI:    "acdc://widget#chunk",
	SourceTitle: "Widget",
	SourcePath:  "widget.md",
	Labels:      []string{"docs"},
	Content:     "the widget handbook",
}

func TestAPI_CancelledDuringSuccessfulBackendCallIsNotA200(t *testing.T) {
	cases := []struct {
		name    string
		target  string
		results []search.LabelledResult
		counts  []search.LabelCount
	}{
		{name: "search without hits", target: "/api/v1/search?q=widget"},
		{name: "search with hits", target: "/api/v1/search?q=widget", results: []search.LabelledResult{widgetHit}},
		{name: "label search", target: "/api/v1/search?label=docs"},
		{name: "labels without counts", target: "/api/v1/labels"},
		{name: "labels with counts", target: "/api/v1/labels?q=do", counts: []search.LabelCount{{Name: "docs", Count: 1}}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			backend := &cancelThenSucceedBackend{cancel: cancel, results: tt.results, counts: tt.counts}
			req := httptest.NewRequest(http.MethodGet, tt.target, nil).WithContext(ctx)

			rec, records := serveLogged(t, backend, req)

			requireCancelledAPIResponse(t, rec, records)
		})
	}
}

func TestAPI_CancelledWhilePresentingSearchHitsIsNotA200(t *testing.T) {
	for name, onDocument := range map[string]bool{"snapshot": false, "document read": true} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			backend := &contextBackend{}
			reader := &cancellingSnapshotReader{fakeReader: newFakeReader(), cancel: cancel, onDocument: onDocument}
			req := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=widget", nil).WithContext(ctx)

			rec, records := serveLoggedWithReader(t, hitsBackend{contextBackend: backend, reader: reader}, reader, req)

			require.Equal(t, 1, reader.snapshots, "precondition: the hits reached presentation")
			requireCancelledAPIResponse(t, rec, records)
		})
	}
}

// hitsBackend returns one hit, paired with a snapshot from reader, while the
// request context is live.
type hitsBackend struct {
	*contextBackend
	reader webui.DocumentReader
}

func (b hitsBackend) LabelledSearch(ctx context.Context, query string, labels []string, limit int) (search.LabelledResults, webui.DocumentSnapshot, error) {
	if _, _, err := b.contextBackend.LabelledSearch(ctx, query, labels, limit); err != nil {
		return search.LabelledResults{}, nil, err
	}
	return search.LabelledResults{Hits: []search.LabelledResult{widgetHit}, Total: 1}, b.reader.Snapshot(ctx), nil
}

// cancelThenFailBackend cancels the request context and then fails with err.
// Cancellation must win over that failure, whatever it is.
type cancelThenFailBackend struct {
	cancel context.CancelFunc
	err    error
}

var errIndexUnavailable = errors.New("index unavailable")

func (b *cancelThenFailBackend) LabelledSearch(context.Context, string, []string, int) (search.LabelledResults, webui.DocumentSnapshot, error) {
	b.cancel()
	return search.LabelledResults{}, nil, b.err
}

func (b *cancelThenFailBackend) Labels(context.Context, string, int) ([]search.LabelCount, error) {
	b.cancel()
	return nil, b.err
}

var cancelBoundaryTargets = []string{
	"/api/v1/search?q=widget",
	"/api/v1/search?label=docs",
	"/api/v1/labels",
	"/api/v1/labels?q=do",
}

// requireCancellationCause asserts that the cancellation record reports the
// context error rather than the failure that followed the cancellation.
func requireCancellationCause(t *testing.T, records []slogtext.Record, unrelated string) {
	t.Helper()
	cancelled := slogtext.Filter(records, slogtext.Record{"level": "INFO", "msg": "Web UI API request cancelled"})
	require.Len(t, cancelled, 1)
	require.Contains(t, cancelled[0]["error"], context.Canceled.Error())
	require.NotContains(t, cancelled[0]["error"], unrelated)
}

func TestAPI_CancelledDuringFailingBackendCallIsLoggedAsCancelled(t *testing.T) {
	for _, target := range cancelBoundaryTargets {
		t.Run(target, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx)

			rec, records := serveLogged(t, &cancelThenFailBackend{cancel: cancel, err: errIndexUnavailable}, req)

			requireCancelledAPIResponse(t, rec, records)
			requireCancellationCause(t, records, errIndexUnavailable.Error())
		})
	}
}

func TestAPI_CancelledDuringBackendCallFailingWithRecognisedErrorIsLoggedAsCancelled(t *testing.T) {
	for _, target := range cancelBoundaryTargets {
		t.Run(target, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx)

			rec, records := serveLogged(t, &cancelThenFailBackend{cancel: cancel, err: webui.ErrDocumentNotFound}, req)

			requireCancelledAPIResponse(t, rec, records)
			requireCancellationCause(t, records, webui.ErrDocumentNotFound.Error())
		})
	}
}

// failingCancellingSnapshot cancels the request context while a search hit's
// document is read, and then fails the read with err.
type failingCancellingSnapshot struct {
	webui.DocumentSnapshot
	cancel context.CancelFunc
	err    error
}

func (s failingCancellingSnapshot) Document(string) (webui.Document, error) {
	s.cancel()
	return webui.Document{}, s.err
}

type failingCancellingReader struct {
	*fakeReader
	cancel context.CancelFunc
	err    error
}

func (r *failingCancellingReader) Snapshot(ctx context.Context) webui.DocumentSnapshot {
	return failingCancellingSnapshot{DocumentSnapshot: r.fakeReader.Snapshot(ctx), cancel: r.cancel, err: r.err}
}

func TestAPI_CancelledWhilePresentingSearchHitsWithFailingReadIsLoggedAsCancelled(t *testing.T) {
	cases := map[string]error{
		"ordinary error":   errIndexUnavailable,
		"recognised error": webui.ErrDocumentNotFound,
	}
	for name, readErr := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reader := &failingCancellingReader{fakeReader: newFakeReader(), cancel: cancel, err: readErr}
			req := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=widget", nil).WithContext(ctx)

			rec, records := serveLoggedWithReader(t, hitsBackend{contextBackend: &contextBackend{}, reader: reader}, reader, req)

			require.Equal(t, 1, reader.snapshots, "precondition: the hits reached presentation")
			requireCancelledAPIResponse(t, rec, records)
			requireCancellationCause(t, records, readErr.Error())
		})
	}
}

func TestAPI_CancelledRequestWithInvalidLimitIsLoggedAsCancelled(t *testing.T) {
	for _, target := range []string{"/api/v1/search?q=widget&limit=bad", "/api/v1/labels?limit=bad"} {
		t.Run(target, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx)

			rec, records := serveLogged(t, &contextBackend{}, req)

			requireCancelledAPIResponse(t, rec, records)
			requireCancellationCause(t, records, "limit must be")
		})
	}
}

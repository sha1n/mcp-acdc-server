package webui_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/sha1n/mcp-acdc-server/internal/testutil/slogtext"
	"github.com/sha1n/mcp-acdc-server/internal/webui"
)

// contextBackend fails with the context error when the request context is
// done, and with err otherwise.
type contextBackend struct {
	err error
}

func (b *contextBackend) LabelledSearch(ctx context.Context, _ string, _ []string, _ int) (search.LabelledResults, webui.DocumentSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return search.LabelledResults{}, nil, fmt.Errorf("labelled search failed: %w", err)
	}
	return search.LabelledResults{}, nil, b.err
}

func (b *contextBackend) Labels(ctx context.Context, _ string, _ int) ([]search.LabelCount, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, b.err
}

// serviceBackend pairs a real search service's hits with a snapshot from reader.
type serviceBackend struct {
	*search.Service
	reader webui.DocumentReader
}

func (b serviceBackend) LabelledSearch(ctx context.Context, query string, labels []string, limit int) (search.LabelledResults, webui.DocumentSnapshot, error) {
	results, err := b.Service.LabelledSearch(ctx, query, labels, limit)
	if err != nil {
		return search.LabelledResults{}, nil, err
	}
	return results, b.reader.Snapshot(ctx), nil
}

var cancelAPITargets = []string{
	"/api/v1/search?q=widget",
	"/api/v1/search?label=docs",
	"/api/v1/labels",
}

func doneRequestContexts() map[string]func() (context.Context, context.CancelFunc) {
	return map[string]func() (context.Context, context.CancelFunc){
		"cancelled": func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		},
		"deadline exceeded": func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Unix(0, 0))
		},
	}
}

func serveLogged(t *testing.T, backend webui.SearchBackend, req *http.Request) (*httptest.ResponseRecorder, []slogtext.Record) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	mux := http.NewServeMux()
	webui.Mount(logger, mux, backend, newFakeReader(), config.UISettings{Enabled: true, MaxResults: testMaxResults})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	records, err := slogtext.Parse(logs.Bytes())
	require.NoError(t, err)
	return rec, records
}

func TestAPI_CancelledRequestIsAnErrorNotLoggedAtErrorLevel(t *testing.T) {
	for name, newCtx := range doneRequestContexts() {
		for _, target := range cancelAPITargets {
			t.Run(name+" "+target, func(t *testing.T) {
				ctx, cancel := newCtx()
				defer cancel()
				req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx)

				rec, records := serveLogged(t, &contextBackend{}, req)

				assertAPIError(t, rec, http.StatusInternalServerError, "internal server error")
				require.Empty(t, slogtext.Filter(records, slogtext.Record{"level": "ERROR"}))
			})
		}
	}
}

func TestAPI_BackendFailureWithLiveContextIsLoggedAtErrorLevel(t *testing.T) {
	for _, target := range cancelAPITargets {
		t.Run(target, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, target, nil)

			rec, records := serveLogged(t, &contextBackend{err: errors.New("index unavailable")}, req)

			assertAPIError(t, rec, http.StatusInternalServerError, "internal server error")
			require.Len(t, slogtext.Filter(records, slogtext.Record{"level": "ERROR", "msg": "Web UI API request failed"}), 1)
		})
	}
}

func TestAPI_CancelledSearchOverServiceIsNotAnEmptyResult(t *testing.T) {
	service := search.NewService(config.SearchSettings{
		MaxResults:    10,
		InMemory:      true,
		KeywordsBoost: config.DefaultKeywordsBoost,
		HeadingBoost:  config.DefaultHeadingBoost,
		TitleBoost:    config.DefaultTitleBoost,
		PathBoost:     config.DefaultPathBoost,
		ContentBoost:  config.DefaultContentBoost,
	})
	t.Cleanup(service.Close)
	chunks := make(chan domain.Chunk, 1)
	chunks <- domain.Chunk{
		ID:         "widget",
		SourceID:   "widget-source",
		SourceURI:  "acdc://widget",
		ChunkURI:   "acdc://widget#chunk",
		PathLabels: []string{"docs"},
		Content:    "the widget handbook",
	}
	close(chunks)
	require.NoError(t, service.Index(context.Background(), chunks))

	for name, newCtx := range doneRequestContexts() {
		for _, target := range []string{"/api/v1/search?q=widget", "/api/v1/search?label=docs"} {
			t.Run(name+" "+target, func(t *testing.T) {
				ctx, cancel := newCtx()
				defer cancel()
				req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx)

				rec, records := serveLogged(t, serviceBackend{Service: service, reader: newFakeReader()}, req)

				assertAPIError(t, rec, http.StatusInternalServerError, "internal server error")
				require.Empty(t, slogtext.Filter(records, slogtext.Record{"level": "ERROR"}))
			})
		}
	}
}

func TestAPI_CancelledBlankSearchIsAnErrorNotAnEmptyResult(t *testing.T) {
	targets := []string{
		"/api/v1/search",
		"/api/v1/search?q=",
		"/api/v1/search?q=%20%20%20",
		"/api/v1/search?q=%09&limit=5",
	}
	for name, newCtx := range doneRequestContexts() {
		for _, target := range targets {
			t.Run(name+" "+target, func(t *testing.T) {
				ctx, cancel := newCtx()
				defer cancel()
				req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx)

				rec, records := serveLogged(t, &contextBackend{}, req)

				assertAPIError(t, rec, http.StatusInternalServerError, "internal server error")
				require.Empty(t, slogtext.Filter(records, slogtext.Record{"level": "ERROR"}))
				require.Len(t, slogtext.Filter(records, slogtext.Record{"level": "INFO", "msg": "Web UI API request cancelled"}), 1)
			})
		}
	}
}

func TestAPI_CancelledLongSearchIsNotAnswered(t *testing.T) {
	for name, newCtx := range doneRequestContexts() {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := newCtx()
			defer cancel()
			target := "/api/v1/search?q=" + strings.Repeat("z", 5000)
			req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx)

			rec, records := serveLogged(t, &contextBackend{}, req)

			assertAPIError(t, rec, http.StatusInternalServerError, "internal server error")
			require.Empty(t, slogtext.Filter(records, slogtext.Record{"level": "ERROR"}))
		})
	}
}

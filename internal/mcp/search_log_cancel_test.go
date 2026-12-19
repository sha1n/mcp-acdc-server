package mcp

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sha1n/mcp-acdc-server/internal/config"
)

// cancellingLogWriter cancels the request context while writing the first
// log line containing marker, as a blocking log sink can let a deadline or a
// disconnect land before logging returns.
type cancellingLogWriter struct {
	mu     sync.Mutex
	marker string
	cancel context.CancelFunc
	hit    bool
}

func (w *cancellingLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if strings.Contains(string(p), w.marker) {
		w.hit = true
		w.cancel()
	}
	return len(p), nil
}

func runSearchCancelledDuringLog(t *testing.T, marker, query string, searcher *contextSearcher) error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writer := &cancellingLogWriter{marker: marker, cancel: cancel}
	logger := slog.New(slog.NewTextHandler(writer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	handler := NewSearchToolHandler(logger, searcher, nil, noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences})

	result, structured, err := handler(ctx, nil, SearchToolArgument{Query: query})

	require.True(t, writer.hit, "precondition: the %q record was written", marker)
	require.Nil(t, result)
	require.Nil(t, structured)
	return err
}

func TestSearchToolHandler_CancelledWhileLoggingBlankQueryReturnsContextError(t *testing.T) {
	err := runSearchCancelledDuringLog(t, `msg="Search request"`, "   ", &contextSearcher{})

	require.ErrorIs(t, err, context.Canceled, "cancellation during the request log must win over the blank-query error")
	require.NotErrorIs(t, err, errEmptyQuery)
}

func TestSearchToolHandler_CancelledWhileLoggingSearchFailureReturnsContextError(t *testing.T) {
	indexErr := errors.New("index unavailable")

	err := runSearchCancelledDuringLog(t, `msg="Search failed"`, "widget", &contextSearcher{err: indexErr})

	require.ErrorIs(t, err, context.Canceled, "cancellation during the failure log must win over the search error")
	require.NotErrorIs(t, err, indexErr)
}

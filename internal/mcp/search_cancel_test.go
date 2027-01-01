package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/sha1n/mcp-acdc-server/internal/testutil/slogtext"
	"github.com/stretchr/testify/require"
)

// cancellingSearcher returns a full window of results from one source, so the
// page never fills and fillSearchPage would widen, and cancels the request
// context during its first retrieval. It ignores ctx itself, so only
// fillSearchPage can stop the widening.
type cancellingSearcher struct {
	search.Searcher
	cancel          context.CancelFunc
	candidateLimits []int
}

func (s *cancellingSearcher) Search(_ context.Context, _ string, candidateLimit int) ([]search.SearchResult, error) {
	s.candidateLimits = append(s.candidateLimits, candidateLimit)
	s.cancel()
	results := make([]search.SearchResult, 0, candidateLimit)
	for i := 0; i < candidateLimit; i++ {
		results = append(results, search.SearchResult{
			ChunkID:  fmt.Sprintf("flood-%d", i),
			SourceID: "flood",
			ChunkURI: fmt.Sprintf("acdc://flood#%d", i),
		})
	}
	return results, nil
}

func TestFillSearchPage_CancelledContextStopsBetweenRetrievals(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	searcher := &cancellingSearcher{cancel: cancel}

	selected, err := fillSearchPage(ctx, searcher, "widget", config.SearchResultModeReferences, 3)

	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, selected, "a cancelled search must not return a partial page")
	require.Len(t, searcher.candidateLimits, 1, "no retrieval may start after the context is cancelled")
}

// contextSearcher fails with ctx.Err() when ctx is done, and with err otherwise.
type contextSearcher struct {
	err error
}

func (s *contextSearcher) Search(ctx context.Context, _ string, _ int) ([]search.SearchResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("search failed: %w", err)
	}
	return nil, s.err
}

func (s *contextSearcher) Index(context.Context, <-chan domain.Chunk) error { return nil }

func (s *contextSearcher) Close() {}

func runLoggedSearch(t *testing.T, ctx context.Context, searcher search.Searcher) ([]slogtext.Record, error) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	handler := NewSearchToolHandler(logger, searcher, nil, noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences})

	result, _, err := handler(ctx, nil, SearchToolArgument{Query: "widget"})

	require.Nil(t, result)
	records, parseErr := slogtext.Parse(logs.Bytes())
	require.NoError(t, parseErr)
	return records, err
}

func TestSearchToolHandler_CancelledRequestIsNotLoggedAsError(t *testing.T) {
	tests := []struct {
		name string
		ctx  func() (context.Context, context.CancelFunc)
		want error
	}{
		{name: "cancelled", want: context.Canceled, ctx: func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}},
		{name: "deadline exceeded", want: context.DeadlineExceeded, ctx: func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Unix(0, 0))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := tt.ctx()
			defer cancel()

			records, err := runLoggedSearch(t, ctx, &contextSearcher{})

			require.ErrorIs(t, err, tt.want)
			require.Empty(t, slogtext.Filter(records, slogtext.Record{"level": "ERROR"}))
		})
	}
}

func TestSearchToolHandler_IndexFailureWithLiveContextIsLoggedAsError(t *testing.T) {
	indexErr := errors.New("index unavailable")

	records, err := runLoggedSearch(t, context.Background(), &contextSearcher{err: indexErr})

	require.ErrorIs(t, err, indexErr)
	require.Len(t, slogtext.Filter(records, slogtext.Record{"level": "ERROR", "msg": "Search failed"}), 1)
}

// cancelOnRetrievalSearcher succeeds on every retrieval and cancels the request
// context during retrieval cancelOn, before returning that retrieval's results.
// It returns size(window) results; with oneSource they all share a source, so
// the per-source cap keeps the page short and fillSearchPage widens.
type cancelOnRetrievalSearcher struct {
	search.Searcher
	cancel    context.CancelFunc
	cancelOn  int
	size      func(window int) int
	oneSource bool
	calls     int
}

func (s *cancelOnRetrievalSearcher) Search(_ context.Context, _ string, window int) ([]search.SearchResult, error) {
	s.calls++
	if s.calls == s.cancelOn {
		s.cancel()
	}
	n := s.size(window)
	results := make([]search.SearchResult, 0, n)
	for i := range n {
		source := fmt.Sprintf("source-%d", i)
		if s.oneSource {
			source = "flood"
		}
		results = append(results, search.SearchResult{
			ChunkID:  fmt.Sprintf("chunk-%d", i),
			SourceID: source,
			ChunkURI: fmt.Sprintf("acdc://%s#%d", source, i),
		})
	}
	return results, nil
}

func (s *cancelOnRetrievalSearcher) Index(context.Context, <-chan domain.Chunk) error { return nil }

func (s *cancelOnRetrievalSearcher) Close() {}

func fullWindow(window int) int { return window }

func cancelOnRetrievalCases() []struct {
	name      string
	searcher  cancelOnRetrievalSearcher
	wantCalls int
} {
	return []struct {
		name      string
		searcher  cancelOnRetrievalSearcher
		wantCalls int
	}{
		{name: "only retrieval fills the page", wantCalls: 1,
			searcher: cancelOnRetrievalSearcher{cancelOn: 1, size: fullWindow}},
		{name: "only retrieval exhausts the candidates", wantCalls: 1,
			searcher: cancelOnRetrievalSearcher{cancelOn: 1, size: func(int) int { return 1 }}},
		{name: "first of several retrievals", wantCalls: 1,
			searcher: cancelOnRetrievalSearcher{cancelOn: 1, size: fullWindow, oneSource: true}},
		{name: "middle widened retrieval", wantCalls: 2,
			searcher: cancelOnRetrievalSearcher{cancelOn: 2, size: fullWindow, oneSource: true}},
		{name: "final widened retrieval", wantCalls: maxCandidateRetrievals,
			searcher: cancelOnRetrievalSearcher{cancelOn: maxCandidateRetrievals, size: fullWindow, oneSource: true}},
	}
}

func TestFillSearchPage_CancelledDuringSuccessfulRetrievalReturnsContextError(t *testing.T) {
	for _, tt := range cancelOnRetrievalCases() {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			searcher := tt.searcher
			searcher.cancel = cancel

			selected, err := fillSearchPage(ctx, &searcher, "widget", config.SearchResultModeReferences, 3)

			require.ErrorIs(t, err, context.Canceled, "a retrieval cancelled before it returned must not publish a page")
			require.Nil(t, selected)
			require.Equal(t, tt.wantCalls, searcher.calls, "no retrieval may start after the context is cancelled")
		})
	}
}

func TestSearchToolHandler_CancelledDuringSuccessfulSearchReturnsContextError(t *testing.T) {
	for _, tt := range cancelOnRetrievalCases() {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			searcher := tt.searcher
			searcher.cancel = cancel

			records, err := runLoggedSearch(t, ctx, &searcher)

			require.ErrorIs(t, err, context.Canceled)
			require.Equal(t, tt.wantCalls, searcher.calls, "no retrieval may start after the context is cancelled")
			require.Empty(t, slogtext.Filter(records, slogtext.Record{"level": "ERROR"}))
		})
	}
}

func cancelledHandlerCall(t *testing.T, query string) (*mcp.CallToolResult, *SearchToolOutput, *TestMockSearcher, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	searcher := &TestMockSearcher{}
	handler := NewSearchToolHandler(slog.New(slog.DiscardHandler), searcher, nil, noopRevalidator{},
		config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences})
	result, output, err := handler(ctx, nil, SearchToolArgument{Query: query})
	return result, output, searcher, err
}

func TestSearchToolHandler_CancelledBlankQueryReturnsContextError(t *testing.T) {
	for _, query := range []string{"", "   ", "\t\n"} {
		t.Run(fmt.Sprintf("%q", query), func(t *testing.T) {
			result, output, searcher, err := cancelledHandlerCall(t, query)

			require.ErrorIs(t, err, context.Canceled, "a cancelled request must not be answered with the blank-query error")
			require.NotErrorIs(t, err, errEmptyQuery)
			require.Nil(t, result)
			require.Nil(t, output)
			require.Zero(t, searcher.calls)
		})
	}
}

func TestSearchToolHandler_CancelledLongQueryReturnsContextError(t *testing.T) {
	for name, query := range map[string]string{
		"text":            strings.Repeat("z", 5000),
		"whitespace-only": strings.Repeat(" ", 5000),
	} {
		t.Run(name, func(t *testing.T) {
			result, output, searcher, err := cancelledHandlerCall(t, query)

			require.ErrorIs(t, err, context.Canceled, "a long query is not rejected; the context is checked first")
			require.Nil(t, result)
			require.Nil(t, output)
			require.Zero(t, searcher.calls)
		})
	}
}

// cancelThenFailSearcher succeeds with a full single-source window, so the page
// widens, until retrieval cancelOn, which cancels the request context and then
// fails with an unrelated error. Cancellation must win over that failure.
type cancelThenFailSearcher struct {
	cancelOnRetrievalSearcher
}

var errIndexUnavailable = errors.New("index unavailable")

func (s *cancelThenFailSearcher) Search(ctx context.Context, query string, window int) ([]search.SearchResult, error) {
	if s.calls+1 == s.cancelOn {
		s.calls++
		s.cancel()
		return nil, errIndexUnavailable
	}
	return s.cancelOnRetrievalSearcher.Search(ctx, query, window)
}

func cancelThenFailCases() map[string]int {
	return map[string]int{
		"first retrieval":         1,
		"widened retrieval":       2,
		"final widened retrieval": maxCandidateRetrievals,
	}
}

func newCancelThenFailSearcher(cancel context.CancelFunc, cancelOn int) *cancelThenFailSearcher {
	return &cancelThenFailSearcher{cancelOnRetrievalSearcher{cancel: cancel, cancelOn: cancelOn, size: fullWindow, oneSource: true}}
}

func TestFillSearchPage_CancelledDuringFailingRetrievalReturnsContextError(t *testing.T) {
	for name, cancelOn := range cancelThenFailCases() {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			searcher := newCancelThenFailSearcher(cancel, cancelOn)

			selected, err := fillSearchPage(ctx, searcher, "widget", config.SearchResultModeReferences, 3)

			require.ErrorIs(t, err, context.Canceled, "cancellation must win over a concurrent backend failure; got %v", err)
			require.Nil(t, selected)
			require.Equal(t, cancelOn, searcher.calls, "no retrieval may start after the context is cancelled")
		})
	}
}

func TestSearchToolHandler_CancelledDuringFailingSearchReturnsContextError(t *testing.T) {
	for name, cancelOn := range cancelThenFailCases() {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			searcher := newCancelThenFailSearcher(cancel, cancelOn)

			records, err := runLoggedSearch(t, ctx, searcher)

			require.ErrorIs(t, err, context.Canceled, "cancellation must win over a concurrent backend failure; got %v", err)
			require.Equal(t, cancelOn, searcher.calls, "no retrieval may start after the context is cancelled")
			require.Empty(t, slogtext.Filter(records, slogtext.Record{"level": "ERROR"}))
		})
	}
}

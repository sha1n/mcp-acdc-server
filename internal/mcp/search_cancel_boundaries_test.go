package mcp

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/stretchr/testify/require"
)

type revalidatorFunc func(context.Context)

func (f revalidatorFunc) Revalidate(ctx context.Context) { f(ctx) }

func TestSearchToolHandler_CancelledDuringRevalidationReturnsContextError(t *testing.T) {
	for _, query := range []string{"", "   ", "\t\n", "widget"} {
		t.Run(fmt.Sprintf("%q", query), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			searcher := &TestMockSearcher{}
			handler := NewSearchToolHandler(slog.New(slog.DiscardHandler), searcher, nil,
				revalidatorFunc(func(context.Context) { cancel() }),
				config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences})

			result, output, err := handler(ctx, nil, SearchToolArgument{Query: query})

			require.ErrorIs(t, err, context.Canceled, "cancellation during revalidation must not be answered with the blank-query error")
			require.NotErrorIs(t, err, errEmptyQuery)
			require.Nil(t, result)
			require.Nil(t, output)
			require.Zero(t, searcher.calls)
		})
	}
}

func TestSearchToolHandler_CancelledQueryOfManyTermsReturnsContextError(t *testing.T) {
	query := strings.TrimSpace(strings.Repeat("zeb ", 1000))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	searcher := &TestMockSearcher{}
	handler := NewSearchToolHandler(logger, searcher, nil, noopRevalidator{},
		config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences})

	result, output, err := handler(ctx, nil, SearchToolArgument{Query: query})

	service := search.NewService(config.SearchSettings{})
	defer service.Close()
	_, serviceErr := service.Search(ctx, query, 1)
	require.ErrorIs(t, serviceErr, context.Canceled, "precondition: the service reports the cancellation")
	require.ErrorIs(t, err, context.Canceled, "the context is checked before parsing, as in Service.Search")
	require.Nil(t, result)
	require.Nil(t, output)
	require.Zero(t, searcher.calls)

	require.NotContains(t, logs.String(), "zeb", "a cancelled request must not log the raw query")
}

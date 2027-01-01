package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/search"
)

func runSearchWithJSONLogs(t *testing.T, ctx context.Context, query string, searcher search.Searcher) (map[string]map[string]any, *SearchToolOutput) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	handler := NewSearchToolHandler(logger, searcher, nil, noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences})

	_, structured, _ := handler(ctx, nil, SearchToolArgument{Query: query})

	records := map[string]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		records[record["msg"].(string)] = record
	}
	return records, structured
}

// requireQueryRecord asserts that the msg record logs exactly wantQuery and
// the full length of query.
func requireQueryRecord(t *testing.T, records map[string]map[string]any, msg, query, wantQuery string) {
	t.Helper()
	record, ok := records[msg]
	require.True(t, ok, "%s is logged", msg)
	logged, isString := record["query"].(string)
	require.True(t, isString, "%s carries a query attribute", msg)
	require.Equal(t, len(wantQuery), len(logged), "logged query length")
	require.Equal(t, wantQuery, logged)
	assert.EqualValues(t, len(query), record["query_bytes"])
	assert.Equal(t, len(wantQuery) < len(query), record["query_truncated"])
}

func TestSearchToolHandler_SearchRequestLogsBoundedQuery(t *testing.T) {
	// "é" is two bytes starting at odd offsets after "a", so byte 256 falls
	// inside a rune and the cut backs off to 255.
	runeSplit := "a" + strings.Repeat("é", search.MaxQueryBytes/2-1)
	ascii257 := strings.Repeat("q", maxLoggedQueryBytes+1)
	tests := []struct {
		name      string
		query     string
		wantQuery string
	}{
		{name: "short", query: "kafka retry", wantQuery: "kafka retry"},
		{name: "exactly the bound", query: strings.Repeat("q", maxLoggedQueryBytes), wantQuery: strings.Repeat("q", maxLoggedQueryBytes)},
		{name: "one byte over the bound", query: ascii257, wantQuery: ascii257[:maxLoggedQueryBytes]},
		{name: "bound inside a rune", query: runeSplit, wantQuery: runeSplit[:maxLoggedQueryBytes-1]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.LessOrEqual(t, len(tt.query), search.MaxQueryBytes)

			records, structured := runSearchWithJSONLogs(t, context.Background(), tt.query, &contextSearcher{})

			requireQueryRecord(t, records, "Search request", tt.query, tt.wantQuery)
			require.NotNil(t, structured)
			assert.Equal(t, tt.query, structured.Query, "the structured result still echoes the whole query")
		})
	}
}

func TestSearchToolHandler_FailedLongQueryIsLoggedBounded(t *testing.T) {
	query := strings.Repeat("q", search.MaxQueryBytes)

	records, _ := runSearchWithJSONLogs(t, context.Background(), query, &contextSearcher{err: errIndexUnavailable})

	requireQueryRecord(t, records, "Search failed", query, query[:maxLoggedQueryBytes])
}

func TestSearchToolHandler_CancelledLongQueryIsLoggedBounded(t *testing.T) {
	query := strings.Repeat("q", search.MaxQueryBytes)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	records, _ := runSearchWithJSONLogs(t, ctx, query, newCancelThenFailSearcher(cancel, 1))

	requireQueryRecord(t, records, "Search cancelled", query, query[:maxLoggedQueryBytes])
}

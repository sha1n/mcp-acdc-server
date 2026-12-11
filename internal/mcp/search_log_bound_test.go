package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/search"
)

func runSearchWithJSONLogs(t *testing.T, query string, searcher search.Searcher) (map[string]map[string]any, *SearchToolOutput) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	handler := NewSearchToolHandler(logger, searcher, noopRevalidator{}, config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences})

	_, structured, _ := handler(context.Background(), nil, SearchToolArgument{Query: query})

	records := map[string]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		records[record["msg"].(string)] = record
	}
	return records, structured
}

func TestSearchToolHandler_LongQueryIsLoggedBounded(t *testing.T) {
	// "é" is two bytes, so an odd prefix length would split a rune.
	query := "a" + strings.Repeat("é", search.MaxQueryBytes/2-1)
	require.LessOrEqual(t, len(query), search.MaxQueryBytes)

	records, structured := runSearchWithJSONLogs(t, query, &contextSearcher{})

	record, ok := records["Search request"]
	require.True(t, ok, "Search request is logged")
	logged, _ := record["query"].(string)
	assert.LessOrEqual(t, len(logged), maxLoggedQueryBytes)
	assert.True(t, strings.HasPrefix(query, logged), "the logged query is a prefix of the query")
	assert.True(t, utf8.ValidString(logged), "the logged query is cut on a rune boundary")
	assert.EqualValues(t, len(query), record["query_bytes"])
	assert.Equal(t, true, record["query_truncated"])
	require.NotNil(t, structured)
	assert.Equal(t, query, structured.Query, "the structured result still echoes the whole query")
}

func TestSearchToolHandler_ShortQueryIsLoggedWhole(t *testing.T) {
	records, _ := runSearchWithJSONLogs(t, "kafka retry", &contextSearcher{})

	record := records["Search request"]
	assert.Equal(t, "kafka retry", record["query"])
	assert.EqualValues(t, len("kafka retry"), record["query_bytes"])
	assert.Equal(t, false, record["query_truncated"])
}

func TestSearchToolHandler_FailedLongQueryIsLoggedBounded(t *testing.T) {
	query := strings.Repeat("q", search.MaxQueryBytes)

	records, _ := runSearchWithJSONLogs(t, query, &contextSearcher{err: errors.New("index unavailable")})

	record, ok := records["Search failed"]
	require.True(t, ok, "Search failed is logged")
	logged, _ := record["query"].(string)
	assert.Equal(t, maxLoggedQueryBytes, len(logged))
	assert.EqualValues(t, len(query), record["query_bytes"])
	assert.Equal(t, true, record["query_truncated"])
}

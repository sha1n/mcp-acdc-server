package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/stretchr/testify/require"
)

// syncBuffer guards a log buffer written by the server's handler goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) records(t *testing.T) []map[string]any {
	t.Helper()
	var records []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(b.String()))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		var record map[string]any
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &record))
		records = append(records, record)
	}
	require.NoError(t, scanner.Err())
	return records
}

func findRecord(records []map[string]any, level, msg string) map[string]any {
	for _, record := range records {
		if record["level"] == level && record["msg"] == msg {
			return record
		}
	}
	return nil
}

// queryChunks are indexed by querySearchService: one per matching behaviour a
// test pins.
var queryChunks = []domain.Chunk{
	{ID: "doc", SourceID: "doc", SourceURI: "acdc://doc", ChunkURI: "acdc://doc", SourceTitle: "Doc", Content: "zebra crossing"},
	{ID: "resource", SourceID: "resource", SourceURI: "acdc://resource", ChunkURI: "acdc://resource", SourceTitle: "Catalog", Content: "Every resource is listed here."},
	{ID: "running", SourceID: "running", SourceURI: "acdc://running", ChunkURI: "acdc://running", SourceTitle: "Daemon", Content: "The daemon keeps running in the background."},
}

func querySearchService(t *testing.T) *search.Service {
	t.Helper()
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
	stream := make(chan domain.Chunk, len(queryChunks))
	for _, chunk := range queryChunks {
		stream <- chunk
	}
	close(stream)
	require.NoError(t, service.Index(context.Background(), stream))
	return service
}

func querySession(t *testing.T, searcher search.Searcher, logs *syncBuffer) *mcp.ClientSession {
	t.Helper()
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s := newTestServer()
	RegisterSearchTool(logger, s, searcher, nil, noopRevalidator{},
		config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences},
		domain.ManifestTool{Name: "search", Description: "Search"})
	return connectClient(context.Background(), t, s, nil)
}

func callSearch(t *testing.T, session *mcp.ClientSession, query string) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "search", Arguments: map[string]any{"query": query}})
	require.NoError(t, err)
	return result
}

// distinctWords returns n distinct four-letter words, none an English stop
// word or reduced to another by stemming, joined by single spaces.
func distinctWords(n int) string {
	words := make([]string, 0, n)
	for i := range n {
		words = append(words, fmt.Sprintf("q%c%c%c", 'a'+i/676, 'a'+i/26%26, 'a'+i%26))
	}
	return strings.Join(words, " ")
}

// resultURIs returns the chunk URIs of a successful search tool result.
func resultURIs(t *testing.T, result *mcp.CallToolResult) []string {
	t.Helper()
	require.False(t, result.IsError, "expected a successful search, got %v", result.Content)
	output := structuredSearchOutput(t, result, nil)
	var uris []string
	for _, entry := range structuredResults(t, output) {
		uri, _ := entry["uri"].(string)
		uris = append(uris, uri)
	}
	return uris
}

func TestSearchTool_AcceptsLongQuery(t *testing.T) {
	for name, tt := range map[string]struct {
		query string
		want  []string
	}{
		"1,000 distinct words":            {query: distinctWords(1000)},
		"1,000 distinct words with a hit": {query: distinctWords(1000) + " zebra", want: []string{"acdc://doc"}},
		"5,000-byte single token":         {query: strings.Repeat("z", 5000)},
		"1,700-byte single token":         {query: strings.Repeat("a", 1700)},
		"quoted 5,000-byte token":         {query: `"` + strings.Repeat("z", 4998) + `"`},
	} {
		t.Run(name, func(t *testing.T) {
			logs := &syncBuffer{}
			session := querySession(t, querySearchService(t), logs)

			result := callSearch(t, session, tt.query)

			require.Equal(t, tt.want, resultURIs(t, result), "a long query is searched like any other")
			records := logs.records(t)
			logged := findRecord(records, "INFO", "Search request")
			require.NotNil(t, logged, "no INFO Search request record in %s", logs.String())
			requireLoggedQuery(t, tt.query, logged)
			require.Nil(t, findRecord(records, "ERROR", "Search failed"))
		})
	}
}

func TestSearchTool_OneEditAwayDoesNotMatch(t *testing.T) {
	session := querySession(t, querySearchService(t), &syncBuffer{})

	require.Empty(t, resultURIs(t, callSearch(t, session, "resouce")),
		"resouce is one edit from resource; matching is stemming-only, with no typo tolerance")
	require.Equal(t, []string{"acdc://resource"}, resultURIs(t, callSearch(t, session, "resource")),
		"control: the correctly spelled word matches")
}

func TestSearchTool_StemmingStillMatches(t *testing.T) {
	session := querySession(t, querySearchService(t), &syncBuffer{})

	require.Equal(t, []string{"acdc://running"}, resultURIs(t, callSearch(t, session, "run")),
		"run and running share the stem run")
	require.Equal(t, []string{"acdc://resource"}, resultURIs(t, callSearch(t, session, "resources")),
		"resources and resource share the stem resourc")
}

func TestSearchTool_LogsAcceptedQuery(t *testing.T) {
	for name, query := range map[string]string{
		"single term":     "zebra",
		"long query":      distinctWords(1000),
		"quoted phrase":   `"zebra crossing"`,
		"no matching doc": "unicorn",
	} {
		t.Run(name, func(t *testing.T) {
			logs := &syncBuffer{}
			session := querySession(t, querySearchService(t), logs)

			result := callSearch(t, session, query)

			require.False(t, result.IsError)
			records := logs.records(t)
			logged := findRecord(records, "INFO", "Search request")
			require.NotNil(t, logged, "no INFO Search request record in %s", logs.String())
			requireLoggedQuery(t, query, logged)
		})
	}
}

// requireLoggedQuery asserts that record logs query whole when it fits the
// log bound, and otherwise a bounded prefix of it, with its full length.
func requireLoggedQuery(t *testing.T, query string, record map[string]any) {
	t.Helper()
	logged, _ := record["query"].(string)
	require.EqualValues(t, len(query), record["query_bytes"])
	if len(query) <= maxLoggedQueryBytes {
		require.Equal(t, query, logged)
		require.Equal(t, false, record["query_truncated"])
		return
	}
	require.LessOrEqual(t, len(logged), maxLoggedQueryBytes)
	require.True(t, strings.HasPrefix(query, logged), "the logged query is a prefix of the query")
	require.Equal(t, true, record["query_truncated"])
}

func TestSearchTool_LogsGenuineSearchFailureAtError(t *testing.T) {
	logs := &syncBuffer{}
	searcher := &TestMockSearcher{err: errors.New("index unavailable")}
	session := querySession(t, searcher, logs)

	result := callSearch(t, session, "zebra")

	require.True(t, result.IsError)
	records := logs.records(t)
	failed := findRecord(records, "ERROR", "Search failed")
	require.NotNil(t, failed, "no ERROR Search failed record in %s", logs.String())
	require.Contains(t, failed["error"], "index unavailable")
}

func TestSearchTool_QueryDescriptionStatesExactPhraseMatching(t *testing.T) {
	session := querySession(t, &TestMockSearcher{}, &syncBuffer{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tools, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, 1)
	raw, err := json.Marshal(tools.Tools[0].InputSchema)
	require.NoError(t, err)
	var schema struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(raw, &schema))

	description := schema.Properties["query"].Description
	for _, rule := range []string{
		"The search query: natural language or keywords.",
		`Without an exact phrase, a chunk is returned when it matches any one unquoted word (common words such as "the" are ignored), and matching more words generally ranks it higher; with one, unquoted words only rank the results.`,
		`Unquoted words match by English stem ("run" matches "running"); there is no typo tolerance or prefix matching.`,
		"Text between double quotes is an exact phrase that every result must contain: words in order and adjacent, case ignored, no stemming, punctuation separating words.",
		`The last word of a phrase also matches longer words that start with it, so "environment variable" matches "environment variables".`,
	} {
		require.Contains(t, description, rule)
	}
}

// The jsonschema tag cannot reference search.MaxQueryBytes, so this guards the
// advertised limit against drift.
func TestSearchTool_QueryDescriptionStatesSizeLimit(t *testing.T) {
	session := querySession(t, &TestMockSearcher{}, &syncBuffer{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tools, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, 1)
	raw, err := json.Marshal(tools.Tools[0].InputSchema)
	require.NoError(t, err)
	var schema struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(raw, &schema))

	require.Contains(t, schema.Properties["query"].Description,
		fmt.Sprintf("Must not be blank or longer than %d bytes.", search.MaxQueryBytes))
}

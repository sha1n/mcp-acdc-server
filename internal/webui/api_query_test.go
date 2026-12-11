package webui_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/sha1n/mcp-acdc-server/internal/webui"
)

// apiDistinctWords returns n distinct four-letter words, none an English stop
// word or reduced to another by stemming, joined by single spaces.
func apiDistinctWords(n int) string {
	words := make([]string, 0, n)
	for i := range n {
		words = append(words, fmt.Sprintf("q%c%c%c", 'a'+i/676, 'a'+i/26%26, 'a'+i%26))
	}
	return strings.Join(words, " ")
}

func queryBackend(t *testing.T) webui.SearchBackend {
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
	chunks := []domain.Chunk{
		{ID: "doc", SourceID: "doc", SourceURI: "acdc://doc", ChunkURI: "acdc://doc", SourceTitle: "Doc", Content: "zebra crossing", PathLabels: []string{"guide"}},
		{ID: "resource", SourceID: "resource", SourceURI: "acdc://resource", ChunkURI: "acdc://resource", SourceTitle: "Catalog", Content: "Every resource is listed here."},
		{ID: "running", SourceID: "running", SourceURI: "acdc://running", ChunkURI: "acdc://running", SourceTitle: "Daemon", Content: "The daemon keeps running in the background."},
	}
	stream := make(chan domain.Chunk, len(chunks))
	for _, chunk := range chunks {
		stream <- chunk
	}
	close(stream)
	require.NoError(t, service.Index(context.Background(), stream))
	return serviceBackend{Service: service, reader: newFakeReader()}
}

func queryAPIHandler(t *testing.T, backend webui.SearchBackend, logs *bytes.Buffer) http.Handler {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	mux := http.NewServeMux()
	webui.Mount(logger, mux, backend, newFakeReader(), config.UISettings{Enabled: true, MaxResults: testMaxResults})
	return mux
}

// apiResultURIs serves a search and returns the chunk URIs of its results,
// requiring a 200 response.
func apiResultURIs(t *testing.T, h http.Handler, target string) []string {
	t.Helper()
	rec := serve(h, http.MethodGet, target)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	var body struct {
		Results []struct {
			ChunkURI string `json:"chunk_uri"`
		} `json:"results"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	var uris []string
	for _, result := range body.Results {
		uris = append(uris, result.ChunkURI)
	}
	return uris
}

func TestAPISearch_AcceptsLongQuery(t *testing.T) {
	for name, tt := range map[string]struct {
		query string
		want  []string
	}{
		"1,000 distinct words":            {query: apiDistinctWords(1000)},
		"1,000 distinct words with a hit": {query: apiDistinctWords(1000) + " zebra", want: []string{"acdc://doc"}},
		"5,000-byte single token":         {query: strings.Repeat("z", 5000)},
		"1,700-byte single token":         {query: strings.Repeat("a", 1700)},
		"quoted 5,000-byte token":         {query: `"` + strings.Repeat("z", 4998) + `"`},
	} {
		t.Run(name, func(t *testing.T) {
			logs := &bytes.Buffer{}
			h := queryAPIHandler(t, queryBackend(t), logs)

			for _, target := range []string{
				"/api/v1/search?q=" + url.QueryEscape(tt.query),
				"/api/v1/search?label=guide&q=" + url.QueryEscape(tt.query),
			} {
				require.Equal(t, tt.want, apiResultURIs(t, h, target), "a long query is searched like any other")
			}
			require.NotContains(t, logs.String(), "level=ERROR")
		})
	}
}

func TestAPISearch_OneEditAwayDoesNotMatch(t *testing.T) {
	h := queryAPIHandler(t, queryBackend(t), &bytes.Buffer{})

	require.Empty(t, apiResultURIs(t, h, "/api/v1/search?q=resouce"),
		"resouce is one edit from resource; matching is stemming-only, with no typo tolerance")
	require.Equal(t, []string{"acdc://resource"}, apiResultURIs(t, h, "/api/v1/search?q=resource"),
		"control: the correctly spelled word matches")
}

func TestAPISearch_StemmingStillMatches(t *testing.T) {
	h := queryAPIHandler(t, queryBackend(t), &bytes.Buffer{})

	require.Equal(t, []string{"acdc://running"}, apiResultURIs(t, h, "/api/v1/search?q=run"),
		"run and running share the stem run")
}

func TestAPISearch_LabelOnlySearch(t *testing.T) {
	h := queryAPIHandler(t, queryBackend(t), &bytes.Buffer{})

	require.Equal(t, []string{"acdc://doc"}, apiResultURIs(t, h, "/api/v1/search?label=guide"))
}

func TestAPISearch_QueryOverSizeLimitIsBadRequest(t *testing.T) {
	logs := &bytes.Buffer{}
	h := queryAPIHandler(t, queryBackend(t), logs)
	query := strings.Repeat("z", 16385)

	for _, target := range []string{
		"/api/v1/search?q=" + url.QueryEscape(query),
		"/api/v1/search?label=guide&q=" + url.QueryEscape(query),
	} {
		rec := serve(h, http.MethodGet, target)
		require.Equal(t, http.StatusBadRequest, rec.Code, "body: %s", rec.Body.String())
		var body struct {
			Error string `json:"error"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Contains(t, body.Error, "16384")
		require.Contains(t, body.Error, "byte")
		require.NotContains(t, body.Error, query[:64], "the error does not echo the query")
	}
	require.NotContains(t, logs.String(), "level=ERROR", "a rejected query is the client's error, not the server's")
}

func TestAPISearch_RawQueryOverSizeLimitIsBadRequest(t *testing.T) {
	logs := &bytes.Buffer{}
	h := queryAPIHandler(t, queryBackend(t), logs)

	for name, query := range map[string]string{
		"limit plus one space":    strings.Repeat("z", 16384) + " ",
		"oversized whitespace":    strings.Repeat(" ", 16385),
		"oversized leading space": " " + strings.Repeat("z", 16384),
	} {
		for _, target := range []string{
			"/api/v1/search?q=" + url.QueryEscape(query),
			"/api/v1/search?label=guide&q=" + url.QueryEscape(query),
		} {
			rec := serve(h, http.MethodGet, target)
			require.Equal(t, http.StatusBadRequest, rec.Code, "%s: the raw query is measured, as over MCP", name)
			require.Contains(t, rec.Body.String(), "16384")
		}
	}
	require.NotContains(t, logs.String(), "level=ERROR")
}

func TestAPISearch_CJKQueryAtSizeLimitIsAccepted(t *testing.T) {
	h := queryAPIHandler(t, queryBackend(t), &bytes.Buffer{})
	query := "zebra " + strings.Repeat("検", (16384-6)/3) + strings.Repeat("x", (16384-6)%3)
	require.Len(t, query, 16384)

	require.Equal(t, []string{"acdc://doc"}, apiResultURIs(t, h, "/api/v1/search?q="+url.QueryEscape(query)))
}

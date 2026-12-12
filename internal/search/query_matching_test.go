package search

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// distinctWords returns n distinct four-letter words, none an English stop
// word or reduced to another by stemming, joined by single spaces.
func distinctWords(n int) string {
	words := make([]string, 0, n)
	for i := range n {
		words = append(words, fmt.Sprintf("q%c%c%c", 'a'+i/676, 'a'+i/26%26, 'a'+i%26))
	}
	return strings.Join(words, " ")
}

func longQueryService(t *testing.T) *Service {
	t.Helper()
	chunk := phraseChunk("doc", "Words and the zebra crossing.")
	chunk.PathLabels = []string{"guide"}
	return phraseService(t, testSettings(), chunk)
}

type searchEntryPoint struct {
	name   string
	search func(ctx context.Context, service *Service, query string) ([]string, error)
}

func searchEntryPoints() []searchEntryPoint {
	return []searchEntryPoint{
		{"Search", func(ctx context.Context, service *Service, query string) ([]string, error) {
			results, err := service.Search(ctx, query, 10)
			return resultIDs(results), err
		}},
		{"LabelledSearch", func(ctx context.Context, service *Service, query string) ([]string, error) {
			resultsPage, err := service.LabelledSearch(ctx, query, nil, 10)
			results := resultsPage.Hits
			return labelledIDs(results), err
		}},
		{"LabelledSearch with labels", func(ctx context.Context, service *Service, query string) ([]string, error) {
			resultsPage, err := service.LabelledSearch(ctx, query, []string{"guide"}, 10)
			results := resultsPage.Hits
			return labelledIDs(results), err
		}},
	}
}

func TestSearch_AcceptsLongQuery(t *testing.T) {
	service := longQueryService(t)
	cases := []struct {
		name  string
		query string
		want  []string
	}{
		{"1,000 distinct words", distinctWords(1000), []string{}},
		{"1,000 distinct words with a hit", distinctWords(1000) + " zebra", []string{"doc"}},
		{"5,000-byte single token", strings.Repeat("z", 5000), []string{}},
		{"1,700-byte single token", strings.Repeat("a", 1700), []string{}},
		{"5,000-byte multibyte token", strings.Repeat("€", 1667), []string{}},
		{"quoted 5,000-byte token", `"` + strings.Repeat("z", 4998) + `"`, []string{}},
		{"1,000-word exact phrase", `"` + distinctWords(1000) + `"`, []string{}},
		{"1,000 stop words and a hit", strings.Repeat("the ", 1000) + "zebra", []string{"doc"}},
	}
	for _, entry := range searchEntryPoints() {
		for _, tc := range cases {
			t.Run(entry.name+"/"+tc.name, func(t *testing.T) {
				ids, err := entry.search(context.Background(), service, tc.query)
				require.NoError(t, err, "%d bytes", len(tc.query))
				require.Equal(t, tc.want, ids, "a long query is searched like any other")
			})
		}
	}
}

func TestSearch_LongQueryHonoursCancellation(t *testing.T) {
	service := longQueryService(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, entry := range searchEntryPoints() {
		for name, query := range map[string]string{
			"1,000 distinct words":    distinctWords(1000) + " zebra",
			"5,000-byte single token": strings.Repeat("z", 5000),
			"5,000 bytes of spaces":   strings.Repeat(" ", 5000),
		} {
			t.Run(entry.name+"/"+name, func(t *testing.T) {
				ids, err := entry.search(cancelled, service, query)
				require.ErrorIs(t, err, context.Canceled)
				require.Empty(t, ids)
			})
		}
	}
}

// Unquoted terms match after stemming only. Each field holds "resource" alone,
// so a query one edit away retrieves nothing however the field is weighted.
func TestSearch_OneEditAwayDoesNotMatch(t *testing.T) {
	fields := map[string]func(*domain.Chunk){
		"keywords":     func(c *domain.Chunk) { c.Keywords = []string{"resource"} },
		"heading_path": func(c *domain.Chunk) { c.HeadingPath = []string{"Resource"} },
		"source_title": func(c *domain.Chunk) { c.SourceTitle = "Resource" },
		"path_labels":  func(c *domain.Chunk) { c.PathLabels = []string{"resource"} },
		"content":      func(c *domain.Chunk) { c.Content = "Every resource is listed here." },
	}
	for field, with := range fields {
		t.Run(field, func(t *testing.T) {
			service := phraseService(t, testSettings(), phraseFieldChunk("doc", with))

			for _, query := range []string{"resouce", "resourse", "rsource"} {
				results, err := service.Search(context.Background(), query, 10)
				require.NoError(t, err)
				require.Empty(t, resultIDs(results), "%q is one edit from resource and must not match", query)
			}

			results, err := service.Search(context.Background(), "resource", 10)
			require.NoError(t, err)
			require.Equal(t, []string{"doc"}, resultIDs(results), "control: the indexed word matches")
		})
	}
}

func TestSearch_StemmingStillMatches(t *testing.T) {
	service := phraseService(t, testSettings(),
		phraseChunk("running", "The daemon keeps running in the background."),
		phraseChunk("run", "Run the daemon once."),
	)
	for _, query := range []string{"run", "running", "runs"} {
		results, err := service.Search(context.Background(), query, 10)
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"running", "run"}, resultIDs(results), "%q shares the stem run", query)
	}
}

func TestSearch_LabelOnlySearchIgnoresBlankQuery(t *testing.T) {
	service := longQueryService(t)
	for _, query := range []string{"", "   "} {
		resultsPage, err := service.LabelledSearch(context.Background(), query, []string{"guide"}, 10)
		results := resultsPage.Hits
		require.NoError(t, err)
		require.Len(t, results, 1)
	}
}

// 1,000 distinct unquoted words over the benchmark corpus.
func BenchmarkSearch_LongQuery(b *testing.B) {
	query := distinctWords(1000)

	service := NewService(testSettings())
	b.Cleanup(service.Close)
	corpus := benchCorpus(b, *benchCorpusDir, *benchCorpusDup)
	stream := make(chan domain.Chunk, len(corpus))
	for _, chunk := range corpus {
		stream <- chunk
	}
	close(stream)
	require.NoError(b, service.Index(context.Background(), stream))

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, err := service.Search(context.Background(), query, 10)
		require.NoError(b, err)
	}
}

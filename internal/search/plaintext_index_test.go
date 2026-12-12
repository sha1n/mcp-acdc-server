package search

import (
	"context"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// searchFunc runs one query through a Service entry point and reports the
// matching chunks as id, raw content and snippet, so the same contract can be
// asserted against Search and LabelledSearch.
type searchFunc func(t *testing.T, service *Service, query string) []plainIndexHit

type plainIndexHit struct {
	id      string
	content string
	snippet []SnippetSpan
}

func plainIndexEntryPoints() map[string]searchFunc {
	return map[string]searchFunc{
		"Search": func(t *testing.T, service *Service, query string) []plainIndexHit {
			results, err := service.Search(context.Background(), query, 10)
			require.NoError(t, err)
			hits := make([]plainIndexHit, 0, len(results))
			for _, r := range results {
				hits = append(hits, plainIndexHit{id: r.ChunkID, content: r.Content, snippet: r.Snippet})
			}
			return hits
		},
		"LabelledSearch": func(t *testing.T, service *Service, query string) []plainIndexHit {
			resultsPage, err := service.LabelledSearch(context.Background(), query, nil, 10)
			results := resultsPage.Hits
			require.NoError(t, err)
			hits := make([]plainIndexHit, 0, len(results))
			for _, r := range results {
				hits = append(hits, plainIndexHit{id: r.ChunkID, content: r.Content, snippet: r.Snippet})
			}
			return hits
		},
	}
}

func plainIndexChunk(id, content string) domain.Chunk {
	return domain.Chunk{
		ID: id, SourceID: id, SourceURI: "acdc://" + id, ChunkURI: "acdc://" + id,
		SourceTitle: "Doc " + id, Content: content,
	}
}

func hitIDs(hits []plainIndexHit) []string {
	ids := make([]string, 0, len(hits))
	for _, h := range hits {
		ids = append(ids, h.id)
	}
	return ids
}

// Regression for #272: a word found only in a link destination is not chunk
// content a reader sees, so it must not make the chunk a hit.
func TestSearch_LinkDestinationOnlyWordIsNotAHit(t *testing.T) {
	tests := []struct {
		name    string
		content string
		query   string
	}{
		{
			name:    "cross-ref URI scheme",
			content: "## See Also\n\n- [Configuration Reference](sha1n://reference/configuration)\n",
			query:   "sha1n",
		},
		{
			name:    "cross-ref URI path segment",
			content: "## See Also\n\n- [Settings](sha1n://reference/configuration)\n",
			query:   "configuration",
		},
		{
			name:    "relative path segment",
			content: "Read the [setup guide](docs/kubernetes/setup.md) first.\n",
			query:   "kubernetes",
		},
		{
			name:    "absolute URL path segment",
			content: "Hosted on [our wiki](https://wiki.example.com/zeppelin/page).\n",
			query:   "zeppelin",
		},
		{
			name:    "image source",
			content: "![architecture diagram](assets/tachyon/overview.png)\n",
			query:   "tachyon",
		},
	}

	for entry, run := range plainIndexEntryPoints() {
		for _, tt := range tests {
			t.Run(entry+"/"+tt.name, func(t *testing.T) {
				service := NewService(testSettings())
				defer service.Close()
				indexChunks(t, service, []domain.Chunk{plainIndexChunk("links", tt.content)})

				hits := run(t, service, tt.query)
				require.Empty(t, hitIDs(hits), "%q appears only in a link destination of %q", tt.query, tt.content)
			})
		}
	}
}

// Link text is visible content: it stays searchable and is marked in the snippet.
func TestSearch_LinkTextStaysSearchableAndHighlighted(t *testing.T) {
	content := "## See Also\n\n- [Deployment Handbook](sha1n://guides/deployment-handbook)\n"
	for entry, run := range plainIndexEntryPoints() {
		t.Run(entry, func(t *testing.T) {
			service := NewService(testSettings())
			defer service.Close()
			indexChunks(t, service, []domain.Chunk{plainIndexChunk("links", content)})

			hits := run(t, service, "handbook")
			require.Equal(t, []string{"links"}, hitIDs(hits))

			spans := hits[0].snippet
			requireCanonicalSpans(t, spans)
			requirePlainSnippetLine(t, spans)
			require.NotContains(t, joinedSpans(spans), "sha1n://")
			marked := spanTexts(spans, true)
			require.NotEmpty(t, marked)
			for _, m := range marked {
				require.Equal(t, "handbook", strings.ToLower(m))
			}
		})
	}
}

// The chunk body a result carries is the raw markdown, links and all, so the
// content result mode keeps returning it verbatim.
func TestSearch_ResultContentIsRawMarkdown(t *testing.T) {
	content := "# Guide\n\nSee [Configuration Reference](sha1n://reference/configuration) and " +
		"![diagram](assets/overview.png).\n\n```sh\nmake build\n```\n"
	for entry, run := range plainIndexEntryPoints() {
		t.Run(entry, func(t *testing.T) {
			service := NewService(testSettings())
			defer service.Close()
			indexChunks(t, service, []domain.Chunk{plainIndexChunk("guide", content)})

			hits := run(t, service, "reference")
			require.Len(t, hits, 1)
			require.Equal(t, content, hits[0].content)
		})
	}
}

// Code is literal text a reader sees: words only inside a fenced block or a
// code span stay searchable.
func TestSearch_CodeTextStaysSearchable(t *testing.T) {
	tests := []struct {
		name    string
		content string
		query   string
	}{
		{name: "fenced block", content: "Run it:\n\n```sh\nkubectl rollout restart\n```\n", query: "kubectl"},
		{name: "indented block", content: "Run it:\n\n    terraform apply\n", query: "terraform"},
		{name: "code span", content: "Call `frobnicate()` once.\n", query: "frobnicate"},
		{name: "link-like text in code", content: "```md\n[x](docs/quasar/setup.md)\n```\n", query: "quasar"},
	}

	for entry, run := range plainIndexEntryPoints() {
		for _, tt := range tests {
			t.Run(entry+"/"+tt.name, func(t *testing.T) {
				service := NewService(testSettings())
				defer service.Close()
				indexChunks(t, service, []domain.Chunk{plainIndexChunk("code", tt.content)})

				hits := run(t, service, tt.query)
				require.Equal(t, []string{"code"}, hitIDs(hits))
				require.Equal(t, tt.content, hits[0].content)
			})
		}
	}
}

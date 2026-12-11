package search

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// requirePlainSnippetLine pins the shape every Search snippet shares: one line
// of plain text with no markdown link or fence syntax, at most snippetRunes
// runes besides the ellipses that mark omitted text.
func requirePlainSnippetLine(t *testing.T, spans []SnippetSpan) {
	t.Helper()
	joined := joinedSpans(spans)
	require.NotContains(t, joined, "\n", "snippet %q spans several lines", joined)
	require.NotContains(t, joined, "](", "snippet %q keeps markdown link syntax", joined)
	require.NotContains(t, joined, "```", "snippet %q keeps a code fence", joined)
	visible := strings.ReplaceAll(joined, snippetEllipsis, "")
	require.LessOrEqual(t, utf8.RuneCountInString(visible), 200, "snippet %q exceeds the bound", joined)
}

// Regression for #270: a hit inside a link destination must not surface, and
// the destination itself must not appear in the snippet.
func TestSearch_SnippetExcludesLinkDestinations(t *testing.T) {
	service := NewService(testSettings())
	defer service.Close()
	content := "# Setup\n\nSee [Configuration Reference](sha1n://reference/configuration) for every flag.\n\n" +
		"## Next\n\n- configuration is reloaded on change\n"
	indexChunks(t, service, []domain.Chunk{{
		ID: "guide", SourceID: "guide", SourceURI: "sha1n://guide", ChunkURI: "sha1n://guide",
		SourceTitle: "Guide", Content: content,
	}})

	results, err := service.Search(context.Background(), "configuration", 10)
	require.NoError(t, err)
	require.Len(t, results, 1)

	spans := results[0].Snippet
	requireCanonicalSpans(t, spans)
	requirePlainSnippetLine(t, spans)
	joined := joinedSpans(spans)
	require.NotContains(t, joined, "sha1n://", "snippet %q keeps a link destination", joined)
	require.NotContains(t, joined, "reference/configuration", "snippet %q keeps a link destination", joined)
	hits := spanTexts(spans, true)
	require.NotEmpty(t, hits, "the visible hit must stay marked")
	for _, hit := range hits {
		require.Equal(t, "configuration", strings.ToLower(hit))
	}
}

// A match only in the title, heading path or keywords must not fall back to
// the whole raw chunk body.
func TestSearch_NonContentMatchYieldsBoundedSnippet(t *testing.T) {
	body := "# Overview\n\n" + strings.Repeat("Lorem ipsum dolor sit amet, consectetur adipiscing elit.\n\n", 20) +
		"```sh\nmake build\n```\n"
	tests := []struct {
		name  string
		chunk domain.Chunk
	}{
		{name: "title", chunk: domain.Chunk{SourceTitle: "Deployment Handbook"}},
		{name: "heading", chunk: domain.Chunk{SourceTitle: "Handbook", HeadingPath: []string{"Deployment"}}},
		{name: "keyword", chunk: domain.Chunk{SourceTitle: "Handbook", Keywords: []string{"deployment"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := NewService(testSettings())
			defer service.Close()
			chunk := tt.chunk
			chunk.ID, chunk.SourceID, chunk.SourceURI, chunk.ChunkURI = "doc", "doc", "acdc://doc", "acdc://doc"
			chunk.Content = body
			indexChunks(t, service, []domain.Chunk{chunk})

			results, err := service.Search(context.Background(), "deployment", 10)
			require.NoError(t, err)
			require.Len(t, results, 1)

			spans := results[0].Snippet
			requireCanonicalSpans(t, spans)
			requirePlainSnippetLine(t, spans)
			joined := joinedSpans(spans)
			require.True(t, strings.HasPrefix(joined, "Overview"), "snippet %q must start the projection", joined)
			require.True(t, strings.HasSuffix(joined, snippetEllipsis), "snippet %q must mark the omitted rest", joined)
			require.Empty(t, spanTexts(spans, true), "no content hit, so nothing is marked")
		})
	}
}

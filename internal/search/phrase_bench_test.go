package search

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/blevesearch/bleve/v2"
	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

func phraseBenchService(b *testing.B, chunks ...domain.Chunk) *Service {
	b.Helper()
	service := NewService(testSettings())
	b.Cleanup(service.Close)
	stream := make(chan domain.Chunk, len(chunks))
	for _, chunk := range chunks {
		stream <- chunk
	}
	close(stream)
	require.NoError(b, service.Index(context.Background(), stream))
	return service
}

func phraseBenchChunks(contents ...string) []domain.Chunk {
	chunks := make([]domain.Chunk, 0, len(contents))
	for i, text := range contents {
		chunks = append(chunks, phraseChunk(fmt.Sprintf("doc-%d", i), text))
	}
	return chunks
}

// oversizedBlockChunks runs a document holding one paragraph of tokens through
// the Markdown chunker. The chunker never splits a block, so the paragraph
// stays one chunk however long it is.
func oversizedBlockChunks(b *testing.B, tokens int) []domain.Chunk {
	b.Helper()
	raw := []byte("# Oversized\n\n" + strings.TrimSpace(strings.Repeat("00 ", tokens)) + "\n")
	parsed, err := content.ParseMarkdown(raw, content.FrontmatterOptional)
	require.NoError(b, err)
	source, err := content.BuildDocument(parsed, content.SourceOptions{URI: "acdc://oversized", RelativePath: "docs/oversized.md", Raw: raw})
	require.NoError(b, err)
	chunks, err := content.ChunkMarkdown(source, parsed)
	require.NoError(b, err)
	require.Len(b, chunks, 1)
	return chunks
}

// benchPhraseQuery builds the service's query for queryStr, expanding its
// phrases' last words, and runs it on the index directly, bypassing the entry
// points' query checks. Each iteration builds the query, since the expansion
// reads the index.
func benchPhraseQuery(b *testing.B, service *Service, queryStr string) {
	b.Helper()
	index, ok := service.index.(bleve.Index)
	require.True(b, ok, "expected a Bleve index")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		request := bleve.NewSearchRequest(service.textQuery(queryStr))
		request.Size = 10
		request.Fields = []string{"*"}
		request.IncludeLocations = true
		request.SortBy(rankedSortOrder)
		result, err := index.SearchInContext(context.Background(), request)
		require.NoError(b, err)
		require.NotEmpty(b, result.Hits)
	}
}

// A short phrase of one repeated token over a single long block of that token.
func BenchmarkSearch_ShortPhraseOverOversizedBlock(b *testing.B) {
	for _, tokens := range []int{5_000, 10_000, 20_000} {
		b.Run(fmt.Sprintf("tokens=%d", tokens), func(b *testing.B) {
			service := phraseBenchService(b, oversizedBlockChunks(b, tokens)...)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				results, err := service.Search(context.Background(), `"00 00 00 00"`, 10)
				require.NoError(b, err)
				require.NotEmpty(b, results)
			}
		})
	}
}

// A long phrase of one repeated token matches at many overlapping positions
// of a block made of that token.
func BenchmarkPhraseQuery_LongRepeatedTokenPhrase(b *testing.B) {
	service := phraseBenchService(b, phraseBenchChunks(strings.TrimSpace(strings.Repeat("aa ", 750)))...)
	benchPhraseQuery(b, service, `"`+strings.TrimSpace(strings.Repeat("aa ", 200))+`"`)
}

func BenchmarkPhraseQuery_ManyPhrases(b *testing.B) {
	words := make([]string, 0, 200)
	for i := range 200 {
		words = append(words, fmt.Sprintf("w%d", i))
	}
	service := phraseBenchService(b, phraseBenchChunks(strings.Join(words, " ")+".")...)

	b.Run("distinct", func(b *testing.B) {
		var queryStr strings.Builder
		for i := 0; i+1 < len(words); i += 2 {
			fmt.Fprintf(&queryStr, `"%s %s" `, words[i], words[i+1])
		}
		benchPhraseQuery(b, service, queryStr.String())
	})
	b.Run("repeated", func(b *testing.B) {
		benchPhraseQuery(b, service, strings.Repeat(`"w1 w2" `, 100))
	})
}

// A one-letter phrase over a dictionary of many words that start with it: the
// expansion cap keeps the cost independent of the dictionary's size.
func BenchmarkPhraseQuery_ShortPrefixOverLargeDictionary(b *testing.B) {
	for _, words := range []int{1_000, 20_000} {
		b.Run(fmt.Sprintf("words=%d", words), func(b *testing.B) {
			contents := make([]string, 0, words/100)
			for chunk := range words / 100 {
				var text strings.Builder
				text.WriteString("a")
				for i := range 100 {
					fmt.Fprintf(&text, " a%05d", chunk*100+i)
				}
				contents = append(contents, text.String())
			}
			service := phraseBenchService(b, phraseBenchChunks(contents...)...)
			benchPhraseQuery(b, service, `"a"`)
		})
	}
}

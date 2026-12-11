package search

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

func phraseBenchService(b *testing.B, contents ...string) *Service {
	b.Helper()
	service := NewService(testSettings())
	b.Cleanup(service.Close)
	stream := make(chan domain.Chunk, len(contents))
	for i, text := range contents {
		stream <- phraseChunk(fmt.Sprintf("doc-%d", i), text)
	}
	close(stream)
	require.NoError(b, service.Index(context.Background(), stream))
	return service
}

func benchPhraseSearch(b *testing.B, service *Service, queryStr string) {
	b.Helper()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		results, err := service.Search(queryStr, 10)
		require.NoError(b, err)
		require.NotEmpty(b, results)
	}
}

// A long phrase of one repeated token matches at many overlapping positions
// of a block made of that token.
func BenchmarkSearch_LongRepeatedTokenPhrase(b *testing.B) {
	service := phraseBenchService(b, strings.TrimSpace(strings.Repeat("aa ", 750)))
	benchPhraseSearch(b, service, `"`+strings.TrimSpace(strings.Repeat("aa ", 200))+`"`)
}

func BenchmarkSearch_ManyPhrases(b *testing.B) {
	words := make([]string, 0, 200)
	for i := range 200 {
		words = append(words, fmt.Sprintf("w%d", i))
	}
	service := phraseBenchService(b, strings.Join(words, " ")+".")

	b.Run("distinct", func(b *testing.B) {
		var queryStr strings.Builder
		for i := 0; i+1 < len(words); i += 2 {
			fmt.Fprintf(&queryStr, `"%s %s" `, words[i], words[i+1])
		}
		benchPhraseSearch(b, service, queryStr.String())
	})
	b.Run("repeated", func(b *testing.B) {
		benchPhraseSearch(b, service, strings.Repeat(`"w1 w2" `, 100))
	})
}

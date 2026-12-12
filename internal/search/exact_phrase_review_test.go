package search

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/blevesearch/bleve/v2"
	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// The plain-text projection writes " / ", " — " and " · " between blocks,
// cells and rows, but an author may type the same characters inside one
// block. Typed punctuation separates words like any other (rule 3) and must
// not stop a phrase.
func TestSearch_ExactPhraseCrossesTypedSeparatorPunctuation(t *testing.T) {
	for _, separator := range []string{" / ", " — ", " · "} {
		t.Run(separator, func(t *testing.T) {
			tests := []struct {
				name string
				with func(*domain.Chunk)
			}{
				{name: "paragraph", with: func(c *domain.Chunk) { c.Content = "Choose alpha" + separator + "beta here." }},
				{name: "title", with: func(c *domain.Chunk) { c.SourceTitle = "Alpha" + separator + "Beta" }},
				{name: "heading path element", with: func(c *domain.Chunk) { c.HeadingPath = []string{"Guide", "Alpha" + separator + "Beta"} }},
				{name: "keyword", with: func(c *domain.Chunk) { c.Keywords = []string{"alpha" + separator + "beta"} }},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					phraseCase{
						chunks: []domain.Chunk{
							phraseFieldChunk("match", tt.with),
							phraseChunk("apart", "Alpha comes first. Then beta."),
						},
						query: `"alpha beta"`, want: []string{"match"},
					}.run(t)
				})
			}
		})
	}
}

func TestSearch_SnippetMarksExactPhraseAcrossTypedSeparatorAsOneSpan(t *testing.T) {
	for _, separator := range []string{" / ", " — ", " · "} {
		t.Run(separator, func(t *testing.T) {
			service := phraseService(t, testSettings(), phraseChunk("doc", "Choose alpha"+separator+"beta here."))

			results, err := service.Search(context.Background(), `"alpha beta"`, 10)
			require.NoError(t, err)
			require.Len(t, results, 1)
			spans := results[0].Snippet
			requireCanonicalSpans(t, spans)
			require.Equal(t, []string{"alpha" + separator + "beta"}, spanTexts(spans, true), "snippet %q", joinedSpans(spans))
		})
	}
}

// pathChunks builds chunks the way the content loader does, so the chunks
// carry the path labels and source path derived from relativePath. Title and
// body avoid every word of the path.
func pathChunks(t *testing.T, relativePaths ...string) []domain.Chunk {
	t.Helper()
	var chunks []domain.Chunk
	for _, relativePath := range relativePaths {
		raw := []byte("---\nname: Neutral\ndescription: Neutral\n---\nUnrelated body text.\n")
		parsed, err := content.ParseMarkdown(raw, content.FrontmatterRequired)
		require.NoError(t, err)
		source, err := content.BuildDocument(parsed, content.SourceOptions{
			URI: "acdc://" + relativePath, FilePath: "/content/" + relativePath, RelativePath: relativePath, Raw: raw,
		})
		require.NoError(t, err)
		fileChunks, err := content.ChunkMarkdown(source, parsed)
		require.NoError(t, err)
		chunks = append(chunks, fileChunks...)
	}
	return chunks
}

// The whole path is one exact field: slashes, dashes, underscores and dots
// separate words, so a phrase may cross path segments. The exact field keeps
// every path word in order, duplicates included. The file extension is not a
// path label, so it is not part of the exact field either.
func TestSearch_ExactPhraseInPath(t *testing.T) {
	chunks := pathChunks(t, "docs/rate-limiting.md", "notes/red-blue-red-green.md", "misc/other_file.md")
	sourceOf := map[string]string{}
	for _, chunk := range chunks {
		sourceOf[chunk.ID] = chunk.SourceURI
	}
	service := phraseService(t, testSettings(), chunks...)

	tests := []struct {
		query string
		want  []string
	}{
		{query: `"rate limiting"`, want: []string{"acdc://docs/rate-limiting.md"}},
		{query: `"docs rate limiting"`, want: []string{"acdc://docs/rate-limiting.md"}},
		{query: `"docs/rate-limiting"`, want: []string{"acdc://docs/rate-limiting.md"}},
		{query: `"notes red"`, want: []string{"acdc://notes/red-blue-red-green.md"}},
		{query: `"red green"`, want: []string{"acdc://notes/red-blue-red-green.md"}},
		{query: `"red blue red green"`, want: []string{"acdc://notes/red-blue-red-green.md"}},
		{query: `"blue green"`, want: []string{}},
		{query: `"other file"`, want: []string{"acdc://misc/other_file.md"}},
		{query: `"limiting md"`, want: []string{}},
		{query: `"green md"`, want: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			results, err := service.Search(context.Background(), tt.query, 50)
			require.NoError(t, err)
			got := []string{}
			for _, result := range results {
				got = append(got, sourceOf[result.ChunkID])
			}
			require.ElementsMatch(t, tt.want, got, "results for %q", tt.query)
		})
	}
}

// Case is ignored under Unicode simple case folding: a capital sigma matches
// both lowercase sigmas, wherever it stands in the word.
func TestSearch_ExactPhraseFoldsUnicodeCase(t *testing.T) {
	tests := []phraseCase{
		{
			name:   "capital sigmas match medial sigmas",
			chunks: []domain.Chunk{phraseChunk("lower", "Το σσ τέλος εδώ."), phraseChunk("other", "Το αα τέλος εδώ.")},
			query:  `"ΣΣ τέλος"`, want: []string{"lower"},
		},
		{
			name:   "medial sigmas match capital sigmas",
			chunks: []domain.Chunk{phraseChunk("upper", "Το ΣΣ τέλος εδώ."), phraseChunk("other", "Το αα τέλος εδώ.")},
			query:  `"σσ τέλος"`, want: []string{"upper"},
		},
		{
			name:   "final sigma matches capital sigma",
			chunks: []domain.Chunk{phraseChunk("lower", "Το τέλος εδώ."), phraseChunk("other", "Το τέλη εδώ.")},
			query:  `"ΤΈΛΟΣ"`, want: []string{"lower"},
		},
		{
			name:   "capital sigma matches final sigma",
			chunks: []domain.Chunk{phraseChunk("upper", "ΤΟ ΤΈΛΟΣ ΕΔΏ."), phraseChunk("other", "Το τέλη εδώ.")},
			query:  `"τέλος"`, want: []string{"upper"},
		},
		{
			name:   "non-ASCII digit is a word character",
			chunks: []domain.Chunk{phraseChunk("digit", "Release ٣ ships today."), phraseChunk("joined", "Release a٣b ships today.")},
			query:  `"release ٣ ships"`, want: []string{"digit"},
		},
		{
			name:   "non-ASCII digit does not separate words",
			chunks: []domain.Chunk{phraseChunk("digit", "Release ٣ ships today."), phraseChunk("joined", "Release a٣b ships today.")},
			query:  `"a٣b"`, want: []string{"joined"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

// Each simple case folding orbit is its own equivalence class: the dotted
// capital I and the dotless small i fold to nothing but themselves, so they
// never match the ASCII i, even though Unicode lowercases İ to i.
func TestSearch_ExactPhraseKeepsCaseFoldOrbitsDistinct(t *testing.T) {
	chunks := []domain.Chunk{
		phraseChunk("dotted", "Visit İstanbul cats today."),
		phraseChunk("ascii", "Visit istanbul cats today."),
		phraseChunk("dotless", "Visit ıstanbul cats today."),
	}
	asciiOnly := []domain.Chunk{phraseChunk("ascii", "Visit istanbul cats today."), phraseChunk("other", "Visit ankara cats today.")}
	tests := []phraseCase{
		{name: "ascii upper matches ascii lower", chunks: asciiOnly, query: `"ISTANBUL cats"`, want: []string{"ascii"}},
		{name: "mixed case matches ascii lower", chunks: asciiOnly, query: `"istanbul CATS"`, want: []string{"ascii"}},
		{name: "ascii lower does not match dotted capital I", chunks: chunks, query: `"istanbul cats"`, want: []string{"ascii"}},
		{name: "ascii upper does not match dotted capital I", chunks: chunks, query: `"ISTANBUL cats"`, want: []string{"ascii"}},
		{name: "dotted capital I matches only itself", chunks: chunks, query: `"İstanbul cats"`, want: []string{"dotted"}},
		{name: "dotless small i matches only itself", chunks: chunks, query: `"ıstanbul cats"`, want: []string{"dotless"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

func TestSearch_SnippetMarksFoldedMultibytePhraseExactly(t *testing.T) {
	service := phraseService(t, testSettings(), phraseChunk("doc", "Πρόλογος 日本 ΣΣ τέλος ok."))

	results, err := service.Search(context.Background(), `"σσ τέλος"`, 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
	spans := results[0].Snippet
	requireCanonicalSpans(t, spans)
	require.Equal(t, "Πρόλογος 日本 <mark>ΣΣ τέλος</mark> ok.", markedSnippet(spans))
}

// A quoted phrase with no letter or digit is discarded; when the rest of the
// query has no letter or digit either, nothing is searchable.
var nothingSearchableAfterQuotes = []string{`"" +`, `"..." -`, "“” ()", `+ ""`, `"" - +`}

func TestSearch_NothingSearchableAroundDiscardedPhraseBehavesLikeBlank(t *testing.T) {
	service := phraseService(t, testSettings(), phraseChunk("doc", "Anything + at - all ()."))
	blank, err := service.Search(context.Background(), "", 10)
	require.NoError(t, err)

	for _, query := range nothingSearchableAfterQuotes {
		t.Run(query, func(t *testing.T) {
			require.True(t, validatedBlank(t, query))
			results, err := service.Search(context.Background(), query, 10)
			require.NoError(t, err)
			require.Equal(t, blank, results)
		})
	}
}

func TestLabelledSearch_NothingSearchableAroundDiscardedPhraseIsLabelOnly(t *testing.T) {
	labelled := func(id string, labels ...string) domain.Chunk {
		chunk := phraseChunk(id, "Anything + at - all ().")
		chunk.Keywords = labels
		return chunk
	}
	service := phraseService(t, testSettings(), labelled("a", "guide"), labelled("b", "guide"), labelled("c", "reference"))

	for _, labels := range [][]string{nil, {"guide"}} {
		blankPage, err := service.LabelledSearch(context.Background(), "", labels, 10)
		blank := blankPage.Hits
		require.NoError(t, err)
		for _, query := range nothingSearchableAfterQuotes {
			resultsPage, err := service.LabelledSearch(context.Background(), query, labels, 10)
			results := resultsPage.Hits
			require.NoError(t, err)
			require.Equal(t, blank, results, "query %q with labels %v", query, labels)
		}
	}
}

// legacyTextQuery is the query textQuery built before exact phrases existed.
func legacyTextQuery(s *Service, queryStr string) any {
	if queryStr == "*" {
		return bleve.NewMatchAllQuery()
	}
	return bleve.NewDisjunctionQuery(s.boostedFieldQueries(queryStr)...)
}

// Without a quote the query is byte-for-byte the one built before exact
// phrases existed, whatever the input: punctuation only, irregular whitespace,
// Bleve query-string syntax or invalid UTF-8.
func TestTextQuery_QuoteFreeQueryIsUnchanged(t *testing.T) {
	service := phraseService(t, testSettings(), phraseChunk("doc", "Anything."))
	queries := []string{
		"+", "-", "()", "*", " * ", "double quotes", "  double\t quotes  ",
		"+double -quotes OR field:x (y)", "don't", "invalid \xff utf8", "\xc3",
	}
	for _, queryStr := range queries {
		t.Run(queryStr, func(t *testing.T) {
			want, err := json.Marshal(legacyTextQuery(service, queryStr))
			require.NoError(t, err)
			got, err := json.Marshal(service.textQuery(queryStr))
			require.NoError(t, err)
			require.Equal(t, string(want), string(got))
			// JSON replaces invalid UTF-8, so compare the query values too.
			require.Equal(t, legacyTextQuery(service, queryStr), service.textQuery(queryStr))
		})
	}
}

// A quote-free query of punctuation only is not blank today; it stays a
// searchable query, unlike the same punctuation next to a discarded phrase.
func TestValidateQuery_QuoteFreePunctuationIsNotBlank(t *testing.T) {
	for _, queryStr := range []string{"+", "-", "()", "+ -"} {
		require.False(t, validatedBlank(t, queryStr), "query %q", queryStr)
	}
}

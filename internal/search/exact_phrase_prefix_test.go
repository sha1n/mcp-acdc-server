package search

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/blevesearch/bleve/v2/search"
	index "github.com/blevesearch/bleve_index_api"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// The last word of an exact phrase matches any indexed word that starts with
// it; every earlier word still matches a whole word, in order, at consecutive
// positions.
func TestSearch_ExactPhraseLastWordMatchesAsPrefix(t *testing.T) {
	environment := []domain.Chunk{
		phraseChunk("plural", "Set environment variables first."),
		phraseChunk("singular", "Set the environment variable once."),
		phraseChunk("earlier-plural", "Both environments variable here."),
		phraseChunk("apart", "The environment and variables differ."),
		phraseChunk("bleed", "Configure the environment\n\nVariables come next."),
	}
	variable := []domain.Chunk{
		phraseChunk("variable", "One variable."),
		phraseChunk("variables", "Two variables."),
		phraseChunk("variableness", "Its variableness."),
		phraseChunk("variance", "The variance."),
		phraseChunk("infix", "Covariance only."),
		phraseChunk("shorter", "A var only."),
	}
	tests := []phraseCase{
		{name: "expanded last word", chunks: environment, query: `"environment variable"`, want: []string{"plural", "singular"}},
		{name: "case folded prefix", chunks: environment, query: `"ENVIRONMENT VARIA"`, want: []string{"plural", "singular"}},
		{name: "earlier words stay whole", chunks: environment, query: `"environment variables"`, want: []string{"plural"}},
		{name: "single word matches itself and longer words", chunks: variable, query: `"variable"`, want: []string{"variable", "variables", "variableness"}},
		{name: "single short prefix", chunks: variable, query: `"var"`, want: []string{"variable", "variables", "variableness", "variance", "shorter"}},
		{name: "prefix never matches inside a word", chunks: variable, query: `"variance"`, want: []string{"variance"}},
		{
			name:   "last word equal to an earlier word",
			chunks: []domain.Chunk{phraseChunk("expanded", "a ab"), phraseChunk("exact", "a a"), phraseChunk("reversed", "ab a")},
			query:  `"a a"`, want: []string{"expanded", "exact"},
		},
		{
			name:   "expanded term equal to an earlier word",
			chunks: []domain.Chunk{phraseChunk("repeat", "go gopher go go"), phraseChunk("once", "go gopher"), phraseChunk("other", "gopher go")},
			query:  `"go go"`, want: []string{"repeat", "once"},
		},
		{
			name:   "prefix of the earlier word does not match it",
			chunks: []domain.Chunk{phraseChunk("whole", "var variable"), phraseChunk("expanded", "variable variable")},
			query:  `"var var"`, want: []string{"whole"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

func TestSearch_ExactPhraseLastWordIsPrefixInEveryField(t *testing.T) {
	tests := []struct {
		name string
		with func(*domain.Chunk)
	}{
		{name: "content", with: func(c *domain.Chunk) { c.Content = "Read environment variables here." }},
		{name: "title", with: func(c *domain.Chunk) { c.SourceTitle = "Environment Variables" }},
		{name: "heading path", with: func(c *domain.Chunk) { c.HeadingPath = []string{"Guide", "Environment variables"} }},
		{name: "keywords", with: func(c *domain.Chunk) { c.Keywords = []string{"config", "environment variables"} }},
		{name: "path labels", with: func(c *domain.Chunk) { c.PathLabels = []string{"docs", "environment-variables"} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			phraseCase{
				chunks: []domain.Chunk{
					phraseFieldChunk("match", tt.with),
					phraseChunk("near", "An environment has variables."),
				},
				query: `"environment variable"`, want: []string{"match"},
			}.run(t)
		})
	}
}

func TestSearch_SnippetMarksExpandedLastWord(t *testing.T) {
	tests := []struct {
		name    string
		content string
		query   string
		want    []string
	}{
		{name: "phrase", content: "Set environment variables first.", query: `"environment variable"`, want: []string{"environment variables"}},
		{name: "single word", content: "Set environment variables first.", query: `"var"`, want: []string{"variables"}},
		{
			name: "whole and expanded occurrences", content: "One environment variable, two environment variables.",
			query: `"environment var"`, want: []string{"environment variable", "environment variables"},
		},
		{name: "last word equal to an earlier word", content: "Say a ab now.", query: `"a a"`, want: []string{"a ab"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := phraseService(t, testSettings(), phraseChunk("doc", tt.content))
			for name, spans := range map[string][]SnippetSpan{
				"search":          onlySearchSnippet(t, service, tt.query),
				"labelled search": onlySnippet(t, service, tt.query, nil),
			} {
				requireCanonicalSpans(t, spans)
				require.Equal(t, tt.want, spanTexts(spans, true), "%s snippet %q", name, joinedSpans(spans))
			}
		})
	}
}

// Past maxPrefixExpansion, a prefix keeps the first terms in dictionary
// order. The word itself sorts first, so it always matches when indexed.
func TestSearch_ExactPhrasePrefixExpansionIsCapped(t *testing.T) {
	words := []string{"pfx"}
	for i := range maxPrefixExpansion + 10 {
		words = append(words, fmt.Sprintf("pfx%03d", i))
	}
	chunks := make([]domain.Chunk, 0, len(words))
	for _, word := range slices.Backward(words) {
		chunks = append(chunks, phraseChunk(word, "Holds "+word+" alone."))
	}
	service := phraseService(t, testSettings(), chunks...)

	results, err := service.Search(context.Background(), `"pfx"`, len(words))
	require.NoError(t, err)
	require.ElementsMatch(t, words[:maxPrefixExpansion], resultIDs(results))
}

// countingFieldDict yields an endless dictionary and counts the entries read.
type countingFieldDict struct {
	reads int
}

func (d *countingFieldDict) Next() (*index.DictEntry, error) {
	d.reads++
	return &index.DictEntry{Term: fmt.Sprintf("p%09d", d.reads), Count: 1}, nil
}

func (d *countingFieldDict) Close() error      { return nil }
func (d *countingFieldDict) Cardinality() int  { return 0 }
func (d *countingFieldDict) BytesRead() uint64 { return 0 }

// A short prefix costs at most maxPrefixExpansion dictionary reads, however
// many indexed terms share it.
func TestExpandPrefix_ReadsAtMostTheCap(t *testing.T) {
	dict := &countingFieldDict{}
	terms, err := expandPrefix(context.Background(), dict)
	require.NoError(t, err)
	require.Len(t, terms, maxPrefixExpansion)
	require.LessOrEqual(t, dict.reads, maxPrefixExpansion)
	require.True(t, slices.IsSorted(terms))
}

func TestExpandPrefix_StopsOnDoneContext(t *testing.T) {
	for _, done := range doneContexts() {
		t.Run(done.name, func(t *testing.T) {
			dict := &countingFieldDict{}
			terms, err := expandPrefix(done.ctx(t), dict)
			require.ErrorIs(t, err, done.want)
			require.Empty(t, terms)
		})
	}
}

func TestAdjacentPhraseQuery_SearcherStopsOnDoneContext(t *testing.T) {
	service := phraseService(t, testSettings(), phraseChunk("doc", "Set environment variables first."))
	reader, err := bleveIndexOf(t, service).Advanced()
	require.NoError(t, err)
	r, err := reader.Reader()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })

	for _, done := range doneContexts() {
		t.Run(done.name, func(t *testing.T) {
			q := &adjacentPhraseQuery{terms: exactTerms("environment var"), field: domain.FieldContentExact, boost: 1}
			_, err := q.Searcher(done.ctx(t), r, nil, search.SearcherOptions{})
			require.ErrorIs(t, err, done.want)
		})
	}
}

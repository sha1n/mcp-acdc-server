package search

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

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

// A short prefix costs at most limit dictionary reads, however many indexed
// terms share it.
func TestExpandPrefix_ReadsAtMostTheLimit(t *testing.T) {
	for _, limit := range []int{1, 3, maxPrefixExpansion} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			dict := &countingFieldDict{}
			terms, err := expandPrefix(context.Background(), dict, limit)
			require.NoError(t, err)
			require.Len(t, terms, limit)
			require.LessOrEqual(t, dict.reads, limit)
			require.True(t, slices.IsSorted(terms))
		})
	}
}

func TestExpandPrefix_StopsOnDoneContext(t *testing.T) {
	for _, done := range doneContexts() {
		t.Run(done.name, func(t *testing.T) {
			dict := &countingFieldDict{}
			terms, err := expandPrefix(done.ctx(t), dict, maxPrefixExpansion)
			require.ErrorIs(t, err, done.want)
			require.Empty(t, terms)
		})
	}
}

func TestExpandPhrases_StopsOnDoneContext(t *testing.T) {
	service := phraseService(t, testSettings(), phraseChunk("doc", "Set environment variables first."))
	for _, done := range doneContexts() {
		t.Run(done.name, func(t *testing.T) {
			_, err := service.expandPhrases(done.ctx(t), parseQuery(`"environment var"`))
			require.ErrorIs(t, err, done.want)
		})
	}
}

// The per-phrase expansion limit shares maxQueryPrefixExpansion among the
// query's required phrase clauses, so a query's expansion cost is bounded
// however many phrases it holds. Every phrase keeps at least its first term.
func TestPrefixExpansionLimit(t *testing.T) {
	tests := []struct {
		clauses int
		want    int
	}{
		{clauses: 1, want: maxPrefixExpansion},
		{clauses: maxQueryPrefixExpansion / maxPrefixExpansion, want: maxPrefixExpansion},
		{clauses: maxQueryPrefixExpansion/maxPrefixExpansion + 1, want: maxQueryPrefixExpansion / (maxQueryPrefixExpansion/maxPrefixExpansion + 1)},
		{clauses: maxQueryPrefixExpansion, want: 1},
		{clauses: 10 * maxQueryPrefixExpansion, want: 1},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, prefixExpansionLimit(tt.clauses), "clauses=%d", tt.clauses)
	}
}

// A query with many phrases shares the expansion budget: its last words
// expand to fewer terms, still the first ones in dictionary order.
func TestSearch_ExactPhrasePrefixBudgetIsSharedByTheQuery(t *testing.T) {
	var dictionary, others strings.Builder
	for i := range 60 {
		fmt.Fprintf(&dictionary, "pfx%03d ", i)
	}
	var query strings.Builder
	for i := range 40 {
		fmt.Fprintf(&others, "alpha%02d ", i)
		fmt.Fprintf(&query, `"alpha%02d" `, i)
	}
	query.WriteString(`"pfx"`)
	limit := prefixExpansionLimit(41)
	require.Less(t, limit, maxPrefixExpansion, "the case must shrink the limit")

	inside := fmt.Sprintf("pfx%03d", limit-2)
	outside := fmt.Sprintf("pfx%03d", limit-1)
	service := phraseService(t, testSettings(),
		phraseChunk("dictionary", "pfx "+dictionary.String()),
		phraseChunk("inside", others.String()+inside),
		phraseChunk("outside", others.String()+outside),
	)

	results, err := service.Search(context.Background(), `"pfx"`, 10)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"dictionary", "inside", "outside"}, resultIDs(results))

	results, err = service.Search(context.Background(), query.String(), 10)
	require.NoError(t, err)
	require.Equal(t, []string{"inside"}, resultIDs(results))
}

// Past the cap, a word that another phrase reports is still not an
// occurrence of a phrase whose expansion stopped before it, so the snippet
// marks only the occurrences the query matched.
func TestSearch_SnippetMarksOnlyOccurrencesTheQueryMatched(t *testing.T) {
	var dictionary strings.Builder
	for i := range 60 {
		fmt.Fprintf(&dictionary, "zz%03d ", i)
	}
	service := phraseService(t, testSettings(),
		phraseChunk("dictionary", "zz "+dictionary.String()),
		phraseChunk("doc", "Say y x zz055 then x zz now."),
	)

	for name, spans := range map[string][]SnippetSpan{
		"search":          onlySearchSnippetOf(t, service, `"x zz" "y x" "zz055"`),
		"labelled search": onlySnippet(t, service, `"x zz" "y x" "zz055"`, nil),
	} {
		requireCanonicalSpans(t, spans)
		require.Equal(t, []string{"y x", "zz055", "x zz"}, spanTexts(spans, true), "%s snippet %q", name, joinedSpans(spans))
	}
}

func onlySearchSnippetOf(t *testing.T, service *Service, query string) []SnippetSpan {
	t.Helper()
	results, err := service.Search(context.Background(), query, 10)
	require.NoError(t, err)
	var ids []string
	for _, result := range results {
		ids = append(ids, result.ChunkID)
		if result.ChunkID == "doc" {
			return result.Snippet
		}
	}
	t.Fatalf("no result for doc among %v", ids)
	return nil
}

package search

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/search"
	"github.com/blevesearch/bleve/v2/search/query"
	index "github.com/blevesearch/bleve_index_api"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// phraseLocation is one indexed term location, as phraseEnds receives it.
type phraseLocation struct {
	term  string
	array []uint64
	pos   uint64
}

// phraseOccurrence identifies an occurrence by its array element and the
// position of its first word.
type phraseOccurrence struct {
	array string
	first uint64
}

func termLocationMap(locations []phraseLocation) search.TermLocationMap {
	tlm := search.TermLocationMap{}
	for _, l := range locations {
		tlm.AddLocation(l.term, &search.Location{Pos: l.pos, Start: l.pos * 10, End: l.pos*10 + 2, ArrayPositions: l.array})
	}
	return tlm
}

func words(array []uint64, firstPos uint64, text string) []phraseLocation {
	var locations []phraseLocation
	for i, term := range strings.Fields(text) {
		locations = append(locations, phraseLocation{term: term, array: array, pos: firstPos + uint64(i)})
	}
	return locations
}

// prefixPhrase is terms with its last word expanded to every term of tlm that
// starts with it, as if the dictionary held exactly those terms.
func prefixPhrase(terms []string, tlm search.TermLocationMap) exactPhrase {
	var last []string
	for term := range tlm {
		if strings.HasPrefix(term, terms[len(terms)-1]) {
			last = append(last, term)
		}
	}
	slices.Sort(last)
	return exactPhrase{terms: terms, last: last}
}

// occurrencesOf checks that each occurrence phraseEnds reports spans
// len(terms) locations at consecutive positions of one array element, holding
// the words before the last in order and then a term that starts with the
// last word, and returns the occurrences.
func occurrencesOf(t *testing.T, terms []string, tlm search.TermLocationMap) []phraseOccurrence {
	t.Helper()
	tokens, ends := phraseEnds(prefixPhrase(terms, tlm), tlm)
	var occurrences []phraseOccurrence
	for _, end := range ends {
		require.GreaterOrEqual(t, end, len(terms)-1)
		require.Less(t, end, len(tokens))
		first := tokens[end-len(terms)+1].loc
		for i, term := range terms {
			token := tokens[end-len(terms)+1+i]
			if i == len(terms)-1 {
				require.True(t, strings.HasPrefix(token.name, term), "%q does not start with %q", token.name, term)
			} else {
				require.Equal(t, term, token.name)
			}
			require.Equal(t, first.Pos+uint64(i), token.loc.Pos)
			require.Equal(t, arrayKey(first.ArrayPositions), arrayKey(token.loc.ArrayPositions))
		}
		occurrences = append(occurrences, phraseOccurrence{array: arrayKey(first.ArrayPositions), first: first.Pos})
	}
	return occurrences
}

func TestPhraseEnds(t *testing.T) {
	tests := []struct {
		name      string
		phrase    string
		locations []phraseLocation
		want      []phraseOccurrence
	}{
		{name: "single occurrence", phrase: "b c", locations: words(nil, 1, "a b c d"), want: []phraseOccurrence{{"", 2}}},
		{name: "no occurrence", phrase: "a c", locations: words(nil, 1, "a b c d")},
		{name: "missing term", phrase: "a z", locations: words(nil, 1, "a b c d")},
		{name: "one-word phrase", phrase: "b", locations: words(nil, 1, "a b c b"), want: []phraseOccurrence{{"", 2}, {"", 4}}},
		{name: "overlapping occurrences", phrase: "a a", locations: words(nil, 1, "a a a"), want: []phraseOccurrence{{"", 1}, {"", 2}}},
		{name: "repeated word needs fallback", phrase: "a a b", locations: words(nil, 1, "a a a b"), want: []phraseOccurrence{{"", 2}}},
		{name: "repeated last word", phrase: "a b b", locations: words(nil, 1, "a b b b a b b"), want: []phraseOccurrence{{"", 1}, {"", 5}}},
		{name: "non-adjacent repeated word", phrase: "a b a", locations: words(nil, 1, "a b a b a"), want: []phraseOccurrence{{"", 1}, {"", 3}}},
		{
			name:   "position gap",
			phrase: "a b",
			locations: []phraseLocation{
				{term: "a", pos: 1}, {term: "b", pos: 3}, {term: "a", pos: 5}, {term: "b", pos: 6},
			},
			want: []phraseOccurrence{{"", 5}},
		},
		{
			name:      "array-element boundary",
			phrase:    "a b",
			locations: append(append(words([]uint64{0}, 1, "x a"), words([]uint64{1}, 3, "b y")...), words([]uint64{2}, 1, "a b")...),
			want:      []phraseOccurrence{{"2,", 1}},
		},
		{
			name:   "locations out of order",
			phrase: "a b",
			locations: []phraseLocation{
				{term: "b", pos: 9}, {term: "a", pos: 8}, {term: "b", pos: 2}, {term: "a", pos: 1},
			},
			want: []phraseOccurrence{{"", 1}, {"", 8}},
		},
		{name: "phrase longer than the text", phrase: "a b c d", locations: words(nil, 1, "a b c")},
		{name: "last word as a prefix", phrase: "a b", locations: words(nil, 1, "a bc a b ab"), want: []phraseOccurrence{{"", 1}, {"", 3}}},
		{name: "earlier word stays whole", phrase: "a b", locations: words(nil, 1, "ab b")},
		{name: "one-word prefix", phrase: "b", locations: words(nil, 1, "a bc ab b"), want: []phraseOccurrence{{"", 2}, {"", 4}}},
		{name: "last word expands to an earlier word", phrase: "a a", locations: words(nil, 1, "a ab a a"), want: []phraseOccurrence{{"", 1}, {"", 3}}},
		{name: "expanded term equal to an earlier word", phrase: "ab a", locations: words(nil, 1, "ab ab ab x"), want: []phraseOccurrence{{"", 1}, {"", 2}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			terms := strings.Fields(tt.phrase)
			require.Equal(t, tt.want, occurrencesOf(t, terms, termLocationMap(tt.locations)))
		})
	}
}

// adjacentFixture holds chunks with repeated words, heading paths and
// keywords, so that a phrase could only match by crossing an element, block
// or field boundary, or by overlapping itself.
func adjacentFixture() []domain.Chunk {
	return []domain.Chunk{
		phraseChunk("repeated-the", "the the the cat sat on the the mat"),
		phraseChunk("repeated-aa", "aa aa aa aa aa"),
		phraseChunk("blocks-aa", "aa aa\n\naa aa aa"),
		phraseChunk("hamlet", "to be or not to be that is the question, to be or not to be"),
		phraseChunk("end-end", "the end end end and the end"),
		phraseChunk("cat-the", "the cat the dog the cat the"),
		phraseChunk("table", "| alpha beta | gamma |\n| --- | --- |\n| beta gamma | delta |"),
		phraseFieldChunk("headings", func(c *domain.Chunk) {
			c.HeadingPath = []string{"alpha beta", "beta gamma", "gamma gamma"}
		}),
		phraseFieldChunk("keywords", func(c *domain.Chunk) {
			c.Keywords = []string{"red green", "green blue", "blue blue blue"}
		}),
		phraseFieldChunk("title", func(c *domain.Chunk) {
			c.SourceTitle = "alpha beta the end"
		}),
	}
}

var fixedParityPhrases = []string{
	"the the", "the the the", "aa aa", "aa aa aa", "aa aa aa aa aa aa", "to be or not to be",
	"not to be", "be or not to be that", "the end end", "end end", "the cat the", "cat the",
	"alpha beta", "beta gamma", "beta beta", "gamma gamma", "red green", "green green",
	"green blue", "blue blue", "blue blue blue", "end the", "unrelated body text", "beta the",
}

// parityPhrases returns the fixed phrases and word windows taken from every
// chunk's content, heading path and keywords.
func parityPhrases(chunks []domain.Chunk) []string {
	phrases := slices.Clone(fixedParityPhrases)
	addWindows := func(text string) {
		terms := exactTerms(text)
		for size := 1; size <= 4; size++ {
			for i := 0; i+size <= len(terms); i += 3 {
				phrases = append(phrases, strings.Join(terms[i:i+size], " "))
			}
		}
	}
	for _, chunk := range chunks {
		addWindows(chunk.Content)
		addWindows(strings.Join(chunk.HeadingPath, " "))
		addWindows(strings.Join(chunk.Keywords, " "))
	}
	slices.Sort(phrases)
	return slices.Compact(phrases)
}

type parityHit struct {
	id        string
	score     float64
	locations []string
}

func normalizedLocations(locations search.FieldTermLocationMap) []string {
	var normalized []string
	for field, terms := range locations {
		for term, list := range terms {
			for _, l := range list {
				normalized = append(normalized, fmt.Sprintf("%s|%s|%d|%d|%d|%v", field, term, l.Pos, l.Start, l.End, l.ArrayPositions))
			}
		}
	}
	slices.Sort(normalized)
	return slices.Compact(normalized)
}

func runParityQuery(t *testing.T, index bleve.Index, q query.Query, withLocations bool) []parityHit {
	t.Helper()
	request := bleve.NewSearchRequest(q)
	request.Size = 10_000
	request.IncludeLocations = withLocations
	request.SortBy(rankedSortOrder)
	result, err := index.SearchInContext(context.Background(), request)
	require.NoError(t, err)
	hits := make([]parityHit, 0, len(result.Hits))
	for _, hit := range result.Hits {
		hits = append(hits, parityHit{id: hit.ID, score: hit.Score, locations: normalizedLocations(hit.Locations)})
	}
	return hits
}

func requireParity(t *testing.T, want, got []parityHit, label string) {
	t.Helper()
	require.Equal(t, len(want), len(got), "%s: hit count", label)
	for i := range want {
		require.Equal(t, want[i].id, got[i].id, "%s: hit %d", label, i)
		require.LessOrEqual(t, math.Abs(want[i].score-got[i].score), 1e-12*math.Abs(want[i].score),
			"%s: score of %s: want %v, got %v", label, want[i].id, want[i].score, got[i].score)
		require.Equal(t, want[i].locations, got[i].locations, "%s: locations of %s", label, want[i].id)
	}
}

func bleveIndexOf(t *testing.T, service *Service) bleve.Index {
	t.Helper()
	index, ok := service.index.(bleve.Index)
	require.True(t, ok, "expected a Bleve index")
	return index
}

// lastWordExpansion lists, independently of the code under test, the terms
// the last word of a phrase stands for in field: the first limit indexed terms
// that start with it, in dictionary order, or the word itself when none does.
func lastWordExpansion(t *testing.T, index bleve.Index, field string, terms []string, limit int) []string {
	t.Helper()
	last := terms[len(terms)-1]
	reader := indexReaderOf(t, index)
	dict, err := reader.FieldDict(field)
	require.NoError(t, err)
	defer func() { require.NoError(t, dict.Close()) }()
	var indexed []string
	for entry, err := dict.Next(); entry != nil || err != nil; entry, err = dict.Next() {
		require.NoError(t, err)
		if strings.HasPrefix(entry.Term, last) {
			indexed = append(indexed, entry.Term)
		}
	}
	slices.Sort(indexed)
	expansion := indexed[:min(len(indexed), limit)]
	if len(expansion) == 0 {
		return []string{last}
	}
	return expansion
}

func indexReaderOf(t *testing.T, idx bleve.Index) index.IndexReader {
	t.Helper()
	advanced, err := idx.Advanced()
	require.NoError(t, err)
	reader, err := advanced.Reader()
	require.NoError(t, err)
	t.Cleanup(func() { _ = reader.Close() })
	return reader
}

// bleveMultiPhrase is Bleve's multi-phrase query for terms with the last
// position standing for every term of expansion.
func bleveMultiPhrase(terms, expansion []string, field string, boost float64) query.Query {
	positions := make([][]string, 0, len(terms))
	for _, term := range terms[:len(terms)-1] {
		positions = append(positions, []string{term})
	}
	positions = append(positions, expansion)
	q := query.NewMultiPhraseQuery(positions, field)
	q.SetBoost(boost)
	return q
}

// The adjacency matcher matches and scores like Bleve's multi-phrase query
// whose last position holds the last word's expansion: same hits, order,
// locations and scores, on every exact field alone and on the boosted
// disjunction the service builds. A last word that expands only to itself
// scores exactly as Bleve's phrase query.
func TestAdjacentPhrase_BleveParity(t *testing.T) {
	chunks := append(corpusChunks(t, zeroConfigCorpus, curatedCorpus), adjacentFixture()...)
	service := NewService(testSettings())
	t.Cleanup(service.Close)
	indexChunks(t, service, chunks)
	index := bleveIndexOf(t, service)

	matched, expanded := 0, 0
	for _, phrase := range parityPhrases(chunks) {
		terms := exactTerms(phrase)
		if len(terms) == 0 {
			continue
		}
		var bleveClauses, adjacentClauses []query.Query
		for _, f := range service.boostedFields() {
			field := exactFields[f.name]
			expansion := lastWordExpansion(t, index, field, terms, maxPrefixExpansion)
			bleveQuery := bleveMultiPhrase(terms, expansion, field, f.boost)
			adjacentQuery := &adjacentPhraseQuery{exactPhrase: exactPhrase{terms: terms, last: expansion}, field: field, boost: f.boost}
			bleveClauses = append(bleveClauses, bleveQuery)
			adjacentClauses = append(adjacentClauses, adjacentQuery)

			label := fmt.Sprintf("%q on %s", phrase, field)
			want := runParityQuery(t, index, bleveQuery, true)
			requireParity(t, want, runParityQuery(t, index, adjacentQuery, true), label)
			requireParity(t, runParityQuery(t, index, bleveQuery, false), runParityQuery(t, index, adjacentQuery, false), label+" without locations")
			if slices.Equal(expansion, terms[len(terms)-1:]) {
				phraseQuery := bleve.NewPhraseQuery(terms, field)
				phraseQuery.SetBoost(f.boost)
				requireParity(t, runParityQuery(t, index, phraseQuery, true), runParityQuery(t, index, adjacentQuery, true), label+" against the phrase query")
			} else if len(want) > 0 {
				expanded++
			}
			if len(want) > 0 {
				matched++
			}
		}
		label := fmt.Sprintf("%q on all fields", phrase)
		requireParity(t,
			runParityQuery(t, index, bleve.NewDisjunctionQuery(bleveClauses...), true),
			runParityQuery(t, index, bleve.NewDisjunctionQuery(adjacentClauses...), true), label)
	}
	require.Greater(t, matched, 100, "the parity phrases must mostly match something")
	require.Greater(t, expanded, 20, "the parity phrases must often match through an expanded last word")
}

func adjacentHits(t *testing.T, service *Service, field, phrase string) map[string]search.FieldTermLocationMap {
	t.Helper()
	terms := exactTerms(phrase)
	last := lastWordExpansion(t, bleveIndexOf(t, service), field, terms, maxPrefixExpansion)
	request := bleve.NewSearchRequest(&adjacentPhraseQuery{exactPhrase: exactPhrase{terms: terms, last: last}, field: field, boost: 1})
	request.Size = 100
	request.IncludeLocations = true
	result, err := bleveIndexOf(t, service).SearchInContext(context.Background(), request)
	require.NoError(t, err)
	hits := map[string]search.FieldTermLocationMap{}
	for _, hit := range result.Hits {
		hits[hit.ID] = hit.Locations
	}
	return hits
}

func TestAdjacentPhrase_ArrayAndPositionBoundaries(t *testing.T) {
	service := phraseService(t, testSettings(),
		phraseChunk("paragraph", "alpha beta gamma"),
		phraseChunk("blocks", "alpha beta\n\ngamma delta"),
		phraseChunk("cells", "| alpha beta | gamma |\n| --- | --- |\n| one | two |"),
		phraseChunk("rows", "| x |\n| --- |\n| alpha beta |\n| gamma |"),
		phraseFieldChunk("headings", func(c *domain.Chunk) { c.HeadingPath = []string{"alpha beta", "gamma delta"} }),
		phraseFieldChunk("keywords", func(c *domain.Chunk) { c.Keywords = []string{"alpha beta", "gamma delta"} }),
		phraseFieldChunk("fields", func(c *domain.Chunk) {
			c.SourceTitle = "alpha beta"
			c.Content = "gamma delta"
		}),
	)

	tests := []struct {
		name   string
		field  string
		phrase string
		want   []string
	}{
		{name: "within a paragraph", field: domain.FieldContentExact, phrase: "beta gamma", want: []string{"paragraph"}},
		{name: "within a block", field: domain.FieldContentExact, phrase: "alpha beta", want: []string{"blocks", "cells", "paragraph", "rows"}},
		{name: "not across a block, cell or row", field: domain.FieldContentExact, phrase: "beta gamma delta"},
		{name: "not across a heading path element", field: domain.FieldHeadingPathExact, phrase: "beta gamma"},
		{name: "within a later heading path element", field: domain.FieldHeadingPathExact, phrase: "gamma delta", want: []string{"headings"}},
		{name: "not across a keyword", field: domain.FieldKeywordsExact, phrase: "beta gamma"},
		{name: "within a later keyword", field: domain.FieldKeywordsExact, phrase: "gamma delta", want: []string{"keywords"}},
		{name: "not across fields", field: domain.FieldSourceTitleExact, phrase: "beta gamma"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hits := adjacentHits(t, service, tt.field, tt.phrase)
			ids := make([]string, 0, len(hits))
			for id := range hits {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			if tt.want == nil {
				tt.want = []string{}
			}
			require.Equal(t, tt.want, ids)
		})
	}

	t.Run("locations carry the element's array position", func(t *testing.T) {
		for _, field := range []string{domain.FieldHeadingPathExact, domain.FieldKeywordsExact} {
			hits := adjacentHits(t, service, field, "gamma delta")
			require.Len(t, hits, 1)
			for _, locations := range hits {
				require.Equal(t, []string{field}, slices.Collect(maps.Keys(locations)))
				for term, list := range locations[field] {
					require.Len(t, list, 1, term)
					require.Equal(t, search.ArrayPositions{1}, list[0].ArrayPositions, term)
				}
			}
		}
	})
}

// termPositions lists the positions reported for each term, in order and
// with any duplicate kept.
func termPositions(locations search.FieldTermLocationMap, field string) map[string][]uint64 {
	positions := map[string][]uint64{}
	for term, list := range locations[field] {
		for _, l := range list {
			positions[term] = append(positions[term], l.Pos)
		}
		slices.Sort(positions[term])
	}
	return positions
}

// Overlapping occurrences report every location they cover exactly once, and
// a phrase word outside every occurrence is not reported.
func TestAdjacentPhrase_OverlappingLocations(t *testing.T) {
	service := phraseService(t, testSettings(),
		phraseChunk("four", "aa aa aa aa"),
		phraseChunk("five", "aa aa aa aa aa"),
		phraseChunk("tail", "aa aa aa bb aa"),
		phraseChunk("stray", "cat sat cat dog sat"),
	)
	field := domain.FieldContentExact

	tests := []struct {
		name   string
		id     string
		phrase string
		want   map[string][]uint64
	}{
		{name: "two-word phrase over four", id: "four", phrase: "aa aa", want: map[string][]uint64{"aa": {1, 2, 3, 4}}},
		{name: "three-word phrase over five", id: "five", phrase: "aa aa aa", want: map[string][]uint64{"aa": {1, 2, 3, 4, 5}}},
		{name: "repeated word before the last", id: "tail", phrase: "aa aa bb", want: map[string][]uint64{"aa": {2, 3}, "bb": {4}}},
		{name: "stray phrase words", id: "stray", phrase: "cat sat", want: map[string][]uint64{"cat": {1}, "sat": {2}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hits := adjacentHits(t, service, field, tt.phrase)
			locations, ok := hits[tt.id]
			require.True(t, ok, "expected a hit on %s", tt.id)
			want := map[string][]uint64{}
			for word, positions := range tt.want {
				want[exactTerms(word)[0]] = positions
			}
			require.Equal(t, want, termPositions(locations, field))
		})
	}

	t.Run("locations keep their byte offsets", func(t *testing.T) {
		locations := adjacentHits(t, service, field, "aa bb")["tail"]
		aa, bb := locations[field][exactTerms("aa")[0]], locations[field][exactTerms("bb")[0]]
		require.Len(t, aa, 1)
		require.Len(t, bb, 1)
		require.Equal(t, [2]uint64{6, 8}, [2]uint64{aa[0].Start, aa[0].End})
		require.Equal(t, [2]uint64{9, 11}, [2]uint64{bb[0].Start, bb[0].End})
	})
}

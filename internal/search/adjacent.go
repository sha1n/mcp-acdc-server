package search

import (
	"context"
	"sort"

	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/blevesearch/bleve/v2/search"
	"github.com/blevesearch/bleve/v2/search/searcher"
	index "github.com/blevesearch/bleve_index_api"
)

// adjacentPhraseQuery matches terms at consecutive positions of one field
// value, as Bleve's phrase query does, with the same score. Bleve's phrase
// searcher enumerates every path through overlapping occurrences, which is
// quadratic or worse on long runs of a repeated word; this one finds the
// occurrences in a single linear scan.
type adjacentPhraseQuery struct {
	terms []string
	field string
	boost float64
}

func (q *adjacentPhraseQuery) Searcher(ctx context.Context, reader index.IndexReader, _ mapping.IndexMapping, options search.SearcherOptions) (search.Searcher, error) {
	termSearchers, err := q.termSearchers(ctx, reader, options)
	if err != nil {
		return nil, err
	}
	conjunctionOptions := options
	conjunctionOptions.IncludeTermVectors = true
	conjunction, err := searcher.NewConjunctionSearcher(ctx, reader, termSearchers, conjunctionOptions)
	if err != nil {
		closeSearchers(termSearchers)
		return nil, err
	}
	var buffer []search.Location
	return searcher.NewFilteringSearcher(ctx, conjunction, func(_ *search.SearchContext, d *search.DocumentMatch) bool {
		buffer = d.Complete(buffer)
		locations := d.Locations
		d.Locations = nil
		for field, tlm := range locations {
			d.FieldTermLocations = appendPhraseLocations(d.FieldTermLocations, field, q.terms, tlm)
		}
		return len(d.FieldTermLocations) > 0
	}), nil
}

// termSearchers keeps one searcher, and so one scorer, per phrase position so
// the score equals Bleve's phrase score. Only the first searcher of each
// distinct term reads term vectors; a duplicate would report the same
// locations again.
func (q *adjacentPhraseQuery) termSearchers(ctx context.Context, reader index.IndexReader, options search.SearcherOptions) ([]search.Searcher, error) {
	termSearchers := make([]search.Searcher, 0, len(q.terms))
	seen := make(map[string]bool, len(q.terms))
	for _, term := range q.terms {
		termOptions := options
		termOptions.IncludeTermVectors = !seen[term]
		seen[term] = true
		ts, err := searcher.NewTermSearcher(ctx, reader, term, q.field, q.boost, termOptions)
		if err != nil {
			closeSearchers(termSearchers)
			return nil, err
		}
		termSearchers = append(termSearchers, ts)
	}
	return termSearchers, nil
}

func closeSearchers(searchers []search.Searcher) {
	for _, s := range searchers {
		_ = s.Close()
	}
}

// appendPhraseLocations appends each location that belongs to an occurrence
// of terms once, even where occurrences overlap.
func appendPhraseLocations(out []search.FieldTermLocation, field string, terms []string, tlm search.TermLocationMap) []search.FieldTermLocation {
	tokens, ends := phraseEnds(terms, tlm)
	next := 0
	for _, end := range ends {
		for i := max(next, end-len(terms)+1); i <= end; i++ {
			out = append(out, search.FieldTermLocation{Field: field, Term: tokens[i].name, Location: *tokens[i].loc})
		}
		next = end + 1
	}
	return out
}

// phraseToken is one location of a phrase term; term identifies the distinct
// phrase word and array is the location's arrayKey.
type phraseToken struct {
	loc   *search.Location
	array string
	term  int
	name  string
}

// phraseEnds finds every occurrence of terms at consecutive positions of one
// array element, overlapping occurrences included. It returns the locations
// of the phrase's terms in position order and, for each occurrence, the index
// of its last token; occurrence i spans tokens[end-len(terms)+1..end].
func phraseEnds(terms []string, tlm search.TermLocationMap) ([]phraseToken, []int) {
	tokens, phrase := phraseTokens(terms, tlm)
	fail := failureTable(phrase)
	var ends []int
	matched := 0
	for i, token := range tokens {
		if i > 0 && !follows(tokens[i-1], token) {
			matched = 0
		}
		for matched > 0 && token.term != phrase[matched] {
			matched = fail[matched-1]
		}
		if token.term == phrase[matched] {
			matched++
		}
		if matched == len(phrase) {
			ends = append(ends, i)
			matched = fail[matched-1]
		}
	}
	return tokens, ends
}

// phraseTokens returns the sorted locations of the phrase's distinct terms
// and the phrase as a sequence of term ids.
func phraseTokens(terms []string, tlm search.TermLocationMap) ([]phraseToken, []int) {
	ids := make(map[string]int, len(terms))
	phrase := make([]int, len(terms))
	var tokens []phraseToken
	for i, term := range terms {
		id, ok := ids[term]
		if !ok {
			id = len(ids)
			ids[term] = id
			for _, loc := range tlm[term] {
				tokens = append(tokens, phraseToken{loc: loc, array: arrayKey(loc.ArrayPositions), term: id, name: term})
			}
		}
		phrase[i] = id
	}
	sort.Slice(tokens, func(a, b int) bool {
		if tokens[a].array != tokens[b].array {
			return tokens[a].array < tokens[b].array
		}
		return tokens[a].loc.Pos < tokens[b].loc.Pos
	})
	return tokens, phrase
}

func follows(previous, token phraseToken) bool {
	return token.array == previous.array && token.loc.Pos == previous.loc.Pos+1
}

// failureTable is the Knuth-Morris-Pratt prefix function of phrase: entry i is
// the length of the longest proper prefix of phrase[:i+1] that is also its
// suffix.
func failureTable(phrase []int) []int {
	fail := make([]int, len(phrase))
	for i, k := 1, 0; i < len(phrase); i++ {
		for k > 0 && phrase[i] != phrase[k] {
			k = fail[k-1]
		}
		if phrase[i] == phrase[k] {
			k++
		}
		fail[i] = k
	}
	return fail
}

package search

import (
	"context"
	"sort"

	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/blevesearch/bleve/v2/search"
	"github.com/blevesearch/bleve/v2/search/searcher"
	index "github.com/blevesearch/bleve_index_api"
)

// maxPrefixExpansion bounds the indexed terms the last word of an exact phrase
// expands to in one field. Every term adds a searcher over its postings, so
// without a bound a short prefix such as "a" would cost a searcher per term of
// the field's dictionary. Past the bound the first terms in dictionary order
// are kept, as Elasticsearch's match_phrase_prefix keeps its default 50
// expansions; the word itself sorts before every longer word that starts with
// it, so it is always kept when it is indexed. prefixExpansionLimit lowers the
// bound for a query with many phrases.
const maxPrefixExpansion = 50

// exactPhrase is an exact phrase as one exact field matches it: the words
// before the last match whole terms, and the last word matches any term of
// last, its expansion in that field.
type exactPhrase struct {
	terms []string
	last  []string
}

// adjacentPhraseQuery matches the words of an exact phrase at consecutive
// positions of one field value. It matches and scores as Bleve's multi-phrase
// query with the expansion of the last word at the last position: a last word
// that expands to one term scores as that term, so a word that expands only to
// itself scores exactly as Bleve's phrase query, and a last word with several
// terms scores as their disjunction, coordination factor included. Bleve's
// phrase searcher enumerates every path through overlapping occurrences, which
// is quadratic or worse on long runs of a repeated word; this one finds the
// occurrences in a single linear scan.
type adjacentPhraseQuery struct {
	exactPhrase
	field string
	boost float64
}

func (q *adjacentPhraseQuery) Searcher(ctx context.Context, reader index.IndexReader, _ mapping.IndexMapping, options search.SearcherOptions) (search.Searcher, error) {
	positionSearchers, err := q.positionSearchers(ctx, reader, options)
	if err != nil {
		return nil, err
	}
	conjunctionOptions := options
	conjunctionOptions.IncludeTermVectors = true
	conjunction, err := searcher.NewConjunctionSearcher(ctx, reader, positionSearchers, conjunctionOptions)
	if err != nil {
		closeSearchers(positionSearchers)
		return nil, err
	}
	// The matcher is built for the first candidate document and reused, so a
	// searcher that never reaches one costs nothing to prepare.
	var matcher *phraseMatcher
	var buffer []search.Location
	return searcher.NewFilteringSearcher(ctx, conjunction, func(_ *search.SearchContext, d *search.DocumentMatch) bool {
		if matcher == nil {
			matcher = newPhraseMatcher(q.exactPhrase)
		}
		buffer = d.Complete(buffer)
		locations := d.Locations
		d.Locations = nil
		for field, tlm := range locations {
			d.FieldTermLocations = appendPhraseLocations(d.FieldTermLocations, field, matcher, tlm)
		}
		return len(d.FieldTermLocations) > 0
	}), nil
}

// lastWordTerms returns the terms word stands for as the last word of a
// phrase in field: the first limit indexed terms that start with it, in
// dictionary order. A word that starts no indexed term stands for itself,
// which matches nothing.
func lastWordTerms(ctx context.Context, reader index.IndexReader, field, word string, limit int) ([]string, error) {
	dict, err := reader.FieldDictPrefix(field, []byte(word))
	if err != nil {
		return nil, err
	}
	terms, err := expandPrefix(ctx, dict, limit)
	if closeErr := dict.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	if len(terms) == 0 {
		return []string{word}, nil
	}
	return terms, nil
}

// expandPrefix reads at most limit terms from a prefix dictionary, in its
// order, so a prefix's cost never grows with the size of the dictionary.
func expandPrefix(ctx context.Context, dict index.FieldDict, limit int) ([]string, error) {
	var terms []string
	for len(terms) < limit {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry, err := dict.Next()
		if err != nil {
			return nil, err
		}
		if entry == nil {
			break
		}
		terms = append(terms, entry.Term)
	}
	return terms, nil
}

// positionSearchers keeps one searcher, and so one scorer, per phrase
// position, as Bleve's multi-phrase searcher does. Only the first searcher of
// each distinct term reads term vectors; a duplicate would report the same
// locations again.
func (q *adjacentPhraseQuery) positionSearchers(ctx context.Context, reader index.IndexReader, options search.SearcherOptions) ([]search.Searcher, error) {
	seen := make(map[string]bool, len(q.terms)+len(q.last))
	termSearcher := func(term string) (search.Searcher, error) {
		termOptions := options
		termOptions.IncludeTermVectors = !seen[term]
		seen[term] = true
		return searcher.NewTermSearcher(ctx, reader, term, q.field, q.boost, termOptions)
	}
	searchers := make([]search.Searcher, 0, len(q.terms))
	for _, term := range q.terms[:len(q.terms)-1] {
		ts, err := termSearcher(term)
		if err != nil {
			closeSearchers(searchers)
			return nil, err
		}
		searchers = append(searchers, ts)
	}
	last, err := lastPositionSearcher(ctx, reader, q.last, termSearcher, options)
	if err != nil {
		closeSearchers(searchers)
		return nil, err
	}
	return append(searchers, last), nil
}

// lastPositionSearcher matches any of terms: one term searcher alone, or
// their disjunction, which is what Bleve's multi-phrase searcher builds.
func lastPositionSearcher(ctx context.Context, reader index.IndexReader, terms []string, termSearcher func(string) (search.Searcher, error), options search.SearcherOptions) (search.Searcher, error) {
	if len(terms) == 1 {
		return termSearcher(terms[0])
	}
	alternatives := make([]search.Searcher, 0, len(terms))
	for _, term := range terms {
		ts, err := termSearcher(term)
		if err != nil {
			closeSearchers(alternatives)
			return nil, err
		}
		alternatives = append(alternatives, ts)
	}
	disjunctionOptions := options
	disjunctionOptions.IncludeTermVectors = true
	disjunction, err := searcher.NewDisjunctionSearcher(ctx, reader, alternatives, 1, disjunctionOptions)
	if err != nil {
		closeSearchers(alternatives)
		return nil, err
	}
	return disjunction, nil
}

func closeSearchers(searchers []search.Searcher) {
	for _, s := range searchers {
		_ = s.Close()
	}
}

// appendPhraseLocations appends each location that belongs to an occurrence
// of the matcher's phrase once, even where occurrences overlap.
func appendPhraseLocations(out []search.FieldTermLocation, field string, m *phraseMatcher, tlm search.TermLocationMap) []search.FieldTermLocation {
	tokens, ends := m.ends(tlm)
	next := 0
	for _, end := range ends {
		for i := max(next, end-m.length+1); i <= end; i++ {
			out = append(out, search.FieldTermLocation{Field: field, Term: tokens[i].name, Location: *tokens[i].loc})
		}
		next = end + 1
	}
	return out
}

// phraseToken is one location of a phrase term. lead is the id of the
// distinct earlier phrase word the term equals, or -1; last reports whether
// the term is in the last word's expansion. array is the location's arrayKey.
type phraseToken struct {
	loc   *search.Location
	array string
	lead  int
	last  bool
	name  string
}

// phraseMatcher is an exactPhrase prepared once for matching against the term
// locations of many documents. lead is the words before the last as distinct
// word ids, ids maps each of those words to its id, fail is lead's
// Knuth-Morris-Pratt failure table and expansion is the set of terms the last
// word stands for.
type phraseMatcher struct {
	length    int
	ids       map[string]int
	lead      []int
	fail      []int
	expansion map[string]bool
}

func newPhraseMatcher(phrase exactPhrase) *phraseMatcher {
	words := phrase.terms[:len(phrase.terms)-1]
	m := &phraseMatcher{
		length:    len(phrase.terms),
		ids:       make(map[string]int, len(words)),
		lead:      make([]int, len(words)),
		expansion: make(map[string]bool, len(phrase.last)),
	}
	for i, word := range words {
		id, ok := m.ids[word]
		if !ok {
			id = len(m.ids)
			m.ids[word] = id
		}
		m.lead[i] = id
	}
	m.fail = failureTable(m.lead)
	for _, term := range phrase.last {
		m.expansion[term] = true
	}
	return m
}

// phraseEnds finds every occurrence of phrase at consecutive positions of one
// array element, overlapping occurrences included: the words before the last
// as whole terms, in order, then any term of the last word's expansion. It
// returns the locations of the phrase's terms in position order and, for each
// occurrence, the index of its last token; occurrence i spans
// tokens[end-len(phrase.terms)+1..end]. The query and the snippet share it
// and the expansion, so the snippet marks exactly the occurrences the query
// matched.
func phraseEnds(phrase exactPhrase, tlm search.TermLocationMap) ([]phraseToken, []int) {
	return newPhraseMatcher(phrase).ends(tlm)
}

// ends is phraseEnds for the matcher's phrase.
func (m *phraseMatcher) ends(tlm search.TermLocationMap) ([]phraseToken, []int) {
	tokens := m.tokens(tlm)
	var ends []int
	matched := 0
	for i, token := range tokens {
		if i > 0 && !follows(tokens[i-1], token) {
			matched = 0
		}
		if token.last && matched == len(m.lead) {
			ends = append(ends, i)
		}
		matched = m.advance(matched, token.lead)
	}
	return tokens, ends
}

// advance extends a Knuth-Morris-Pratt match of matched words of lead by the
// word id, falling back past a complete match so occurrences may overlap.
func (m *phraseMatcher) advance(matched, id int) int {
	if len(m.lead) == 0 {
		return 0
	}
	for matched > 0 && (matched == len(m.lead) || m.lead[matched] != id) {
		matched = m.fail[matched-1]
	}
	if m.lead[matched] == id {
		matched++
	}
	return matched
}

// tokens returns the sorted locations of every term that is an earlier
// phrase word or in the last word's expansion.
func (m *phraseMatcher) tokens(tlm search.TermLocationMap) []phraseToken {
	var tokens []phraseToken
	for term, locations := range tlm {
		id, isLead := m.ids[term]
		isLast := m.expansion[term]
		if !isLead && !isLast {
			continue
		}
		if !isLead {
			id = -1
		}
		for _, loc := range locations {
			tokens = append(tokens, phraseToken{loc: loc, array: arrayKey(loc.ArrayPositions), lead: id, last: isLast, name: term})
		}
	}
	sort.Slice(tokens, func(a, b int) bool {
		if tokens[a].array != tokens[b].array {
			return tokens[a].array < tokens[b].array
		}
		return tokens[a].loc.Pos < tokens[b].loc.Pos
	})
	return tokens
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

package search

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"unicode"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/analysis"
	"github.com/blevesearch/bleve/v2/registry"
	"github.com/blevesearch/bleve/v2/search/query"
)

// MaxQueryBytes is the largest query, in bytes, that a search accepts.
// Repetition is clamped, but every distinct term still adds a searcher per
// field, so only a size cap bounds a query's cost.
const MaxQueryBytes = 16384

// ErrQueryTooLong rejects a query longer than MaxQueryBytes. A query is
// rejected rather than truncated because truncation can split a quoted phrase.
var ErrQueryTooLong = fmt.Errorf("query exceeds the %d-byte limit", MaxQueryBytes)

// ValidateQuery returns the context's error when ctx is done, or
// ErrQueryTooLong when raw is longer than MaxQueryBytes, else reports
// whether raw is blank: it has nothing to search for. A query is blank when it
// is empty or whitespace, or it holds quotes and neither its exact phrases nor
// the text around them has a letter or digit. A quote-free query is blank only
// when it is empty or whitespace, and the match-all query "*" is never blank.
// Search and LabelledSearch treat a blank query like an empty one.
func ValidateQuery(ctx context.Context, raw string) (blank bool, err error) {
	parsed, err := validateAndParseQuery(ctx, raw)
	if err != nil {
		return false, err
	}
	return parsed.blank(), nil
}

// validateAndParseQuery checks the context and the query's size, then parses
// the query once.
func validateAndParseQuery(ctx context.Context, raw string) (parsedQuery, error) {
	if err := ctx.Err(); err != nil {
		return parsedQuery{}, err
	}
	if len(raw) > MaxQueryBytes {
		return parsedQuery{}, ErrQueryTooLong
	}
	return parseQuery(raw), nil
}

// parsedQuery is a query string split into its exact phrases and the unquoted
// text around them. Every search parses its query once and derives the blank
// check, the Bleve query and the snippet phrases from this value.
type parsedQuery struct {
	phrases []string
	text    string
	// terms holds the exact-field terms of each distinct phrase, and
	// phraseTerms the index into terms of each phrase.
	terms       [][]string
	phraseTerms []int
}

// "*" is not blank.
func (p parsedQuery) blank() bool {
	return len(p.phrases) == 0 && strings.TrimSpace(p.text) == ""
}

// maxRepeatedClauses bounds the clauses a query keeps per distinct analysed
// term in each field, and per identical exact phrase. Every clause costs a
// searcher over the term's postings, so without a bound a query's cost grows
// with its repetitions rather than with its distinct content.
const maxRepeatedClauses = 8

// maxQueryPrefixExpansion bounds the terms the last words of a query's exact
// phrases expand to in one field, all phrase clauses together. Every expanded
// term costs a searcher over its postings in each clause, so a per-phrase
// bound alone lets a long query of many phrases multiply its cost by
// maxPrefixExpansion. A query of up to maxRepeatedClauses phrase clauses
// keeps the full per-phrase bound.
const maxQueryPrefixExpansion = maxRepeatedClauses * maxPrefixExpansion

// prefixExpansionLimit is the number of terms each last word of a query with
// clauses phrase clauses expands to at most: an equal share of
// maxQueryPrefixExpansion, no more than maxPrefixExpansion and at least one,
// so every phrase can still match its first term in dictionary order.
func prefixExpansionLimit(clauses int) int {
	return min(maxPrefixExpansion, max(1, maxQueryPrefixExpansion/max(clauses, 1)))
}

// searchableAnalyzerName is the analyzer of every searchable field. Unquoted
// query text is analysed with it once and shared by the fields' clauses.
const searchableAnalyzerName = "en"

var searchableAnalyzer = sync.OnceValue(func() analysis.Analyzer {
	analyzer, err := registry.NewCache().AnalyzerNamed(searchableAnalyzerName)
	if err != nil {
		panic(err)
	}
	return analyzer
})

func isQuote(r rune) bool {
	return r == '"' || r == '“' || r == '”'
}

// parseQuery extracts double-quoted exact phrases. Straight and curly quotes
// pair with each other in any combination. It never fails: an unpaired
// trailing quote is dropped and the text after it stays unquoted, and a
// phrase without a letter or digit is dropped. A quote-free query is returned
// as its text byte for byte, so it builds the query it built before exact
// phrases existed. A query with quotes but no word left is reduced to the
// empty query.
func parseQuery(queryStr string) parsedQuery {
	if !strings.ContainsFunc(queryStr, isQuote) {
		return parsedQuery{text: queryStr}
	}
	parsed := splitQuotes(queryStr)
	if len(parsed.phrases) == 0 && !hasWord(parsed.text) {
		return parsedQuery{}
	}
	parsed.terms, parsed.phraseTerms = distinctPhraseTerms(parsed.phrases)
	return parsed
}

func splitQuotes(queryStr string) parsedQuery {
	pairedQuotes := strings.Count(queryStr, `"`) + strings.Count(queryStr, "“") + strings.Count(queryStr, "”")
	pairedQuotes -= pairedQuotes % 2

	var parsed parsedQuery
	var text []string
	var segment strings.Builder
	flush := func(inside bool) {
		if inside && hasWord(segment.String()) {
			parsed.phrases = append(parsed.phrases, segment.String())
		} else if !inside {
			text = append(text, segment.String())
		}
		segment.Reset()
	}

	inside := false
	seen := 0
	for _, r := range queryStr {
		if !isQuote(r) {
			segment.WriteRune(r)
			continue
		}
		seen++
		if seen > pairedQuotes {
			segment.WriteRune(' ')
			continue
		}
		flush(inside)
		inside = !inside
	}
	flush(inside)
	parsed.text = strings.Join(text, " ")
	return parsed
}

func distinctPhraseTerms(phrases []string) ([][]string, []int) {
	terms := make([][]string, 0, len(phrases))
	indexes := make([]int, 0, len(phrases))
	seen := make(map[string]int, len(phrases))
	for _, phrase := range phrases {
		words := exactTerms(phrase)
		// A word separator cannot occur inside an exact term, so the joined
		// terms identify the phrase.
		key := strings.Join(words, " ")
		index, ok := seen[key]
		if !ok {
			index = len(terms)
			seen[key] = index
			terms = append(terms, words)
		}
		indexes = append(indexes, index)
	}
	return terms, indexes
}

func hasWord(s string) bool {
	return strings.IndexFunc(s, isWordRune) >= 0
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

// phraseExpansions holds, for each boosted exact field, one exactPhrase per
// distinct phrase of a parsed query, in the order of parsedQuery.terms. The
// query and the snippets share it, so both apply the same expansion.
type phraseExpansions map[string][]exactPhrase

// expandPhrases expands the last word of each distinct phrase in every
// boosted exact field (see lastWordTerms), sharing maxQueryPrefixExpansion
// among the query's phrase clauses. It reads the index the search then runs
// on; the caller holds the service's read lock, so the index cannot change in
// between.
func (s *Service) expandPhrases(ctx context.Context, parsed parsedQuery) (phraseExpansions, error) {
	if len(parsed.terms) == 0 {
		return nil, nil
	}
	advanced, err := s.index.Advanced()
	if err != nil {
		return nil, err
	}
	reader, err := advanced.Reader()
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()

	limit := prefixExpansionLimit(len(keptPhraseClauses(parsed)))
	expansions := make(phraseExpansions, len(exactFields))
	for _, f := range s.boostedFields() {
		field := exactFields[f.name]
		phrases := make([]exactPhrase, 0, len(parsed.terms))
		for _, terms := range parsed.terms {
			last, err := lastWordTerms(ctx, reader, field, terms[len(terms)-1], limit)
			if err != nil {
				return nil, err
			}
			phrases = append(phrases, exactPhrase{terms: terms, last: last})
		}
		expansions[field] = phrases
	}
	return expansions, nil
}

// parsedTextQuery matches the parsed query across the boosted fields, or every
// chunk for "*". Every exact phrase is required; unquoted text only ranks the
// chunks that contain them all. expansions comes from expandPhrases.
func (s *Service) parsedTextQuery(parsed parsedQuery, expansions phraseExpansions) query.Query {
	if len(parsed.phrases) == 0 {
		if parsed.text == "*" {
			return bleve.NewMatchAllQuery()
		}
		return bleve.NewDisjunctionQuery(s.boostedFieldQueries(parsed.text)...)
	}

	phraseQuery := bleve.NewBooleanQuery()
	phraseQuery.AddMust(s.requiredPhraseQueries(parsed, expansions)...)
	if strings.TrimSpace(parsed.text) != "" {
		phraseQuery.AddShould(bleve.NewDisjunctionQuery(s.boostedFieldQueries(parsed.text)...))
	}
	return phraseQuery
}

// keptPhraseClauses returns the index into parsed.terms of each phrase clause
// a query keeps, in query order: every phrase, but at most
// maxRepeatedClauses per identical phrase.
func keptPhraseClauses(parsed parsedQuery) []int {
	kept := make([]int, len(parsed.terms))
	clauses := make([]int, 0, min(len(parsed.phraseTerms), len(parsed.terms)*maxRepeatedClauses))
	for _, index := range parsed.phraseTerms {
		if kept[index] == maxRepeatedClauses {
			continue
		}
		kept[index]++
		clauses = append(clauses, index)
	}
	return clauses
}

// requiredPhraseQueries returns one clause per kept phrase clause (see
// keptPhraseClauses). A repeated phrase contributes one clause per kept
// repetition, because each clause adds to the score, but the repetitions
// share one built clause.
func (s *Service) requiredPhraseQueries(parsed parsedQuery, expansions phraseExpansions) []query.Query {
	clauses := make([]query.Query, 0, len(parsed.terms))
	for i := range parsed.terms {
		clauses = append(clauses, bleve.NewDisjunctionQuery(s.boostedPhraseQueries(expansions, i)...))
	}
	kept := keptPhraseClauses(parsed)
	required := make([]query.Query, 0, len(kept))
	for _, index := range kept {
		required = append(required, clauses[index])
	}
	return required
}

// boostedPhraseQueries builds one clause for distinct phrase i per exact field
// whose searchable counterpart carries a positive boost (see
// boostedFieldQueries).
func (s *Service) boostedPhraseQueries(expansions phraseExpansions, i int) []query.Query {
	queries := make([]query.Query, 0, len(exactFields))
	for _, f := range s.boostedFields() {
		field := exactFields[f.name]
		queries = append(queries, &adjacentPhraseQuery{exactPhrase: expansions[field][i], field: field, boost: f.boost})
	}
	return queries
}

// boostedFieldQueries builds one clause per field carrying a positive boost.
// Bleve's boost only scales a matching clause's score contribution — it does not
// stop the clause from matching — so a field configured at boost 0 is omitted
// entirely rather than included with a score of zero (see boostedFields).
func (s *Service) boostedFieldQueries(queryStr string) []query.Query {
	terms := clampedSearchableTerms(queryStr)
	fields := s.boostedFields()
	queries := make([]query.Query, 0, len(fields))
	for _, f := range fields {
		queries = append(queries, fieldTermsQuery(terms, f))
	}
	return queries
}

// fieldTermsQuery is the query a Bleve MatchQuery with the default OR operator
// expands to for already analysed terms, boosts included: any other shape
// changes the scores.
func fieldTermsQuery(terms []string, f boostedField) query.Query {
	if len(terms) == 0 {
		return bleve.NewMatchNoneQuery()
	}
	clauses := make([]query.Query, 0, len(terms))
	for _, term := range terms {
		clause := bleve.NewTermQuery(term)
		clause.SetField(f.name)
		clause.SetBoost(f.boost)
		clauses = append(clauses, clause)
	}
	fieldQuery := bleve.NewDisjunctionQuery(clauses...)
	fieldQuery.SetMin(1)
	fieldQuery.SetBoost(f.boost)
	return fieldQuery
}

// clampedSearchableTerms analyses unquoted text as the searchable fields do,
// one term per token in order, keeping the first maxRepeatedClauses
// occurrences of each distinct term. Repetitions are clamped rather than
// dropped or folded into a boost: the clause count feeds Bleve's coord factor,
// so either would change the ranking of ordinary queries.
func clampedSearchableTerms(text string) []string {
	tokens := searchableAnalyzer().Analyze([]byte(text))
	terms := make([]string, 0, len(tokens))
	kept := make(map[string]int, len(tokens))
	for _, token := range tokens {
		term := string(token.Term)
		if kept[term] == maxRepeatedClauses {
			continue
		}
		kept[term]++
		terms = append(terms, term)
	}
	return terms
}

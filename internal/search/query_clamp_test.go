package search

import (
	"context"
	"strings"
	"testing"

	"github.com/blevesearch/bleve/v2"
	bleveQuery "github.com/blevesearch/bleve/v2/search/query"
	"github.com/stretchr/testify/require"
)

// clampK is the contract value from #295: a query keeps at most this many
// clauses per distinct analysed term per field, and at most this many required
// clauses per identical exact phrase. It is restated here, not read from
// production, so that changing the bound fails the contract.
const clampK = 8

// realisticParagraph is the shape of a pasted paragraph: stop words, stemming
// variants and a few repeated terms, none more than clampK times.
const realisticParagraph = "When the access token expires the client must refresh the token before " +
	"calling the API again. Token rotation replaces the refresh token on every use, so a stolen " +
	"token stops working once the client rotates it. Configure the rotation interval in the " +
	"authentication settings and check the rate limiting quotas when requests start failing."

func repeated(unit string, n int) string {
	return strings.TrimSpace(strings.Repeat(unit+" ", n))
}

type scoredHit struct {
	ID    string
	Score float64
}

func scoredHits(results []SearchResult) []scoredHit {
	hits := make([]scoredHit, 0, len(results))
	for _, result := range results {
		hits = append(hits, scoredHit{ID: result.ChunkID, Score: result.Score})
	}
	return hits
}

// matchQueryReference builds the query Service.Search built before the clamp:
// one MatchQuery per boosted field over the unquoted text, and one required
// clause per exact phrase, repetitions included. It is the "current
// implementation" the parity criterion of #295 compares against, so it is
// assembled here from Bleve's constructors and must not call the production
// query builders.
func matchQueryReference(t *testing.T, service *Service, queryStr string) bleveQuery.Query {
	t.Helper()
	parsed := parseQuery(queryStr)
	fields := service.boostedFields()

	matches := make([]bleveQuery.Query, 0, len(fields))
	for _, f := range fields {
		match := bleve.NewMatchQuery(parsed.text)
		match.SetField(f.name)
		match.SetBoost(f.boost)
		matches = append(matches, match)
	}
	if len(parsed.phrases) == 0 {
		return bleve.NewDisjunctionQuery(matches...)
	}

	reference := bleve.NewBooleanQuery()
	limit := prefixExpansionLimit(len(parsed.phrases))
	for _, phrase := range parsed.phrases {
		terms := exactTerms(phrase)
		clauses := make([]bleveQuery.Query, 0, len(fields))
		for _, f := range fields {
			field := exactFields[f.name]
			last := lastWordExpansion(t, bleveIndexOf(t, service), field, terms, limit)
			clauses = append(clauses, &adjacentPhraseQuery{exactPhrase: exactPhrase{terms: terms, last: last}, field: field, boost: f.boost})
		}
		reference.AddMust(bleve.NewDisjunctionQuery(clauses...))
	}
	if strings.TrimSpace(parsed.text) != "" {
		reference.AddShould(bleve.NewDisjunctionQuery(matches...))
	}
	return reference
}

func referenceHits(t *testing.T, service *Service, queryStr string, limit int) []scoredHit {
	t.Helper()
	request := bleve.NewSearchRequest(matchQueryReference(t, service, queryStr))
	request.Size = limit
	request.SortBy(rankedSortOrder)
	result, err := service.index.SearchInContext(context.Background(), request)
	require.NoError(t, err)

	hits := make([]scoredHit, 0, len(result.Hits))
	for _, hit := range result.Hits {
		hits = append(hits, scoredHit{ID: hit.ID, Score: hit.Score})
	}
	return hits
}

// TestSearch_QueryWithinClampMatchesMatchQuery is the parity criterion of
// #295: a query in which no analysed term and no exact phrase occurs more than
// clampK times returns the same chunks with bit-identical scores as the
// MatchQuery-built query.
func TestSearch_QueryWithinClampMatchesMatchQuery(t *testing.T) {
	service := goldenService(t, zeroConfigCorpus, curatedCorpus)

	cases := []struct {
		name  string
		query string
		// empty marks a query expected to retrieve nothing; every other case
		// must retrieve, so parity is never satisfied by two empty results.
		empty bool
	}{
		{name: "single word", query: "authentication"},
		{name: "natural question", query: "how do i configure the search index"},
		{name: "two words", query: "token rotation"},
		{name: "path words", query: "content directory layout"},
		{name: "realistic paragraph", query: realisticParagraph},
		{name: "term repeated twice", query: "token token rotation"},
		{name: "term repeated clampK times", query: repeated("token", clampK)},
		{name: "term repeated clampK times among others", query: "rotation " + repeated("token", clampK) + " authentication"},
		{name: "interleaved repetitions", query: repeated("token rotation", clampK)},
		{name: "stemming variants of one term", query: "token tokens Token TOKENS rotate rotation rotating"},
		{name: "stop words only", query: "the of and", empty: true},
		{name: "no match", query: "zzzunmatchedzzz", empty: true},
		{name: "han", query: "搜索 token 搜索"},
		{name: "exact phrase", query: `"token rotation"`},
		{name: "exact phrase with unquoted text", query: `"token rotation" authentication token`},
		{name: "exact phrase repeated twice", query: `"token" "token" rotation`},
		{name: "exact phrase repeated clampK times", query: repeated(`"token"`, clampK)},
		{name: "exact phrase and term both repeated clampK times", query: repeated(`"token" token`, clampK)},
		{name: "two distinct phrases", query: `"token" "authentication" settings`},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			results, err := service.Search(context.Background(), tt.query, goldenCandidates)
			require.NoError(t, err)

			want := referenceHits(t, service, tt.query, goldenCandidates)
			if tt.empty {
				require.Empty(t, want, "the reference query retrieved chunks; the case is mislabelled")
			} else {
				require.NotEmpty(t, want, "the reference query retrieved nothing; the case compares two empty results")
			}
			require.Equal(t, want, scoredHits(results))
		})
	}
}

// TestSearch_RepetitionBeyondClampScoresLikeClamp pins the clamp at the public
// surface: repetitions of one analysed term, or of one exact phrase, past
// clampK contribute nothing, so the query returns the chunks and scores of the
// same query with exactly clampK repetitions.
func TestSearch_RepetitionBeyondClampScoresLikeClamp(t *testing.T) {
	service := goldenService(t, zeroConfigCorpus, curatedCorpus)

	cases := []struct {
		name    string
		query   string
		clamped string
	}{
		{
			name:    "term one past the clamp",
			query:   repeated("token", clampK+1),
			clamped: repeated("token", clampK),
		},
		{
			name:    "term far past the clamp",
			query:   repeated("token", 2700),
			clamped: repeated("token", clampK),
		},
		{
			name:    "term past the clamp after another term",
			query:   "rotation " + repeated("token", 100),
			clamped: "rotation " + repeated("token", clampK),
		},
		{
			name:    "repetitions count per analysed term, not per spelling",
			query:   repeated("tokens", 5) + " " + repeated("Token", 5),
			clamped: repeated("token", clampK),
		},
		{
			name:    "phrase one past the clamp",
			query:   repeated(`"token"`, clampK+1),
			clamped: repeated(`"token"`, clampK),
		},
		{
			name:    "phrase far past the clamp",
			query:   repeated(`"token"`, 2000),
			clamped: repeated(`"token"`, clampK),
		},
		{
			name:    "identical phrases in different case and quotes",
			query:   repeated(`"Token Rotation"`, 5) + " " + repeated(`“token rotation”`, 5),
			clamped: repeated(`"token rotation"`, clampK),
		},
		{
			name:    "phrase and unquoted term both past the clamp",
			query:   repeated(`"token"`, 20) + " " + repeated("rotation", 20),
			clamped: repeated(`"token"`, clampK) + " " + repeated("rotation", clampK),
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			want, err := service.Search(context.Background(), tt.clamped, goldenCandidates)
			require.NoError(t, err)
			require.NotEmpty(t, want, "the clamped query retrieved nothing; the case compares two empty results")

			got, err := service.Search(context.Background(), tt.query, goldenCandidates)
			require.NoError(t, err)
			require.Equal(t, scoredHits(want), scoredHits(got))
		})
	}
}

// searcherLeaf identifies the leaf searchers Bleve builds for one clause: the
// field searched, and the analysed term or the exact phrase searched for.
type searcherLeaf struct {
	field  string
	phrase bool
	text   string
}

// searcherLeaves counts the leaf searchers Bleve builds for q, by field and by
// term or phrase. A MatchQuery counts one per analysed token, because that is
// what Bleve expands it to at search time. An unknown query type fails the
// test rather than being counted as free: teach this function its cost.
func searcherLeaves(t *testing.T, q bleveQuery.Query, leaves map[searcherLeaf]int) {
	t.Helper()
	switch q := q.(type) {
	case nil, *bleveQuery.MatchNoneQuery:
	case *bleveQuery.BooleanQuery:
		searcherLeaves(t, q.Must, leaves)
		searcherLeaves(t, q.Should, leaves)
		searcherLeaves(t, q.MustNot, leaves)
	case *bleveQuery.DisjunctionQuery:
		for _, disjunct := range q.Disjuncts {
			searcherLeaves(t, disjunct, leaves)
		}
	case *bleveQuery.ConjunctionQuery:
		for _, conjunct := range q.Conjuncts {
			searcherLeaves(t, conjunct, leaves)
		}
	case *bleveQuery.MatchQuery:
		for _, term := range analysedTerms(t, q.FieldVal, q.Match) {
			leaves[searcherLeaf{field: q.FieldVal, text: term}]++
		}
	case *bleveQuery.TermQuery:
		leaves[searcherLeaf{field: q.FieldVal, text: q.Term}]++
	case *adjacentPhraseQuery:
		leaves[searcherLeaf{field: q.field, phrase: true, text: strings.Join(q.terms, " ")}]++
	default:
		t.Fatalf("searcherLeaves does not know the cost of %T", q)
	}
}

// analysedTerms analyses text the way a MatchQuery on field does.
func analysedTerms(t *testing.T, field, text string) []string {
	t.Helper()
	indexMapping := buildMapping()
	analyzer := indexMapping.AnalyzerNamed(indexMapping.AnalyzerNameForPath(field))
	require.NotNil(t, analyzer, "no analyzer for field %s", field)

	tokens := analyzer.Analyze([]byte(text))
	terms := make([]string, 0, len(tokens))
	for _, token := range tokens {
		terms = append(terms, string(token.Term))
	}
	return terms
}

// clampedLeaves is the contract for parsed: each boosted field keeps one
// clause per analysed token of the unquoted text, at most clampK per distinct
// term, and each boosted field's exact counterpart keeps one clause per exact
// phrase, at most clampK per identical phrase.
func clampedLeaves(t *testing.T, fields []boostedField, parsed parsedQuery) map[searcherLeaf]int {
	t.Helper()
	leaves := map[searcherLeaf]int{}
	keep := func(leaf searcherLeaf) {
		if leaves[leaf] < clampK {
			leaves[leaf]++
		}
	}
	for _, f := range fields {
		for _, term := range analysedTerms(t, f.name, parsed.text) {
			keep(searcherLeaf{field: f.name, text: term})
		}
		for _, phrase := range parsed.phrases {
			keep(searcherLeaf{field: exactFields[f.name], phrase: true, text: strings.Join(exactTerms(phrase), " ")})
		}
	}
	return leaves
}

// TestParsedTextQuery_BoundsSearchersPerDistinctTermAndPhrase asserts the work
// a query costs, not its wall time: the leaf searchers in the built query,
// counted per field and per term or phrase, so that over-building one field or
// term cannot be offset by under-building another. Each field keeps one clause
// per analysed token up to clampK per distinct term, and the query keeps one
// required clause (one searcher per boosted field) per exact phrase up to
// clampK per identical phrase. Fewer clauses than that would change scores;
// more is the unbounded cost of #295.
func TestParsedTextQuery_BoundsSearchersPerDistinctTermAndPhrase(t *testing.T) {
	// Phrases are expanded from an index, so the query needs one.
	service := phraseService(t, testSettings(), phraseChunk("doc", "Access token rotation."))
	fields := service.boostedFields()
	require.Len(t, fields, 5)

	cases := []struct {
		name  string
		query string
		// termClauses and phraseClauses are the clauses each field keeps,
		// stated by hand so the expectation does not rest on the analyzers
		// alone. termClauses is left zero where stop words and stemming make
		// a hand count unreliable.
		termClauses   int
		phraseClauses int
	}{
		{name: "ordinary query", query: "how do i configure the search index"},
		{name: "realistic paragraph", query: realisticParagraph},
		{name: "term repeated below the clamp", query: repeated("token", 3), termClauses: 3},
		{name: "term repeated clampK times", query: repeated("token", clampK), termClauses: clampK},
		{name: "term one past the clamp", query: repeated("token", clampK+1), termClauses: clampK},
		{name: "term repeated 2,700 times", query: repeated("token", 2700), termClauses: clampK},
		{name: "two terms repeated past the clamp", query: repeated("token rotation", 500), termClauses: 2 * clampK},
		{name: "one term past the clamp and one below it", query: repeated("token", 9) + " " + repeated("rotation", 7), termClauses: clampK + 7},
		{name: "repeated term among distinct words", query: distinctWords(20) + " " + repeated("token", 500), termClauses: 20 + clampK},
		{name: "spellings of one analysed term", query: repeated("token Tokens TOKEN", 100), termClauses: clampK},
		{name: "six repeated han ideographs", query: strings.Repeat("搜索引擎文档", 500)},
		{name: "phrase repeated below the clamp", query: repeated(`"token"`, 3), phraseClauses: 3},
		{name: "phrase repeated clampK times", query: repeated(`"token"`, clampK), phraseClauses: clampK},
		{name: "phrase one past the clamp", query: repeated(`"token"`, clampK+1), phraseClauses: clampK},
		{name: "phrase repeated 2,000 times", query: repeated(`"token"`, 2000), phraseClauses: clampK},
		{name: "two phrases repeated past the clamp", query: repeated(`"token" "access token"`, 300), phraseClauses: 2 * clampK},
		{name: "one phrase past the clamp and one below it", query: repeated(`"token"`, 9) + " " + repeated(`"access token"`, 7), phraseClauses: clampK + 7},
		{name: "spellings of one phrase", query: repeated(`"Token Rotation" “token rotation”`, 100), phraseClauses: clampK},
		{name: "repeated phrase and repeated term", query: repeated(`"token" rotation`, 400), termClauses: clampK, phraseClauses: clampK},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseQuery(tt.query)

			want := clampedLeaves(t, fields, parsed)
			require.NotEmpty(t, want, "the case builds no clause")
			for _, f := range fields {
				terms, phrases := 0, 0
				for leaf, count := range want {
					switch leaf.field {
					case f.name:
						terms += count
					case exactFields[f.name]:
						phrases += count
					}
				}
				if tt.termClauses > 0 {
					require.Equal(t, tt.termClauses, terms, "expected term clauses of field %s", f.name)
				}
				require.Equal(t, tt.phraseClauses, phrases, "expected phrase clauses of field %s", f.name)
			}

			got := map[searcherLeaf]int{}
			searcherLeaves(t, service.textQuery(tt.query), got)
			require.Equal(t, want, got)
		})
	}
}

// TestRequiredPhraseQueries_KeepsAtMostClampPerIdenticalPhrase pins the
// required-clause count directly, through keptPhraseClauses, from which
// requiredPhraseQueries builds one clause each: each clause adds to the score
// and runs its own adjacency scan, so an identical phrase keeps its
// repetitions up to clampK and no more.
func TestRequiredPhraseQueries_KeepsAtMostClampPerIdenticalPhrase(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  int
	}{
		{"single phrase", `"token"`, 1},
		{"phrase repeated below the clamp", repeated(`"token"`, clampK-1), clampK - 1},
		{"phrase repeated clampK times", repeated(`"token"`, clampK), clampK},
		{"phrase one past the clamp", repeated(`"token"`, clampK+1), clampK},
		{"phrase repeated 2,000 times", repeated(`"token"`, 2000), clampK},
		{"distinct phrases are clamped separately", repeated(`"token"`, 20) + " " + repeated(`"rotation"`, 3), clampK + 3},
		{"many distinct phrases are all kept", `"a1" "a2" "a3" "a4" "a5" "a6" "a7" "a8" "a9" "a10"`, 10},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, len(keptPhraseClauses(parseQuery(tt.query))))
		})
	}
}

// The repetitive queries of #295 beside a short query, over the benchmark
// corpus. The acceptance criterion is that the three cost about the same; it
// is read off this benchmark, never asserted. The issue's figures are for a
// 15k-chunk corpus:
//
//	go test ./internal/search/ -run '^$' -bench 'BenchmarkSearch_RepetitiveQuery' -corpus-dup=375
func BenchmarkSearch_RepetitiveQuery(b *testing.B) {
	corpus := benchCorpus(b, *benchCorpusDir, *benchCorpusDup)
	service := phraseBenchService(b, corpus...)

	queries := []struct {
		name  string
		query string
	}{
		{"short query", "token rotation"},
		{"token x 2700", repeated("token", 2700)},
		{"quoted token x 2000", repeated(`"token"`, 2000)},
	}

	for _, q := range queries {
		b.Run(q.name, func(b *testing.B) {
			results, err := service.Search(context.Background(), q.query, 10)
			require.NoError(b, err)
			require.NotEmpty(b, results, "query retrieved nothing; it measures the empty-result path")

			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_, err := service.Search(context.Background(), q.query, 10)
				require.NoError(b, err)
			}
			b.StopTimer()

			// Reported after the loop: resetting the timer discards metrics
			// reported before it.
			b.ReportMetric(float64(len(corpus)), "chunks")
		})
	}
}

package search

import "testing"

// Golden cases for exact phrases. Unquoted queries are pinned by the other
// golden suites, which must keep passing unchanged.
func TestGolden_ExactPhraseRanking(t *testing.T) {
	corpus := []string{zeroConfigCorpus}
	queries := []goldenQuery{
		{
			name:    "a phrase in a path label retrieves the page",
			corpora: corpus,
			query:   `"rate limiting"`,
			rationale: "The quotas page carries the phrase only in its path label rate-limiting; punctuation separates words inside a phrase. " +
				"The troubleshooting section mentions an append rate but never the phrase, so it must not be retrieved at all.",
			top:    "acdc://docs/rate-limiting/quotas",
			absent: []string{"acdc://docs/troubleshooting#queries-are-slow"},
		},
		{
			name:    "a phrase is not stemmed",
			corpora: corpus,
			query:   `"bearer tokens"`,
			rationale: "Only the Bearer tokens heading writes the plural phrase. The README and the 401 section write 'bearer token', " +
				"which an unquoted query stems to the same terms and an exact phrase must not.",
			top:    "acdc://docs/authentication#bearer-tokens",
			absent: []string{"acdc://README", "acdc://docs/troubleshooting#requests-fail-with-401"},
		},
		{
			name:    "an unquoted word does not retrieve chunks without the phrase",
			corpora: corpus,
			query:   `"helm chart" readiness`,
			rationale: "The phrase is required, so the Readiness section, which the unquoted word alone would retrieve, must not appear. " +
				"The Helm chart section carries the phrase in its heading and its body.",
			within: map[string]int{"acdc://docs/deployment/kubernetes#helm-chart": 2},
			absent: []string{
				"acdc://docs/deployment/kubernetes#readiness",
				"acdc://docs/deployment/kubernetes#rolling-updates",
				"acdc://docs/deployment/docker",
			},
		},
	}

	for _, query := range queries {
		t.Run(query.name, query.run)
	}
}

package search

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// queryByteLimit is the contract value from #295, restated here rather than
// read from production so that changing the limit fails the contract.
const queryByteLimit = 16384

// cjkQueryOfSize returns prefix followed by Han characters and ASCII padding,
// exactly size bytes long.
func cjkQueryOfSize(t *testing.T, prefix string, size int) string {
	t.Helper()
	const han = "検"
	fill := size - len(prefix)
	query := prefix + strings.Repeat(han, fill/len(han)) + strings.Repeat("x", fill%len(han))
	require.Len(t, query, size)
	return query
}

func oversizedQueries(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		"distinct words": distinctWords(4000)[:queryByteLimit+1],
		"CJK":            cjkQueryOfSize(t, "docker ", queryByteLimit+1),
		"whitespace":     strings.Repeat(" ", queryByteLimit+1),
		"quotes only":    strings.Repeat(`""`, queryByteLimit/2) + `"`,
	}
}

func requireQueryTooLong(t *testing.T, err error) {
	t.Helper()
	require.ErrorIs(t, err, ErrQueryTooLong)
	require.ErrorContains(t, err, "16384")
	require.ErrorContains(t, err, "byte")
}

func TestSearch_QueryOverSizeLimitIsRejected(t *testing.T) {
	service := labelService(t)
	ctx := context.Background()

	for name, query := range oversizedQueries(t) {
		t.Run(name, func(t *testing.T) {
			results, err := service.Search(ctx, query, 10)
			requireQueryTooLong(t, err)
			require.Nil(t, results)

			for _, labels := range [][]string{nil, {"guides"}} {
				labelledPage, err := service.LabelledSearch(ctx, query, labels, 10)
				labelled := labelledPage.Hits
				requireQueryTooLong(t, err)
				require.Nil(t, labelled, "labels %v", labels)
			}
		})
	}
}

func TestSearch_CJKQueryAtSizeLimitIsAccepted(t *testing.T) {
	service := labelService(t)
	ctx := context.Background()
	query := cjkQueryOfSize(t, "docker ", queryByteLimit)

	results, err := service.Search(ctx, query, 10)
	require.NoError(t, err)
	require.NotEmpty(t, results, "the query is searched, not truncated to nothing")

	labelledPage, err := service.LabelledSearch(ctx, query, nil, 10)
	labelled := labelledPage.Hits
	require.NoError(t, err)
	require.NotEmpty(t, labelled)

	blank, err := ValidateQuery(ctx, query)
	require.NoError(t, err)
	require.False(t, blank)
}

func TestValidateQuery_RejectsOversizedQueryBeforeParsing(t *testing.T) {
	for name, query := range oversizedQueries(t) {
		t.Run(name, func(t *testing.T) {
			blank, err := ValidateQuery(context.Background(), query)
			requireQueryTooLong(t, err)
			require.False(t, blank, "an oversized query is rejected even when parsing would find it blank")
		})
	}
}

func TestSearch_RejectsOversizedQueryBeforeAnalysis(t *testing.T) {
	// Without an index, a search returns no results without analysing its
	// query, so an error here can only come from the validation entry.
	service := NewService(testSettings())
	defer service.Close()
	query := oversizedQueries(t)["distinct words"]

	_, err := service.Search(context.Background(), query, 10)
	requireQueryTooLong(t, err)
	_, err = service.LabelledSearch(context.Background(), query, []string{"guides"}, 10)
	requireQueryTooLong(t, err)
}

func TestValidateAndParseQuery_RejectsOversizedQueryWithoutAllocating(t *testing.T) {
	// Parsing quoted phrases allocates, so any parsing or analysis before the
	// size check shows up as allocations.
	query := strings.Repeat(`"token rotation" `, queryByteLimit/len(`"token rotation" `)+1)
	require.Greater(t, len(query), queryByteLimit)
	ctx := context.Background()

	var err error
	allocs := testing.AllocsPerRun(10, func() {
		_, err = validateAndParseQuery(ctx, query)
	})
	requireQueryTooLong(t, err)
	require.Zero(t, allocs, "an oversized query is rejected before it is parsed")
}

func TestValidateQuery_ChecksContextBeforeSize(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := ValidateQuery(cancelled, oversizedQueries(t)["distinct words"])
	require.ErrorIs(t, err, context.Canceled)
}

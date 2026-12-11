package search

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// validatedBlank returns ValidateQuery's blankness for a query it accepts.
func validatedBlank(t *testing.T, query string) bool {
	t.Helper()
	blank, err := ValidateQuery(context.Background(), query)
	require.NoError(t, err, "query %q", query)
	return blank
}

func TestValidateQuery_NothingSearchableIsBlank(t *testing.T) {
	cases := []struct {
		query string
		blank bool
	}{
		{"", true},
		{"   ", true},
		{`""`, true},
		{`"   "`, true},
		{`"?!"`, true},
		{"\u201c\u201d", true},
		{`"" "-"`, true},
		{"*", false},
		{" * ", false},
		{"word", false},
		{`"exact phrase"`, false},
		{`"" word`, false},
	}
	for _, tc := range cases {
		require.Equal(t, tc.blank, validatedBlank(t, tc.query), "query %q", tc.query)
	}
}

func TestValidateQuery_ChecksContextBeforeParsing(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	long := distinctWords(1000)

	for name, query := range map[string]string{
		"long query":       long,
		"long single term": strings.Repeat("z", 5000),
		"blank":            "   ",
		"long blank":       strings.Repeat(" ", 5000),
	} {
		t.Run("cancelled "+name, func(t *testing.T) {
			blank, err := ValidateQuery(cancelled, query)

			require.ErrorIs(t, err, context.Canceled)
			require.False(t, blank, "a cancelled query is not reported as blank")
		})
	}
}

func TestValidateQuery_AcceptsLongQuery(t *testing.T) {
	require.False(t, validatedBlank(t, distinctWords(1000)))
	require.False(t, validatedBlank(t, strings.Repeat("z", 5000)))
	require.False(t, validatedBlank(t, `"`+distinctWords(1000)+`"`))
	require.True(t, validatedBlank(t, strings.Repeat(" ", 5000)))
}

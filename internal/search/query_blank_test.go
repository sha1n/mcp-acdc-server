package search

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsBlankQuery_NothingSearchable(t *testing.T) {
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
		require.Equal(t, tc.blank, IsBlankQuery(tc.query), "query %q", tc.query)
	}
}

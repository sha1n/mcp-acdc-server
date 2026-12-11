package integration

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// longQueryWords is 1,000 distinct four-letter words matching nothing in the
// exact-phrase fixture.
func longQueryWords() string {
	words := make([]string, 0, 1000)
	for i := range 1000 {
		words = append(words, fmt.Sprintf("q%c%c%c", 'a'+i/676, 'a'+i/26%26, 'a'+i%26))
	}
	return strings.Join(words, " ")
}

type longQueryCase struct {
	name  string
	query string
	want  []string
}

func longQueryCases() []longQueryCase {
	return []longQueryCase{
		{name: "1,000 distinct words", query: longQueryWords(), want: []string{}},
		{name: "1,000 distinct words with a hit", query: longQueryWords() + " apostrophes", want: []string{"acdc://reordered"}},
		{name: "5,000-byte single token", query: strings.Repeat("z", 5000), want: []string{}},
		{name: "1,700-byte single token", query: strings.Repeat("a", 1700), want: []string{}},
	}
}

func TestSearchTool_LongQueriesAreSearched(t *testing.T) {
	client := newExactPhraseClient(t)
	defer client.Close()
	ctx := context.Background()

	for _, tt := range longQueryCases() {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, mcpSearchSources(t, ctx, client, tt.query))
		})
	}
}

func TestWebUIAPI_LongQueriesAreSearched(t *testing.T) {
	baseURL := startExactPhraseWebUI(t)

	for _, tt := range longQueryCases() {
		t.Run(tt.name, func(t *testing.T) {
			resp := webUISearch(t, baseURL, url.Values{"q": {tt.query}})
			require.Equal(t, tt.want, distinctSorted(webUISources(resp)))
		})
	}
}

func TestSearchTool_MatchesStemsNotTypos(t *testing.T) {
	client := newExactPhraseClient(t)
	defer client.Close()
	ctx := context.Background()

	require.Equal(t, []string{}, mcpSearchSources(t, ctx, client, "apostophes"),
		"apostophes is one edit from apostrophes; matching is stemming-only, with no typo tolerance")
	require.Equal(t, []string{"acdc://reordered"}, mcpSearchSources(t, ctx, client, "apostrophe"),
		"apostrophe and apostrophes share a stem")
}

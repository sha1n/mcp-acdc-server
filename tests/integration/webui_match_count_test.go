package integration

import (
	"net/url"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/require"
)

// webUIMatchCountFixture holds more chunks matching "orbit" than the limits
// the tests ask for; every matching document is labelled "space".
func webUIMatchCountFixture() map[string]string {
	resources := map[string]string{}
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		resources[name+".md"] = "---\nname: Doc " + strings.ToUpper(name) + "\ndescription: Fixture\nkeywords:\n  - space\n---\n" +
			"# Doc\n\nThe orbit of body " + name + ".\n"
	}
	resources["other.md"] = "---\nname: Other\ndescription: Fixture\n---\n# Other\n\nNothing relevant here.\n"
	return resources
}

func TestWebUIAPI_TotalCountsAllMatchesBeyondTheLimit(t *testing.T) {
	baseURL, _ := testkit.StartSSE(t,
		&testkit.ContentDirOptions{Resources: webUIMatchCountFixture()},
		&testkit.FlagOptions{UIEnabled: true})

	all := webUISearch(t, baseURL, url.Values{"q": {"orbit"}, "limit": {"100"}})
	require.Greater(t, len(all.Results), 3, "fixture must match more chunks than the small limit")
	require.Equal(t, len(all.Results), all.Total, "with fewer matches than the limit, total equals the results")

	limited := webUISearch(t, baseURL, url.Values{"q": {"orbit"}, "limit": {"3"}})
	require.Len(t, limited.Results, 3)
	require.Equal(t, len(all.Results), limited.Total, "total counts every match, not only the returned results")

	labelled := webUISearch(t, baseURL, url.Values{"q": {"orbit"}, "label": {"space"}, "limit": {"2"}})
	require.Len(t, labelled.Results, 2)
	require.Equal(t, len(all.Results), labelled.Total, "a label filter that keeps every match keeps the total")
}

func TestWebUIAPI_TotalForLabelOnlySearch(t *testing.T) {
	baseURL, _ := testkit.StartSSE(t,
		&testkit.ContentDirOptions{Resources: webUIMatchCountFixture()},
		&testkit.FlagOptions{UIEnabled: true})

	all := webUISearch(t, baseURL, url.Values{"label": {"space"}, "limit": {"100"}})
	require.NotEmpty(t, all.Results)
	require.Equal(t, len(all.Results), all.Total)

	limited := webUISearch(t, baseURL, url.Values{"label": {"space"}, "limit": {"1"}})
	require.Len(t, limited.Results, 1)
	require.Equal(t, len(all.Results), limited.Total, "total counts every chunk carrying the label")
}

func TestWebUIAPI_TotalIsZeroForIdleSearch(t *testing.T) {
	baseURL, _ := testkit.StartSSE(t,
		&testkit.ContentDirOptions{Resources: webUIMatchCountFixture()},
		&testkit.FlagOptions{UIEnabled: true})

	resp := webUISearch(t, baseURL, url.Values{"limit": {"1"}})
	require.Empty(t, resp.Results)
	require.Zero(t, resp.Total)
}

// The phrase filter drops candidates the underlying term query matched, so
// the total must count only true phrase matches, not those candidates.
func TestWebUIAPI_TotalCountsOnlyExactPhraseMatches(t *testing.T) {
	t.Run("exact phrase", func(t *testing.T) {
		baseURL := startExactPhraseWebUI(t)

		resp := webUISearch(t, baseURL, url.Values{"q": {`"double quotes"`}, "limit": {"1"}})
		require.Len(t, resp.Results, 1)
		require.Equal(t, len(exactPhraseMatches), resp.Total)

		withLabel := webUISearch(t, baseURL, url.Values{"q": {`"double quotes"`}, "label": {"phrasebook"}, "limit": {"1"}})
		require.Equal(t, 1, withLabel.Total)
	})

	t.Run("last word is a prefix", func(t *testing.T) {
		baseURL, _ := testkit.StartSSE(t,
			&testkit.ContentDirOptions{Resources: prefixPhraseFixture()},
			&testkit.FlagOptions{UIEnabled: true})

		resp := webUISearch(t, baseURL, url.Values{"q": {`"environment variable"`}, "limit": {"1"}})
		require.Len(t, resp.Results, 1)
		require.Equal(t, 2, resp.Total, "only acdc://plural and acdc://singular hold the phrase")

		single := webUISearch(t, baseURL, url.Values{"q": {`"var"`}, "limit": {"1"}})
		require.Len(t, single.Results, 1)
		require.Equal(t, 5, single.Total)
	})
}

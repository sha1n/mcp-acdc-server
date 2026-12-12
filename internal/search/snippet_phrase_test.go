package search

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSearch_SnippetMarksExactPhraseAsOneSpan(t *testing.T) {
	tests := []struct {
		name    string
		content string
		query   string
		want    []string
	}{
		{name: "two words", content: "Prefer double quotes in prose.", query: `"double quotes"`, want: []string{"double quotes"}},
		{name: "case kept as written", content: "Prefer Double Quotes in prose.", query: `"double quotes"`, want: []string{"Double Quotes"}},
		{name: "dot kept as written", content: "Install node.js first.", query: `"node js"`, want: []string{"node.js"}},
		{name: "dash kept as written", content: "Install node-js first.", query: `"node.js"`, want: []string{"node-js"}},
		{name: "colon kept as written", content: "Setup: install the binary.", query: `"setup install"`, want: []string{"Setup: install"}},
		{name: "single word", content: "Quotes matter here.", query: `"quotes"`, want: []string{"Quotes"}},
		{
			name: "two phrases", content: "Use double quotes to find the exact phrase.",
			query: `"double quotes" "exact phrase"`, want: []string{"double quotes", "exact phrase"},
		},
		{name: "every occurrence", content: "Double quotes here, double quotes there.", query: `"double quotes"`, want: []string{"Double quotes", "double quotes"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := phraseService(t, testSettings(), phraseChunk("doc", tt.content))

			results, err := service.Search(context.Background(), tt.query, 10)
			require.NoError(t, err)
			require.Len(t, results, 1)
			spans := results[0].Snippet
			requireCanonicalSpans(t, spans)
			require.Equal(t, tt.want, spanTexts(spans, true), "snippet %q", joinedSpans(spans))
		})
	}
}

// The unquoted word recurs densely far from the only phrase occurrence; the
// snippet must still show the phrase.
func TestSearch_SnippetCentresOnExactPhrase(t *testing.T) {
	content := strings.Repeat("Quotes, quotes and more quotes. ", 12) +
		strings.Repeat("Filler prose without the words. ", 12) +
		"Here are double quotes at last." +
		strings.Repeat(" Trailing prose follows.", 12)
	service := phraseService(t, testSettings(), phraseChunk("doc", content))

	results, err := service.Search(context.Background(), `"double quotes" quotes`, 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
	spans := results[0].Snippet
	requireCanonicalSpans(t, spans)
	requirePlainSnippetLine(t, spans)
	require.Contains(t, spanTexts(spans, true), "double quotes", "snippet %q", joinedSpans(spans))
}

func TestLabelledSearch_SnippetMarksExactPhraseAsOneSpan(t *testing.T) {
	chunk := phraseChunk("doc", "Install node.js first, then node and js.")
	chunk.Keywords = []string{"guide"}
	service := phraseService(t, testSettings(), chunk)

	for _, labels := range [][]string{nil, {"guide"}} {
		resultsPage, err := service.LabelledSearch(context.Background(), `"node js"`, labels, 10)
		results := resultsPage.Hits
		require.NoError(t, err)
		require.Len(t, results, 1)
		spans := results[0].Snippet
		requireCanonicalSpans(t, spans)
		require.Equal(t, []string{"node.js"}, spanTexts(spans, true), "snippet %q", joinedSpans(spans))
	}
}

func TestSearch_SnippetMarksPhraseAndUnquotedWordsSeparately(t *testing.T) {
	service := phraseService(t, testSettings(), phraseChunk("doc", "Use double quotes for ranking."))

	results, err := service.Search(context.Background(), `"double quotes" ranking`, 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
	spans := results[0].Snippet
	requireCanonicalSpans(t, spans)
	require.Equal(t, []string{"double quotes", "ranking"}, spanTexts(spans, true), "snippet %q", joinedSpans(spans))
}

// An occurrence wider than the snippet window is still shown and marked as
// one span: the window grows to hold it.
func TestSearch_SnippetShowsExactPhraseWiderThanWindow(t *testing.T) {
	occurrence := "target" + strings.Repeat("-", 210) + "word"
	content := strings.Repeat("Preface prose without the phrase. ", 20) + "Then " + occurrence + " ends it."
	service := phraseService(t, testSettings(), phraseChunk("doc", content))

	results, err := service.Search(context.Background(), `"target word"`, 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
	spans := results[0].Snippet
	requireCanonicalSpans(t, spans)
	require.Equal(t, []string{occurrence}, spanTexts(spans, true), "snippet %q", joinedSpans(spans))
}

// The oversized-hit exception belongs to a required whole phrase only: the
// same 300-rune word unquoted is an ordinary hit, which keeps the 200-rune
// window and stays unmarked as it did before exact phrases.
func TestSearch_SnippetBoundsOversizedHitUnlessQuoted(t *testing.T) {
	word := strings.Repeat("a", 300)
	content := "introduction " + word + " end"

	t.Run("unquoted", func(t *testing.T) {
		service := snippetService(t, snippetChunk("one", "One", content))
		for name, spans := range map[string][]SnippetSpan{
			"search":          onlySearchSnippet(t, service, word),
			"labelled search": onlySnippet(t, service, word, nil),
		} {
			require.Equal(t, []SnippetSpan{{Text: "introduction…"}}, spans, "%s snippet %q", name, joinedSpans(spans))
		}
	})

	t.Run("quoted", func(t *testing.T) {
		service := snippetService(t, snippetChunk("one", "One", content))
		query := `"` + word + `"`
		for name, spans := range map[string][]SnippetSpan{
			"search":          onlySearchSnippet(t, service, query),
			"labelled search": onlySnippet(t, service, query, nil),
		} {
			requireCanonicalSpans(t, spans)
			require.Equal(t, []string{word}, spanTexts(spans, true), "%s snippet %q", name, joinedSpans(spans))
		}
	})
}

func onlySearchSnippet(t *testing.T, service *Service, query string) []SnippetSpan {
	t.Helper()
	results, err := service.Search(context.Background(), query, 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
	return results[0].Snippet
}

// Overlapping occurrences of a repeated phrase whose union is wider than the
// window still yield a marked snippet.
func TestSearch_SnippetMarksRepeatedOverlappingExactPhrase(t *testing.T) {
	content := strings.Repeat("Preface prose without the phrase. ", 20) + strings.TrimSpace(strings.Repeat("aa ", 150)) + "."
	service := phraseService(t, testSettings(), phraseChunk("doc", content))

	results, err := service.Search(context.Background(), `"aa aa"`, 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
	spans := results[0].Snippet
	requireCanonicalSpans(t, spans)
	marked := spanTexts(spans, true)
	require.NotEmpty(t, marked, "snippet %q", joinedSpans(spans))
	for _, text := range marked {
		require.Regexp(t, `^aa( aa)+$`, text, "each mark holds whole occurrences; snippet %q", joinedSpans(spans))
	}
}

// Rule 9 marks a phrase occurrence as one span even inside a prose URL, while
// an unquoted word's hit there stays unmarked (#270).
func TestSearch_SnippetMarksExactPhraseInsideProseURL(t *testing.T) {
	const url = "https://example.com/double-quotes"
	service := phraseService(t, testSettings(), phraseChunk("doc", "The guide lives at "+url+" today."))

	results, err := service.Search(context.Background(), "double quotes", 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
	spans := results[0].Snippet
	require.Empty(t, spanTexts(spans, true), "unquoted hits inside a URL stay unmarked; snippet %q", joinedSpans(spans))
	require.Contains(t, joinedSpans(spans), url)

	results, err = service.Search(context.Background(), `"double quotes"`, 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
	spans = results[0].Snippet
	requireCanonicalSpans(t, spans)
	require.Equal(t, []string{"double-quotes"}, spanTexts(spans, true), "snippet %q", joinedSpans(spans))
}

// The reserved characters U+FDD0 and U+FDD1 separate words; a phrase that
// crosses one is marked whole, the character kept as in the text.
func TestSearch_SnippetKeepsReservedCharactersInsideExactPhrase(t *testing.T) {
	for _, reserved := range []string{"\uFDD0", "\uFDD1"} {
		t.Run(fmt.Sprintf("U+%04X", []rune(reserved)[0]), func(t *testing.T) {
			service := phraseService(t, testSettings(), phraseChunk("doc", "Before α"+reserved+"β after."))

			results, err := service.Search(context.Background(), `"α β"`, 10)
			require.NoError(t, err)
			require.Len(t, results, 1)
			spans := results[0].Snippet
			requireCanonicalSpans(t, spans)
			require.Equal(t, []string{"α" + reserved + "β"}, spanTexts(spans, true))
			require.Equal(t, "Before <mark>α"+reserved+"β</mark> after.", markedSnippet(spans))
		})
	}
}

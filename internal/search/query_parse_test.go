package search

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The contract under test:
//
//	type parsedQuery struct {
//		phrases []string // exact phrases in query order, as written between the quotes
//		text    string   // the unquoted remainder, quote characters removed
//	}
//	func parseQuery(queryStr string) parsedQuery
//
// Whitespace inside a phrase and in the remainder is compared word by word, so
// the parser is free to keep or collapse it.
func TestParseQuery_Quotes(t *testing.T) {
	tests := []struct {
		name    string
		query   string
		phrases []string
		text    []string
	}{
		{name: "no quotes", query: "double quotes", text: []string{"double", "quotes"}},
		{name: "straight quotes", query: `"double quotes"`, phrases: []string{"double quotes"}},
		{name: "curly quotes", query: "“double quotes”", phrases: []string{"double quotes"}},
		{name: "curly and straight quotes pair", query: "“double quotes\"", phrases: []string{"double quotes"}},
		{
			name: "mixed quoted and unquoted", query: `look for "double quotes" and only them`,
			phrases: []string{"double quotes"}, text: []string{"look", "for", "and", "only", "them"},
		},
		{
			name: "several phrases", query: `"double quotes" between "exact phrase" words`,
			phrases: []string{"double quotes", "exact phrase"}, text: []string{"between", "words"},
		},
		{name: "adjacent phrases", query: `"double quotes""exact phrase"`, phrases: []string{"double quotes", "exact phrase"}},
		{name: "single quoted word", query: `"word"`, phrases: []string{"word"}},
		{name: "punctuation kept inside a phrase", query: `"node.js"`, phrases: []string{"node.js"}},
		{name: "unterminated quote is ignored", query: `foo "bar baz`, text: []string{"foo", "bar", "baz"}},
		{
			name: "stray quote after a phrase is ignored", query: `"double quotes" foo "bar`,
			phrases: []string{"double quotes"}, text: []string{"foo", "bar"},
		},
		{name: "empty quotes are ignored", query: `foo "" bar`, text: []string{"foo", "bar"}},
		{name: "whitespace-only quotes are ignored", query: `foo "   " bar`, text: []string{"foo", "bar"}},
		{name: "punctuation-only quotes are ignored", query: `foo "...!?" bar`, text: []string{"foo", "bar"}},
		{name: "only empty quotes", query: `""`},
		{name: "quoted star is punctuation", query: `"*"`},
		{name: "star untouched", query: "*", text: []string{"*"}},
		{
			name: "operators stay plain text", query: `+foo -bar OR baz AND field:qux (x)`,
			text: []string{"+foo", "-bar", "OR", "baz", "AND", "field:qux", "(x)"},
		},
		{name: "operators inside a phrase stay plain text", query: `"foo -bar OR baz"`, phrases: []string{"foo -bar OR baz"}},
		{name: "blank", query: "   "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parseQuery(tt.query)

			var phrases [][]string
			for _, phrase := range parsed.phrases {
				phrases = append(phrases, strings.Fields(phrase))
			}
			var want [][]string
			for _, phrase := range tt.phrases {
				want = append(want, strings.Fields(phrase))
			}
			require.Equal(t, want, phrases, "phrases of %q", tt.query)
			require.Equal(t, tt.text, nonEmptyFields(parsed.text), "unquoted text of %q", tt.query)
		})
	}
}

func nonEmptyFields(text string) []string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return nil
	}
	return fields
}

package search

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/analysis"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/blevesearch/bleve/v2/registry"
	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
)

// exactAnalyzerName analyzes the exact metadata fields and quoted phrases:
// words are runs of letters and digits under Unicode simple case folding,
// with no stop words and no stemming.
const exactAnalyzerName = "acdc_exact"

// exactContentAnalyzerName analyzes the exact content field like
// exactAnalyzerName, and also leaves a position gap at every boundaryMark,
// so that a phrase never crosses a block, table cell or table row.
const exactContentAnalyzerName = "acdc_exact_content"

// boundaryMark overwrites, byte for byte, each separator the plain-text
// projection inserted between blocks, cells and rows in the exact content
// text. Overwriting keeps every byte offset equal to the projection's, which
// the snippet code relies on.
const boundaryMark = 0

var exactFields = map[string]string{
	domain.FieldContent:     domain.FieldContentExact,
	domain.FieldSourceTitle: domain.FieldSourceTitleExact,
	domain.FieldHeadingPath: domain.FieldHeadingPathExact,
	domain.FieldKeywords:    domain.FieldKeywordsExact,
	domain.FieldPathLabels:  domain.FieldPathLabelsExact,
}

func init() {
	for name, tokenizer := range map[string]exactTokenizer{
		exactAnalyzerName:        {},
		exactContentAnalyzerName: {gapAtBoundaries: true},
	} {
		err := registry.RegisterAnalyzer(name, func(map[string]interface{}, *registry.Cache) (analysis.Analyzer, error) {
			return newExactAnalyzer(tokenizer), nil
		})
		if err != nil {
			panic(err)
		}
	}
}

func newExactAnalyzer(tokenizer exactTokenizer) *analysis.DefaultAnalyzer {
	return &analysis.DefaultAnalyzer{
		Tokenizer:    tokenizer,
		TokenFilters: []analysis.TokenFilter{caseFoldFilter{}},
	}
}

func exactTextMapping(name, analyzer string) *mapping.FieldMapping {
	fieldMapping := bleve.NewTextFieldMapping()
	fieldMapping.Name = name
	fieldMapping.Store = false
	fieldMapping.IncludeInAll = false
	fieldMapping.IncludeTermVectors = true
	fieldMapping.Analyzer = analyzer
	return fieldMapping
}

// exactContentText is the plain-text projection with its block, cell and row
// separators overwritten by boundaryMark. A boundaryMark byte in the text
// itself becomes a space: both separate words, and neither shifts an offset.
func exactContentText(projection content.PlainText) string {
	text := []byte(projection.Text)
	for i, b := range text {
		if b == boundaryMark {
			text[i] = ' '
		}
	}
	for _, boundary := range projection.Boundaries() {
		for i := boundary.Start; i < boundary.End; i++ {
			text[i] = boundaryMark
		}
	}
	return string(text)
}

// exactPathText is the source path without its extension. Unlike the path
// labels it keeps every path word, in order and with duplicates, so an exact
// phrase matches only words that are adjacent in the path. A chunk with no
// source path has only its path labels to offer.
func exactPathText(chunk domain.Chunk) string {
	if chunk.SourcePath == "" {
		return strings.Join(chunk.PathLabels, " ")
	}
	return strings.TrimSuffix(chunk.SourcePath, path.Ext(chunk.SourcePath))
}

// exactTerms splits a quoted phrase into the terms the exact analyzers index.
func exactTerms(phrase string) []string {
	tokens := newExactAnalyzer(exactTokenizer{}).Analyze([]byte(phrase))
	terms := make([]string, 0, len(tokens))
	for _, token := range tokens {
		terms = append(terms, string(token.Term))
	}
	return terms
}

// exactTokenizer emits every run of letters and digits as a token; every
// other rune separates words. With gapAtBoundaries, every boundaryMark byte
// also skips a position, so no phrase spans it.
type exactTokenizer struct {
	gapAtBoundaries bool
}

func (t exactTokenizer) Tokenize(input []byte) analysis.TokenStream {
	stream := make(analysis.TokenStream, 0)
	position := 1
	start := -1
	for i := 0; i < len(input); {
		r, size := utf8.DecodeRune(input[i:])
		if isWordRune(r) {
			if start < 0 {
				start = i
			}
			i += size
			continue
		}
		if start >= 0 {
			stream = append(stream, exactToken(input, start, i, position))
			position++
			start = -1
		}
		if t.gapAtBoundaries && input[i] == boundaryMark {
			position++
		}
		i += size
	}
	if start >= 0 {
		stream = append(stream, exactToken(input, start, len(input), position))
	}
	return stream
}

func exactToken(input []byte, start, end, position int) *analysis.Token {
	return &analysis.Token{
		Term:     input[start:end],
		Start:    start,
		End:      end,
		Position: position,
		Type:     analysis.AlphaNumeric,
	}
}

// caseFoldFilter replaces each term by a canonical member of its Unicode
// simple case folding orbit. Bleve's lowercase filter is not an equivalence:
// it rewrites a word-final capital sigma to ς, which then fails to match σ.
// Only Term changes; Start and End still address the original text.
type caseFoldFilter struct{}

func (caseFoldFilter) Filter(input analysis.TokenStream) analysis.TokenStream {
	for _, token := range input {
		token.Term = []byte(strings.Map(foldRune, string(token.Term)))
	}
	return input
}

// foldRune maps every rune of a simple case folding orbit to the orbit's
// smallest member. Lowercasing that member would merge distinct orbits:
// İ is an orbit of its own, yet lowercases to i.
func foldRune(r rune) rune {
	smallest := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		smallest = min(smallest, f)
	}
	return smallest
}

package search

import (
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/blevesearch/bleve/v2/search"
	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
)

// SnippetSpan is a run of raw, unescaped snippet text; Hit marks a query term match.
type SnippetSpan struct {
	Text string
	Hit  bool
}

// Reserved Unicode noncharacters, stripped from snippet text outside exact
// phrase occurrences, which keep them as projected.
const (
	hitStart = '﷐'
	hitEnd   = '﷑'

	snippetRunes = 200
	ellipsis     = "…"
)

// textRange is a byte range of a projection's text. A phrase range covers
// at least one whole exact-phrase occurrence.
type textRange struct {
	start, end int
	phrase     bool
}

// snippetSpans cuts the plain-text projection of a chunk's markdown around
// its densest run of content-field hits. The content field indexes that same
// projection, so its term locations are offsets into the projection's text and
// follow its analyzer (stemming, fuzziness) exactly. The exact content field
// indexes the same projection too; each occurrence of a whole phrase in it
// becomes one hit, including the punctuation between its words. Without hits
// it shows the start of the projection, or the title when the projection is
// blank.
func snippetSpans(locations search.FieldTermLocationMap, phrases [][]string, markdown, title string) []SnippetSpan {
	plain := content.ProjectPlainText(markdown)
	if strings.TrimSpace(plain.Text) == "" {
		return formatSnippet(content.PlainText{Text: title}, nil)
	}
	hits := append(
		phraseOccurrences(plain, locations[domain.FieldContentExact], phrases),
		disjointHits(plain, termHits(locations[domain.FieldContent]))...,
	)
	sortHits(hits)
	return formatSnippet(plain, hits)
}

type termPosition struct {
	term  string
	array string
	pos   uint64
}

func arrayKey(arrayPositions search.ArrayPositions) string {
	if len(arrayPositions) == 0 {
		return ""
	}
	var key []byte
	for _, position := range arrayPositions {
		key = strconv.AppendUint(key, position, 10)
		key = append(key, ',')
	}
	return string(key)
}

// phraseOccurrences returns the range of every occurrence of a whole phrase
// among the exact field's term locations: its words at consecutive positions
// of one field value. Occurrences may overlap, and unlike term hits they are
// kept inside a prose URL, since the phrase is marked wherever it occurs.
func phraseOccurrences(plain content.PlainText, terms search.TermLocationMap, phrases [][]string) []textRange {
	if len(phrases) == 0 {
		return nil
	}
	byPosition := make(map[termPosition]*search.Location)
	for term, locations := range terms {
		for _, location := range locations {
			byPosition[termPosition{term, arrayKey(location.ArrayPositions), location.Pos}] = location
		}
	}
	var occurrences []textRange
	for _, words := range phrases {
		for _, first := range terms[words[0]] {
			last := phraseEnd(byPosition, words, first)
			if last != nil && inText(plain, int(first.Start), int(last.End)) {
				occurrences = append(occurrences, textRange{start: int(first.Start), end: int(last.End), phrase: true})
			}
		}
	}
	return occurrences
}

// phraseEnd returns nil when the phrase's words do not follow first in order.
func phraseEnd(byPosition map[termPosition]*search.Location, words []string, first *search.Location) *search.Location {
	array := arrayKey(first.ArrayPositions)
	last := first
	for i, word := range words[1:] {
		last = byPosition[termPosition{word, array, first.Pos + uint64(i+1)}]
		if last == nil {
			return nil
		}
	}
	return last
}

func termHits(terms search.TermLocationMap) []textRange {
	var hits []textRange
	for _, locations := range terms {
		for _, location := range locations {
			hits = append(hits, textRange{start: int(location.Start), end: int(location.End)})
		}
	}
	return hits
}

// A range outside the projection's text is dropped rather than trusted.
func inText(plain content.PlainText, start, end int) bool {
	return start >= 0 && start < end && end <= len(plain.Text)
}

// sortHits orders hits by start, the longest first among hits sharing one.
func sortHits(hits []textRange) {
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].start != hits[j].start {
			return hits[i].start < hits[j].start
		}
		return hits[i].end > hits[j].end
	})
}

// disjointHits returns term hits as ordered, non-overlapping ranges of the
// projection; overlapping hits merge into one, since several query terms may
// match the same token. A hit inside a prose URL is dropped, so the snippet
// shows it unmarked.
func disjointHits(plain content.PlainText, hits []textRange) []textRange {
	valid := make([]textRange, 0, len(hits))
	for _, hit := range hits {
		if inText(plain, hit.start, hit.end) && !plain.OverlapsURL(hit.start, hit.end) {
			valid = append(valid, hit)
		}
	}
	sortHits(valid)
	return mergeOverlapping(valid)
}

// mergeOverlapping merges overlapping ranges of sorted hits into one; a range
// holding a phrase occurrence stays a phrase range.
func mergeOverlapping(hits []textRange) []textRange {
	merged := make([]textRange, 0, len(hits))
	for _, hit := range hits {
		last := len(merged) - 1
		if last < 0 || hit.start >= merged[last].end {
			merged = append(merged, hit)
			continue
		}
		merged[last].end = max(merged[last].end, hit.end)
		merged[last].phrase = merged[last].phrase || hit.phrase
	}
	return merged
}

// formatSnippet takes sorted hits, which may overlap. Whole hits are ranked
// before overlapping ones merge into the marked spans, so a phrase occurrence
// is never cut and overlapping occurrences each count.
func formatSnippet(plain content.PlainText, hits []textRange) []SnippetSpan {
	text := plain.Text
	first, count := densestHits(text, hits)
	hits = mergeOverlapping(hits[first : first+count])
	window := snippetWindow(text, hits)
	keep := textRange{}
	if len(hits) > 0 {
		keep = textRange{start: hits[0].start, end: hits[len(hits)-1].end}
	}
	excerpt := plain.Excerpt(window.start, window.end, keep.start, keep.end)

	spans := []SnippetSpan{}
	if excerpt.CutBefore {
		spans = appendSpan(spans, ellipsis, false)
	}
	curr := excerpt.Start
	for _, hit := range hits {
		spans = appendSpan(spans, stripReserved(text[curr:hit.start]), false)
		spans = appendSpan(spans, hitText(text, hit), true)
		curr = hit.end
	}
	spans = appendSpan(spans, stripReserved(text[curr:excerpt.End]), false)
	if excerpt.CutAfter {
		spans = appendSpan(spans, ellipsis, false)
	}
	return spans
}

// hitText keeps a phrase range exactly as projected, reserved characters
// included, since the phrase was matched across them.
func hitText(text string, hit textRange) string {
	if hit.phrase {
		return text[hit.start:hit.end]
	}
	return stripReserved(text[hit.start:hit.end])
}

// appendSpan drops empty text and coalesces text with the previous span when
// both share one mark state.
func appendSpan(spans []SnippetSpan, text string, hit bool) []SnippetSpan {
	switch {
	case text == "":
		return spans
	case len(spans) > 0 && spans[len(spans)-1].Hit == hit:
		spans[len(spans)-1].Text += text
		return spans
	default:
		return append(spans, SnippetSpan{Text: text, Hit: hit})
	}
}

// snippetWindow spans snippetRunes runes with the hits centred in it, or the
// start of the text without hits. Hits wider than that start the window; the
// excerpt then grows to hold them whole.
func snippetWindow(text string, hits []textRange) textRange {
	if len(hits) == 0 {
		return textRange{end: runesForward(text, 0, snippetRunes)}
	}
	first, last := hits[0], hits[len(hits)-1]
	slack := max(0, snippetRunes-utf8.RuneCountInString(text[first.start:last.end]))
	end := runesForward(text, runesBack(text, first.start, slack/2), snippetRunes)
	return textRange{start: runesBack(text, end, snippetRunes), end: end}
}

// densestHits returns the first index and length of the run of sorted hits
// that fits in one snippet with the most phrase hits, then the most hits,
// preferring the earliest. A run always holds its first hit, even one wider
// than a snippet.
func densestHits(text string, hits []textRange) (int, int) {
	best, bestCount, bestPhrases := 0, 0, -1
	for i := range hits {
		count, phrases := hitRun(text, hits[i:])
		if phrases > bestPhrases || (phrases == bestPhrases && count > bestCount) {
			best, bestCount, bestPhrases = i, count, phrases
		}
	}
	return best, bestCount
}

// hitRun returns how many hits from the first one fit in one snippet, and how
// many of them are phrase occurrences.
func hitRun(text string, hits []textRange) (int, int) {
	count, phrases, end := 0, 0, hits[0].end
	for _, hit := range hits {
		end = max(end, hit.end)
		if count > 0 && utf8.RuneCountInString(text[hits[0].start:end]) > snippetRunes {
			break
		}
		if hit.phrase {
			phrases++
		}
		count++
	}
	return count, phrases
}

func runesForward(text string, offset, runes int) int {
	for ; runes > 0 && offset < len(text); runes-- {
		_, size := utf8.DecodeRuneInString(text[offset:])
		offset += size
	}
	return offset
}

func runesBack(text string, offset, runes int) int {
	for ; runes > 0 && offset > 0; runes-- {
		_, size := utf8.DecodeLastRuneInString(text[:offset])
		offset -= size
	}
	return offset
}

func stripReserved(text string) string {
	return strings.Map(func(r rune) rune {
		if r == hitStart || r == hitEnd {
			return -1
		}
		return r
	}, text)
}

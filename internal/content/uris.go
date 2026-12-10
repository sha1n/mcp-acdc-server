package content

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// schemeURIs finds the scheme URIs (RFC 3986 scheme, then "://") in text
// outside the code ranges, so that URIs the GFM linkifier leaves unlinked —
// localhost URLs, custom schemes — still count as prose URIs. A URI ends at
// the first whitespace or "<", at the end of the autolink it starts in, or at
// the start of the next code range, whichever comes first; trailing sentence
// punctuation and unbalanced closing parentheses are then trimmed, as GFM
// trims a linkified URL.
func schemeURIs(text string, autolinks, code []span) []span {
	var uris []span
	for offset := 0; ; {
		i := strings.Index(text[offset:], "://")
		if i < 0 {
			return uris
		}
		marker := offset + i
		offset = marker + len("://")
		start := schemeStart(text, marker)
		if start == marker || containing(code, start) {
			continue
		}
		limit := min(boundEnd(autolinks, start, len(text)), nextStart(code, start, len(text)))
		if end := uriEnd(text, offset, limit); end > offset {
			uris = append(uris, span{start, end})
		}
	}
}

// schemeStart returns where the scheme ending at marker starts: the earliest
// letter of the run of scheme characters before it, or marker for none.
func schemeStart(text string, marker int) int {
	start := marker
	for start > 0 && isSchemeChar(text[start-1]) {
		start--
	}
	for start < marker && !isASCIILetter(text[start]) {
		start++
	}
	return start
}

func uriEnd(text string, from, limit int) int {
	end := from
	for end < limit {
		r, size := utf8.DecodeRuneInString(text[end:limit])
		if r == '<' || unicode.IsSpace(r) {
			break
		}
		end += size
	}
	for end > from {
		switch c := text[end-1]; {
		case strings.IndexByte("?!.,:*_~'\"", c) >= 0:
			end--
		case c == ')' && strings.Count(text[from:end], ")") > strings.Count(text[from:end], "("):
			end--
		default:
			return end
		}
	}
	return end
}

// containing reports whether offset falls inside one of the sorted spans.
func containing(spans []span, offset int) bool {
	return boundEnd(spans, offset, -1) >= 0
}

// boundEnd returns the end of the sorted span containing offset, or fallback.
func boundEnd(spans []span, offset, fallback int) int {
	i := sort.Search(len(spans), func(i int) bool { return spans[i].end > offset })
	if i < len(spans) && spans[i].start <= offset {
		return spans[i].end
	}
	return fallback
}

// nextStart returns the start of the first sorted span starting after offset,
// or fallback.
func nextStart(spans []span, offset, fallback int) int {
	i := sort.Search(len(spans), func(i int) bool { return spans[i].start > offset })
	if i < len(spans) {
		return spans[i].start
	}
	return fallback
}

func isSchemeChar(c byte) bool {
	return isASCIILetter(c) || c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'
}

func isASCIILetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// mergeSpans sorts spans and coalesces the overlapping ones, as OverlapsURL's
// binary search requires.
func mergeSpans(spans []span) []span {
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	merged := spans[:0]
	for _, s := range spans {
		if n := len(merged); n > 0 && s.start <= merged[n-1].end {
			merged[n-1].end = max(merged[n-1].end, s.end)
			continue
		}
		merged = append(merged, s)
	}
	return merged
}

package resources

import (
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

var codeAwareParser = goldmark.New(goldmark.WithExtensions(extension.GFM))

// byteRange is a half-open [start, stop) byte range of a document.
type byteRange struct {
	start, stop int
}

// rewriteLinkTargets replaces the destination of every markdownLinkRe link
// with resolve's result, copying every other byte verbatim. Matching runs on
// the original content, so prose output is identical to a code-unaware
// rewrite; image links and links whose destination overlaps code are kept.
func rewriteLinkTargets(content string, resolve func(target string) (string, bool)) string {
	if !strings.Contains(content, "](") {
		return content
	}
	matches := markdownLinkRe.FindAllStringSubmatchIndex(content, -1)
	if len(matches) == 0 {
		return content
	}
	ranges := codeRanges(content)

	var b strings.Builder
	b.Grow(len(content))
	prev := 0
	for _, m := range matches {
		// m[4]:m[5] is the destination (group 2), which the regex always captures.
		start, stop := m[4], m[5]
		if content[m[0]] == '!' || overlapsCode(ranges, start, stop) {
			continue
		}
		target, ok := resolve(content[start:stop])
		if !ok {
			continue
		}
		b.WriteString(content[prev:start])
		b.WriteString(target)
		prev = stop
	}
	b.WriteString(content[prev:])
	return b.String()
}

// overlapsCode reports whether [start, stop) intersects any of the ascending,
// disjoint ranges.
func overlapsCode(ranges []byteRange, start, stop int) bool {
	i := sort.Search(len(ranges), func(i int) bool { return ranges[i].stop > start })
	return i < len(ranges) && ranges[i].start < stop
}

// codeRanges returns the ascending, non-overlapping byte ranges of content
// that CommonMark (with GFM) parses as code: fenced and indented code blocks,
// including a fence's info string, and code span contents.
func codeRanges(content string) []byteRange {
	source := []byte(content)
	doc := codeAwareParser.Parser().Parse(text.NewReader(source))

	var ranges []byteRange
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.FencedCodeBlock:
			ranges = appendRange(ranges, fencedCodeRange(node))
			return ast.WalkSkipChildren, nil
		case *ast.CodeBlock:
			ranges = appendRange(ranges, linesRange(node.Lines()))
			return ast.WalkSkipChildren, nil
		case *ast.CodeSpan:
			ranges = appendRange(ranges, codeSpanRange(node))
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return ranges
}

func fencedCodeRange(node *ast.FencedCodeBlock) byteRange {
	r := linesRange(node.Lines())
	if node.Info == nil {
		return r
	}
	info := node.Info.Segment
	if r.stop <= r.start {
		return byteRange{start: info.Start, stop: info.Stop}
	}
	return byteRange{start: info.Start, stop: r.stop}
}

func linesRange(lines *text.Segments) byteRange {
	if lines.Len() == 0 {
		return byteRange{}
	}
	return byteRange{start: lines.At(0).Start, stop: lines.At(lines.Len() - 1).Stop}
}

func codeSpanRange(node *ast.CodeSpan) byteRange {
	first, okFirst := node.FirstChild().(*ast.Text)
	last, okLast := node.LastChild().(*ast.Text)
	if !okFirst || !okLast {
		return byteRange{}
	}
	return byteRange{start: first.Segment.Start, stop: last.Segment.Stop}
}

// appendRange drops empty ranges. Code nodes never nest and the walk visits
// them in document order, so the result stays ascending and disjoint.
func appendRange(ranges []byteRange, r byteRange) []byteRange {
	if r.stop <= r.start {
		return ranges
	}
	return append(ranges, r)
}

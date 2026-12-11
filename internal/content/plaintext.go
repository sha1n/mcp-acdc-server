package content

import (
	"bytes"
	"sort"
	"strings"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// PlainText is the readable text of a markdown document with its syntax
// removed.
type PlainText struct {
	Text       string
	separators []span
	boundaries []span
	urls       []span
}

// Boundary is a byte range of PlainText.Text holding a separator the
// projection inserted between two blocks, two table cells or two table rows.
type Boundary struct{ Start, End int }

// Boundaries returns, in text order, the separators the projection inserted
// between blocks, table cells and table rows. Characters an author typed are
// never a boundary, even where they read the same as a separator.
func (p PlainText) Boundaries() []Boundary {
	boundaries := make([]Boundary, len(p.boundaries))
	for i, boundary := range p.boundaries {
		boundaries[i] = Boundary{Start: boundary.start, End: boundary.end}
	}
	return boundaries
}

// ProjectPlainText removes markdown syntax: heading markers, emphasis,
// backticks, link destinations, code fences and table pipes. Backslash
// escapes and entity and character references outside code are decoded, as a
// reader sees them. Lines within a block are joined by a space, blocks by
// " — ", table cells by " · " and table rows by " / ". Raw inline HTML is kept
// verbatim as text.
func ProjectPlainText(markdown string) PlainText {
	source := []byte(markdown)
	projector := &plainTextProjector{source: source}
	root := markdownParser.Parser().Parse(text.NewReader(source))
	_ = ast.Walk(root, projector.visit)
	projected := projector.text.String()
	urls := mergeSpans(append(projector.urls, schemeURIs(projected, projector.urls, projector.code)...))
	return PlainText{Text: projected, separators: projector.separators, boundaries: projector.boundaries, urls: urls}
}

// OverlapsURL reports whether the non-empty Text byte range [start, end)
// overlaps a URI or email address written in prose: an autolink, a bare URL
// GFM links, or any other scheme URI such as acdc://guide. URIs in code are
// code text, not prose URIs.
func (p PlainText) OverlapsURL(start, end int) bool {
	if start >= end {
		return false
	}
	i := sort.Search(len(p.urls), func(i int) bool { return p.urls[i].end > start })
	return i < len(p.urls) && p.urls[i].start < end
}

type plainTextProjector struct {
	source     []byte
	text       strings.Builder
	separators []span
	boundaries []span
	urls       []span
	code       []span
	pending    separator
}

// separator values are ordered by strength: where several boundaries meet,
// the strongest one is written, once.
type separator int

const (
	noSeparator separator = iota
	spaceSeparator
	cellSeparator
	rowSeparator
	blockSeparator
)

var separatorText = [...]string{
	spaceSeparator: " ",
	cellSeparator:  " · ",
	rowSeparator:   " / ",
	blockSeparator: " — ",
}

func blockBoundary(node ast.Node) separator {
	switch node.Kind() {
	case extast.KindTableCell:
		return cellSeparator
	case extast.KindTableRow, extast.KindTableHeader:
		return rowSeparator
	}
	return blockSeparator
}

func (p *plainTextProjector) visit(node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	if node.Type() == ast.TypeBlock {
		p.separate(blockBoundary(node))
	}
	switch n := node.(type) {
	case *ast.CodeSpan:
		p.writeCodeText(codeSpanContent(p.source, n))
		return ast.WalkSkipChildren, nil
	case *ast.Text:
		p.writeText(n)
	case *ast.AutoLink:
		p.writeAutoLink(n)
	case *ast.RawHTML:
		for i := 0; i < n.Segments.Len(); i++ {
			p.writeSource(n.Segments.At(i))
		}
	case *ast.FencedCodeBlock, *ast.CodeBlock:
		p.writeCode(n.Lines())
	case *ast.HTMLBlock:
		p.writeLines(n.Lines())
		if n.HasClosure() {
			p.writeLine(n.ClosureLine)
		}
	}
	return ast.WalkContinue, nil
}

// writeText decodes escapes and references the way goldmark's renderer does.
func (p *plainTextProjector) writeText(n *ast.Text) {
	p.writeDecodedText(n.Segment)
	if n.SoftLineBreak() || n.HardLineBreak() {
		p.separate(spaceSeparator)
	}
}

// codeSpanContent returns a code span's content as CommonMark defines it:
// line endings become spaces, then one paired padding space is stripped
// unless the content is all spaces. goldmark's text segments are already
// trimmed, and not always as CommonMark trims them (it leaves the CR of a
// trailing CRLF), so the raw content is rebuilt from the source. The gaps
// between the opening delimiter, the segments and the closing delimiter hold
// the whitespace goldmark trimmed and, after a line ending, the indentation
// or container markers of the next line, which are not content.
func codeSpanContent(source []byte, n *ast.CodeSpan) []byte {
	pos := n.Pos()
	for pos < len(source) && source[pos] == '`' {
		pos++
	}
	var raw []byte
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		segment := c.(*ast.Text).Segment
		raw = append(raw, contentGap(raw, source[pos:segment.Start])...)
		raw = append(raw, segment.Value(source)...)
		pos = segment.Stop
	}
	end := pos
	for end < len(source) && source[end] != '`' {
		end++
	}
	raw = append(raw, contentGap(raw, source[pos:end])...)
	content := joinCodeSpanLines(raw)
	if len(content) > 1 && content[0] == ' ' && content[len(content)-1] == ' ' &&
		len(bytes.Trim(content, " ")) > 0 {
		content = content[1 : len(content)-1]
	}
	return content
}

// contentGap returns the part of gap that is content: none of it when raw
// ends a line, and only up to its first line ending otherwise.
func contentGap(raw, gap []byte) []byte {
	if bytes.HasSuffix(raw, []byte("\n")) {
		return nil
	}
	if i := bytes.IndexByte(gap, '\n'); i >= 0 {
		return gap[:i+1]
	}
	return gap
}

// joinCodeSpanLines turns each LF, CRLF or CR into one space.
func joinCodeSpanLines(raw []byte) []byte {
	content := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\r' && raw[i] != '\n' {
			content = append(content, raw[i])
			continue
		}
		if raw[i] == '\r' && i+1 < len(raw) && raw[i+1] == '\n' {
			i++
		}
		content = append(content, ' ')
	}
	return content
}

func (p *plainTextProjector) writeDecodedText(segment text.Segment) {
	verbatimStart := segment.Start
	for i := segment.Start; i < segment.Stop; {
		decoded, width := decodeReference(p.source[i:segment.Stop])
		if width == 0 {
			i++
			continue
		}
		p.writeSource(text.NewSegment(verbatimStart, i))
		p.write(decoded)
		i += width
		verbatimStart = i
	}
	p.writeSource(text.NewSegment(verbatimStart, segment.Stop))
}

// decodeReference decodes the backslash escape or entity or character
// reference value starts with, returning its source width, or 0 for none.
func decodeReference(value []byte) ([]byte, int) {
	if len(value) > 1 && value[0] == '\\' && util.IsPunct(value[1]) {
		return value[1:2], 2
	}
	width := referenceWidth(value)
	if width == 0 {
		return nil, 0
	}
	reference := value[:width]
	decoded := util.ResolveEntityNames(util.ResolveNumericReferences(reference))
	if bytes.Equal(decoded, reference) {
		return nil, 0
	}
	return decoded, width
}

// referenceWidth returns the width of the "&name;" or "&#digits;" shape
// value starts with, so that resolution sees exactly one reference.
func referenceWidth(value []byte) int {
	if len(value) == 0 || value[0] != '&' {
		return 0
	}
	for i := 1; i < len(value); i++ {
		switch c := value[i]; {
		case c == ';':
			return i + 1
		case c != '#' && !util.IsAlphaNumeric(c):
			return 0
		}
	}
	return 0
}

// writeAutoLink derives the label's offset from the node position, as goldmark
// exposes the label's segment only as bytes. That position is the label's
// first byte or the byte just before it: the "<" of an angle autolink, or the
// delimiter a GFM bare URL follows. The label is verbatim source text, never
// decoded, as CommonMark renders autolinks.
func (p *plainTextProjector) writeAutoLink(n *ast.AutoLink) {
	label := n.Label(p.source)
	start := n.Pos()
	if !bytes.HasPrefix(p.source[start:], label) {
		start++
	}
	p.writeSource(text.NewSegment(start, start+len(label)))
	if len(label) > 0 {
		end := p.text.Len()
		p.urls = append(p.urls, span{end - len(label), end})
	}
}

func (p *plainTextProjector) writeCode(lines *text.Segments) {
	for i := 0; i < lines.Len(); i++ {
		line := lines.At(i)
		p.writeCodeSource(line.TrimRightSpace(p.source))
		p.separate(spaceSeparator)
	}
}

// writeCodeSource writes code text and records its range, so that URIs in
// code are not taken for prose URIs.
func (p *plainTextProjector) writeCodeSource(segment text.Segment) {
	p.writeCodeText(p.source[segment.Start:segment.Stop])
}

func (p *plainTextProjector) writeCodeText(value []byte) {
	if len(value) > 0 {
		p.write(value)
		end := p.text.Len()
		p.code = append(p.code, span{end - len(value), end})
	}
}

func (p *plainTextProjector) writeLines(lines *text.Segments) {
	for i := 0; i < lines.Len(); i++ {
		p.writeLine(lines.At(i))
	}
}

func (p *plainTextProjector) writeLine(line text.Segment) {
	p.writeSource(line.TrimRightSpace(p.source))
	p.separate(spaceSeparator)
}

// writeSource ignores the segment's padding: those are spaces goldmark
// synthesises from tab expansion and not part of the source text.
func (p *plainTextProjector) writeSource(segment text.Segment) {
	if segment.Stop > segment.Start {
		p.write(p.source[segment.Start:segment.Stop])
	}
}

func (p *plainTextProjector) write(value []byte) {
	p.startWrite()
	p.text.Write(value)
}

func (p *plainTextProjector) startWrite() {
	if p.pending != noSeparator {
		start := p.text.Len()
		p.text.WriteString(separatorText[p.pending])
		inserted := span{start, p.text.Len()}
		p.separators = append(p.separators, inserted)
		if p.pending >= cellSeparator {
			p.boundaries = append(p.boundaries, inserted)
		}
		p.pending = noSeparator
	}
}

// separate defers the separator to the next write so the projection never
// starts or ends with one, and never repeats one around an empty block.
func (p *plainTextProjector) separate(boundary separator) {
	if p.text.Len() > 0 {
		p.pending = max(p.pending, boundary)
	}
}

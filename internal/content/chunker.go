package content

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/yuin/goldmark/ast"
)

const maxChunkRunes = 4000

type markdownBlock struct {
	start int
	stop  int
	line  int
	end   int
	kind  ast.NodeKind
}

type markdownSection struct {
	headings []string
	base     string
	blocks   []markdownBlock
}

// ChunkMarkdown divides parsed Markdown into stable, heading-aware chunks.
func ChunkMarkdown(source domain.SourceDocument, parsed *ParsedMarkdown) ([]domain.Chunk, error) {
	if parsed == nil {
		return nil, fmt.Errorf("parsed markdown is required")
	}
	if parsed.root == nil {
		return nil, fmt.Errorf("parsed markdown AST is required")
	}

	sections := []markdownSection{{base: preambleFragment}}
	current := 0
	fragments := newFragmentAllocator()
	var headingStack [6]string

	for node := parsed.root.FirstChild(); node != nil; node = node.NextSibling() {
		heading, isHeading := node.(*ast.Heading)
		if isHeading {
			level := heading.Level
			headingStack[level-1] = headingLabel(heading, parsed.Body)
			for index := level; index < len(headingStack); index++ {
				headingStack[index] = ""
			}

			if headingStack[level-1] == "" {
				continue
			}

			path := headingPath(headingStack)
			section := markdownSection{
				headings: path,
				base:     fragments.allocate(headingStack[level-1]),
			}
			section.blocks = append(section.blocks, sourceBlock(node, parsed.Body, parsed.BodyStartLine))
			sections = append(sections, section)
			current = len(sections) - 1
			continue
		}

		sections[current].blocks = append(sections[current].blocks, sourceBlock(node, parsed.Body, parsed.BodyStartLine))
	}

	var chunks []domain.Chunk
	for _, section := range sections {
		if !sectionHasContent(section) {
			continue
		}
		parts := splitSection(section, parsed.Body)
		for part, blocks := range parts {
			start := blocks[0].start
			stop := blocks[len(blocks)-1].stop
			fragment := section.base
			partCount := len(parts)
			if partCount > 1 {
				fragment = fmt.Sprintf("%s~%d", section.base, part+1)
			}

			chunks = append(chunks, domain.Chunk{
				ID:              source.ID + "#" + fragment,
				SourceID:        source.ID,
				SourceURI:       source.URI,
				ChunkURI:        source.URI + "#" + fragment,
				SourceTitle:     source.Name,
				SourcePath:      source.RelativePath,
				PathLabels:      append([]string(nil), source.PathLabels...),
				HeadingPath:     append([]string(nil), section.headings...),
				SectionFragment: section.base,
				Fragment:        fragment,
				Part:            part + 1,
				PartCount:       partCount,
				StartLine:       blocks[0].line,
				EndLine:         blocks[len(blocks)-1].end,
				Content:         string(parsed.Body[start:stop]),
				Keywords:        append([]string(nil), source.Keywords...),
			})
		}
	}

	return chunks, nil
}

func sectionHasContent(section markdownSection) bool {
	for _, block := range section.blocks {
		if block.kind != ast.KindHeading {
			return true
		}
	}
	return false
}

func headingPath(stack [6]string) []string {
	path := make([]string, 0, len(stack))
	for _, heading := range stack {
		if heading != "" {
			path = append(path, heading)
		}
	}
	return path
}

func splitSection(section markdownSection, source []byte) [][]markdownBlock {
	parts := make([][]markdownBlock, 0, 1)
	current := make([]markdownBlock, 0, len(section.blocks))
	for _, block := range section.blocks {
		start := block.start
		if len(current) > 0 {
			start = current[0].start
		}
		combinedRunes := utf8.RuneCount(source[start:block.stop])
		blockRunes := utf8.RuneCount(source[block.start:block.stop])
		if len(current) > 0 && combinedRunes > maxChunkRunes {
			keepHeadingWithOversizedBlock := blockRunes > maxChunkRunes && len(current) == 1 && current[0].kind == ast.KindHeading
			if !keepHeadingWithOversizedBlock {
				parts = append(parts, current)
				current = nil
			}
		}
		current = append(current, block)
	}
	if len(current) > 0 {
		parts = append(parts, current)
	}
	return parts
}

func sourceBlock(node ast.Node, source []byte, bodyStartLine int) markdownBlock {
	start, stop, ok := nodeSourceRange(node, source)
	if !ok {
		start = node.Pos()
		stop = start
	}

	start = lineStart(source, start)
	stop = lineStop(source, stop)
	if _, isHeading := node.(*ast.Heading); isHeading && !isATXHeadingLine(source, start) {
		stop = lineStop(source, stop)
	}

	return markdownBlock{
		start: start,
		stop:  stop,
		line:  sourceLine(source, start) + bodyStartLine - 1,
		end:   sourceLine(source, stop-1) + bodyStartLine - 1,
		kind:  node.Kind(),
	}
}

// openingFence returns the fence run (e.g. "````") that opens the line at
// offset, or nil if the line is not a fence.
func openingFence(source []byte, offset int) []byte {
	offset = skipFenceIndent(source, offset)
	end := offset
	for end < len(source) && (source[end] == '`' || source[end] == '~') && source[end] == source[offset] {
		end++
	}
	if end-offset < 3 {
		return nil
	}
	return source[offset:end]
}

// isClosingFence reports whether the line at offset closes a block opened by
// opener: the same fence character, at least as long, and nothing but
// whitespace after it.
func isClosingFence(source []byte, offset int, opener []byte) bool {
	if len(opener) == 0 || offset >= len(source) {
		return false
	}
	offset = skipFenceIndent(source, offset)
	count := 0
	for offset < len(source) && source[offset] == opener[0] {
		count++
		offset++
	}
	if count < len(opener) {
		return false
	}
	rest := source[offset:lineStop(source, offset)]
	return len(bytes.TrimSpace(rest)) == 0
}

// skipFenceIndent skips up to three leading spaces, the most a fence may have.
func skipFenceIndent(source []byte, offset int) int {
	for indent := 0; indent < 3 && offset < len(source) && source[offset] == ' '; indent++ {
		offset++
	}
	return offset
}

// fenceOpenerStart returns the start of a fenced block's opening line, or -1
// when the node has no position. The opener is located from the node itself,
// because a first body line that is a nested, shorter fence looks like an
// opener too.
func fenceOpenerStart(node *ast.FencedCodeBlock, source []byte) int {
	if pos := node.Pos(); pos >= 0 && pos < len(source) {
		return lineStart(source, pos)
	}
	return -1
}

// nodeSourceRange spans the node's segments. A fenced block's segments are its
// body lines only, so its opener and closing lines are added explicitly;
// otherwise a list or blockquote holding a fence would lose them.
func nodeSourceRange(node ast.Node, source []byte) (int, int, bool) {
	start, stop := 0, 0
	found := false
	visit := func(segmentStart, segmentStop int) {
		if segmentStart >= segmentStop {
			return
		}
		if !found || segmentStart < start {
			start = segmentStart
		}
		if !found || segmentStop > stop {
			stop = segmentStop
		}
		found = true
	}

	limit := len(source)
	if next := node.NextSibling(); next != nil && next.Pos() >= 0 {
		// Pos is past the next block's indentation; its line is the boundary.
		limit = lineStart(source, next.Pos())
	}
	_ = ast.Walk(node, func(descendant ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		visitNodeSegments(descendant, source, limit, visit)
		return ast.WalkContinue, nil
	})
	return start, stop, found
}

// visitNodeSegments visits the source ranges of node. limit is where the
// enclosing top-level block's next sibling starts; a fence closer is never
// looked for at or past it.
func visitNodeSegments(node ast.Node, source []byte, limit int, visit func(start, stop int)) {
	if fenced, ok := node.(*ast.FencedCodeBlock); ok {
		if opener := fenceOpenerStart(fenced, source); opener >= 0 {
			// The visited stop stays inside the last line, which callers
			// extend to its end.
			visit(opener, containedFenceStop(fenced, source, opener, limit)-1)
		}
		return
	}
	if node.Type() != ast.TypeInline {
		for index := 0; index < node.Lines().Len(); index++ {
			segment := node.Lines().At(index)
			visit(segment.Start, segment.Stop)
		}
	}
	if textNode, ok := node.(*ast.Text); ok {
		visit(textNode.Segment.Start, textNode.Segment.Stop)
	}
}

// containedFenceStop returns the end of a fenced block's last line: its own
// closing fence when the line after its body (or opener) is one, otherwise its
// last body line. Container prefixes ('>' and indentation) are skipped when
// matching the closer.
func containedFenceStop(node *ast.FencedCodeBlock, source []byte, opener, limit int) int {
	stop := lineStop(source, opener)
	if lines := node.Lines(); lines.Len() > 0 {
		stop = lineStop(source, lines.At(lines.Len()-1).Stop-1)
	}
	if stop >= limit {
		return stop
	}
	// Pos is the fence run itself, past any container prefix on the opener line.
	fence := openingFence(source, node.Pos())
	if isClosingFence(source, skipContainerPrefix(source, stop), fence) {
		return lineStop(source, stop)
	}
	return stop
}

// skipContainerPrefix skips the blockquote markers and indentation that open
// the line at offset.
func skipContainerPrefix(source []byte, offset int) int {
	for offset < len(source) && (source[offset] == ' ' || source[offset] == '\t' || source[offset] == '>') {
		offset++
	}
	return offset
}

func lineStart(source []byte, offset int) int {
	for offset > 0 && source[offset-1] != '\n' {
		offset--
	}
	return offset
}

func lineStop(source []byte, offset int) int {
	for offset < len(source) && source[offset] != '\n' {
		offset++
	}
	if offset < len(source) {
		offset++
	}
	return offset
}

func sourceLine(source []byte, offset int) int {
	return bytes.Count(source[:offset], []byte("\n")) + 1
}

func isATXHeadingLine(source []byte, offset int) bool {
	for offset < len(source) && source[offset] == ' ' {
		offset++
	}
	return offset < len(source) && source[offset] == '#'
}

func slugifyHeading(value string) string {
	var slug strings.Builder
	whitespace := false
	for _, character := range strings.ToLower(strings.TrimSpace(value)) {
		switch {
		case unicode.IsLetter(character), unicode.IsNumber(character):
			if whitespace && slug.Len() > 0 {
				slug.WriteByte('-')
			}
			slug.WriteRune(character)
			whitespace = false
		case character == '-', character == '_':
			if whitespace && slug.Len() > 0 {
				slug.WriteByte('-')
			}
			slug.WriteRune(character)
			whitespace = false
		case unicode.IsSpace(character):
			whitespace = slug.Len() > 0
		}
	}
	normalized := strings.Trim(slug.String(), "-_")
	if normalized == "" {
		return "section"
	}
	return normalized
}

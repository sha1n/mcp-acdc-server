package content

import (
	"regexp"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark/ast"
)

// chunkInvariantCorpus holds documents whose code structure has broken chunk
// boundaries before. Filler forces a split before the block that follows it;
// minChunks proves the split happened.
type chunkInvariantDoc struct {
	name      string
	doc       string
	minChunks int
}

func chunkInvariantCorpus() []chunkInvariantDoc {
	filler := strings.Repeat("a", 3950)
	tildeFiller := strings.Repeat("a", 3960)
	// A container after the filler ends the first part; the paragraph
	// after it forces the split.
	containerSplit := func(container string) string {
		return "# Big\n\n" + strings.Repeat("a", 3900) + "\n\n" + container + "\n" + strings.Repeat("b", 200) + "\n"
	}
	return []chunkInvariantDoc{
		{name: "adjacent fences at a forced split", doc: "# Big\n\n" + filler + "\n\n```sh\nA\n```\n```md\nSee [Code](code.md)\n```\n\nAfter.\n", minChunks: 2},
		{name: "adjacent fences without a split", doc: "# Small\n\n```sh\nA\n```\n```md\nSee [Code](code.md)\n```\n", minChunks: 1},
		{name: "adjacent tilde fences at a split", doc: "# Big\n\n" + tildeFiller + "\n\n~~~\nA\n~~~\n~~~md\nSee [Code](code.md)\n~~~\n", minChunks: 2},
		{name: "nested fence opening a chunk", doc: "````markdown\n```sh\nA\n```\n\nSee [Code](code.md)\n````\n\n# Next\nText.\n", minChunks: 2},
		{name: "nested fence after a forced split", doc: "# Big\n\n" + filler + "\n\n````markdown\n```sh\nA\n```\nSee [Code](code.md)\n````\n", minChunks: 2},
		{name: "fence in a list item", doc: "# List\n\n- item\n\n  ```md\n  See [Code](code.md)\n  ```\n- ```sh\n  B\n  ```\n", minChunks: 1},
		{name: "fence in a blockquote", doc: "# Quote\n\n> ```md\n> See [Code](code.md)\n> ```\n> ```sh\n> B\n> ```\n", minChunks: 1},
		{name: "indented code", doc: "# Indented\n\n    See [Code](code.md)\n    more\n\nProse [Other](other.md).\n", minChunks: 1},
		{name: "crlf line endings", doc: "# Crlf\r\n\r\n```md\r\nSee [Code](code.md)\r\n```\r\n```sh\r\nB\r\n```\r\n", minChunks: 1},
		{name: "unclosed fence at eof", doc: "# Open\n\nProse.\n\n```md\nSee [Code](code.md)\n", minChunks: 1},
		{name: "empty fence with info in a list item at a split", doc: containerSplit("- item\n  ```md\n  ```\n"), minChunks: 2},
		{name: "empty fence in a list item at a split", doc: containerSplit("- item\n  ```\n  ```\n"), minChunks: 2},
		{name: "empty fence with info in a blockquote at a split", doc: containerSplit("> quote\n> ```md\n> ```\n"), minChunks: 2},
		{name: "empty fence in a blockquote at a split", doc: containerSplit("> quote\n> ```\n> ```\n"), minChunks: 2},
		{name: "fence in a blockquote at a split", doc: containerSplit("> quote\n> ```md\n> See [Code](code.md)\n> ```\n"), minChunks: 2},
		{name: "one-space indented fence after an unclosed blockquote fence", doc: "# Big\n\n> ```md\n> " + strings.Repeat("q", 4100) + "\n ```\n See [Code](code.md)\n ```\n", minChunks: 2},
		{name: "two-space indented fence after an unclosed blockquote fence", doc: "# Big\n\n> ```md\n> " + strings.Repeat("q", 4100) + "\n  ```\n  See [Code](code.md)\n  ```\n", minChunks: 2},
		{name: "three-space indented fence after an unclosed blockquote fence", doc: "# Big\n\n> ```md\n> " + strings.Repeat("q", 4100) + "\n   ```\n   See [Code](code.md)\n   ```\n", minChunks: 2},
		{name: "frontmatter before fences", doc: "---\nname: Doc\ndescription: Doc\n---\n```md\nSee [Code](code.md)\n```\n```sh\nB\n```\n\n# Next\nText.\n", minChunks: 2},
	}
}

var (
	fenceRunRe    = regexp.MustCompile("(`{3,}|~{3,})")
	fenceCloserRe = regexp.MustCompile("^[ \t>]*(`{3,}|~{3,})[ \t]*$")
)

// TestChunkMarkdown_RangeInvariants pins, for every corpus document, that
// chunks cover ordered, non-overlapping line ranges, that each chunk's content
// is exactly the (LF-normalized) source slice for its range, and that every
// fenced block, opener and closer included, lies inside a single chunk.
func TestChunkMarkdown_RangeInvariants(t *testing.T) {
	for _, tc := range chunkInvariantCorpus() {
		t.Run(tc.name, func(t *testing.T) {
			doc := tc.doc
			raw := []byte(doc)
			parsed, err := ParseMarkdown(raw, FrontmatterOptional)
			require.NoError(t, err)
			source, err := BuildSourceDocument(parsed, SourceOptions{URI: "acdc://doc", RelativePath: "doc.md", Raw: raw})
			require.NoError(t, err)
			chunks, err := ChunkMarkdown(source, parsed)
			require.NoError(t, err)
			require.GreaterOrEqual(t, len(chunks), tc.minChunks)

			lines := strings.SplitAfter(strings.ReplaceAll(doc, "\r\n", "\n"), "\n")
			for i, chunk := range chunks {
				require.LessOrEqual(t, chunk.StartLine, chunk.EndLine, "chunk %s range", chunk.Fragment)
				if i > 0 {
					prev := chunks[i-1]
					require.Less(t, prev.EndLine, chunk.StartLine,
						"chunks %s (lines %d-%d) and %s (lines %d-%d) overlap",
						prev.Fragment, prev.StartLine, prev.EndLine, chunk.Fragment, chunk.StartLine, chunk.EndLine)
				}
				require.Equal(t, strings.Join(lines[chunk.StartLine-1:chunk.EndLine], ""), chunk.Content,
					"chunk %s content is not its source slice (lines %d-%d)", chunk.Fragment, chunk.StartLine, chunk.EndLine)
			}

			for line := parsed.BodyStartLine; line <= len(lines); line++ {
				if strings.TrimSpace(lines[line-1]) == "" {
					continue
				}
				require.True(t, rangeInOneChunk(chunks, line, line), "line %d %q is in no chunk", line, lines[line-1])
			}

			for _, fence := range fencedLineRanges(parsed, lines) {
				require.True(t, rangeInOneChunk(chunks, fence[0], fence[1]),
					"fenced block at lines %d-%d is not inside one chunk", fence[0], fence[1])
			}
		})
	}
}

// fencedLineRanges returns the 1-based [opener, closer] lines of every fenced
// block, derived from body or info segments rather than from chunker helpers.
// An unclosed fence ends at its last body line. An empty fence without an info
// string has neither body nor info segments, so this oracle skips it and only
// the line coverage check covers it.
// A closer candidate must share the opener's blockquote depth and precede the
// next top-level block, so a later block's fence line is never taken as it.
func fencedLineRanges(parsed *ParsedMarkdown, lines []string) [][2]int {
	var ranges [][2]int
	_ = ast.Walk(parsed.root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		fenced, ok := node.(*ast.FencedCodeBlock)
		if !entering || !ok || (fenced.Lines().Len() == 0 && fenced.Info == nil) {
			return ast.WalkContinue, nil
		}
		offset := parsed.BodyStartLine - 1
		var opener, last int
		if fenced.Lines().Len() == 0 {
			opener = sourceLine(parsed.Body, fenced.Info.Segment.Start) + offset
			last = opener
		} else {
			opener = sourceLine(parsed.Body, fenced.Lines().At(0).Start) + offset - 1
			last = sourceLine(parsed.Body, fenced.Lines().At(fenced.Lines().Len()-1).Start) + offset
		}
		closer := last
		run := fenceRunRe.FindString(lines[opener-1])
		if last < len(lines) && last+1 < nextTopLevelLine(parsed, fenced) && quoteDepth(lines[last]) == quoteDepth(lines[opener-1]) {
			if m := fenceCloserRe.FindStringSubmatch(strings.TrimRight(lines[last], "\n")); m != nil &&
				m[1][0] == run[0] && len(m[1]) >= len(run) {
				closer = last + 1
			}
		}
		ranges = append(ranges, [2]int{opener, closer})
		return ast.WalkContinue, nil
	})
	return ranges
}

// nextTopLevelLine returns the 1-based line on which the top-level block after
// node's top-level ancestor starts, or a line past the end when there is none.
func nextTopLevelLine(parsed *ParsedMarkdown, node ast.Node) int {
	for node.Parent() != nil && node.Parent() != parsed.root {
		node = node.Parent()
	}
	next := node.NextSibling()
	if next == nil {
		return int(^uint(0) >> 1)
	}
	return sourceLine(parsed.Body, next.Pos()) + parsed.BodyStartLine - 1
}

// quoteDepth counts the blockquote markers that prefix a line.
func quoteDepth(line string) int {
	depth := 0
	for _, r := range line {
		switch r {
		case '>':
			depth++
		case ' ', '\t':
		default:
			return depth
		}
	}
	return depth
}

func rangeInOneChunk(chunks []domain.Chunk, start, end int) bool {
	for _, chunk := range chunks {
		if chunk.StartLine <= start && end <= chunk.EndLine {
			return true
		}
	}
	return false
}

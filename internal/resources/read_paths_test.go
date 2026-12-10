package resources

import (
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// TestResourceProvider_CrossRefReadPathsAgree pins, with cross-ref enabled,
// that the full-document, exact-chunk, and logical-section reads serve the
// same bytes for each chunk, and that links inside code (all to code.md)
// stay relative on every path. An exact chunk must equal its line slice of
// the full read, since rewriting never adds or removes lines. A logical
// section is its parts joined by a blank line, so a multi-part section must
// equal the join of its exact-chunk reads, and a single-part section must
// equal its only chunk.
func TestResourceProvider_CrossRefReadPathsAgree(t *testing.T) {
	filler := strings.Repeat("a", 3960)
	containerSplit := func(container string) string {
		return "# Big\n\n" + strings.Repeat("a", 3900) + "\n\n" + container + "\n" + strings.Repeat("b", 200) + " See [Other](other.md).\n"
	}
	docs := []struct {
		name string
		doc  string
	}{
		{"adjacent fences at a forced split", "# Big\n\n" + filler + "\n\n```sh\nA\n```\n```\nSee [Code](code.md)\n```\n\nSee [Other](other.md).\n"},
		{"nested fence opening a chunk", "````markdown\n```sh\nA\n```\n\nSee [Code](code.md)\n````\n\n# Next\nSee [Other](other.md).\n"},
		{"nested fence after a forced split", "# Big\n\n" + filler + "\n\n````markdown\n```sh\nA\n```\nSee [Code](code.md)\n````\n"},
		{"fences in a list and a blockquote", "# Mixed\n\n- ```md\n  See [Code](code.md)\n  ```\n\n> ```md\n> See [Code](code.md)\n> ```\n\nSee [Other](other.md).\n"},
		{"empty fence with info in a list item at a split", containerSplit("- item\n  ```md\n  ```\n")},
		{"empty fence in a list item at a split", containerSplit("- item\n  ```\n  ```\n")},
		{"empty fence with info in a blockquote at a split", containerSplit("> quote\n> ```md\n> ```\n")},
		{"empty fence in a blockquote at a split", containerSplit("> quote\n> ```\n> ```\n")},
		{"fence in a blockquote at a split", containerSplit("> quote\n> ```md\n> See [Code](code.md)\n> ```\n")},
		{"one-space indented fence after an unclosed blockquote fence", "# Big\n\n> ```md\n> " + strings.Repeat("q", 4100) + "\n ```\n See [Code](code.md)\n ```\n"},
		{"two-space indented fence after an unclosed blockquote fence", "# Big\n\n> ```md\n> " + strings.Repeat("q", 4100) + "\n  ```\n  See [Code](code.md)\n  ```\n"},
		{"three-space indented fence after an unclosed blockquote fence", "# Big\n\n> ```md\n> " + strings.Repeat("q", 4100) + "\n   ```\n   See [Code](code.md)\n   ```\n"},
		{"unclosed fence at eof", "# Open\n\nSee [Other](other.md).\n\n```md\nSee [Code](code.md)\n"},
	}

	for _, tc := range docs {
		t.Run(tc.name, func(t *testing.T) {
			guide, chunks, bodyStartLine := chunkedSource(t, "acdc://guide", "/content/guide.md", tc.doc)
			code := domain.SourceDocument{ID: "acdc://code", URI: "acdc://code", FilePath: "/content/code.md", Content: "# Code\n"}
			other := domain.SourceDocument{ID: "acdc://other", URI: "acdc://other", FilePath: "/content/other.md", Content: "# Other\n"}
			sources := []domain.SourceDocument{guide, code, other}
			provider, err := NewResourceProvider(sources, chunks, WithTransformer(NewCrossRefTransformer(sources, "acdc")))
			require.NoError(t, err)

			full, err := provider.ReadResource(guide.URI)
			require.NoError(t, err)
			require.NotContains(t, full, "acdc://code")
			fullLines := strings.SplitAfter(full, "\n")

			sections := map[string][]string{}
			var order []string
			for _, chunk := range chunks {
				exact, err := provider.ReadResource(chunk.ChunkURI)
				require.NoError(t, err)
				require.NotContains(t, exact, "acdc://code", "exact read of %s", chunk.Fragment)
				first, last := chunk.StartLine-bodyStartLine, chunk.EndLine-bodyStartLine+1
				require.Equal(t, strings.Join(fullLines[first:last], ""), exact,
					"exact read of %s differs from its slice of the full read", chunk.Fragment)
				if _, seen := sections[chunk.SectionFragment]; !seen {
					order = append(order, chunk.SectionFragment)
				}
				sections[chunk.SectionFragment] = append(sections[chunk.SectionFragment], exact)
			}

			for _, fragment := range order {
				section, err := provider.ReadResource(guide.URI + "#" + fragment)
				require.NoError(t, err)
				require.NotContains(t, section, "acdc://code", "section read of %s", fragment)
				require.Equal(t, strings.Join(sections[fragment], "\n\n"), section,
					"section read of %s differs from its exact-chunk reads", fragment)
			}
		})
	}
}

func chunkedSource(t *testing.T, uri, filePath, doc string) (domain.SourceDocument, []domain.Chunk, int) {
	t.Helper()
	raw := []byte(doc)
	parsed, err := content.ParseMarkdown(raw, content.FrontmatterOptional)
	require.NoError(t, err)
	source, err := content.BuildSourceDocument(parsed, content.SourceOptions{URI: uri, FilePath: filePath, RelativePath: "guide.md", Raw: raw})
	require.NoError(t, err)
	chunks, err := content.ChunkMarkdown(source, parsed)
	require.NoError(t, err)
	return source, chunks, parsed.BodyStartLine
}

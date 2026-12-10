package content

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChunkMarkdown_ContainerStartingWithFenceKeepsOpener(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		first string
	}{
		{
			name:  "list item",
			raw:   "- ```md\n  [a](b.md)\n  ```\n\n# Next\nText.\n",
			first: "- ```md\n  [a](b.md)\n  ```\n",
		},
		{
			name:  "list item without info string",
			raw:   "- ```\n  [a](b.md)\n  ```\n\n# Next\nText.\n",
			first: "- ```\n  [a](b.md)\n  ```\n",
		},
		{
			name:  "blockquote",
			raw:   "> ```\n> [a](b.md)\n> ```\n\n# Next\nText.\n",
			first: "> ```\n> [a](b.md)\n> ```\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := []byte(tt.raw)
			parsed, err := ParseMarkdown(raw, FrontmatterOptional)
			require.NoError(t, err)
			source, err := BuildSourceDocument(parsed, SourceOptions{URI: "acdc://doc", RelativePath: "doc.md", Raw: raw})
			require.NoError(t, err)

			chunks, err := ChunkMarkdown(source, parsed)
			require.NoError(t, err)
			require.Equal(t, []string{"document", "next"}, chunkFragments(chunks))
			require.Equal(t, tt.first, chunks[0].Content)
			require.Equal(t, 1, chunks[0].StartLine)
		})
	}
}

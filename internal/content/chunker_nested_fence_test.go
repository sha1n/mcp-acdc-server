package content

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestChunkMarkdown_NestedFenceStartsAtOuterFence pins that a fenced block
// whose body opens with a shorter nested fence is sliced from its own opener,
// so a chunk that begins with it keeps the outer fence and its contents remain
// code.
func TestChunkMarkdown_NestedFenceStartsAtOuterFence(t *testing.T) {
	raw := []byte("````markdown\n```sh\nacdc-mcp\n```\n\nSee [Guide](guide.md).\n````\n\n# Next\nText.\n")
	parsed, err := ParseMarkdown(raw, FrontmatterOptional)
	require.NoError(t, err)
	source, err := BuildSourceDocument(parsed, SourceOptions{URI: "acdc://doc", RelativePath: "doc.md", Raw: raw})
	require.NoError(t, err)

	chunks, err := ChunkMarkdown(source, parsed)
	require.NoError(t, err)
	require.Equal(t, []string{"document", "next"}, chunkFragments(chunks))
	require.Equal(t, "````markdown\n```sh\nacdc-mcp\n```\n\nSee [Guide](guide.md).\n````\n", chunks[0].Content)
}

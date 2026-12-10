package search

import (
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"

	"github.com/stretchr/testify/require"
)

// The #270 contract keeps a snippet on one line, including when an inline
// code span's content spans lines.
func TestSearch_SnippetOfMultilineCodeSpanIsOneLine(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "LF", content: "Run `quasar\nlaunch` now.\n"},
		{name: "CRLF", content: "Run `quasar\r\nlaunch` now.\r\n"},
	}

	for entry, run := range plainIndexEntryPoints() {
		for _, tt := range tests {
			t.Run(entry+"/"+tt.name, func(t *testing.T) {
				service := NewService(testSettings())
				defer service.Close()
				indexChunks(t, service, []domain.Chunk{plainIndexChunk("codespan", tt.content)})

				hits := run(t, service, "quasar")
				require.Equal(t, []string{"codespan"}, hitIDs(hits))
				snippet := markedSnippet(hits[0].snippet)
				require.NotContains(t, snippet, "\n")
				require.NotContains(t, snippet, "\r")
				require.Equal(t, "Run <mark>quasar</mark> launch now.", strings.TrimSpace(snippet))
			})
		}
	}
}

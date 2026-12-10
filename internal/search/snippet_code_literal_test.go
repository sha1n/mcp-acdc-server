package search

import (
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"

	"github.com/stretchr/testify/require"
)

// Pins the #282 decision: code text is literal. Markdown written inside a code
// span or code block is not re-parsed, so the snippet shows the link syntax as
// written and marks hits inside it, including in the link destination.
func TestSearch_SnippetShowsCodeTextLiterally(t *testing.T) {
	const mdLink = "[Configuration Reference](../reference/configuration.md)"
	const uriLink = "[Configuration Reference](acdc://reference/configuration)"
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "markdown fenced block",
			content: "Before:\n\n```markdown\nSee " + mdLink + "\n```\n",
			// The analyzer keeps "configuration.md" as one token, so only the link text is a hit.
			want: "[<mark>Configuration</mark> Reference](../reference/configuration.md)",
		},
		{
			name:    "inline code span",
			content: "Before: `" + mdLink + "`\n",
			want:    "[<mark>Configuration</mark> Reference](../reference/configuration.md)",
		},
		{
			name:    "URI destination in fenced block",
			content: "Before:\n\n```markdown\nSee " + uriLink + "\n```\n",
			want:    "[<mark>Configuration</mark> Reference](acdc://reference/<mark>configuration</mark>)",
		},
	}

	for entry, run := range plainIndexEntryPoints() {
		for _, tt := range tests {
			t.Run(entry+"/"+tt.name, func(t *testing.T) {
				service := NewService(testSettings())
				defer service.Close()
				indexChunks(t, service, []domain.Chunk{plainIndexChunk("code", tt.content)})

				hits := run(t, service, "configuration")
				require.Equal(t, []string{"code"}, hitIDs(hits))
				spans := hits[0].snippet
				requireCanonicalSpans(t, spans)
				require.Contains(t, markedSnippet(spans), tt.want)
			})
		}
	}
}

func markedSnippet(spans []SnippetSpan) string {
	var b strings.Builder
	for _, span := range spans {
		if span.Hit {
			b.WriteString("<mark>" + span.Text + "</mark>")
		} else {
			b.WriteString(span.Text)
		}
	}
	return b.String()
}

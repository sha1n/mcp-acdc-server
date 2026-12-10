package resources

import (
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/assert"
)

func TestCrossRefTransformer_OtherCodeFormsAreVerbatim(t *testing.T) {
	defs := []domain.SourceDocument{
		{URI: "acdc://reference/configuration", FilePath: "/content/resources/reference/configuration.md"},
	}
	transformer := NewCrossRefTransformer(defs, "acdc")
	current := domain.SourceDocument{FilePath: "/content/resources/guides/authoring.md"}

	const link = "[Configuration Reference](../reference/configuration.md)"
	const rewritten = "[Configuration Reference](acdc://reference/configuration)"

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "indented code block",
			input: "Text.\n\n    " + link + "\n\nSee " + link + ".\n",
			want:  "Text.\n\n    " + link + "\n\nSee " + rewritten + ".\n",
		},
		{
			name:  "fence info string with empty body",
			input: "```" + link + "\n```\n\nSee " + link + ".\n",
			want:  "```" + link + "\n```\n\nSee " + rewritten + ".\n",
		},
		{
			name:  "fence info string with body",
			input: "~~~" + link + "\ncode\n~~~\n\nSee " + link + ".\n",
			want:  "~~~" + link + "\ncode\n~~~\n\nSee " + rewritten + ".\n",
		},
		{
			name:  "empty fence",
			input: "```\n```\n\nSee " + link + ".\n",
			want:  "```\n```\n\nSee " + rewritten + ".\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, transformer(tt.input, current))
		})
	}
}

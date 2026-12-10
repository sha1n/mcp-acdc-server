package resources

import (
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/assert"
)

// TestCrossRefTransformer_CodeIsVerbatim pins #271: links inside fenced code
// blocks and code spans are left verbatim, while prose links are rewritten.
// An unclosed fence runs to the end of the document (CommonMark), so every
// link after its opening line is code and is kept.
func TestCrossRefTransformer_CodeIsVerbatim(t *testing.T) {
	defs := []domain.SourceDocument{
		{URI: "acdc://reference/configuration", FilePath: "/content/resources/reference/configuration.md"},
		{URI: "acdc://guides/target", FilePath: "/content/resources/guides/target.md"},
		{URI: "acdc://guides/config", FilePath: "/content/resources/guides/config.md"},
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
			name:  "backtick fence",
			input: "Before:\n\n```markdown\nSee " + link + ".\n```\n",
			want:  "Before:\n\n```markdown\nSee " + link + ".\n```\n",
		},
		{
			name:  "tilde fence",
			input: "Before:\n\n~~~\nSee " + link + ".\n~~~\n",
			want:  "Before:\n\n~~~\nSee " + link + ".\n~~~\n",
		},
		{
			name:  "longer backtick fence holding a shorter fence line",
			input: "````md\n```\n" + link + "\n```\n````\n",
			want:  "````md\n```\n" + link + "\n```\n````\n",
		},
		{
			name:  "indented fence",
			input: "Text.\n\n   ```\n   " + link + "\n   ```\n",
			want:  "Text.\n\n   ```\n   " + link + "\n   ```\n",
		},
		{
			name:  "inline code span",
			input: "Write `" + link + "` in prose.",
			want:  "Write `" + link + "` in prose.",
		},
		{
			name:  "double backtick code span",
			input: "Write `` a ` " + link + " `` in prose.",
			want:  "Write `` a ` " + link + " `` in prose.",
		},
		{
			name:  "prose link on the same line as a code span",
			input: "Write `" + link + "` or see " + link + ".",
			want:  "Write `" + link + "` or see " + rewritten + ".",
		},
		{
			name:  "prose link after a closed fence",
			input: "```\n" + link + "\n```\n\nSee " + link + ".\n",
			want:  "```\n" + link + "\n```\n\nSee " + rewritten + ".\n",
		},
		{
			name:  "prose link before a fence",
			input: "See " + link + ".\n\n```\n" + link + "\n```\n",
			want:  "See " + rewritten + ".\n\n```\n" + link + "\n```\n",
		},
		{
			name:  "unclosed fence runs to end of document",
			input: "See " + link + ".\n\n```\n" + link + "\n\nMore " + link + ".\n",
			want:  "See " + rewritten + ".\n\n```\n" + link + "\n\nMore " + link + ".\n",
		},
		{
			name:  "prose link only",
			input: "See " + link + ".",
			want:  "See " + rewritten + ".",
		},
		{
			name:  "prose link whose label holds a code span",
			input: "[Run `help`](../reference/configuration.md) first.",
			want:  "[Run `help`](acdc://reference/configuration) first.",
		},
		{
			name:  "prose link whose label holds a double backtick span",
			input: "[Use `` a ` b `` here](../reference/configuration.md).",
			want:  "[Use `` a ` b `` here](acdc://reference/configuration).",
		},
		{
			name:  "code span holding a link beside a prose link with a code span label",
			input: "Write `" + link + "` or [Run `help`](../reference/configuration.md).",
			want:  "Write `" + link + "` or [Run `help`](acdc://reference/configuration).",
		},
		{
			name:  "code span holding an opening bracket before a prose link",
			input: "Use `[` then see " + link + ".",
			want:  "Use `[` then see " + rewritten + ".",
		},
		{
			name:  "code span holding a closing bracket and paren before a prose link",
			input: "Type `](x)` and see " + link + ".",
			want:  "Type `](x)` and see " + rewritten + ".",
		},
		{
			name:  "fenced code ending with an opening bracket span before a prose link",
			input: "```\nUse `[`\n```\n\nSee " + link + ".\n",
			want:  "```\nUse `[`\n```\n\nSee " + rewritten + ".\n",
		},
		{
			name:  "label code span holding a closing bracket",
			input: "[Use `]` here](../reference/configuration.md).",
			want:  "[Use `]` here](../reference/configuration.md).",
		},
		{
			name:  "prose link right after a code span",
			input: "`cmd`" + link + ".",
			want:  "`cmd`" + rewritten + ".",
		},
		{
			name:  "code span swallowing a link destination",
			input: "[not a `link](../reference/configuration.md`) here.",
			want:  "[not a `link](../reference/configuration.md`) here.",
		},
		{
			// Oracle is main: without code the same bytes ("`]`" read as "]") are
			// left unchanged, so the code span must not enable any rewrite.
			name:  "image nested in a link label after a code span",
			input: "[Example `]` ![alt](../reference/configuration.md)](target.md)",
			want:  "[Example `]` ![alt](../reference/configuration.md)](target.md)",
		},
		{
			// Matches main, which reads "[Example ![alt" as the label of a link.
			name:  "image nested in a link label without code",
			input: "[Example ![alt](../reference/configuration.md)](target.md)",
			want:  "[Example ![alt](acdc://reference/configuration)](target.md)",
		},
		// Expected outputs below are main's, which already keeps the code bytes.
		{
			name:  "label code span holding empty brackets",
			input: "[See the `items[]` option](config.md)",
			want:  "[See the `items[]` option](config.md)",
		},
		{
			name:  "label code span holding an indexed expression",
			input: "[See `a[0]` here](config.md)",
			want:  "[See `a[0]` here](config.md)",
		},
		{
			name:  "label code span holding brackets before a prose link",
			input: "[See the `items[]` option](config.md) or " + link + ".",
			want:  "[See the `items[]` option](config.md) or " + rewritten + ".",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, transformer(tt.input, current))
		})
	}
}

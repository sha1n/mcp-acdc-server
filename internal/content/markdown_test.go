package content

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseMarkdown_BodyStartsAtFirstContentLineAfterFrontmatter(t *testing.T) {
	tests := []struct {
		name          string
		raw           string
		wantBody      string
		wantStartLine int
	}{
		{
			name:          "single blank line after frontmatter",
			raw:           "---\nname: Guide\n---\n\n# Title\n\nBody\n",
			wantBody:      "# Title\n\nBody\n",
			wantStartLine: 5,
		},
		{
			name:          "multiple blank lines after frontmatter",
			raw:           "---\nname: Guide\n---\n\n\n\n# Title\n",
			wantBody:      "# Title\n",
			wantStartLine: 7,
		},
		{
			name:          "CRLF blank line after frontmatter",
			raw:           "---\r\nname: Guide\r\n---\r\n\r\n# Title\r\n",
			wantBody:      "# Title\n",
			wantStartLine: 5,
		},
		{
			name:          "blank line after empty frontmatter",
			raw:           "---\n---\n\n# Title\n",
			wantBody:      "# Title\n",
			wantStartLine: 4,
		},
		{
			name:          "no blank line after frontmatter",
			raw:           "---\nname: Guide\n---\n# Title\n",
			wantBody:      "# Title\n",
			wantStartLine: 4,
		},
		{
			name:          "space and tab only line after frontmatter",
			raw:           "---\nname: Guide\n---\n \t \n# Title\n",
			wantBody:      "# Title\n",
			wantStartLine: 5,
		},
		{
			name:          "whitespace-only CRLF lines after frontmatter",
			raw:           "---\r\nname: Guide\r\n---\r\n  \r\n\t\r\n# Title\r\n",
			wantBody:      "# Title\n",
			wantStartLine: 6,
		},
		{
			name:          "indented first content line after blank line keeps indentation",
			raw:           "---\nname: Guide\n---\n\n    code\n",
			wantBody:      "    code\n",
			wantStartLine: 5,
		},
		{
			name:          "indented first content line after whitespace-only line keeps indentation",
			raw:           "---\nname: Guide\n---\n  \n    code\n",
			wantBody:      "    code\n",
			wantStartLine: 5,
		},
		{
			name:          "no frontmatter leaves leading blank lines unaltered",
			raw:           "\n\n# Title\n\nBody\n",
			wantBody:      "\n\n# Title\n\nBody\n",
			wantStartLine: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := ParseMarkdown([]byte(tt.raw), FrontmatterOptional)
			require.NoError(t, err)
			require.Equal(t, tt.wantBody, string(parsed.Body))
			require.Equal(t, tt.wantStartLine, parsed.BodyStartLine)
		})
	}
}

package content

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// CommonMark code span content turns line endings into spaces, then trims one
// paired padding space, so a multiline code span projects to one line.
func TestProjectPlainText_MultilineCodeSpanIsOneLine(t *testing.T) {
	tests := []struct {
		name     string
		markdown string
		want     string
	}{
		{name: "LF inside code span", markdown: "Run `foo\nbar` now.", want: "Run foo bar now."},
		{name: "CRLF inside code span", markdown: "Run `foo\r\nbar` now.", want: "Run foo bar now."},
		{name: "padded multiline code span", markdown: "Run ` foo\nbar ` now.", want: "Run foo bar now."},
		// CommonMark 0.31.2 examples 335-337: line endings become spaces before
		// the paired padding space is stripped; 334: an all-space span is kept.
		{name: "padded span ending in CRLF", markdown: "Run ` foo\r\n` now.", want: "Run foo now."},
		{name: "span beginning with CRLF and ending with a space", markdown: "Run `\r\nfoo ` now.", want: "Run foo now."},
		{name: "bare CR inside code span", markdown: "Run `foo\rbar` now.", want: "Run foo bar now."},
		{name: "CRLF at both ends", markdown: "Run `\r\nfoo\r\n` now.", want: "Run foo now."},
		{name: "all spaces after conversion", markdown: "Run `\r\n` now.", want: "Run   now."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, ProjectPlainText(tt.markdown).Text)
		})
	}
}

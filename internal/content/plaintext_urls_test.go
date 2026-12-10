package content

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlainText_OverlapsURL(t *testing.T) {
	tests := []struct {
		name     string
		markdown string
		text     string
		want     bool
	}{
		{name: "bare URL", markdown: "See https://x.io/quasar now.", text: "quasar", want: true},
		{name: "angle autolink", markdown: "See <https://x.io/quasar> now.", text: "quasar", want: true},
		{name: "email autolink", markdown: "Mail <quasar@x.io> now.", text: "quasar", want: true},
		{name: "range straddling the URL start", markdown: "See https://x.io now.", text: "See https", want: true},
		{name: "prose before the URL", markdown: "See https://x.io now.", text: "See", want: false},
		{name: "prose after the URL", markdown: "See https://x.io now.", text: "now", want: false},
		{name: "URL in code span", markdown: "See `https://x.io/quasar` now.", text: "quasar", want: false},
		{name: "URL in fenced block", markdown: "```\ncurl https://x.io/quasar\n```", text: "quasar", want: false},
		{name: "link text", markdown: "See [quasar](https://x.io) now.", text: "quasar", want: false},
		{name: "second of two URLs", markdown: "a https://x.io b https://y.io/quasar c", text: "quasar", want: true},
		{name: "prose between two URLs", markdown: "a https://x.io b https://y.io c", text: " b ", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projection := ProjectPlainText(tt.markdown)
			start := nthIndex(t, projection.Text, tt.text, 1)

			require.Equal(t, tt.want, projection.OverlapsURL(start, start+len(tt.text)), "%q in %q", tt.text, projection.Text)
		})
	}
}

// An empty range covers no text, so it overlaps nothing, even inside a URL.
func TestPlainText_OverlapsURL_EmptyRange(t *testing.T) {
	projection := ProjectPlainText("See https://x.io/quasar now.")
	start := nthIndex(t, projection.Text, "quasar", 1)

	for _, offset := range []int{start, start + 1} {
		require.False(t, projection.OverlapsURL(offset, offset), "empty range at %d in %q", offset, projection.Text)
	}
}

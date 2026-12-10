package search

import (
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"

	"github.com/stretchr/testify/require"
)

// A URL shown in prose stays readable in the snippet, but a hit inside it is
// not marked: the #270 contract puts no <mark> inside a URI. Code shows its
// text as written, so a URL in code keeps its hits marked.
func TestSearch_SnippetDoesNotMarkHitsInsideProseURLs(t *testing.T) {
	const url = "https://example.com/quasar"
	tests := []struct {
		name       string
		content    string
		wantMarked []string
	}{
		{name: "bare URL in prose", content: "Quasar docs live at " + url + " today.\n", wantMarked: []string{"Quasar"}},
		{name: "autolink in prose", content: "Quasar docs live at <" + url + "> today.\n", wantMarked: []string{"Quasar"}},
		{name: "URL in code span", content: "Quasar docs live at `" + url + "` today.\n", wantMarked: []string{"Quasar", "quasar"}},
		{name: "URL in fenced block", content: "Quasar docs:\n\n```sh\ncurl " + url + "\n```\n", wantMarked: []string{"Quasar", "quasar"}},
	}

	for entry, run := range plainIndexEntryPoints() {
		for _, tt := range tests {
			t.Run(entry+"/"+tt.name, func(t *testing.T) {
				service := NewService(testSettings())
				defer service.Close()
				indexChunks(t, service, []domain.Chunk{plainIndexChunk("urls", tt.content)})

				hits := run(t, service, "quasar")
				require.Len(t, hits, 1)
				spans := hits[0].snippet
				requireCanonicalSpans(t, spans)
				require.Contains(t, joinedSpans(spans), url, "the visible URL stays in the snippet")
				require.Equal(t, tt.wantMarked, spanTexts(spans, true), "marked spans in %q", joinedSpans(spans))
			})
		}
	}
}

// Hit offsets are byte offsets; a multi-byte prefix must not shift the mark.
func TestSearch_SnippetMarksExactlyAfterMultibyteText(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "accented prefix", content: "héllo wörld quasar\n", want: "héllo wörld <quasar>"},
		{name: "CJK prefix", content: "日本語 テキスト quasar end\n", want: "日本語 テキスト <quasar> end"},
		{name: "emoji prefix", content: "🚀🚀 launch quasar now\n", want: "🚀🚀 launch <quasar> now"},
	}

	for entry, run := range plainIndexEntryPoints() {
		for _, tt := range tests {
			t.Run(entry+"/"+tt.name, func(t *testing.T) {
				service := NewService(testSettings())
				defer service.Close()
				indexChunks(t, service, []domain.Chunk{plainIndexChunk("multibyte", tt.content)})

				hits := run(t, service, "quasar")
				require.Len(t, hits, 1)
				var b strings.Builder
				for _, span := range hits[0].snippet {
					if span.Hit {
						b.WriteString("<" + span.Text + ">")
					} else {
						b.WriteString(span.Text)
					}
				}
				require.Equal(t, tt.want, strings.TrimSpace(b.String()))
			})
		}
	}
}

// Prose URIs the GFM linkifier does not recognize, such as localhost URLs and
// custom-scheme resource URIs, are URIs all the same: no <mark> inside them.
func TestSearch_SnippetDoesNotMarkHitsInsideNonGFMProseURIs(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		uri        string
		wantMarked []string
	}{
		{name: "localhost with port", content: "Quasar runs at http://localhost:8080/quasar today.\n",
			uri: "http://localhost:8080/quasar", wantMarked: []string{"Quasar"}},
		{name: "acdc scheme", content: "Quasar is documented at acdc://guide/quasar today.\n",
			uri: "acdc://guide/quasar", wantMarked: []string{"Quasar"}},
		{name: "sha1n scheme", content: "Quasar is documented at sha1n://reference/quasar today.\n",
			uri: "sha1n://reference/quasar", wantMarked: []string{"Quasar"}},
		{name: "custom scheme before sentence punctuation", content: "Read acdc://guide/quasar. Quasar follows.\n",
			uri: "acdc://guide/quasar", wantMarked: []string{"Quasar"}},
		{name: "custom scheme before closing parenthesis", content: "Read the guide (acdc://guide/quasar) on quasar setup.\n",
			uri: "acdc://guide/quasar", wantMarked: []string{"quasar"}},
		{name: "plain word after a custom-scheme URI", content: "Read acdc://guide/quasar or ask quasar support.\n",
			uri: "acdc://guide/quasar", wantMarked: []string{"quasar"}},
		{name: "localhost in code span", content: "Quasar runs at `http://localhost:8080/quasar` today.\n",
			uri: "http://localhost:8080/quasar", wantMarked: []string{"Quasar", "quasar"}},
		{name: "acdc scheme in code span", content: "Quasar is documented at `acdc://guide/quasar` today.\n",
			uri: "acdc://guide/quasar", wantMarked: []string{"Quasar", "quasar"}},
		{name: "sha1n scheme in code span", content: "Quasar is documented at `sha1n://reference/quasar` today.\n",
			uri: "sha1n://reference/quasar", wantMarked: []string{"Quasar", "quasar"}},
	}

	for entry, run := range plainIndexEntryPoints() {
		for _, tt := range tests {
			t.Run(entry+"/"+tt.name, func(t *testing.T) {
				service := NewService(testSettings())
				defer service.Close()
				indexChunks(t, service, []domain.Chunk{plainIndexChunk("uris", tt.content)})

				hits := run(t, service, "quasar")
				require.Len(t, hits, 1)
				spans := hits[0].snippet
				requireCanonicalSpans(t, spans)
				require.Contains(t, joinedSpans(spans), tt.uri, "the visible URI stays in the snippet")
				require.Equal(t, tt.wantMarked, spanTexts(spans, true), "marked spans in %q", joinedSpans(spans))
			})
		}
	}
}

// A prose URI ends at the first Unicode whitespace, at the end of a GFM
// autolink it starts in, or at the start of a code span, whichever comes
// first. It is truncated there, never discarded: hits inside it stay unmarked
// and hits after it are marked.
func TestSearch_SnippetEndsProseURIsAtBoundaries(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		uri        string
		wantMarked []string
	}{
		{name: "em dash after an angle autolink", content: "Read <https://example.com/guide>—quasar follows.\n",
			uri: "https://example.com/guide", wantMarked: []string{"quasar"}},
		{name: "no-break space after a localhost URL", content: "Run http://localhost:8080/guide\u00a0quasar today.\n",
			uri: "http://localhost:8080/guide", wantMarked: []string{"quasar"}},
		{name: "em dash and code span after a localhost URL", content: "Quasar: see http://localhost:8080/quasar—`curl` works.\n",
			uri: "http://localhost:8080/quasar", wantMarked: []string{"Quasar"}},
		{name: "em dash after a bare URL", content: "Read https://example.com/guide—quasar follows.\n",
			uri: "https://example.com/guide", wantMarked: []string{"quasar"}},
		// No GFM autolink bounds a custom-scheme URI, and an em dash is
		// neither whitespace nor trailing punctuation, so the URI runs on.
		{name: "em dash inside a custom-scheme URI", content: "Read acdc://guide—quasar follows.\n",
			uri: "acdc://guide—quasar", wantMarked: nil},
		{name: "ideographic space after a URI", content: "Read acdc://guide/intro\u3000quasar follows.\n",
			uri: "acdc://guide/intro", wantMarked: []string{"quasar"}},
		{name: "code span directly after a URI", content: "Quasar: see acdc://guide/quasar`/curl` works.\n",
			uri: "acdc://guide/quasar", wantMarked: []string{"Quasar"}},
		{name: "code span with a hit directly after a URI", content: "See acdc://guide/intro`/quasar` works.\n",
			uri: "acdc://guide/intro", wantMarked: []string{"quasar"}},
	}

	for entry, run := range plainIndexEntryPoints() {
		for _, tt := range tests {
			t.Run(entry+"/"+tt.name, func(t *testing.T) {
				service := NewService(testSettings())
				defer service.Close()
				indexChunks(t, service, []domain.Chunk{plainIndexChunk("bounds", tt.content)})

				hits := run(t, service, "quasar")
				require.Len(t, hits, 1)
				spans := hits[0].snippet
				requireCanonicalSpans(t, spans)
				require.Contains(t, joinedSpans(spans), tt.uri, "the visible URI stays in the snippet")
				require.Equal(t, tt.wantMarked, spanTexts(spans, true), "marked spans in %q", joinedSpans(spans))
			})
		}
	}
}

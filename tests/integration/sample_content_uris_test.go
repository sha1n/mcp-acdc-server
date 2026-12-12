package integration

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const (
	sampleContentDir = "../../examples/sample-content"
	defaultURIScheme = "acdc"
	// schemePlaceholder marks a scheme-relative example URI in sample prose.
	schemePlaceholder = "<scheme>"
)

// sampleURIScheme matches a URI scheme or the <scheme> placeholder, plus "://".
const sampleURIScheme = `(?:<scheme>|[A-Za-z][A-Za-z0-9+.-]*)://`

// sampleURIPattern matches a complete URI token so that a malformed tail such as
// "?typo" or "(typo)" is tested rather than silently cut off. A URI enclosed in a
// backtick or quote runs to the matching closing delimiter, brackets included.
// An unquoted URI (prose, a Markdown link target) ends at whitespace, a quote, or
// an unbalanced bracket; balanced parentheses stay in the token, as CommonMark
// allows them in link destinations. Regexp alternation is leftmost-first, so an
// enclosed URI is always taken by its quoted alternative, which starts one
// character earlier at the opening delimiter. A bare scheme such as "`acdc://`"
// (no path) is prose about the scheme itself, not an example URI.
var sampleURIPattern = regexp.MustCompile(
	"`(" + sampleURIScheme + "[^`\\s]+)`" +
		`|'(` + sampleURIScheme + `[^'\s]+)'` +
		`|"(` + sampleURIScheme + `[^"\s]+)"` +
		"|(" + sampleURIScheme + "(?:[^\\s`'\"()<>\\[\\]{}|]|\\([^\\s`'\"()]*\\))+)")

// extractSampleURIs returns every non-web URI token in text, as written.
func extractSampleURIs(text string) []string {
	var uris []string
	for _, groups := range sampleURIPattern.FindAllStringSubmatch(text, -1) {
		uri := strings.Join(groups[1:], "")
		if strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") {
			continue
		}
		uris = append(uris, uri)
	}
	return uris
}

// sampleURIToRead maps a URI cited in sample content to the URI the read tool
// must resolve under the default scheme. Sample references must be written with
// the <scheme> placeholder: a literal scheme is wrong under any other
// --uri-scheme, so it is rejected rather than resolved.
func sampleURIToRead(cited string) (string, error) {
	path, ok := strings.CutPrefix(cited, schemePlaceholder+"://")
	if !ok {
		return "", fmt.Errorf("%q uses a literal scheme; write it as %s://…", cited, schemePlaceholder)
	}
	if strings.HasSuffix(path, ".md") {
		return "", fmt.Errorf("%q must not carry the .md file suffix", cited)
	}
	return defaultURIScheme + "://" + path, nil
}

func TestSampleURIs_ExtractAndMap(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		want    []string
		wantErr bool
	}{
		{name: "placeholder", text: "read `<scheme>://guides/a` now", want: []string{"acdc://guides/a"}},
		{name: "fragment kept", text: "'<scheme>://guides/a#sec~2'", want: []string{"acdc://guides/a#sec~2"}},
		{name: "query suffix kept", text: "`<scheme>://guides/a?typo`", want: []string{"acdc://guides/a?typo"}},
		{name: "backtick token keeps parens", text: "`<scheme>://guides/a(typo)`", want: []string{"acdc://guides/a(typo)"}},
		{name: "single-quoted token keeps brackets", text: "'<scheme>://guides/a[typo]'", want: []string{"acdc://guides/a[typo]"}},
		{name: "double-quoted token keeps parens", text: `"<scheme>://guides/a(typo)"`, want: []string{"acdc://guides/a(typo)"}},
		{name: "markdown link target", text: "[A](<scheme>://guides/a) next", want: []string{"acdc://guides/a"}},
		{name: "markdown link target keeps balanced parens", text: "[A](<scheme>://guides/a(typo)) next", want: []string{"acdc://guides/a(typo)"}},
		{name: "unquoted prose in parens", text: "(see <scheme>://guides/a)", want: []string{"acdc://guides/a"}},
		{name: "trailing period kept", text: "see <scheme>://guides/a.", want: []string{"acdc://guides/a."}},
		{name: "md suffix rejected", text: "`<scheme>://guides/a.md`", wantErr: true},
		{name: "default literal scheme rejected", text: "`acdc://guides/a`", wantErr: true},
		{name: "custom literal scheme rejected", text: "`myteam://guides/a`", wantErr: true},
		{name: "bare scheme ignored", text: "`acdc://` by default", want: nil},
		{name: "web URL ignored", text: "https://example.com/x", want: nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			var gotErr error
			for _, cited := range extractSampleURIs(tc.text) {
				uri, err := sampleURIToRead(cited)
				if err != nil {
					gotErr = err
					continue
				}
				got = append(got, uri)
			}
			if tc.wantErr {
				assert.Error(t, gotErr)
				return
			}
			assert.NoError(t, gotErr)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestSampleContent_ExampleURIsResolve guards the sample content against example
// URIs that an agent cannot follow: every URI cited in config.yaml, resources, and
// prompts must use the <scheme> placeholder and resolve with the read tool under
// the default scheme.
func TestSampleContent_ExampleURIsResolve(t *testing.T) {
	cited := collectSampleURIs(t, sampleContentDir)
	require.NotEmpty(t, cited, "expected the sample content to cite example URIs")

	client := testkit.NewStdioTestClientForDir(t, sampleContentDir)
	defer client.Close()
	ctx := context.Background()

	for file, uris := range cited {
		for _, uri := range uris {
			toRead, err := sampleURIToRead(uri)
			if !assert.NoError(t, err, file) {
				continue
			}
			result, err := client.CallTool(ctx, "read", map[string]any{"uri": toRead})
			if !assert.NoError(t, err, "%s: reading %q (cited as %q)", file, toRead, uri) {
				continue
			}
			assert.False(t, result.IsError, "%s: %q (cited as %q) does not resolve: %s",
				file, toRead, uri, firstTextContentOrEmpty(result))
		}
	}
}

// collectSampleURIs returns the URIs cited in each .md and .yaml file under
// root/.acdc, keyed by path relative to root.
func collectSampleURIs(t *testing.T, root string) map[string][]string {
	t.Helper()

	cited := map[string][]string{}
	err := filepath.WalkDir(filepath.Join(root, ".acdc"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if ext := filepath.Ext(path); ext != ".md" && ext != ".yaml" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if uris := extractSampleURIs(string(data)); len(uris) > 0 {
			rel, _ := filepath.Rel(root, path)
			cited[rel] = uris
		}
		return nil
	})
	require.NoError(t, err)
	return cited
}

// TestSampleContent_ReadDescriptionMentionsChunkFragment guards the sample
// manifest's read override against describing whole-document reads only.
func TestSampleContent_ReadDescriptionMentionsChunkFragment(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(sampleContentDir, ".acdc", "config.yaml"))
	require.NoError(t, err)
	var manifest domain.Manifest
	require.NoError(t, yaml.Unmarshal(raw, &manifest))

	var read string
	for _, tool := range manifest.Tools {
		if tool.Name == "read" {
			read = tool.Description
		}
	}
	require.NotEmpty(t, read, "expected the sample manifest to override the read description")
	require.Contains(t, read, "single chunk")
	require.Contains(t, read, "'#fragment' suffix")
	require.Contains(t, read, "exactly as returned by search")
}

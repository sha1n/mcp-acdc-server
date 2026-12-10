package resources

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
)

// markdownLinkRe matches markdown links including images: ![text](target) and [text](target "title")
// It captures:
//   - Group 0 (full match): may start with '!' for images
//   - Group 1: link text
//   - Group 2: link target (URL/path part only, no title)
//   - Group 3: optional title with leading space (e.g. ` "Title"`)
var markdownLinkRe = regexp.MustCompile(`!?\[([^\]]*)\]\(([^)\s]+)(\s+"[^"]*")?\)`)

// NewCrossRefTransformer creates a ContentTransformer that rewrites relative
// markdown links to MCP resource URIs. The scheme parameter is used to
// recognize and skip links that already use the configured URI scheme.
func NewCrossRefTransformer(sources []domain.SourceDocument, scheme string) ContentTransformer {
	filePathToURI := make(map[string]string, len(sources))
	for _, source := range sources {
		filePathToURI[source.FilePath] = source.URI
	}

	schemePrefix := scheme + "://"

	return func(content string, currentDef domain.SourceDocument) string {
		currentDir := filepath.Dir(currentDef.FilePath)

		return rewriteLinkTargets(content, func(target string) (string, bool) {
			// Skip fragment-only links
			if strings.HasPrefix(target, "#") {
				return "", false
			}

			// Skip links that already use the configured scheme or any other scheme
			if strings.HasPrefix(target, schemePrefix) || strings.Contains(target, "://") {
				return "", false
			}

			// Skip mailto: and other colon-prefixed schemes
			if strings.Contains(target, ":") {
				return "", false
			}

			// Separate path from fragment
			fragment := ""
			if idx := strings.Index(target, "#"); idx >= 0 {
				fragment = target[idx:]
				target = target[:idx]
			}

			// Resolve relative path against current document's directory
			resolved := filepath.Clean(filepath.Join(currentDir, target))

			// Look up in the file path to URI map
			uri, ok := filePathToURI[resolved]
			if !ok {
				return "", false
			}
			return uri + fragment, true
		})
	}
}

package content

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MarkdownWithFrontmatter parsed markdown file with YAML frontmatter
type MarkdownWithFrontmatter struct {
	Metadata map[string]interface{}
	Content  string
}

// Layout names for the ACDC content convention. Every path ACDC resolves inside
// a content directory composes from these, so relocating the layout is a change to
// this block alone.
const (
	ConfigDirName    = ".acdc"
	ConfigFileName   = "config.yaml"
	PromptsDirName   = "prompts"
	ResourcesDirName = "resources"
)

// ContentProvider provider for loading content files
type ContentProvider struct {
	ContentDir   string
	ConfigDir    string
	ConfigFile   string
	ResourcesDir string
	PromptsDir   string
}

// NewContentProvider creates a new ContentProvider
func NewContentProvider(contentDir string) *ContentProvider {
	configDir := filepath.Join(contentDir, ConfigDirName)
	return &ContentProvider{
		ContentDir:   contentDir,
		ConfigDir:    configDir,
		ConfigFile:   filepath.Join(configDir, ConfigFileName),
		ResourcesDir: filepath.Join(configDir, ResourcesDirName),
		PromptsDir:   filepath.Join(configDir, PromptsDirName),
	}
}

// LoadText loads a text file
func (p *ContentProvider) LoadText(filePath string) (string, error) {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	return string(content), nil
}

// LoadMarkdownWithFrontmatter loads a markdown file with YAML frontmatter
func (p *ContentProvider) LoadMarkdownWithFrontmatter(filePath string) (*MarkdownWithFrontmatter, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	parsed, err := ParseMarkdown(raw, FrontmatterRequired)
	if err != nil {
		if yamlErr := errors.Unwrap(err); yamlErr != nil && strings.HasPrefix(err.Error(), "invalid YAML in frontmatter: ") {
			return nil, fmt.Errorf("invalid YAML in frontmatter of %s: %w", filePath, yamlErr)
		}
		return nil, fmt.Errorf("%w in %s", err, filePath)
	}

	return &MarkdownWithFrontmatter{
		Metadata: parsed.Metadata,
		Content:  string(parsed.Body),
	}, nil
}

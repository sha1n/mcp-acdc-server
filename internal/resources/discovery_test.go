package resources

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestDiscover_ConfiguredSources(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/guide.md", "# Guide\n\nUseful guide.\n")
	writeFile(t, root, "docs/api/auth.md", "# Auth\n\nToken details.\n")
	writeFile(t, root, "docs/generated/skip.md", "# Skip\n")

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/**/*.md"},
		Exclude: []string{"docs/generated/**"},
	}, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/api/auth", "acdc://docs/guide"}, sourceURIs(result.Documents))
	require.NotEmpty(t, result.Chunks)
}

func TestDiscover_ConfiguredValidation(t *testing.T) {
	tests := []struct {
		name    string
		include []string
		wantErr string
	}{
		{name: "absolute", include: []string{"/tmp/*.md"}, wantErr: "index pattern must be relative"},
		{name: "escape", include: []string{"../docs/*.md"}, wantErr: "index pattern escapes content directory"},
		{name: "bad pattern", include: []string{"docs/[.md"}, wantErr: "invalid index pattern"},
		{name: "zero matches", include: []string{"docs/**/*.md"}, wantErr: "configured index matched no files"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(t.TempDir()), &domain.ManifestIndex{Include: tt.include}, "acdc")
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestDiscover_ConfiguredRejectsInvalidExcludeAndMissingRoot(t *testing.T) {
	root := t.TempDir()

	_, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/**/*.md"},
		Exclude: []string{"/private/*.md"},
	}, "acdc")
	require.ErrorContains(t, err, "index pattern must be relative")

	_, err = Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(filepath.Join(root, "missing")), &domain.ManifestIndex{
		Include: []string{"docs/**/*.md"},
	}, "acdc")
	require.ErrorContains(t, err, "resolve content directory")
}

func TestDiscover_ConfiguredMatching(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/top.md", "# Top\n")
	writeFile(t, root, "docs/nested/guide.markdown", "# Nested\n")
	writeFile(t, root, "docs/ignored.md", "# Ignored\n")

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/**/*.md", "docs/**/*.*"},
		Exclude: []string{"docs/ignored.md"},
	}, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/nested/guide", "acdc://docs/top"}, sourceURIs(result.Documents))
}

func TestDiscover_ConfiguredRejectsSelectedNonMarkdown(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/readme.txt", "not markdown")

	_, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{Include: []string{"docs/**"}}, "acdc")
	require.ErrorContains(t, err, "configured index selected non-Markdown file")
}

func TestDiscover_ConfiguredCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := Discover(ctx, slog.New(slog.DiscardHandler), content.NewContentProvider(t.TempDir()), &domain.ManifestIndex{Include: []string{"**/*.md"}}, "acdc")
	require.ErrorIs(t, err, context.Canceled)
}

func TestDiscover_ConfiguredSkipsSymlinksAndPreservesContainment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks requires additional permissions on Windows")
	}
	root := t.TempDir()
	external := t.TempDir()
	writeFile(t, root, "docs/inside.md", "# Inside\n")
	outside := writeFile(t, external, "outside.md", "# Outside\n")
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "docs", "outside.md")))
	require.NoError(t, os.Symlink(external, filepath.Join(root, "docs", "linked-dir")))

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{Include: []string{"docs/**/*.md"}}, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/inside"}, sourceURIs(result.Documents))
}

func TestDiscover_RelativeContentDirUnderSymlinkedWorkingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks requires additional permissions on Windows")
	}
	physical := symlinkFreeTempDir(t)
	writeFile(t, physical, "docs/guide.md", "# Guide\n\nUseful guide.\n")
	writeFile(t, physical, "content/docs/guide.md", "# Guide\n\nUseful guide.\n")

	// The working directory must reach the content through a symlink. macOS supplies
	// one for free under /tmp and /var and Linux does not, so the link is created here
	// and the temporary directories are resolved first, leaving this the only symlink
	// in play on either platform.
	link := filepath.Join(symlinkFreeTempDir(t), "link")
	require.NoError(t, os.Symlink(physical, link))
	t.Chdir(link)
	workingDir, err := os.Getwd()
	require.NoError(t, err)
	require.Equal(t, link, workingDir, "the working directory must keep the symlink unresolved for this case to gate anything")

	tests := []struct {
		name       string
		contentDir string
	}{
		{name: "nested directory", contentDir: "./content"},
		{name: "working directory itself", contentDir: "."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(tt.contentDir), &domain.ManifestIndex{
				Include: []string{"docs/**/*.md"},
			}, "acdc")
			require.NoError(t, err)
			require.Equal(t, []string{"acdc://docs/guide"}, sourceURIs(result.Documents))
		})
	}
}

func TestDiscover_LegacySkipsInvalidFilesAndBuildsChunks(t *testing.T) {
	root := t.TempDir()
	resourcesDir := content.NewContentProvider(root).ResourcesDir
	writeFile(t, resourcesDir, "valid.md", "---\nname: Valid\ndescription: Valid description\n---\n# Valid\n\nBody.\n")
	writeFile(t, resourcesDir, "broken.md", "---\nname: [\n---\n# Broken\n")
	writeFile(t, resourcesDir, "missing.md", "---\nname: Missing description\n---\n# Missing\n")
	writeFile(t, resourcesDir, "ignore.txt", "not a resource")

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), nil, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://valid"}, sourceURIs(result.Documents))
	require.NotEmpty(t, result.Chunks)
	require.Equal(t, "# Valid\n\nBody.\n", result.Documents[0].Content)
}

func TestDiscover_LegacyMissingDirectoryAndCancellation(t *testing.T) {
	root := t.TempDir()

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), nil, "acdc")
	require.NoError(t, err)
	require.Empty(t, result.Documents)

	resourcesDir := content.NewContentProvider(root).ResourcesDir
	require.NoError(t, os.MkdirAll(resourcesDir, 0o755))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Discover(ctx, slog.New(slog.DiscardHandler), content.NewContentProvider(root), nil, "acdc")
	require.ErrorIs(t, err, context.Canceled)
}

func TestDiscover_LegacyIgnoresLenientOption(t *testing.T) {
	root := t.TempDir()
	resourcesDir := content.NewContentProvider(root).ResourcesDir
	writeFile(t, resourcesDir, "valid.md", "---\nname: Valid\ndescription: Valid description\n---\n# Valid\n\nBody.\n")
	writeFile(t, resourcesDir, "no-frontmatter.md", "# No Frontmatter\n\nBody.\n")

	strict, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), nil, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://valid"}, sourceURIs(strict.Documents))

	lenient, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), nil, "acdc", WithLenientIndex())
	require.NoError(t, err)

	require.Equal(t, strict, lenient)
}

func TestDiscover_FailsForUnresolvableLegacyRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks requires additional permissions on Windows")
	}
	root := t.TempDir()
	cp := content.NewContentProvider(root)
	require.NoError(t, os.MkdirAll(cp.ConfigDir, 0o755))
	require.NoError(t, os.Symlink(cp.ResourcesDir, cp.ResourcesDir))

	_, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), nil, "acdc")
	require.ErrorContains(t, err, "resolve resources root")
}

func TestDiscover_LenientZeroMatchesReturnsEmptyResult(t *testing.T) {
	root := t.TempDir()

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/**/*.md"},
	}, "acdc", WithLenientIndex())
	require.NoError(t, err)
	require.Empty(t, result.Documents)
	require.Empty(t, result.Chunks)
}

func TestDiscover_LenientSkipsUnparsableFilesButIndexesSiblings(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/good.md", "# Good\n\nBody.\n")
	writeFile(t, root, "docs/bad.md", "---\nname: [\n---\n# Bad\n")

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/*.md"},
	}, "acdc", WithLenientIndex())
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/good"}, sourceURIs(result.Documents))
}

// TestDiscover_LenientSkipsUnaddressableURIButIndexesSiblings covers the
// zero-config side of the same failure: the user declared nothing, so
// refusing to start over one malformed filename would turn it into zero
// documentation. The file is skipped and its siblings are still discovered.
func TestDiscover_LenientSkipsUnaddressableURIButIndexesSiblings(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/good.md", "# Good\n\nBody.\n")
	badPath := writeFile(t, root, "docs/a\nb.md", "# Bad\n")
	_, statErr := os.Stat(badPath)
	require.NoError(t, statErr, "fixture file with a control character in its name must exist")

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/*.md"},
	}, "acdc", WithLenientIndex())
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/good"}, sourceURIs(result.Documents))
}

// TestDiscover_LegacySkipsUnaddressableURI pins legacy discovery's existing,
// policy-agnostic convention: skip with a warning and keep going, the same
// way it already treats an unreadable or unparsable legacy resource file.
func TestDiscover_LegacySkipsUnaddressableURI(t *testing.T) {
	root := t.TempDir()
	resourcesDir := content.NewContentProvider(root).ResourcesDir
	writeFile(t, resourcesDir, "valid.md", "---\nname: Valid\ndescription: Valid description\n---\n# Valid\n\nBody.\n")
	badPath := writeFile(t, resourcesDir, "a\nb.md", "---\nname: Bad\ndescription: Bad description\n---\n# Bad\n")
	_, statErr := os.Stat(badPath)
	require.NoError(t, statErr, "fixture file with a control character in its name must exist")

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), nil, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://valid"}, sourceURIs(result.Documents))
}

func TestDiscover_LenientStillRejectsRootEscapingPatterns(t *testing.T) {
	root := t.TempDir()

	_, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"../docs/*.md"},
	}, "acdc", WithLenientIndex())
	require.ErrorContains(t, err, "index pattern escapes content directory")
}

func TestDiscover_PrunesGitDirectoryUnderBothPolicies(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".git/x.md", "# Git\n")
	writeFile(t, root, "docs/guide.md", "# Guide\n")

	for _, opts := range [][]DiscoverOption{nil, {WithLenientIndex()}} {
		result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
			Include: []string{"**/*.md"},
		}, "acdc", opts...)
		require.NoError(t, err)
		require.Equal(t, []string{"acdc://docs/guide"}, sourceURIs(result.Documents))
	}
}

func TestDiscover_PrunesBuildArtifactDirectoriesOnlyWhenLenient(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "node_modules/x.md", "# Vendored\n")
	writeFile(t, root, "docs/guide.md", "# Guide\n")

	strict, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"**/*.md"},
	}, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/guide", "acdc://node_modules/x"}, sourceURIs(strict.Documents))

	lenient, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"**/*.md"},
	}, "acdc", WithLenientIndex())
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/guide"}, sourceURIs(lenient.Documents))
}

func TestDiscover_PrunesNestedBuildArtifactDirectoriesOnlyWhenLenient(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/build/generated.md", "# Generated\n")
	writeFile(t, root, "docs/guide.md", "# Guide\n")

	strict, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"**/*.md"},
	}, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/build/generated", "acdc://docs/guide"}, sourceURIs(strict.Documents))

	lenient, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"**/*.md"},
	}, "acdc", WithLenientIndex())
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/guide"}, sourceURIs(lenient.Documents))
}

func TestDiscover_DoesNotPruneContentRootItself(t *testing.T) {
	root := t.TempDir()
	buildRoot := filepath.Join(root, "build")
	require.NoError(t, os.MkdirAll(filepath.Join(buildRoot, "docs"), 0o755))
	writeFile(t, buildRoot, "docs/guide.md", "# Guide\n")

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(buildRoot), &domain.ManifestIndex{
		Include: []string{"docs/**/*.md"},
	}, "acdc", WithLenientIndex())
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/guide"}, sourceURIs(result.Documents))
}

func TestDiscover_DescendsOnlyDirectoriesIncludePatternsCanReach(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "README.md", "# Readme\n")
	writeFile(t, root, "docs/guide.md", "# Guide\n")
	writeFile(t, root, "docs/api/auth.md", "# Auth\n")
	writeFile(t, root, "src/main.md", "# Main\n")
	writeFile(t, root, "node_modules/pkg/readme.md", "# Vendored\n")

	everything := []string{".", "docs", "docs/api", "node_modules", "node_modules/pkg", "src"}
	tests := []struct {
		name          string
		include       []string
		wantDescended []string
		wantSources   []string
	}{
		{
			name:          "a literal base bounds traversal to its own subtree",
			include:       []string{"docs/**/*.md"},
			wantDescended: []string{".", "docs", "docs/api"},
			wantSources:   []string{"acdc://docs/api/auth", "acdc://docs/guide"},
		},
		{
			name:          "a root anchored pattern descends nothing",
			include:       []string{"README.md"},
			wantDescended: []string{"."},
			wantSources:   []string{"acdc://README"},
		},
		{
			name:          "a globstar descends everything",
			include:       []string{"**/*.md"},
			wantDescended: everything,
			wantSources: []string{
				"acdc://README", "acdc://docs/api/auth", "acdc://docs/guide",
				"acdc://node_modules/pkg/readme", "acdc://src/main",
			},
		},
		{
			name:          "a wildcard first segment descends everything it cannot rule out",
			include:       []string{"d*cs/**"},
			wantDescended: everything,
			wantSources:   []string{"acdc://docs/api/auth", "acdc://docs/guide"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var descended []string
			result, err := discoverWithOps(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
				Include: tt.include,
			}, "acdc", recordingDiscoveryOps(&descended))
			require.NoError(t, err)
			require.Equal(t, tt.wantDescended, descended)
			require.Equal(t, tt.wantSources, sourceURIs(result.Documents))
		})
	}
}

func TestDiscover_DescendsTheAncestorsOfANestedPatternBase(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a/b/guide.md", "# Guide\n")
	writeFile(t, root, "a/c/other.md", "# Other\n")

	var descended []string
	result, err := discoverWithOps(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"a/b/*.md"},
	}, "acdc", recordingDiscoveryOps(&descended))
	require.NoError(t, err)
	require.Equal(t, []string{".", "a", "a/b"}, descended)
	require.Equal(t, []string{"acdc://a/b/guide"}, sourceURIs(result.Documents))
}

func TestDiscover_PrunesArtifactDirectoriesInsidePatternAdmittedSubtrees(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/guide.md", "# Guide\n")
	writeFile(t, root, "docs/build/generated.md", "# Generated\n")

	var descended []string
	result, err := discoverWithOps(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/**/*.md"},
	}, "acdc", recordingDiscoveryOps(&descended), WithLenientIndex())
	require.NoError(t, err)
	require.Equal(t, []string{".", "docs"}, descended)
	require.Equal(t, []string{"acdc://docs/guide"}, sourceURIs(result.Documents))
}

// Bounding traversal must never change what is selected.
func TestDiscover_BoundedTraversalPreservesSelection(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "README.md", "# Readme\n")
	writeFile(t, root, "docs/guide.md", "# Guide\n")
	writeFile(t, root, "docs/api/auth.md", "# Auth\n")
	writeFile(t, root, "docs/generated/skip.md", "# Skip\n")
	writeFile(t, root, "adr/0001-record.md", "# Record\n")
	writeFile(t, root, "src/internal/notes.md", "# Notes\n")
	writeFile(t, root, "node_modules/pkg/readme.md", "# Vendored\n")

	tests := []struct {
		name    string
		include []string
		exclude []string
		opts    []DiscoverOption
		want    []string
	}{
		{
			name:    "zero-config defaults",
			include: []string{"README.md", "docs/**/*.md"},
			exclude: []string{"docs/generated/**"},
			want:    []string{"acdc://README", "acdc://docs/api/auth", "acdc://docs/guide"},
		},
		{
			name:    "everything under a strict policy",
			include: []string{"**/*.md"},
			want: []string{
				"acdc://README", "acdc://adr/0001-record", "acdc://docs/api/auth",
				"acdc://docs/generated/skip", "acdc://docs/guide",
				"acdc://node_modules/pkg/readme", "acdc://src/internal/notes",
			},
		},
		{
			name:    "everything under a lenient policy",
			include: []string{"**/*.md"},
			opts:    []DiscoverOption{WithLenientIndex()},
			want: []string{
				"acdc://README", "acdc://adr/0001-record", "acdc://docs/api/auth",
				"acdc://docs/generated/skip", "acdc://docs/guide", "acdc://src/internal/notes",
			},
		},
		{
			name:    "a bare globstar",
			include: []string{"**"},
			want: []string{
				"acdc://README", "acdc://adr/0001-record", "acdc://docs/api/auth",
				"acdc://docs/generated/skip", "acdc://docs/guide",
				"acdc://node_modules/pkg/readme", "acdc://src/internal/notes",
			},
		},
		{
			name:    "braced alternatives",
			include: []string{"{docs,adr}/**/*.md"},
			want: []string{
				"acdc://adr/0001-record", "acdc://docs/api/auth",
				"acdc://docs/generated/skip", "acdc://docs/guide",
			},
		},
		{
			name:    "several disjoint bases",
			include: []string{"src/**/*.md", "adr/*.md"},
			want:    []string{"acdc://adr/0001-record", "acdc://src/internal/notes"},
		},
		{
			name:    "a nested base reached through its ancestors",
			include: []string{"docs/api/*.md"},
			want:    []string{"acdc://docs/api/auth"},
		},
		{
			name:    "root level files only",
			include: []string{"*.md"},
			want:    []string{"acdc://README"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
				Include: tt.include,
				Exclude: tt.exclude,
			}, "acdc", tt.opts...)
			require.NoError(t, err)
			require.Equal(t, tt.want, sourceURIs(result.Documents))
		})
	}
}

// recordingDiscoveryOps walks the real filesystem while recording the directories
// the walk actually descended into, as slash paths relative to the content directory.
func recordingDiscoveryOps(descended *[]string) discoveryOps {
	ops := defaultDiscoveryOps()
	ops.walkDir = func(root string, walk fs.WalkDirFunc) error {
		return filepath.WalkDir(root, func(filePath string, entry fs.DirEntry, walkErr error) error {
			err := walk(filePath, entry, walkErr)
			if walkErr != nil || err != nil || !entry.IsDir() {
				return err
			}
			relativePath, relativeErr := filepath.Rel(root, filePath)
			if relativeErr != nil {
				return relativeErr
			}
			*descended = append(*descended, filepath.ToSlash(relativePath))
			return nil
		})
	}
	return ops
}

func symlinkFreeTempDir(t *testing.T) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return resolved
}

// Index patterns resolve against the content directory, never against the directory
// holding the config file. The two coincided while the manifest sat at the root;
// re-anchoring to the config file's directory would silently break every
// docs/**/*.md selection in the wild.
func TestDiscover_PatternsAnchorToContentRootNotConfigDir(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/guide.md", "# Guide\n\nRoot-anchored body.\n")
	writeFile(t, root, ".acdc/docs/decoy.md", "# Decoy\n\nConfig-anchored body.\n")
	writeFile(t, root, ".acdc/config.yaml", "server:\n  name: test\n  version: \"1.0\"\n  instructions: test\n")

	cp := content.NewContentProvider(root)
	index := &domain.ManifestIndex{Include: []string{"docs/**/*.md"}}

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), cp, index, "acdc")
	require.NoError(t, err)

	var paths []string
	for _, s := range result.Documents {
		paths = append(paths, s.RelativePath)
	}

	require.Contains(t, paths, "docs/guide.md")
	require.NotContains(t, paths, ".acdc/docs/decoy.md")
}

func writeFile(t *testing.T, root, name, body string) string {
	t.Helper()
	path := filepath.Join(root, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func sourceURIs(sources []domain.Document) []string {
	uris := make([]string, len(sources))
	for i, source := range sources {
		uris[i] = source.URI
	}
	return uris
}

// sortSelectedFiles must order by the native canonical path, not by the
// slash-converted relativePath -- the two disagree whenever a directory
// separator byte and an ordinary filename byte fall on opposite sides of each
// other under the two encodings. This test constructs that disagreement
// directly as data, with a literal '\' byte in one path, rather than relying
// on a filesystem walk: a real walk's paths use whatever separator the host
// OS produces, so on a '/'-separator platform the two sort keys always
// coincide and a walk-based test cannot observe a regression here at all.
//
// The pair is "a\sub.md" vs "aZ.md": '\' is 0x5C and 'Z' is 0x5A, so 'Z'
// sorts first natively (byte 0x5A < 0x5C) but last under the slash form,
// where the corresponding byte is '/' (0x2F < 0x5A). Any implementation
// that sorts by relativePath instead of path fails this on every platform.
func TestSortSelectedFiles_OrdersByNativePathNotSlashForm(t *testing.T) {
	nested := selectedFile{path: `root\a\sub.md`, relativePath: "a/sub.md"}
	sibling := selectedFile{path: `root\aZ.md`, relativePath: "aZ.md"}

	tests := []struct {
		name  string
		input []selectedFile
	}{
		{name: "nested first", input: []selectedFile{nested, sibling}},
		{name: "sibling first", input: []selectedFile{sibling, nested}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := append([]selectedFile(nil), tt.input...)
			sortSelectedFiles(files)
			require.Equal(t, []selectedFile{sibling, nested}, files)
		})
	}
}

func captureDiscoveryLogs() (*slog.Logger, *bytes.Buffer) {
	var buffer bytes.Buffer
	return slog.New(slog.NewTextHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug})), &buffer
}

// TestDiscover_SkipsUnparsableFileUnderDeclaredIndex pins the contract change:
// a document the operator's own manifest selected, whose frontmatter is
// invalid, no longer fails discovery. A single malformed file costs one
// resource, not the whole server.
func TestDiscover_SkipsUnparsableFileUnderDeclaredIndex(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/good.md", "# Good\n\nBody.\n")
	writeFile(t, root, "docs/nested/bad.md", "---\ndescription: A series: what shipped\n---\n# Bad\n")

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/**/*.md"},
	}, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/good"}, sourceURIs(result.Documents))
}

// TestDiscover_SkipLogIdentifiesFileByRelativePath pins the diagnostic that
// makes the skip actionable: the log names the file by its path relative to
// the content directory, not by its base name, so it is locatable in a corpus where
// many directories hold a file of the same name.
func TestDiscover_SkipLogIdentifiesFileByRelativePath(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/nested/bad.md", "---\ndescription: A series: what shipped\n---\n# Bad\n")
	writeFile(t, root, "docs/good.md", "# Good\n\nBody.\n")

	logger, logs := captureDiscoveryLogs()
	_, err := Discover(context.Background(), logger, content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/**/*.md"},
	}, "acdc")
	require.NoError(t, err)

	output := logs.String()
	require.Contains(t, output, "docs/nested/bad.md")
	require.Contains(t, output, "invalid YAML in frontmatter")
	require.Contains(t, output, "level=WARN")
}

// TestDiscover_SkipsUnreadableFileUnderDeclaredIndex covers the second
// content-level failure: an unreadable selected file is skipped, not fatal.
func TestDiscover_SkipsUnreadableFileUnderDeclaredIndex(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/good.md", "# Good\n\nBody.\n")
	writeFile(t, root, "docs/bad.md", "# Bad\n")

	// Matched on base name, not on the path writeFile returned: discovery
	// canonicalizes every selected path, which on macOS rewrites the temp
	// root's /var prefix to /private/var and would never compare equal.
	ops := defaultDiscoveryOps()
	ops.readFile = func(path string) ([]byte, error) {
		if filepath.Base(path) == "bad.md" {
			return nil, errors.New("permission denied")
		}
		return os.ReadFile(path)
	}

	result, err := discoverWithOps(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/*.md"},
	}, "acdc", ops)
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/good"}, sourceURIs(result.Documents))
}

// TestDiscover_SkipsUnaddressableFileUnderDeclaredIndex covers the third
// content-level failure: a selected file whose relative path cannot form a
// valid resource URI is skipped, not fatal.
func TestDiscover_SkipsUnaddressableFileUnderDeclaredIndex(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/good.md", "# Good\n\nBody.\n")
	badPath := writeFile(t, root, "docs/a\nb.md", "# Bad\n")
	_, statErr := os.Stat(badPath)
	require.NoError(t, statErr, "fixture file with a control character in its name must exist")

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/*.md"},
	}, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/good"}, sourceURIs(result.Documents))
}

// TestDiscover_ConfiguredStillFailsOnConfigurationErrors pins the other side
// of the line the change draws: what the manifest *selected* stays fatal even
// though what discovery *found* no longer is.
func TestDiscover_ConfiguredStillFailsOnConfigurationErrors(t *testing.T) {
	t.Run("selected non-Markdown file", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, "docs/readme.txt", "not markdown")

		_, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
			Include: []string{"docs/**"},
		}, "acdc")
		require.ErrorContains(t, err, "configured index selected non-Markdown file")
	})

	t.Run("zero files matched", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, "docs/guide.md", "# Guide\n")

		_, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
			Include: []string{"handbook/**/*.md"},
		}, "acdc")
		require.ErrorContains(t, err, "configured index matched no files")
	})
}

// TestDiscover_AllSelectedFilesUnparsableYieldsEmptyCatalog covers the extreme
// of the skip contract: a selection every one of whose documents is malformed
// is still a valid, if empty, catalog. The manifest selected files, so the
// "matched no files" configuration error does not apply.
func TestDiscover_AllSelectedFilesUnparsableYieldsEmptyCatalog(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/one.md", "---\ndescription: A series: what shipped\n---\n# One\n")
	writeFile(t, root, "docs/two.md", "---\nname: [\n---\n# Two\n")

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/*.md"},
	}, "acdc")
	require.NoError(t, err)
	require.Empty(t, result.Documents)
	require.Empty(t, result.Chunks)
}

// TestDiscover_ConfiguredSkipsDocumentWhoseURIIsAlreadyClaimed pins the
// collision half of the skip contract. guide.md and guide.markdown both
// resolve to acdc://docs/guide, which NewResourceProvider rejects outright, so
// emitting both would take the catalog down over two files that merely share a
// name.
func TestDiscover_ConfiguredSkipsDocumentWhoseURIIsAlreadyClaimed(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "docs/guide.md", "# Guide\n\n## Setup\n\nMarkdown extension.\n")
	writeFile(t, root, "docs/guide.markdown", "# Guide\n\n## Setup\n\nMarkdown extension, longer form.\n")

	logger, logs := captureDiscoveryLogs()
	result, err := Discover(context.Background(), logger, content.NewContentProvider(root), &domain.ManifestIndex{
		Include: []string{"docs/*"},
	}, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/guide"}, sourceURIs(result.Documents))

	// The surviving document must own every chunk: an orphaned chunk from the
	// dropped document would collide in the provider and defeat the skip.
	for _, chunk := range result.Chunks {
		require.Equal(t, "acdc://docs/guide", chunk.SourceURI)
	}

	output := logs.String()
	require.Contains(t, output, "docs/guide.md")
	require.Contains(t, output, "docs/guide.markdown")
	require.Contains(t, output, "level=WARN")
}

// TestDiscover_LegacySkipsDocumentWhoseURIIsAlreadyClaimed pins the same
// collision handling in legacy .acdc/resources mode, which shares the
// provider that rejects duplicates.
func TestDiscover_LegacySkipsDocumentWhoseURIIsAlreadyClaimed(t *testing.T) {
	root := t.TempDir()
	resourcesDir := content.NewContentProvider(root).ResourcesDir
	writeFile(t, resourcesDir, "guide.md", "---\nname: Guide\ndescription: Short form.\n---\n# Guide\n\nBody.\n")
	writeFile(t, resourcesDir, "guide.markdown", "---\nname: Guide\ndescription: Long form.\n---\n# Guide\n\nBody.\n")

	result, err := Discover(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), nil, "acdc")
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://guide"}, sourceURIs(result.Documents))
}

package resources

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestDiscoverWithOps_ConfiguredFilesystemFailures(t *testing.T) {
	root := "/catalog"
	file := root + "/docs/guide.md"
	infoErr := errors.New("entry metadata unavailable")
	canonicalErr := errors.New("file disappeared")
	containmentErr := "selected file escapes content directory"
	relativeErr := errors.New("cannot make relative path")
	walkErr := errors.New("directory traversal failed")

	tests := []struct {
		name      string
		configure func(ops *discoveryOps)
		wantErr   error
		contains  string
	}{
		{
			name: "walk error", wantErr: walkErr,
			configure: func(ops *discoveryOps) {
				ops.walkDir = func(path string, walk fs.WalkDirFunc) error {
					return walk(path+"/docs", nil, walkErr)
				}
			},
		},
		{
			name: "entry metadata error", wantErr: infoErr,
			configure: func(ops *discoveryOps) {
				ops.walkDir = walkOne(file, testDirEntry{name: "guide.md", infoErr: infoErr})
			},
		},
		{
			name: "canonicalization error", wantErr: canonicalErr,
			configure: func(ops *discoveryOps) {
				ops.walkDir = walkOne(file, regularEntry("guide.md"))
				ops.canonicalPath = func(path string) (string, error) {
					if path == root {
						return root, nil
					}
					return "", canonicalErr
				}
			},
		},
		{
			name: "containment error", contains: containmentErr,
			configure: func(ops *discoveryOps) {
				ops.walkDir = walkOne(file, regularEntry("guide.md"))
				ops.canonicalPath = func(path string) (string, error) {
					if path == root {
						return root, nil
					}
					return "/outside/guide.md", nil
				}
			},
		},
		{
			name: "relative path error", wantErr: relativeErr,
			configure: func(ops *discoveryOps) {
				ops.walkDir = walkOne(file, regularEntry("guide.md"))
				ops.relativePath = func(_, _ string) (string, error) { return "", relativeErr }
			},
		},
		{
			name: "directory relative path error", wantErr: relativeErr,
			configure: func(ops *discoveryOps) {
				ops.walkDir = walkOne(root+"/docs", directoryEntry("docs"))
				ops.relativePath = func(_, _ string) (string, error) { return "", relativeErr }
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ops := successfulDiscoveryOps(root)
			tt.configure(&ops)

			_, err := discoverWithOps(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{Include: []string{"docs/*.md"}}, "acdc", ops)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			}
			if tt.contains != "" {
				require.ErrorContains(t, err, tt.contains)
			}
		})
	}
}

func TestDiscoverWithOps_LegacyTraversalAndCancellationFailures(t *testing.T) {
	root := "/catalog"
	resourcesRoot := content.NewContentProvider(root).ResourcesDir
	file := resourcesRoot + "/guide.md"
	walkErr := errors.New("legacy traversal failed")
	infoErr := errors.New("legacy entry metadata unavailable")
	relativeErr := errors.New("legacy relative path unavailable")

	tests := []struct {
		name      string
		configure func(ops *discoveryOps, cancel context.CancelFunc)
		wantErr   error
	}{
		{
			name: "walk error", wantErr: walkErr,
			configure: func(ops *discoveryOps, _ context.CancelFunc) {
				ops.walkDir = func(path string, walk fs.WalkDirFunc) error {
					return walk(path+"/nested", nil, walkErr)
				}
			},
		},
		{
			name: "entry metadata error", wantErr: infoErr,
			configure: func(ops *discoveryOps, _ context.CancelFunc) {
				ops.walkDir = walkOne(file, testDirEntry{name: "guide.md", infoErr: infoErr})
			},
		},
		{
			name: "relative path error", wantErr: relativeErr,
			configure: func(ops *discoveryOps, _ context.CancelFunc) {
				ops.walkDir = walkOne(file, regularEntry("guide.md"))
				ops.relativePath = func(_, _ string) (string, error) { return "", relativeErr }
			},
		},
		{
			name: "cancellation after scan", wantErr: context.Canceled,
			configure: func(ops *discoveryOps, cancel context.CancelFunc) {
				ops.walkDir = func(path string, walk fs.WalkDirFunc) error {
					require.NoError(t, walk(file, regularEntry("guide.md"), nil))
					cancel()
					return nil
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ops := successfulDiscoveryOps(root)
			tt.configure(&ops, cancel)

			_, err := discoverWithOps(ctx, slog.New(slog.DiscardHandler), content.NewContentProvider(root), nil, "acdc", ops)
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestDiscoverWithOps_ConfiguredCancellationBeforeCatalogRead(t *testing.T) {
	root := "/catalog"
	file := root + "/docs/guide.md"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ops := successfulDiscoveryOps(root)
	ops.walkDir = func(path string, walk fs.WalkDirFunc) error {
		require.NoError(t, walk(file, regularEntry("guide.md"), nil))
		cancel()
		return nil
	}
	ops.readFile = func(string) ([]byte, error) {
		t.Fatal("a cancelled discovery must not read selected files")
		return nil, nil
	}

	_, err := discoverWithOps(ctx, slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{Include: []string{"docs/*.md"}}, "acdc", ops)
	require.ErrorIs(t, err, context.Canceled)
}

func TestDiscoverWithOps_ConfiguredSkipsUnreadableFileAndIndexesSibling(t *testing.T) {
	root := "/catalog"
	readableFile := root + "/docs/good.md"
	unreadableFile := root + "/docs/bad.md"
	readErr := errors.New("cannot read selected file")

	buildOps := func() discoveryOps {
		ops := successfulDiscoveryOps(root)
		ops.walkDir = func(_ string, walk fs.WalkDirFunc) error {
			if err := walk(unreadableFile, regularEntry("bad.md"), nil); err != nil {
				return err
			}
			return walk(readableFile, regularEntry("good.md"), nil)
		}
		ops.relativePath = func(_, path string) (string, error) {
			return strings.TrimPrefix(path, root+"/"), nil
		}
		ops.readFile = func(path string) ([]byte, error) {
			if path == unreadableFile {
				return nil, readErr
			}
			return []byte("# Good\n\nBody.\n"), nil
		}
		return ops
	}
	index := &domain.ManifestIndex{Include: []string{"docs/*.md"}}

	result, err := discoverWithOps(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), index, "acdc", buildOps(), WithLenientIndex())
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/good"}, sourceURIs(result.Documents))
}

func TestDiscoverWithOps_ConfiguredSkipsNonregularFileAndIndexesSibling(t *testing.T) {
	root := "/catalog"
	pipeFile := root + "/docs/pipe.md"
	regularFile := root + "/docs/good.md"

	ops := successfulDiscoveryOps(root)
	ops.walkDir = func(_ string, walk fs.WalkDirFunc) error {
		if err := walk(pipeFile, testDirEntry{name: "pipe.md", mode: fs.ModeNamedPipe}, nil); err != nil {
			return err
		}
		return walk(regularFile, regularEntry("good.md"), nil)
	}
	ops.relativePath = func(_, path string) (string, error) {
		return strings.TrimPrefix(path, root+"/"), nil
	}
	ops.readFile = func(path string) ([]byte, error) {
		if path == pipeFile {
			t.Fatal("a nonregular entry must be skipped before it is read")
		}
		return []byte("# Good\n\nBody.\n"), nil
	}

	result, err := discoverWithOps(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), &domain.ManifestIndex{Include: []string{"docs/*.md"}}, "acdc", ops)
	require.NoError(t, err)
	require.Equal(t, []string{"acdc://docs/good"}, sourceURIs(result.Documents))
}

func TestDiscoverWithOps_LegacySkipsUnreadableAndNonregularEntries(t *testing.T) {
	root := "/catalog"
	resourcesRoot := content.NewContentProvider(root).ResourcesDir
	file := resourcesRoot + "/guide.md"
	readErr := errors.New("legacy file unreadable")

	tests := []struct {
		name      string
		configure func(ops *discoveryOps)
	}{
		{
			name: "unreadable file",
			configure: func(ops *discoveryOps) {
				ops.walkDir = walkOne(file, regularEntry("guide.md"))
				ops.readFile = func(string) ([]byte, error) { return nil, readErr }
			},
		},
		{
			name: "nonregular file",
			configure: func(ops *discoveryOps) {
				ops.walkDir = walkOne(file, testDirEntry{name: "guide.md", mode: fs.ModeNamedPipe})
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ops := successfulDiscoveryOps(root)
			tt.configure(&ops)

			result, err := discoverWithOps(context.Background(), slog.New(slog.DiscardHandler), content.NewContentProvider(root), nil, "acdc", ops)
			require.NoError(t, err)
			require.Empty(t, result.Documents)
			require.Empty(t, result.Chunks)
		})
	}
}

func successfulDiscoveryOps(root string) discoveryOps {
	resourcesDir := content.NewContentProvider(root).ResourcesDir
	return discoveryOps{
		canonicalPath: func(path string) (string, error) { return path, nil },
		walkDir:       walkOne(root+"/docs/guide.md", regularEntry("guide.md")),
		readFile: func(string) ([]byte, error) {
			return []byte("---\nname: Guide\ndescription: Guide description\n---\n# Guide\n"), nil
		},
		relativePath: func(walkRoot, path string) (string, error) {
			if walkRoot == resourcesDir {
				return "guide.md", nil
			}
			return "docs/guide.md", nil
		},
	}
}

func walkOne(file string, entry fs.DirEntry) func(string, fs.WalkDirFunc) error {
	return func(_ string, walk fs.WalkDirFunc) error { return walk(file, entry, nil) }
}

func regularEntry(name string) testDirEntry {
	return testDirEntry{name: name}
}

func directoryEntry(name string) testDirEntry {
	return testDirEntry{name: name, mode: fs.ModeDir}
}

type testDirEntry struct {
	name    string
	infoErr error
	mode    fs.FileMode
}

func (entry testDirEntry) Name() string      { return entry.name }
func (entry testDirEntry) IsDir() bool       { return entry.mode.IsDir() }
func (entry testDirEntry) Type() fs.FileMode { return entry.mode }
func (entry testDirEntry) Info() (fs.FileInfo, error) {
	return testFileInfo{entry: entry}, entry.infoErr
}

type testFileInfo struct{ entry testDirEntry }

func (info testFileInfo) Name() string       { return info.entry.name }
func (info testFileInfo) Size() int64        { return 0 }
func (info testFileInfo) Mode() fs.FileMode  { return info.entry.mode }
func (info testFileInfo) ModTime() time.Time { return time.Time{} }
func (info testFileInfo) IsDir() bool        { return info.entry.mode.IsDir() }
func (info testFileInfo) Sys() any           { return nil }

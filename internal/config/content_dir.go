package config

import (
	"fmt"
	"path/filepath"
)

// ResolveContentDir returns an absolute content directory with symlinks
// resolved. Server identity and diagnostics use the same normalization.
func ResolveContentDir(dir string) (string, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve content directory %q: %w", dir, err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", fmt.Errorf("resolve content directory %q: %w", dir, err)
	}
	return resolved, nil
}

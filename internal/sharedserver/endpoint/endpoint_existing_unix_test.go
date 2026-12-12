//go:build unix

package endpoint

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenExistingEndpoint_AMissingDirectoryIsNotCreated(t *testing.T) {
	tests := []struct {
		name string
		dir  func(root string) string
	}{
		{name: "missing directory", dir: func(root string) string { return filepath.Join(root, "ep") }},
		{name: "missing parent", dir: func(root string) string { return filepath.Join(root, "parent", "ep") }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := shortTempDir(t)
			dir := tt.dir(root)

			_, err := OpenExistingEndpoint(dir)

			require.ErrorIs(t, err, fs.ErrNotExist)
			assert.NoDirExists(t, dir)
			assertDirEmpty(t, root)
		})
	}
}

func TestOpenExistingEndpoint_AcceptsAPrivateDirectoryAndLeavesItUnchanged(t *testing.T) {
	dir := filepath.Join(shortTempDir(t), "ep")
	require.NoError(t, os.Mkdir(dir, 0o700))
	before, err := os.Lstat(dir)
	require.NoError(t, err)

	endpoint, err := OpenExistingEndpoint(dir)
	require.NoError(t, err)

	socketPath, err := endpoint.SocketPath(testIdentity)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, testIdentity+".sock"), socketPath)
	lockPath, err := endpoint.LockPath(testIdentity)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, testIdentity+".lock"), lockPath)
	after, err := os.Lstat(dir)
	require.NoError(t, err)
	assert.Equal(t, before.Mode(), after.Mode())
	assert.Equal(t, before.ModTime(), after.ModTime(), "nothing may be created in the directory")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestOpenExistingEndpoint_RejectsAModeOtherThan0700WithoutRepairingIt(t *testing.T) {
	for _, mode := range []fs.FileMode{0o750, 0o755, 0o600, 0o777} {
		t.Run(mode.String(), func(t *testing.T) {
			dir := filepath.Join(shortTempDir(t), "ep")
			require.NoError(t, os.Mkdir(dir, 0o700))
			require.NoError(t, os.Chmod(dir, mode))
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

			_, err := OpenExistingEndpoint(dir)

			require.Error(t, err)
			assert.Contains(t, err.Error(), fmt.Sprintf("endpoint directory %s: mode %#o, want 0700", dir, mode))
			assert.NotErrorIs(t, err, fs.ErrNotExist)
			info, statErr := os.Lstat(dir)
			require.NoError(t, statErr)
			assert.Equal(t, mode, info.Mode().Perm(), "the check must not repair the mode")
		})
	}
}

func TestOpenExistingEndpoint_RejectsWhatIsNotADirectory(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, path string)
	}{
		{name: "regular file", prepare: func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, []byte("keep"), 0o700))
		}},
		{name: "symlink to a private directory", prepare: func(t *testing.T, path string) {
			target := path + ".target"
			require.NoError(t, os.Mkdir(target, 0o700))
			require.NoError(t, os.Symlink(target, path))
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(shortTempDir(t), "ep")
			tt.prepare(t, path)
			before, err := os.Lstat(path)
			require.NoError(t, err)

			_, err = OpenExistingEndpoint(path)

			require.Error(t, err)
			assert.Contains(t, err.Error(), "not a directory")
			assert.NotErrorIs(t, err, fs.ErrNotExist)
			after, err := os.Lstat(path)
			require.NoError(t, err)
			assert.Equal(t, before.Mode(), after.Mode(), "the entry must be left as it was")
		})
	}
}

func TestOpenExistingEndpoint_RejectsANonAbsoluteDir(t *testing.T) {
	for _, dir := range []string{"", "ep", "runtime/acdc-mcp", "@runtime/acdc-mcp"} {
		t.Run(fmt.Sprintf("%q", dir), func(t *testing.T) {
			cwd := chdirToEmptyDir(t)
			if dir == "ep" {
				// A relative path is rejected even when it names a directory
				// that would pass every other check.
				require.NoError(t, os.Mkdir(filepath.Join(cwd, dir), 0o700))
			}

			_, err := OpenExistingEndpoint(dir)

			require.Error(t, err)
			assert.Contains(t, err.Error(), fmt.Sprintf("endpoint directory %q is not an absolute path", dir))
		})
	}
}

func TestOpenExistingEndpoint_RejectsADirectoryOfAnotherOwner(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root owns the probe directory")
	}

	_, err := OpenExistingEndpoint("/")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "owned by uid 0")
}

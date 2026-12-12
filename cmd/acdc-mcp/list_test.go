package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// isolateEndpointDir points the per-user endpoint directory of this process
// at a directory that does not exist, on every platform, so a command that
// reaches discovery sees no shared server of the developer's.
func isolateEndpointDir(t *testing.T) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("HOME", base)
	t.Setenv("XDG_RUNTIME_DIR", base)
	t.Chdir(base)
}

func TestExecute_ListIsListedInHelp(t *testing.T) {
	out := captureStdout(t, func() {
		require.NoError(t, Execute("test", "test", "acdc-mcp", []string{"--help"}))
	})

	assert.Regexp(t, `(?m)^\s+list\s`, out)
	assert.Regexp(t, `(?m)^\s+browse\s`, out)
	assert.NotContains(t, out, "completion")
}

func TestExecute_ListHelpListsItsFlagsAndNoSettingsFlags(t *testing.T) {
	out := captureStdout(t, func() {
		require.NoError(t, Execute("test", "test", "acdc-mcp", []string{"list", "--help"}))
	})

	for _, flag := range []string{"--servers", "--clients", "--settings", "--format", "--no-trunc"} {
		assert.Contains(t, out, flag)
	}
	assert.Contains(t, out, "table")
	assert.Contains(t, out, "json")
	for _, flag := range []string{"--content-dir", "--transport", "--server-mode", "--no-open", "--pid"} {
		assert.NotContains(t, out, flag)
	}
}

func TestExecute_ListRejectsPositionalArguments(t *testing.T) {
	isolateEndpointDir(t)
	var err error

	out := captureStdout(t, func() {
		err = Execute("test", "test", "acdc-mcp", []string{"list", "extra"})
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "extra")
	assert.Empty(t, out)
}

func TestExecute_ListRejectsUnknownFlags(t *testing.T) {
	isolateEndpointDir(t)

	for _, flag := range []string{"--unknown-flag", "--content-dir=x", "--no-open"} {
		err := Execute("test", "test", "acdc-mcp", []string{"list", flag})

		require.Error(t, err, flag)
	}
}

func TestExecute_BrowseHelpListsPID(t *testing.T) {
	out := captureStdout(t, func() {
		require.NoError(t, Execute("test", "test", "acdc-mcp", []string{"browse", "--help"}))
	})

	assert.Contains(t, out, "--pid")
	assert.Contains(t, out, "acdc-mcp list")
}

func TestExecute_RootCommandRejectsPID(t *testing.T) {
	t.Chdir(t.TempDir())

	err := Execute("test", "test", "acdc-mcp", []string{"--pid", "1"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "pid")
}

func TestExecute_BrowseByPIDRejectsOtherFlagsBeforeAnything(t *testing.T) {
	isolateEndpointDir(t)
	var err error

	out := captureStdout(t, func() {
		err = Execute("test", "test", "acdc-mcp", []string{"browse", "--pid", "1", "--content-dir", "x", "--server-mode", "session"})
	})

	require.EqualError(t, err, "--pid cannot be combined with --content-dir, --server-mode")
	assert.Empty(t, out)
}

func TestExecute_BrowseRejectsAPIDThatIsNotANumber(t *testing.T) {
	isolateEndpointDir(t)

	err := Execute("test", "test", "acdc-mcp", []string{"browse", "--pid", "abc", "--no-open"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "pid")
}

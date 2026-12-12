//go:build unix

package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// With no endpoint directory there is no shared server: a completed scan.
func TestExecute_ListWithNoEndpointDirectoryPrintsAnEmptyResult(t *testing.T) {
	isolateEndpointDir(t)
	var err error

	out := captureStdout(t, func() {
		err = Execute("test", "test", "acdc-mcp", []string{"list", "--format", "json"})
	})

	require.NoError(t, err)
	assert.JSONEq(t, `{"servers": [], "clients": [], "unavailable": []}`, out)
}

func TestExecute_ListPrintsTheFullTableWhenStdoutIsNotATerminal(t *testing.T) {
	isolateEndpointDir(t)
	var err error

	out := captureStdout(t, func() {
		err = Execute("test", "test", "acdc-mcp", []string{"list", "--settings", "--servers"})
	})

	require.NoError(t, err)
	assert.Equal(t, "SERVERS\nPID  STATE  CLIENTS  STARTED  VERSION  WEB UI  LIVE VIEWERS  LOG PATH  ID  CONTENT DIR\n\n"+
		"SETTINGS\nPID  ID  KEY  VALUE\n\n"+
		"UNAVAILABLE\nPID  ID  SECTION  REASON\n", trimLineEnds(out))
}

func TestExecute_BrowseByPIDFailsWhenNoSharedServerHasThatPID(t *testing.T) {
	isolateEndpointDir(t)
	var err error

	out := captureStdout(t, func() {
		err = Execute("test", "test", "acdc-mcp", []string{"browse", "--pid", "1", "--no-open"})
	})

	require.EqualError(t, err, "failed to get the Web UI URL: no running shared server of this user has PID 1")
	assert.Empty(t, out)
}

func TestExecute_ListRejectsAnUnknownFormat(t *testing.T) {
	isolateEndpointDir(t)
	var err error

	out := captureStdout(t, func() {
		err = Execute("test", "test", "acdc-mcp", []string{"list", "--format", "nope"})
	})

	require.EqualError(t, err, `unknown format "nope": must be table or json`)
	assert.Empty(t, out)
}

func TestExecute_ListDoesNotDumpUsageOnAnError(t *testing.T) {
	isolateEndpointDir(t)

	stderr := captureStderr(t, func() {
		_ = Execute("test", "test", "acdc-mcp", []string{"list", "--format", "nope"})
	})

	assert.Contains(t, stderr, `Error: unknown format "nope": must be table or json`)
	assert.NotContains(t, stderr, "Usage:")
}

func TestExecute_BrowseByPIDRejectsANonPositivePID(t *testing.T) {
	isolateEndpointDir(t)

	err := Execute("test", "test", "acdc-mcp", []string{"browse", "--pid", "0", "--no-open"})

	require.EqualError(t, err, "--pid must be a positive process ID, got: 0")
}

// trimLineEnds drops the padding tabwriter may leave after the last column.
func trimLineEnds(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return strings.Join(lines, "\n")
}

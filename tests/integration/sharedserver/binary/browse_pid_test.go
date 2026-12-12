//go:build unix

package binary

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runBrowseByPID runs `browse --pid` with args from the root of env, which
// is not a content directory, and returns how it ended.
func runBrowseByPID(t *testing.T, env *testkit.BinaryEnv, deadline time.Time, pid int, args ...string) testkit.CommandResult {
	t.Helper()
	return env.Run(t, deadline, append([]string{"browse", "--pid", strconv.Itoa(pid)}, args...)...)
}

// requireBrowseFailure requires exit code 1, nothing on stdout and one
// "Error: " line on stderr, and returns that line.
func requireBrowseFailure(t *testing.T, result testkit.CommandResult) string {
	t.Helper()
	require.Equal(t, 1, result.ExitCode, "stdout:\n%s\nstderr:\n%s", result.Stdout, result.Stderr)
	assert.Empty(t, result.Stdout)
	errorLines := stderrLinesWithPrefix(result.Stderr, "Error: ")
	require.Len(t, errorLines, 1, "stderr:\n%s", result.Stderr)
	return errorLines[0]
}

func TestBinary_BrowseByPIDPrintsTheWebUIURLOfThatServerWithoutStartingAnother(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	s := startAttachedSession(t, deadline)
	entries := dirEntries(t, s.env.EndpointDir())
	logs := dirEntries(t, s.env.LogDir())

	result := runBrowseByPID(t, s.env, deadline, s.owned.PID(), "--no-open", "--ui-max-results", "7")

	require.Equal(t, 0, result.ExitCode, "stderr:\n%s", result.Stderr)
	uiURL := strings.TrimSuffix(result.Stdout, "\n")
	require.Equal(t, uiURL+"\n", result.Stdout, "stdout must hold the URL line only")
	require.True(t, strings.HasPrefix(uiURL, "http://127.0.0.1:") && strings.HasSuffix(uiURL, "/ui/"), "unexpected URL %q", uiURL)
	requireUIServed(t, uiURL)

	doc := listJSON(t, s.env, deadline, "--servers", "--settings")
	require.Len(t, doc.Servers, 1, "no other shared server was started")
	assert.Equal(t, ptr(s.owned.PID()), doc.Servers[0].PID)
	assert.Equal(t, ptr(uiURL), doc.Servers[0].UIURL, "the URL is that of the Web UI of the server with the PID")
	assert.Equal(t, ptr(1), doc.Servers[0].ClientCount, "a browse is not an attached session")
	require.Len(t, doc.Settings, 1)
	assert.Equal(t, float64(7), doc.Settings[0].Values["ui.max_results"])
	assert.Equal(t, entries, dirEntries(t, s.env.EndpointDir()))
	assert.Equal(t, logs, dirEntries(t, s.env.LogDir()))
	runs, err := testkit.ReadServerRuns(s.logPath)
	require.NoError(t, err)
	require.Len(t, runs, 1, "browse --pid starts no shared server")
	assert.Equal(t, []string{"attached:" + s.session}, runs[0].Sessions)

	again := runBrowseByPID(t, s.env, deadline, s.owned.PID(), "--no-open")
	require.Equal(t, 0, again.ExitCode, "stderr:\n%s", again.Stderr)
	assert.Equal(t, uiURL+"\n", again.Stdout, "a second request gets the URL of the running Web UI")
	endSession(t, s.launch, deadline)
}

func TestBinary_BrowseByPIDOpensTheBrowserOnThePrintedURL(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	s := startAttachedSession(t, deadline)
	opened := fakeBrowserOpeners(t, s.env)

	result := runBrowseByPID(t, s.env, deadline, s.owned.PID())

	require.Equal(t, 0, result.ExitCode, "stderr:\n%s", result.Stderr)
	data, err := os.ReadFile(opened)
	require.NoError(t, err)
	assert.Equal(t, result.Stdout, string(data))
	endSession(t, s.launch, deadline)
}

// The settings of the caller are not those of the server: with --pid the
// server mode and the transport of the environment do not matter.
func TestBinary_BrowseByPIDIgnoresTheServerModeAndTransportOfItsEnvironment(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	s := startAttachedSession(t, deadline)
	s.env.Setenv("ACDC_MCP_SERVER_MODE=session", "ACDC_MCP_TRANSPORT=sse", "ACDC_MCP_CONTENT_DIR=/nonexistent/acdc/content")

	result := runBrowseByPID(t, s.env, deadline, s.owned.PID(), "--no-open")

	require.Equal(t, 0, result.ExitCode, "stderr:\n%s", result.Stderr)
	requireUIServed(t, strings.TrimSuffix(result.Stdout, "\n"))
	endSession(t, s.launch, deadline)
}

func TestBinary_BrowseByPIDFailsWhenNoSharedServerHasThatPID(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	s := startAttachedSession(t, deadline)
	// A live process of this user that is not a shared server.
	proxy := s.launch.PID()

	result := runBrowseByPID(t, s.env, deadline, proxy, "--no-open")

	assert.Equal(t, "Error: failed to get the Web UI URL: no running shared server of this user has PID "+strconv.Itoa(proxy), requireBrowseFailure(t, result))
	doc := listJSON(t, s.env, deadline)
	require.Len(t, doc.Servers, 1)
	assert.Nil(t, doc.Servers[0].UIURL, "no Web UI was started")
	endSession(t, s.launch, deadline)
}

func TestBinary_BrowseByPIDFailsWithoutAnEndpointDirectoryAndCreatesNothing(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)
	pid := os.Getpid()

	result := runBrowseByPID(t, env, deadline, pid, "--no-open")

	assert.Equal(t, "Error: failed to get the Web UI URL: no running shared server of this user has PID "+strconv.Itoa(pid), requireBrowseFailure(t, result))
	requireAbsent(t, env.EndpointDir())
	requireAbsent(t, env.LogDir())
}

func TestBinary_BrowseByPIDRejectsTheSettingsFlags(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)

	result := runBrowseByPID(t, env, deadline, 1, "--content-dir", "x")

	assert.Equal(t, "Error: --pid cannot be combined with --content-dir", requireBrowseFailure(t, result))
	requireAbsent(t, env.EndpointDir())
	requireAbsent(t, env.LogDir())
}

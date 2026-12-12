//go:build darwin || linux

package binary

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testProcessInitialized bounds from above the start time of this test
// process: package variables are initialized after it started.
var testProcessInitialized = time.Now()

// The fake server runs in this test process, so its start time is that of
// the test process and its arguments hold no --content-dir.
func TestBinary_ListShowsTheProcessStartTimeOfAServerThatGivesNoStatus(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)
	id := strings.Repeat("0b", 16)
	// One connection per list run; the fake hangs up on the status hello as
	// a binary older than it does.
	env.EndpointHarness(t).ServeScripted(id, testkit.ScriptedConnection{HangUp: true}, testkit.ScriptedConnection{HangUp: true})

	doc := listJSON(t, env, deadline, "--servers", "--clients")
	blocks := listTable(t, env, deadline, "--servers", "--clients")

	require.Len(t, doc.Servers, 1)
	server := doc.Servers[0]
	assert.Equal(t, id, server.ServerID)
	assert.Equal(t, "no-status", server.State)
	assert.Equal(t, ptr(os.Getpid()), server.PID)
	assert.Nil(t, server.Version)
	assert.Nil(t, server.ContentDir, "the test process has no --content-dir argument")
	require.NotNil(t, server.StartedAt, "the start time of the server process is known")
	assert.WithinRange(t, *server.StartedAt, testProcessInitialized.Add(-time.Hour), testProcessInitialized.Add(2*time.Second))
	assert.Equal(t, []listedUnavailable{{ServerID: id, PID: ptr(os.Getpid()), Section: "clients", Reason: "no_status"}}, doc.Unavailable)

	assert.Equal(t, []string{"no-status"}, cells(t, blocks, "SERVERS", "STATE"))
	assert.Equal(t, []string{server.StartedAt.UTC().Format(time.RFC3339)}, cells(t, blocks, "SERVERS", "STARTED"))
	assert.Equal(t, []string{"-"}, cells(t, blocks, "SERVERS", "CONTENT DIR"))
	assert.Equal(t, []string{"-"}, cells(t, blocks, "SERVERS", "VERSION"))
}

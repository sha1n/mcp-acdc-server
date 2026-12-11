//go:build unix

package binary

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/sha1n/mcp-acdc-server/internal/testutil/slogtext"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// attachedLinger is the linger of a session's launch, so of every run the
// session spawns: a cold-attach run or a recovery run. Each such run has the
// session attached from its first hello to the test's end, so the linger
// bounds only the window from its bind to that hello, and its exit once the
// session ends; no such run expires or is replaced except by the test's own
// signal.
const attachedLinger = "5s"

// ownedServerLinger outlasts the window from the owned server's bind to the
// session's attach, which spans the start of a second process; the linger is
// not part of the identity, and the test stops the owned server itself. As
// the largest launch linger of its environment it also sets the leak guard's
// bound: the guard waits that long plus its grace for a run that has logged
// no linger expiry.
const ownedServerLinger = "1m"

// attachedSession is a handshaken session and the run serving it. The run is
// owned, a child the test started as the shared server, so the test signals
// it through its own handle only.
type attachedSession struct {
	env        *testkit.BinaryEnv
	endpoints  *testkit.SharedServerHarness
	contentDir string
	args       []string
	owned      *testkit.BinaryLaunch
	launch     *testkit.BinaryLaunch
	session    string
	logPath    string
	server     testkit.ServerRun
}

func startAttachedSession(t *testing.T, deadline time.Time) attachedSession {
	t.Helper()
	return startAttachedSessionWith(t, deadline, (*testkit.BinaryEnv).Start)
}

// startAttachedSessionWith starts the owned shared server of the session's
// arguments, then the session with start, and requires that the session
// attached to the owned server rather than to a candidate it spawned.
func startAttachedSessionWith(t *testing.T, deadline time.Time, start func(*testkit.BinaryEnv, testing.TB, ...string) *testkit.BinaryLaunch) attachedSession {
	t.Helper()
	s := attachedSession{env: testkit.NewBinaryEnv(t, acdcBinary), contentDir: testkit.CreateTestContentDir(t, nil)}
	s.args = sharedLaunchArgs(s.contentDir, "--shared-server-linger", attachedLinger)
	s.endpoints = s.env.EndpointHarness(t)
	s.endpoints.Binary = identity.Binary{Version: "dev", Build: "unknown", Executable: s.env.Binary}
	s.owned = startOwnedServer(t, s.env, s.endpoints, s.args, deadline)

	s.launch = start(s.env, t, s.args...)
	handshake(t, s.launch, deadline)
	s.session, s.logPath = awaitIsolatedAttach(t, s.env, s.launch, deadline)
	s.server = awaitServerRun(t, s.logPath, "attached:"+s.session, deadline)
	require.Equal(t, s.owned.PID(), s.server.PID, "the session attached to a shared server the test does not own")
	return s
}

// startOwnedServer runs the binary as the shared server of args with no
// handoff, and returns once its socket exists, so a session started after it
// dials it instead of spawning a candidate.
func startOwnedServer(t *testing.T, env *testkit.BinaryEnv, endpoints *testkit.SharedServerHarness, args []string, deadline time.Time) *testkit.BinaryLaunch {
	t.Helper()
	id := endpoints.Identity(args)
	socket, err := endpoints.Endpoint().SocketPath(id)
	require.NoError(t, err)
	owned := env.Start(t, slices.Concat([]string{"--shared-server-identity", id}, args, []string{"--shared-server-linger", ownedServerLinger})...)
	for {
		_, err := os.Stat(socket)
		if err == nil {
			return owned
		}
		require.True(t, errors.Is(err, os.ErrNotExist), "stat %s: %v", socket, err)
		_, exited := owned.Wait(time.Now())
		require.Error(t, exited, "the owned shared server exited before binding; stderr:\n%s", owned.Stderr())
		require.True(t, time.Now().Before(deadline), "the owned shared server did not bind %s before the deadline", filepath.Base(socket))
		time.Sleep(20 * time.Millisecond)
	}
}

// requireNextRequestRecovers sends a request only after the proxy has
// reported the crash, so the request is never in flight at the crash, and
// requires its success on a new run of the same log, reached by the
// session's second attach. It returns the crashed run as read once the new
// run holds the lock, when the crashed process can no longer write to the log.
func (s attachedSession) requireNextRequestRecovers(t *testing.T, deadline time.Time) (crashed, recovered testkit.ServerRun) {
	t.Helper()
	_, err := s.launch.AwaitStderrRecord(slogtext.Record{"level": "WARN", "msg": "Shared server connection lost, recovering"}, deadline)
	require.NoError(t, err)

	next := request(t, s.launch, deadline, 3, "tools/list", `{}`)
	require.Nil(t, next.Error, "the request after the crash fails")
	assert.Contains(t, string(next.Result), `"search"`)

	session, logPath, err := s.launch.AwaitNthAttach(2, deadline)
	require.NoError(t, err)
	require.Equal(t, s.logPath, logPath)
	_, err = s.launch.AwaitStderrRecord(slogtext.Record{"level": "INFO", "msg": "Recovered the shared server connection"}, deadline)
	require.NoError(t, err)
	recovered = awaitServerRun(t, logPath, "attached:"+session, deadline)
	require.NotEqual(t, s.server.PID, recovered.PID, "the session recovers on a new shared server")
	assert.True(t, recovered.Started.After(s.server.Started), "the recovery's run starts after the crashed one")

	runs, err := testkit.ReadServerRuns(logPath)
	require.NoError(t, err)
	for _, run := range runs {
		if run.PID == s.server.PID && run.Started.Equal(s.server.Started) {
			return run, recovered
		}
	}
	require.FailNow(t, "the crashed run is gone from the log")
	return testkit.ServerRun{}, recovered
}

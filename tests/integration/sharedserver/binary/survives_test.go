//go:build unix

package binary

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/endpoint"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reuseLinger outlasts the gap between the first session's detach and the
// second launch's attach: a launch, a dial and a hello.
const reuseLinger = "15s"

// guardLinger is short enough that the leak guard's wait for the server to
// expire on its own stays within the test's budget.
const guardLinger = "3s"

// awaitServerRun polls the log until a run contains entry and returns it.
func awaitServerRun(t *testing.T, logPath, entry string, deadline time.Time) testkit.ServerRun {
	t.Helper()
	for {
		runs, err := testkit.ReadServerRuns(logPath)
		require.NoError(t, err)
		for _, run := range runs {
			if slices.Contains(run.Sessions, entry) {
				return run
			}
		}
		require.True(t, time.Now().Before(deadline), "no %q entry in %s before the deadline", entry, logPath)
		time.Sleep(20 * time.Millisecond)
	}
}

func TestBinary_SharedServerSurvivesTheLaunchingSessionAndASecondLaunchAttaches(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)
	args := sharedLaunchArgs(testkit.CreateTestContentDir(t, nil), "--shared-server-linger", reuseLinger)

	first := env.Start(t, args...)
	handshake(t, first, deadline)
	firstSession, firstLog, err := first.AwaitAttach(deadline)
	require.NoError(t, err)
	assert.Equal(t, env.LogDir(), filepath.Dir(firstLog))
	endSession(t, first, deadline)
	spawner := awaitServerRun(t, firstLog, "detached:"+firstSession, deadline)

	second := env.Start(t, args...)
	handshake(t, second, deadline)
	secondSession, secondLog, err := second.AwaitAttach(deadline)
	require.NoError(t, err)

	require.Equal(t, firstLog, secondLog)
	served := awaitServerRun(t, secondLog, "attached:"+secondSession, deadline)
	assert.Equal(t, spawner.PID, served.PID, "the second launch attaches to the server the first one spawned")
	assert.Contains(t, served.Sessions, "attached:"+firstSession)
	assert.True(t, served.Stopped.IsZero())
	answered := request(t, second, deadline, 3, "tools/list", `{}`)
	require.Nil(t, answered.Error, "the shared server outlives its spawning session")
	assert.Contains(t, string(answered.Result), `"search"`)
	endSession(t, second, deadline)
}

// The guard waits for a shared server whose session ended to expire on its
// own linger and release its lock, and signals nothing.
func TestBinary_LeakGuardWaitsOutALingeringSharedServer(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)
	launch := env.Start(t, sharedLaunchArgs(testkit.CreateTestContentDir(t, nil), "--shared-server-linger", guardLinger)...)
	handshake(t, launch, deadline)
	session, logPath, err := launch.AwaitAttach(deadline)
	require.NoError(t, err)
	assert.Equal(t, env.LogDir(), filepath.Dir(logPath))
	endSession(t, launch, deadline)
	awaitServerRun(t, logPath, "detached:"+session, deadline)

	env.CheckSharedServerLeaks(t)

	ep, err := endpoint.OpenEndpoint(env.EndpointDir())
	require.NoError(t, err)
	lockPath, err := ep.LockPath(strings.TrimSuffix(filepath.Base(logPath), ".log"))
	require.NoError(t, err)
	lock := flock.New(lockPath)
	locked, err := lock.TryLock()
	require.NoError(t, err)
	assert.True(t, locked, "the guard returned before the shared server released its lock")
	require.NoError(t, lock.Unlock())

	run := awaitServerRun(t, logPath, "detached:"+session, deadline)
	assert.False(t, run.LingerExpired.IsZero(), "the shared server did not expire on its own linger")
	assert.Equal(t, 3*time.Second, run.Linger)
	assert.False(t, run.Stopped.IsZero(), "the shared server did not log its stop")
}

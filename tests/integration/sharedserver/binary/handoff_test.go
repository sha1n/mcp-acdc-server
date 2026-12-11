//go:build unix

package binary

import (
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const handoffFlagArg = "--shared-server-handoff=1"

// The serving run is a candidate the proxy granted: its argv carries the
// handoff flag right after the identity flag and its value.
func TestBinary_ColdAttachThroughTheHandoff(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)
	launch := env.Start(t, sharedLaunchArgs(testkit.CreateTestContentDir(t, nil), "--shared-server-linger", attachedLinger)...)
	handshake(t, launch, deadline)
	session, logPath := awaitIsolatedAttach(t, env, launch, deadline)
	server := awaitServerRun(t, logPath, "attached:"+session, deadline)

	args, err := testkit.ProcessArgs(server.PID)
	require.NoError(t, err)
	require.Greater(t, len(args), 3, "argv of the shared server %d: %q", server.PID, args)
	assert.Equal(t, handoffFlagArg, args[3], "argv of the shared server %d: %q", server.PID, args)
	endSession(t, launch, deadline)
}

// A granted candidate is no longer its spawner's to kill: a SIGKILL of the
// proxy that started it leaves it serving every other session.
func TestBinary_ACommittedSharedServerSurvivesAHardKillOfItsProxy(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)
	args := sharedLaunchArgs(testkit.CreateTestContentDir(t, nil), "--shared-server-linger", attachedLinger)

	first := env.Start(t, args...)
	handshake(t, first, deadline)
	session, logPath := awaitIsolatedAttach(t, env, first, deadline)
	server := awaitServerRun(t, logPath, "attached:"+session, deadline)

	second := env.Start(t, args...)
	handshake(t, second, deadline)
	secondSession, secondLogPath, err := second.AwaitNthAttach(1, deadline)
	require.NoError(t, err)
	require.Equal(t, logPath, secondLogPath)
	require.Equal(t, server.PID, awaitServerRun(t, logPath, "attached:"+secondSession, deadline).PID,
		"the second launch attaches to the first launch's server")

	require.NoError(t, first.HardKill())
	_, err = first.Wait(deadline)
	require.NoError(t, err)

	tools := request(t, second, deadline, 3, "tools/list", `{}`)
	require.Nil(t, tools.Error, "the request after the hard kill of the first proxy fails")
	assert.Contains(t, string(tools.Result), `"search"`)
	runs, err := testkit.ReadServerRuns(logPath)
	require.NoError(t, err)
	require.NotEmpty(t, runs)
	last := runs[len(runs)-1]
	assert.Equal(t, server.PID, last.PID, "the serving run changed after the hard kill of its spawner")
	assert.True(t, last.Stopped.IsZero(), "the serving run stopped after the hard kill of its spawner")
	endSession(t, second, deadline)
}

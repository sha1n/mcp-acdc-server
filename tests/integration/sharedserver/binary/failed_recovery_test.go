//go:build unix

package binary

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/sha1n/mcp-acdc-server/internal/testutil/slogtext"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const failedRecoveryErrorLine = "Error: failed to recover the shared server connection (dropped_twice)"

func TestBinary_AFailedRecoveryAnswersTheHeldRequestAndExitsWithOneErrorLine(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)

	launch, _ := failRecoveryWithAHeldRequest(t, deadline, (*testkit.BinaryEnv).Start)

	stderr := launch.Stderr()
	assert.Len(t, stderrLinesWithPrefix(stderr, "Error: "), 1, stderr)
	assert.Len(t, stderrLinesWithPrefix(stderr, failedRecoveryErrorLine), 1, stderr)
	assert.NotContains(t, stderr, "level=ERROR")
}

// One pipe carries both streams here, so the order of the lines in it is the
// order of the writes; the test above attributes them to their streams.
func TestBinary_AFailedRecoveryAnswersTheHeldRequestBeforeWritingItsErrorLine(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)

	launch, answer := failRecoveryWithAHeldRequest(t, deadline, (*testkit.BinaryEnv).StartInterleaved)

	output := strings.Split(launch.Output(), "\n")
	answerAt, errorAt := -1, -1
	for i, line := range output {
		switch {
		case line == answer:
			answerAt = i
		case strings.HasPrefix(line, "Error: "):
			require.Equal(t, -1, errorAt, "more than one error line:\n%s", launch.Output())
			errorAt = i
		}
	}
	require.NotEqual(t, -1, answerAt, "the answer is not in the output:\n%s", launch.Output())
	require.NotEqual(t, -1, errorAt, "no error line in the output:\n%s", launch.Output())
	assert.True(t, strings.HasPrefix(output[errorAt], failedRecoveryErrorLine), output[errorAt])
	assert.Less(t, answerAt, errorAt, "the held request is answered before the error line is written:\n%s", launch.Output())
}

// failRecoveryWithAHeldRequest edits the content configuration after the
// attach, which changes the identity the recovery computes, and holds that
// identity's lock, so no candidate of the recovery can serve it. It serves
// that identity's socket with a listener that drops every connection before
// the ready line, which fails the recovery; the connect wait never expires.
// It returns the exited launch and the held request's answer, its only
// stdout line after the handshake.
func failRecoveryWithAHeldRequest(t *testing.T, deadline time.Time, start func(*testkit.BinaryEnv, testing.TB, ...string) *testkit.BinaryLaunch) (*testkit.BinaryLaunch, string) {
	t.Helper()
	env := testkit.NewBinaryEnv(t, acdcBinary)
	contentDir := testkit.CreateTestContentDir(t, nil)
	args := sharedLaunchArgs(contentDir, "--shared-server-linger", attachedLinger)
	endpoints := env.EndpointHarness(t)
	endpoints.Binary = identity.Binary{Version: "dev", Build: "unknown", Executable: env.Binary}
	oldID := endpoints.Identity(args)
	launch := start(env, t, args...)
	handshake(t, launch, deadline)
	session, logPath := awaitIsolatedAttach(t, env, launch, deadline)
	server := awaitServerRun(t, logPath, "attached:"+session, deadline)

	appendToFile(t, content.NewContentProvider(contentDir).ConfigFile, "\n# edited\n")
	newID := endpoints.Identity(args)
	require.NotEqual(t, oldID, newID, "the edit does not change the identity")
	endpoints.HoldLock(newID)
	accepted := endpoints.BreakBeforeReady(newID, 0, testkit.CloseConnection)
	require.NoError(t, syscall.Kill(server.PID, syscall.SIGKILL))
	_, err := launch.AwaitStderrRecord(slogtext.Record{"level": "WARN", "msg": "Shared server connection lost, recovering"}, deadline)
	require.NoError(t, err)
	require.NoError(t, launch.Send(`{"jsonrpc":"2.0","id":7,"method":"tools/list","params":{}}`))

	answer, err := launch.ReadLine(deadline)
	require.NoError(t, err, "stderr:\n%s", launch.Stderr())
	var line rpcLine
	require.NoError(t, json.Unmarshal([]byte(answer), &line), answer)
	assert.JSONEq(t, `7`, string(line.ID))
	require.NotNil(t, line.Error, answer)
	assert.Equal(t, -32000, line.Error.Code)
	_, err = launch.ReadLine(deadline)
	assert.EqualError(t, err, "stdout ended", "the held request's answer is the only line written")

	code, err := launch.Wait(deadline)
	require.NoError(t, err)
	assert.Equal(t, 1, code)
	assert.GreaterOrEqual(t, accepted(), 2, "the recovery dialed the broken listener fewer than twice")
	return launch, answer
}

func appendToFile(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteString(text)
	require.NoError(t, errors.Join(err, f.Close()))
}

//go:build unix

package binary

import (
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// No session is started, so no proxy can spawn a successor that rebinds the
// socket: a socket present after the exit is the signalled run's own.
func TestBinary_ASignalledSharedServerRemovesItsSocket(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			deadline := time.Now().Add(binaryTestBudget)
			env := testkit.NewBinaryEnv(t, acdcBinary)
			args := sharedLaunchArgs(testkit.CreateTestContentDir(t, nil))
			endpoints := env.EndpointHarness(t)
			endpoints.Binary = identity.Binary{Version: "dev", Build: "unknown", Executable: env.Binary}
			socket, err := endpoints.Endpoint().SocketPath(endpoints.Identity(args))
			require.NoError(t, err)
			owned := startOwnedServer(t, env, endpoints, args, deadline)

			require.NoError(t, owned.Signal(sig))

			_, err = owned.Wait(deadline)
			require.NoError(t, err, "stderr:\n%s", owned.Stderr())
			_, err = os.Stat(socket)
			assert.ErrorIs(t, err, os.ErrNotExist, "the signalled shared server left its socket behind")
		})
	}
}

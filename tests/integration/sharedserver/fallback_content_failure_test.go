//go:build unix

package sharedserver

import (
	"os"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// contentFailureConnectWait is long enough that a launch waiting it out
// cannot pass for a prompt failure.
const contentFailureConnectWait = "20s"

// promptContentFailure bounds a launch whose content cannot be loaded: it
// must not wait out contentFailureConnectWait.
const promptContentFailure = 5 * time.Second

func TestSessionProxyFallback_ContentThatFailsToLoadFailsPromptlyWithoutRespawnOrSocket(t *testing.T) {
	cases := []struct {
		name string
		opts *testkit.ContentDirOptions
	}{
		{
			name: "legacy layout",
			opts: &testkit.ContentDirOptions{Files: map[string]string{"mcp-metadata.yaml": "server:\n  name: legacy\n"}},
		},
		{
			name: "invalid manifest",
			opts: &testkit.ContentDirOptions{Metadata: "server:\n  version: \"1.0\"\n  instructions: test instructions\n"},
		},
		{
			name: "index selection matching nothing",
			opts: &testkit.ContentDirOptions{
				Metadata:  testkit.DefaultMetadata() + "index:\n  include: [\"nothing/**/*.md\"]\n",
				Resources: map[string]string{"guide.md": "---\nname: Guide\ndescription: A guide\n---\nBody."},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := testkit.NewSharedServerHarness(t)
			contentDir := testkit.CreateTestContentDir(t, tc.opts)
			args := testkit.SharedLaunchArgs(contentDir, "--shared-server-connect-wait", contentFailureConnectWait)
			sessionArgs := testkit.SharedLaunchArgs(contentDir, "--server-mode", "session")

			started := time.Now()
			l := testkit.StartLaunch(t, h.SessionProxyParams(args), h.Binary, args...)
			// The launch can fail before its stdin reader first runs.
			l.WriteLineUnlessEnded(rawInitializeRequest)
			proxyErr := l.Wait(testkit.SharedServerDeadline)
			elapsed := time.Since(started)
			referenceErr := testkit.StartLaunch(t, h.SessionProxyParams(sessionArgs), h.Binary, sessionArgs...).
				Wait(testkit.SharedServerDeadline)

			require.Error(t, proxyErr)
			require.Error(t, referenceErr)
			assert.Equal(t, referenceErr.Error(), proxyErr.Error(), "the error is the one a per-session launch reports")
			assert.Less(t, elapsed, promptContentFailure, "the launch does not wait out the connect wait")
			assert.Equal(t, 1, h.Spawns(), "a shared server that failed to start is not started again")
			warnings := l.FallbackWarnings()
			require.Len(t, warnings, 1, "stderr: %s", l.Stderr())
			assert.Contains(t, warnings[0], "cause=shared_server_failed")
			socketPath, err := h.Endpoint().SocketPath(h.Identity(args))
			require.NoError(t, err)
			_, statErr := os.Lstat(socketPath)
			assert.ErrorIs(t, statErr, os.ErrNotExist, "a shared server that failed to start leaves no socket")
		})
	}
}

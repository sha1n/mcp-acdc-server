//go:build unix

package sharedserver

import (
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/testutil/slogtext"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
)

// The shared server sends nothing for a cancelled request, so it is still
// unanswered when the shared server is lost. The host gave it up: the crash
// answers it with no connection-lost error either.
func TestSessionRecovery_ACancelledRequestGetsNoConnectionLostError(t *testing.T) {
	deadline := time.Now().Add(testkit.SharedServerDeadline)
	h := testkit.NewSharedServerHarness(t)
	held := h.HoldSearches()
	l := h.Launch(recoveryLaunchArgs(newSessionProxyContentDir(t))...)
	attachRecords(t, l, 1, deadline)

	l.WriteLine(modernSearch(`"cancelled"`, testkit.HeldSearchQuery))
	held.AwaitReceived()
	l.WriteLine(cancelRequest(`"cancelled"`))
	requireNextLineAnswersALaterRequest(t, l, `"after-cancel"`)
	h.StopSharedServers()
	awaitStderrRecords(t, l, slogtext.Record{"level": "WARN", "msg": crashWarningMessage}, 1, deadline)

	requireNextLineAnswersALaterRequest(t, l, `"after-crash"`)
	requireCrashWarnings(t, l, "0")
	assert.Zero(t, h.FallbackWarnings())
}

//go:build unix

package sharedserver

import (
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/testutil/slogtext"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
)

// The shared server sends nothing for a cancelled stream. It reads a
// session's lines in order, so the answer to a later request shows it
// consumed the cancellation, which the proxy therefore wrote whole. The
// response to a request after the loss is the first line: an announcement
// would precede it.
func TestSessionListenRepair_CancelledStreamIsNotReissuedAndNothingIsAnnounced(t *testing.T) {
	deadline := time.Now().Add(testkit.SharedServerDeadline)
	h := testkit.NewSharedServerHarness(t)
	received := h.RecordReceived()
	l := h.Launch(recoveryLaunchArgs(listenRepairContentDir(t))...)
	attachRecords(t, l, 1, deadline)

	l.WriteLine(modernListen(listenID))
	readAcknowledgement(t, l, listenID)
	l.WriteLine(cancelRequest(listenID))
	requireNextLineAnswersALaterRequest(t, l, `"after-cancel"`)
	h.StopSharedServers()
	awaitStderrRecords(t, l, slogtext.Record{"level": "WARN", "msg": crashWarningMessage}, 1, deadline)

	requireModernSearchSucceeds(t, l, "8")
	assert.Equal(t, 1, listensReceived(received), "the cancelled stream was never re-issued")
	assert.Len(t, attachRecords(t, l, 2, deadline), 2)
	assert.Equal(t, 2, h.Builds(), "the recovery built a new shared server")
	assert.Zero(t, h.FallbackWarnings())
}

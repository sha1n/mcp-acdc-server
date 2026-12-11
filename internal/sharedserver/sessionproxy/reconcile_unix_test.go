//go:build unix

package sessionproxy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A candidate whose grant arrives only after the dial that reaches it is
// still the shared server the session attached to: its later crash is
// recovered, not reported as a failed start.
func TestEstablish_AGrantSeenAfterTheDialIsRecoveredFromLikeAnyCrash(t *testing.T) {
	dir := sessionEndTestDir(t)
	attempts := make(chan *FakeAttempt, 2)
	listeners := make(chan *identityListener, 2)
	cfg := Config{
		EndpointDir: func() (string, error) { return dir, nil },
		Identity:    func() (string, error) { return firstIdentity, nil },
		ConnectWait: supervisionTestDeadline,
		Spawn: func(string, time.Time) Attempt {
			a := NewFakeAttempt()
			listeners <- listenFor(t, dir, firstIdentity)
			attempts <- a
			return a
		},
		slot: &candidateSlot{},
	}

	first := establishAsync(t, cfg)
	crashing := <-listeners
	conn := crashing.nextConn()
	started := <-attempts
	started.Grant()
	sendReady(t, conn)
	awaitEstablished(t, first)

	// The shared server crashes: its socket goes and it exits with an error.
	require.NoError(t, crashing.listener.Close())
	_ = conn.Close()
	started.Retire(Retirement{Reason: RetiredAfterGrant, Err: errors.New("signal: killed")})

	recovery := establishAsync(t, cfg)
	select {
	case l := <-listeners:
		sendReady(t, l.nextConn())
	case r := <-recovery:
		t.Fatalf("the recovery ended without starting a shared server: %v", r.err)
	case <-time.After(supervisionTestDeadline):
		t.Fatal("the recovery started no shared server")
	}
	awaitEstablished(t, recovery)
}

// An older granted candidate that neither binds nor exits must not hide a
// newer one that fails while the second drop waits for a failing exit.
func TestAwaitWatchedExit_ReportsANewerFailureBehindAFrozenOlderCandidate(t *testing.T) {
	exitErr := errors.New("exit status 1")
	slot := &candidateSlot{}
	frozen, failing := NewFakeAttempt(), NewFakeAttempt()
	slot.watch(frozen, time.Now())
	slot.watch(failing, time.Now())
	cfg := Config{slot: slot}
	go func() {
		time.Sleep(50 * time.Millisecond)
		failing.Retire(Retirement{Reason: RetiredAfterGrant, Err: exitErr})
	}()

	started := time.Now()
	err := awaitWatchedExit(context.Background(), cfg, nil)

	require.Less(t, time.Since(started), initialGrantBudget/2, "the failure is seen when it happens, not when the hold ends")
	require.ErrorIs(t, err, exitErr)
	var setupErr *connectionSetupError
	require.ErrorAs(t, err, &setupErr)
	require.Equal(t, causeSharedServerFailed, setupErr.cause)
}

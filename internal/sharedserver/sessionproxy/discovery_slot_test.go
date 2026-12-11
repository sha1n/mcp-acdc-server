package sessionproxy

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noLateAbandon is how long a test watches for an Abandon that a phase's
// cancellation could still deliver after connect returned.
const noLateAbandon = 100 * time.Millisecond

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

// claimFirstWaitAfterEachSpawn lets the event of an attempt that resolved at
// its spawn win the wait that follows that spawn, at the same instant.
func (h *slotHarness) claimFirstWaitAfterEachSpawn() func(*eventClock, time.Duration) bool {
	handled := 0
	return func(*eventClock, time.Duration) bool {
		if n := h.rec.Count(); n > handled {
			handled = n
			return true
		}
		return false
	}
}

func retiredAttempt(reason RetireReason) *FakeAttempt {
	a := NewFakeAttempt()
	a.Retire(Retirement{Reason: reason})
	return a
}

func TestDiscovery_StartsNoSecondCandidateWhileOneIsUncommitted(t *testing.T) {
	h := newSlotHarness(t, nil)

	_, err := h.connect(t, context.Background(), time.Second)

	require.ErrorIs(t, err, ErrConnectWaitExpired)
	assert.Equal(t, 1, h.rec.Count())
	assert.Greater(t, len(h.dials), 1, "dialing goes on while the candidate is pending")
}

func TestDiscovery_PassesTheGrantDeadlineToTheCandidate(t *testing.T) {
	for _, tt := range []struct {
		name    string
		wait    time.Duration
		grantBy time.Duration
	}{
		{name: "5s connect wait", wait: 5 * time.Second, grantBy: 2100 * time.Millisecond},
		{name: "1s connect wait", wait: time.Second, grantBy: time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newSlotHarness(t, nil)
			h.onDial = func() {
				if len(h.dials) == 1 {
					h.clock.now = h.clock.now.Add(ms(100))
				}
			}

			_, err := h.connect(t, context.Background(), tt.wait)

			require.ErrorIs(t, err, ErrConnectWaitExpired)
			records := h.rec.Records()
			require.Len(t, records, 1)
			assert.Equal(t, ms(100), sinceEpoch(records[0].At))
			assert.Equal(t, tt.grantBy, sinceEpoch(records[0].GrantBy))
		})
	}
}

func TestDiscovery_SlotReleaseWakesTheDialButNotTheNextSpawn(t *testing.T) {
	h := newSlotHarness(t, func(int) *FakeAttempt { return retiredAttempt(RetiredDenied) })
	h.clock.script = h.claimFirstWaitAfterEachSpawn()

	_, err := h.connect(t, context.Background(), 1200*time.Millisecond)

	require.ErrorIs(t, err, ErrConnectWaitExpired)
	spawnTimes := []time.Duration{0, ms(20), ms(60), ms(140), ms(300), ms(620), ms(1120)}
	var got []time.Duration
	var dials []time.Duration
	for _, r := range h.rec.Records() {
		got = append(got, sinceEpoch(r.At))
	}
	for _, at := range spawnTimes {
		dials = append(dials, at, at)
	}
	assert.Equal(t, spawnTimes, got, "spawns keep the back-off schedule")
	assert.Equal(t, dials, h.dials, "each retirement is followed at once by a dial")
}

func TestDiscovery_PhaseEndAbandonsOnlyItsOwnAttempt(t *testing.T) {
	h := newSlotHarness(t, nil)
	_, err := h.connect(t, context.Background(), ms(100))
	require.ErrorIs(t, err, ErrConnectWaitExpired)
	records := h.rec.Records()
	require.Len(t, records, 1)
	first := records[0].Attempt
	assert.Positive(t, first.Abandons(), "the first phase abandons its pending candidate")

	var second *FakeAttempt
	h.clock.script = func(c *eventClock, _ time.Duration) bool {
		if !resolved(first) {
			c.now = c.now.Add(time.Millisecond)
			first.Retire(Retirement{Reason: RetiredAbandoned})
			return true
		}
		if records := h.rec.Records(); len(records) == 2 && !resolved(records[1].Attempt) {
			second = records[1].Attempt
			second.Grant()
			return true
		}
		return false
	}
	h.dialOK = func() bool { return second != nil }

	conn, err := h.connect(t, context.Background(), time.Second)

	require.NoError(t, err)
	require.NotNil(t, conn)
	require.NotNil(t, second, "the second phase spawned once the first candidate retired")
	assert.Never(t, func() bool { return second.Abandons() > 0 }, noLateAbandon, 10*time.Millisecond,
		"the second phase's candidate is never abandoned")
}

func TestDiscovery_AnotherServerAnsweringAbandonsTheUncommittedCandidate(t *testing.T) {
	h := newSlotHarness(t, nil)
	h.dialOK = func() bool { return h.rec.Count() > 0 }

	conn, err := h.connect(t, context.Background(), time.Second)

	require.NoError(t, err)
	require.NotNil(t, conn)
	records := h.rec.Records()
	require.Len(t, records, 1)
	assert.Positive(t, records[0].Attempt.Abandons(), "abandoned before connect returned")
}

func TestDiscovery_CancelAndHostEOFAbandonBeforeReturning(t *testing.T) {
	for _, tt := range []struct {
		name    string
		wantErr error
		end     func(cancel context.CancelFunc, abort chan struct{})
	}{
		{name: "cancel", wantErr: context.Canceled, end: func(cancel context.CancelFunc, _ chan struct{}) { cancel() }},
		{name: "host EOF", wantErr: errSessionEnded, end: func(_ context.CancelFunc, abort chan struct{}) { close(abort) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newSlotHarness(t, nil)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			abort := make(chan struct{})
			h.clock.script = func(*eventClock, time.Duration) bool {
				tt.end(cancel, abort)
				return true
			}

			_, err := h.discovery(time.Second).connect(ctx, abort)

			require.ErrorIs(t, err, tt.wantErr)
			records := h.rec.Records()
			require.Len(t, records, 1)
			assert.Positive(t, records[0].Attempt.Abandons(), "abandoned before connect returned")
		})
	}
}

func TestDiscovery_NeverAbandonsAGrantedCandidate(t *testing.T) {
	h := newSlotHarness(t, nil)
	h.clock.script = func(*eventClock, time.Duration) bool {
		records := h.rec.Records()
		if len(records) == 1 && !resolved(records[0].Attempt) {
			records[0].Attempt.Grant()
			return true
		}
		return false
	}
	h.dialOK = func() bool { return h.rec.Count() > 0 }

	conn, err := h.connect(t, context.Background(), time.Second)

	require.NoError(t, err)
	require.NotNil(t, conn)
	a := h.rec.Records()[0].Attempt
	assert.Never(t, func() bool { return a.Abandons() > 0 }, noLateAbandon, 10*time.Millisecond)
	assert.Zero(t, a.Abandons())
	assert.False(t, a.AbandonedAfterGrant())
}

func slotTestEndpointDir(t *testing.T) string {
	t.Helper()
	parent, err := os.MkdirTemp("/tmp", "acdc-slot-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	return filepath.Join(parent, "ep")
}

func TestDiscovery_UnresolvedStartHoldsTheSlotAcrossPhases(t *testing.T) {
	t.Run("never resolves", func(t *testing.T) {
		dir := slotTestEndpointDir(t)
		rec := NewSpawnRecorder(time.Now, nil)
		cfg := Config{
			EndpointDir: func() (string, error) { return dir, nil },
			Identity:    func() (string, error) { return "0123456789abcdef0123456789abcdef", nil },
			ConnectWait: ms(100),
			Spawn:       rec.Spawn,
			Logger:      slog.New(slog.DiscardHandler),
			slot:        &candidateSlot{},
		}
		_, err := discover(context.Background(), cfg, nil)
		var failure *connectionSetupError
		require.ErrorAs(t, err, &failure)
		require.Equal(t, 1, rec.Count())

		_, err = discover(context.Background(), cfg, nil)

		require.ErrorAs(t, err, &failure)
		assert.Equal(t, causeConnectWait, failure.cause)
		assert.ErrorIs(t, err, ErrConnectWaitExpired)
		assert.Equal(t, 1, rec.Count(), "the second phase spawns nothing while the first candidate is unresolved")
	})

	t.Run("retires during the next phase", func(t *testing.T) {
		h := newSlotHarness(t, nil)
		_, err := h.connect(t, context.Background(), ms(10))
		require.ErrorIs(t, err, ErrConnectWaitExpired)
		first := h.rec.Records()[0].Attempt
		h.clock.script = func(c *eventClock, _ time.Duration) bool {
			if resolved(first) {
				return false
			}
			c.now = c.now.Add(time.Millisecond)
			first.Retire(Retirement{Reason: RetiredAbandoned})
			return true
		}

		_, err = h.connect(t, context.Background(), time.Second)

		require.ErrorIs(t, err, ErrConnectWaitExpired)
		records := h.rec.Records()
		require.Len(t, records, 2, "the second phase spawns once the slot is free")
		assert.Equal(t, ms(20), sinceEpoch(records[1].At), "not before the next spawn time the first phase set")
	})
}

func TestDiscovery_DropsAGrantedAttemptFromTheSelect(t *testing.T) {
	h := newSlotHarness(t, nil)
	granted := false
	h.clock.script = func(*eventClock, time.Duration) bool {
		if granted {
			return false
		}
		granted = true
		h.rec.Records()[0].Attempt.Grant()
		return true
	}

	_, err := h.connect(t, context.Background(), ms(30))

	require.ErrorIs(t, err, ErrConnectWaitExpired)
	assert.Equal(t, []time.Duration{0, 0, ms(20)}, h.dials, "one dial after the grant, then the next scheduled wake")
	require.GreaterOrEqual(t, len(h.clock.waits), 2)
	assert.Equal(t, ms(20), h.clock.waits[1], "the loop waits for the next spawn time after the grant")
}

func TestDiscovery_StartFailureIsASpawnFailure(t *testing.T) {
	spawnErr := errors.New("exec failed")
	h := newSlotHarness(t, nil)
	h.clock.script = func(*eventClock, time.Duration) bool { return true }
	d := h.discovery(time.Second)
	d.spawn = func(time.Time) Attempt { return FailedAttempt(spawnErr) }

	_, err := d.connect(context.Background(), nil)

	var failure *connectionSetupError
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, causeSpawn, failure.cause)
	assert.ErrorIs(t, err, spawnErr)
}

func TestDiscovery_AnEarlierPhasesRetirementNeitherFailsNorCountsInThisPhase(t *testing.T) {
	for _, reason := range []RetireReason{RetiredStartFailed, RetiredGrantExpired} {
		t.Run(retireReasonName(reason), func(t *testing.T) {
			h := newSlotHarness(t, nil)
			_, err := h.connect(t, context.Background(), ms(10))
			require.ErrorIs(t, err, ErrConnectWaitExpired)
			first := h.rec.Records()[0].Attempt
			h.clock.script = func(c *eventClock, _ time.Duration) bool {
				if resolved(first) {
					return false
				}
				c.now = c.now.Add(time.Millisecond)
				first.Retire(Retirement{Reason: reason, Err: errors.New("exec failed")})
				return true
			}
			h.dialOK = func() bool { return h.rec.Count() >= 2 }

			conn, err := h.connect(t, context.Background(), 5*time.Second)

			require.NoError(t, err, "an inherited retirement is not this phase's spawn failure")
			require.NotNil(t, conn)
			records := h.rec.Records()
			require.Len(t, records, 2)
			assert.Equal(t, 2*time.Second, records[1].Budget(), "an inherited expiry does not double this phase's budget")
		})
	}
}

func retireReasonName(r RetireReason) string {
	switch r {
	case RetiredStartFailed:
		return "start failed"
	case RetiredGrantExpired:
		return "grant expired"
	default:
		return "other"
	}
}

func TestDiscovery_WaitsOnTheDialScheduleWhilePending(t *testing.T) {
	h := newSlotHarness(t, nil)

	_, err := h.connect(t, context.Background(), 2*time.Second)

	require.ErrorIs(t, err, ErrConnectWaitExpired)
	assert.Equal(t, []time.Duration{ms(20), ms(40), ms(80), ms(160), ms(320), ms(500), ms(500), ms(380)}, h.clock.waits)
	for _, w := range h.clock.waits {
		assert.Positive(t, w)
	}
}

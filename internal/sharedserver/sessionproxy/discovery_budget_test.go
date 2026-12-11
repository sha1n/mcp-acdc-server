package sessionproxy

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var slotEpoch = time.Unix(0, 0)

func sinceEpoch(t time.Time) time.Duration { return t.Sub(slotEpoch) }

// slotHarness drives discovery phases that share one candidate slot, with
// dials that fail unless the test makes them succeed.
type slotHarness struct {
	clock  *eventClock
	rec    *SpawnRecorder
	slot   *candidateSlot
	dials  []time.Duration
	dialOK func() bool
	onDial func()
}

func newSlotHarness(t *testing.T, next func(n int) *FakeAttempt) *slotHarness {
	h := &slotHarness{clock: &eventClock{t: t, now: slotEpoch}, slot: &candidateSlot{}}
	h.rec = NewSpawnRecorder(h.clock.Now, next)
	return h
}

func (h *slotHarness) dial(context.Context) (net.Conn, error) {
	h.dials = append(h.dials, sinceEpoch(h.clock.now))
	if h.onDial != nil {
		h.onDial()
	}
	if h.dialOK != nil && h.dialOK() {
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}
	return nil, errors.New("connection refused")
}

func (h *slotHarness) discovery(wait time.Duration) discovery {
	return discovery{
		dial:        h.dial,
		spawn:       func(grantBy time.Time) Attempt { return h.rec.Spawn("id", grantBy) },
		slot:        h.slot,
		clock:       h.clock,
		connectWait: wait,
		logger:      slog.New(slog.DiscardHandler),
	}
}

func (h *slotHarness) connect(t *testing.T, ctx context.Context, wait time.Duration) (net.Conn, error) {
	t.Helper()
	conn, err := h.discovery(wait).connect(ctx, nil)
	if conn != nil {
		t.Cleanup(func() { _ = conn.Close() })
	}
	return conn, err
}

func (h *slotHarness) budgets() []time.Duration {
	var budgets []time.Duration
	for _, r := range h.rec.Records() {
		budgets = append(budgets, r.Budget())
	}
	return budgets
}

func resolved(a *FakeAttempt) bool {
	select {
	case <-a.Granted():
		return true
	case <-a.Retired():
		return true
	default:
		return false
	}
}

// expireAtTheGrantDeadline retires the latest candidate with
// RetiredGrantExpired at its grant deadline, once a wait reaches it.
func (h *slotHarness) expireAtTheGrantDeadline(c *eventClock, d time.Duration) bool {
	records := h.rec.Records()
	if len(records) == 0 {
		return false
	}
	last := records[len(records)-1]
	if resolved(last.Attempt) || c.now.Add(d).Before(last.GrantBy) {
		return false
	}
	c.now = last.GrantBy
	last.Attempt.Retire(Retirement{Reason: RetiredGrantExpired})
	return true
}

func TestDiscovery_DoublesTheBudgetPerExpiryCappedByTheRemainingWait(t *testing.T) {
	tests := []struct {
		name    string
		wait    time.Duration
		budgets []time.Duration
	}{
		{
			name:    "doubles until the remaining wait caps it",
			wait:    20 * time.Second,
			budgets: []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 6 * time.Second},
		},
		{
			name:    "remaining wait one nanosecond above the budget",
			wait:    6*time.Second + time.Nanosecond,
			budgets: []time.Duration{2 * time.Second, 4 * time.Second, time.Nanosecond},
		},
		{
			name:    "remaining wait equal to the budget",
			wait:    6 * time.Second,
			budgets: []time.Duration{2 * time.Second, 4 * time.Second},
		},
		{
			name:    "remaining wait one nanosecond below the budget",
			wait:    6*time.Second - time.Nanosecond,
			budgets: []time.Duration{2 * time.Second, 4*time.Second - time.Nanosecond},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSlotHarness(t, nil)
			h.clock.script = h.expireAtTheGrantDeadline

			_, err := h.connect(t, context.Background(), tt.wait)

			require.ErrorIs(t, err, ErrConnectWaitExpired)
			assert.Equal(t, tt.budgets, h.budgets())
		})
	}
}

func TestGrantBudget_DoublesAndSaturates(t *testing.T) {
	assert.Equal(t, 2*time.Second, grantBudget(0))
	assert.Equal(t, 4*time.Second, grantBudget(1))
	assert.Equal(t, 8*time.Second, grantBudget(2))
	assert.Equal(t, 2*time.Second<<32, grantBudget(32), "the last budget that fits")
	for _, k := range []int{33, 63, 64, 70} {
		assert.Equal(t, time.Duration(math.MaxInt64), grantBudget(k), "k=%d", k)
	}
	for k := 1; k <= 100; k++ {
		assert.GreaterOrEqual(t, grantBudget(k), grantBudget(k-1), "k=%d", k)
	}
}

func TestDiscovery_ResetsTheBudgetForEachPhase(t *testing.T) {
	h := newSlotHarness(t, nil)
	h.clock.script = h.expireAtTheGrantDeadline

	_, err := h.connect(t, context.Background(), 6*time.Second)
	require.ErrorIs(t, err, ErrConnectWaitExpired)
	require.Equal(t, []time.Duration{2 * time.Second, 4 * time.Second}, h.budgets(), "two expiries in the first phase")

	_, err = h.connect(t, context.Background(), 5*time.Second)

	require.ErrorIs(t, err, ErrConnectWaitExpired)
	budgets := h.budgets()
	require.Greater(t, len(budgets), 2, "the second phase spawned")
	assert.Equal(t, 2*time.Second, budgets[2], "the second phase starts from the initial budget")
}

func TestDiscovery_ShortConnectWaitGivesOneCandidateTheWholeWait(t *testing.T) {
	h := newSlotHarness(t, nil)
	h.clock.script = h.expireAtTheGrantDeadline

	_, err := h.connect(t, context.Background(), 1500*time.Millisecond)

	require.ErrorIs(t, err, ErrConnectWaitExpired)
	records := h.rec.Records()
	require.Len(t, records, 1)
	assert.Equal(t, slotEpoch.Add(1500*time.Millisecond), records[0].GrantBy, "the candidate gets the whole wait")
}

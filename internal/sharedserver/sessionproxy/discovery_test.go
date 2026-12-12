package sessionproxy

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type steppingClock struct {
	now   time.Time
	waits []time.Duration
}

func (c *steppingClock) Now() time.Time { return c.now }

// AfterFunc never fires: stepping time moves only through After, so the
// connect wait is reached only at a back-off.
func (c *steppingClock) AfterFunc(time.Duration, func()) func() bool {
	return func() bool { return true }
}

func (c *steppingClock) After(d time.Duration) <-chan time.Time {
	c.waits = append(c.waits, d)
	c.now = c.now.Add(d)
	fired := make(chan time.Time, 1)
	fired <- c.now
	return fired
}

// eventClock steps time as steppingClock does, except that its script may
// claim a wait: the script resolves an attempt, setting the time it happens,
// and that wait's timer never fires, so the attempt's event wins the select.
type eventClock struct {
	t      *testing.T
	now    time.Time
	waits  []time.Duration
	script func(c *eventClock, d time.Duration) (claimed bool)
}

func (c *eventClock) Now() time.Time { return c.now }

func (c *eventClock) AfterFunc(time.Duration, func()) func() bool {
	return func() bool { return true }
}

// maxEventClockWaits bounds a discovery loop that would otherwise never end,
// such as one that keeps selecting an event it already handled.
const maxEventClockWaits = 10000

func (c *eventClock) After(d time.Duration) <-chan time.Time {
	c.waits = append(c.waits, d)
	if c.t != nil && len(c.waits) > maxEventClockWaits {
		c.t.Fatalf("discovery waited more than %d times", maxEventClockWaits)
	}
	if c.script != nil && c.script(c, d) {
		return make(chan time.Time)
	}
	c.now = c.now.Add(d)
	fired := make(chan time.Time, 1)
	fired <- c.now
	return fired
}

type stalledClock struct{ now time.Time }

func (c *stalledClock) Now() time.Time { return c.now }

func (c *stalledClock) After(time.Duration) <-chan time.Time { return nil }

func (c *stalledClock) AfterFunc(time.Duration, func()) func() bool {
	return func() bool { return true }
}

type dialScript struct {
	failures int
	dials    int
	spawns   int
	last     *FakeAttempt
}

func (s *dialScript) dial(context.Context) (net.Conn, error) {
	s.dials++
	if s.dials <= s.failures {
		return nil, errors.New("connection refused")
	}
	client, server := net.Pipe()
	_ = server.Close()
	return client, nil
}

func (s *dialScript) spawn(time.Time) Attempt {
	s.spawns++
	s.last = NewFakeAttempt()
	return s.last
}

// grantAtTheTimer grants the latest candidate when the wait that follows its
// spawn ends, so each candidate frees the slot just as its back-off is over.
func (s *dialScript) grantAtTheTimer(c *eventClock, d time.Duration) bool {
	if s.last == nil {
		return false
	}
	select {
	case <-s.last.Granted():
		return false
	default:
	}
	c.now = c.now.Add(d)
	s.last.Grant()
	// A candidate that loses the lock exits cleanly, which lets the next
	// one start.
	s.last.Retire(Retirement{Reason: RetiredAfterGrant})
	return true
}

func discoveryFor(script *dialScript, c clock, wait time.Duration) discovery {
	return discovery{
		dial:        script.dial,
		spawn:       script.spawn,
		slot:        &candidateSlot{},
		clock:       c,
		connectWait: wait,
		logger:      slog.New(slog.DiscardHandler),
	}
}

func grantingClock(t *testing.T, script *dialScript) *eventClock {
	return &eventClock{t: t, now: time.Unix(0, 0), script: script.grantAtTheTimer}
}

func TestDiscoveryConnect_SpawnsOnEveryFailedDialAndStopsAtTheConnectWait(t *testing.T) {
	script := &dialScript{failures: 1 << 30}
	c := grantingClock(t, script)

	conn, err := discoveryFor(script, c, time.Second).connect(context.Background(), nil)

	require.ErrorIs(t, err, ErrConnectWaitExpired)
	assert.Nil(t, conn)
	assert.Equal(t, 6, script.dials)
	assert.Equal(t, script.dials, script.spawns, "a candidate is spawned on every failed dial once the previous one is granted")
	assert.Equal(t, []time.Duration{
		20 * time.Millisecond,
		40 * time.Millisecond,
		80 * time.Millisecond,
		160 * time.Millisecond,
		320 * time.Millisecond,
		380 * time.Millisecond,
	}, c.waits, "the last back-off is cut to the connect wait")
}

func TestDiscoveryConnect_ReturnsTheFirstSuccessfulDial(t *testing.T) {
	script := &dialScript{failures: 2}
	c := grantingClock(t, script)

	conn, err := discoveryFor(script, c, time.Second).connect(context.Background(), nil)

	require.NoError(t, err)
	require.NotNil(t, conn)
	t.Cleanup(func() { _ = conn.Close() })
	assert.Equal(t, 3, script.dials)
	assert.Equal(t, 2, script.spawns)
	assert.Equal(t, []time.Duration{20 * time.Millisecond, 40 * time.Millisecond}, c.waits)
}

func TestDiscoveryConnect_DoesNotSpawnWhenTheFirstDialSucceeds(t *testing.T) {
	script := &dialScript{}
	c := &steppingClock{now: time.Unix(0, 0)}

	conn, err := discoveryFor(script, c, time.Second).connect(context.Background(), nil)

	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	assert.Zero(t, script.spawns)
	assert.Empty(t, c.waits)
}

func TestDiscoveryConnect_SpawnFailureEndsDiscovery(t *testing.T) {
	spawnErr := errors.New("exec failed")
	script := &dialScript{failures: 1 << 30}
	d := discoveryFor(script, &stalledClock{now: time.Unix(0, 0)}, time.Second)
	d.spawn = func(time.Time) Attempt { return FailedAttempt(spawnErr) }

	_, err := d.connect(context.Background(), nil)

	require.ErrorIs(t, err, spawnErr)
	assert.Equal(t, 1, script.dials)
}

func TestDiscoveryConnect_GrantedCandidateExit(t *testing.T) {
	exitErr := errors.New("exit status 1")
	tests := []struct {
		name string
		// seenGranted retires the candidate only after discovery saw the
		// grant, on the next dial; otherwise it is granted and retired at once.
		seenGranted bool
		exitErr     error
	}{
		{name: "failure before the grant is seen ends discovery", exitErr: exitErr},
		{name: "failure after the grant is seen ends discovery", seenGranted: true, exitErr: exitErr},
		{name: "clean exit before the grant is seen keeps discovering"},
		{name: "clean exit after the grant is seen keeps discovering", seenGranted: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A failure is seen on a failed dial; a clean exit lets the next
			// dial reach the shared server that won the lock.
			script := &dialScript{failures: 1}
			if tt.exitErr != nil {
				script.failures = 2
			}
			d := discoveryFor(script, &stalledClock{now: time.Unix(0, 0)}, time.Second)
			retirement := Retirement{Reason: RetiredAfterGrant, Err: tt.exitErr}
			d.spawn = func(grantBy time.Time) Attempt {
				a := script.spawn(grantBy).(*FakeAttempt)
				a.Grant()
				if !tt.seenGranted {
					a.Retire(retirement)
				}
				return a
			}
			d.dial = func(ctx context.Context) (net.Conn, error) {
				if script.last != nil {
					script.last.Retire(retirement)
				}
				return script.dial(ctx)
			}

			conn, err := d.connect(context.Background(), nil)

			assert.Equal(t, 1, script.spawns, "no candidate replaces the granted one")
			if tt.exitErr == nil {
				require.NoError(t, err)
				t.Cleanup(func() { _ = conn.Close() })
				return
			}
			require.ErrorIs(t, err, exitErr)
			var setupErr *connectionSetupError
			require.ErrorAs(t, err, &setupErr)
			assert.Equal(t, causeSharedServerFailed, setupErr.cause)
		})
	}
}

func TestDiscoveryConnect_AnEarlierGrantedCandidateFailingIsReportedAfterALaterOneExitsCleanly(t *testing.T) {
	exitErr := errors.New("exit status 1")
	script := &dialScript{failures: 1 << 30}
	d := discoveryFor(script, &eventClock{t: t, now: time.Unix(0, 0)}, 5*time.Second)
	var first *FakeAttempt
	d.spawn = func(grantBy time.Time) Attempt {
		a := script.spawn(grantBy).(*FakeAttempt)
		a.Grant()
		if first == nil {
			first = a
		}
		return a
	}
	d.dial = func(ctx context.Context) (net.Conn, error) {
		if script.spawns == 2 {
			// Both grants were seen. The later candidate loses the lock to
			// the earlier one, which then fails its build.
			script.last.Retire(Retirement{Reason: RetiredAfterGrant})
			first.Retire(Retirement{Reason: RetiredAfterGrant, Err: exitErr})
		}
		return script.dial(ctx)
	}

	_, err := d.connect(context.Background(), nil)

	require.ErrorIs(t, err, exitErr)
	var setupErr *connectionSetupError
	require.ErrorAs(t, err, &setupErr)
	assert.Equal(t, causeSharedServerFailed, setupErr.cause)
	assert.Equal(t, 2, script.spawns)
}

func TestDiscoveryConnect_HoldsSpawningWhileAFreshlyGrantedCandidateRuns(t *testing.T) {
	script := &dialScript{failures: 1 << 30}
	c := &eventClock{t: t, now: time.Unix(0, 0)}
	d := discoveryFor(script, c, 3*time.Second)
	var spawnedAt []time.Duration
	d.spawn = func(grantBy time.Time) Attempt {
		spawnedAt = append(spawnedAt, c.now.Sub(time.Unix(0, 0)))
		a := script.spawn(grantBy).(*FakeAttempt)
		a.Grant()
		return a
	}
	// The grant happens at the spawn, before the timer of the wait that
	// follows it, so that wait is claimed. Otherwise both select cases are
	// ready, the timer may win several times in a row, and the grant is seen
	// late enough that its hold outlasts the connect wait.
	seen := 0
	c.script = func(*eventClock, time.Duration) bool {
		if len(spawnedAt) > seen {
			seen = len(spawnedAt)
			return true
		}
		return false
	}

	_, err := d.connect(context.Background(), nil)

	require.ErrorIs(t, err, ErrConnectWaitExpired)
	require.Len(t, spawnedAt, 2, "a granted candidate that neither binds nor exits holds the next spawn for the grant budget")
	assert.GreaterOrEqual(t, spawnedAt[1]-spawnedAt[0], initialGrantBudget)
	assert.Greater(t, script.dials, 3, "dialing goes on during the hold")
}

func TestDiscoveryConnect_CancellationEndsTheBackOff(t *testing.T) {
	script := &dialScript{failures: 1 << 30}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := discoveryFor(script, &stalledClock{now: time.Unix(0, 0)}, time.Second).connect(ctx, nil)

	require.ErrorIs(t, err, context.Canceled)
}

func TestDiscoveryConnect_AbortEndsTheBackOff(t *testing.T) {
	script := &dialScript{failures: 1 << 30}
	abort := make(chan struct{})
	close(abort)

	_, err := discoveryFor(script, &stalledClock{now: time.Unix(0, 0)}, time.Second).connect(context.Background(), abort)

	require.ErrorIs(t, err, errSessionEnded)
}

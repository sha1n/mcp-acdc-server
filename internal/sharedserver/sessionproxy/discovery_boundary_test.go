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

// boundaryClock is a stepping clock that runs onRead once, at the first read
// after it is armed, after taking the time that read returns. It records
// whether any read returned the deadline or later.
type boundaryClock struct {
	now          time.Time
	deadline     time.Time
	onRead       func()
	readDeadline bool
}

func (c *boundaryClock) Now() time.Time {
	now := c.now
	if !now.Before(c.deadline) {
		c.readDeadline = true
	}
	if f := c.onRead; f != nil {
		c.onRead = nil
		f()
	}
	return now
}

func (c *boundaryClock) After(d time.Duration) <-chan time.Time {
	c.now = c.now.Add(d)
	fired := make(chan time.Time, 1)
	fired <- c.now
	return fired
}

// AfterFunc never fires, so only discovery's own clock reads can end the
// phase at its deadline.
func (c *boundaryClock) AfterFunc(time.Duration, func()) func() bool {
	return func() bool { return true }
}

const boundaryConnectWait = time.Second

// TestDiscovery_NeverSpawnsOnceThePhaseHasEnded moves the phase to its end
// right after discovery's last expiry check has read the clock, so only a
// launch decision that revalidates the phase at its own timestamp avoids the
// spawn.
func TestDiscovery_NeverSpawnsOnceThePhaseHasEnded(t *testing.T) {
	epoch := time.Unix(0, 0)
	deadline := epoch.Add(boundaryConnectWait)
	tests := []struct {
		name    string
		arm     func(c *boundaryClock, cancel context.CancelFunc)
		wantErr error
	}{
		{
			name:    "the clock reaches the deadline",
			arm:     func(c *boundaryClock, _ context.CancelFunc) { c.onRead = func() { c.now = deadline } },
			wantErr: ErrConnectWaitExpired,
		},
		{
			name: "the clock passes the deadline",
			arm: func(c *boundaryClock, _ context.CancelFunc) {
				c.onRead = func() { c.now = deadline.Add(time.Millisecond) }
			},
			wantErr: ErrConnectWaitExpired,
		},
		{
			name:    "the context is cancelled",
			arm:     func(c *boundaryClock, cancel context.CancelFunc) { c.onRead = cancel },
			wantErr: context.Canceled,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := &boundaryClock{now: epoch, deadline: deadline}
			var dials int
			var spawnsAfterTheEnd []string
			d := discovery{
				dial: func(context.Context) (net.Conn, error) {
					dials++
					if dials == 1 {
						c.now = deadline.Add(-time.Nanosecond)
						tt.arm(c, cancel)
					}
					return nil, errors.New("connection refused")
				},
				spawn: func(time.Time) Attempt {
					if c.readDeadline {
						spawnsAfterTheEnd = append(spawnsAfterTheEnd, "after the clock read the deadline")
					}
					if ctx.Err() != nil {
						spawnsAfterTheEnd = append(spawnsAfterTheEnd, "after the context was cancelled")
					}
					return NewFakeAttempt()
				},
				slot:        &candidateSlot{},
				clock:       c,
				connectWait: boundaryConnectWait,
				logger:      slog.New(slog.DiscardHandler),
			}

			conn, err := d.connect(ctx, nil)

			assert.Nil(t, conn)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Empty(t, spawnsAfterTheEnd, "a candidate was spawned once its phase had ended")
		})
	}
}

// spawnRecordGate runs onSpawnRecord while discovery emits its spawn debug
// record, holding discovery up for as long as it runs.
type spawnRecordGate struct {
	onSpawnRecord func()
}

func (g *spawnRecordGate) Enabled(context.Context, slog.Level) bool { return true }

func (g *spawnRecordGate) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "Shared server not reachable, spawning a candidate" {
		g.onSpawnRecord()
	}
	return nil
}

func (g *spawnRecordGate) WithAttrs([]slog.Attr) slog.Handler { return g }

func (g *spawnRecordGate) WithGroup(string) slog.Handler { return g }

func TestDiscovery_ABlockedSpawnRecordDoesNotDelayTheAbandon(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var spawned *FakeAttempt
	var spawnedAfterCancel bool
	var problems []string
	gate := &spawnRecordGate{onSpawnRecord: func() {
		if spawned == nil {
			problems = append(problems, "the spawn was logged before the candidate was started")
			cancel()
			return
		}
		cancel()
		select {
		case <-spawned.AbandonCalled():
		case <-time.After(supervisionTestDeadline):
			problems = append(problems, "the candidate was not abandoned while its spawn record was held")
		}
	}}
	d := discovery{
		dial: func(context.Context) (net.Conn, error) { return nil, errors.New("connection refused") },
		spawn: func(time.Time) Attempt {
			spawnedAfterCancel = spawnedAfterCancel || ctx.Err() != nil
			spawned = NewFakeAttempt()
			return spawned
		},
		slot:        &candidateSlot{},
		clock:       &steppingClock{now: time.Unix(0, 0)},
		connectWait: 5 * time.Second,
		logger:      slog.New(gate),
	}

	_, err := d.connect(ctx, nil)

	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, problems)
	assert.False(t, spawnedAfterCancel, "a candidate was spawned after the phase was cancelled")
}

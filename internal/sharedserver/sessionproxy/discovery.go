package sessionproxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"time"
)

// ErrConnectWaitExpired reports that no shared server accepted a connection
// within the session's connect wait.
var ErrConnectWaitExpired = errors.New("connect wait expired before a shared server accepted the connection")

// errSessionEnded reports that host stdin ended before the session attached.
var errSessionEnded = errors.New("host input ended")

// discovery is the dial-or-spawn loop. Dial success is its only liveness
// signal: it never looks at the shared server's lock, so a shared server that
// is shutting down while still holding the lock is met with more candidates
// until one of them wins the lock and listens.
type discovery struct {
	dial        func(context.Context) (net.Conn, error)
	spawn       func(grantBy time.Time) Attempt
	slot        *candidateSlot
	clock       clock
	connectWait time.Duration
	logger      *slog.Logger
}

// candidateSlot is shared by every discovery phase of one spawner. Phases run
// one at a time, so it has no lock.
type candidateSlot struct {
	current     Attempt   // the spawner's ungranted, unretired attempt; nil when free
	nextSpawnAt time.Time // earliest next launch; survives releases and phases
	// granted are the spawner's granted attempts that have not exited, oldest
	// first, kept across phases until a session attaches.
	granted []grantedAttempt
}

// initialGrantBudget leaves a second candidate about 3 s of the default 5 s
// connect wait when the first one is frozen.
const initialGrantBudget = 2 * time.Second

// grantBudget returns initialGrantBudget << k, saturating at math.MaxInt64.
func grantBudget(k int) time.Duration {
	if k >= 63 || initialGrantBudget > math.MaxInt64>>k {
		return math.MaxInt64
	}
	return initialGrantBudget << k
}

// connect bounds the whole dial-or-spawn phase by the connect wait: no
// attempt starts at or after its expiry, and a dial in progress is abandoned
// when it expires, when ctx ends or when abort closes. The candidate this
// phase started is abandoned before connect returns unless it was granted.
func (d discovery) connect(ctx context.Context, abort <-chan struct{}) (net.Conn, error) {
	deadline := d.clock.Now().Add(d.connectWait)
	phase, cancel := untilAborted(ctx, abort)
	defer cancel(nil)
	stopExpiry := d.clock.AfterFunc(d.connectWait, func() { cancel(ErrConnectWaitExpired) })
	defer stopExpiry()

	p := &discoveryPhase{d: d, phase: phase, deadline: deadline, schedule: newBackoff()}
	defer p.abandonOwned()
	for {
		if err := p.endedAt(d.clock.Now()); err != nil {
			return nil, err
		}
		if err := p.watchFailure(); err != nil {
			return nil, err
		}
		conn, err := d.dial(phase)
		if err == nil {
			// The grant may have arrived while the timer woke the loop.
			p.adoptGranted()
			return conn, nil
		}
		if err := p.endedAt(d.clock.Now()); err != nil {
			return nil, err
		}
		wait, err := p.spawnIfDue(err)
		if err != nil {
			return nil, err
		}
		if err := p.await(wait); err != nil {
			return nil, err
		}
	}
}

// discoveryPhase is the state of one connect call.
type discoveryPhase struct {
	d        discovery
	phase    context.Context
	deadline time.Time
	schedule *backoff
	// expiries counts this phase's own candidates that missed their grant
	// deadline.
	expiries int
	// owned is the ungranted attempt this phase started. While it is set, it
	// is the one in the slot.
	owned       Attempt
	stopAbandon func() bool
}

// spawnIfDue starts a candidate when the slot is free and the schedule
// allows it, and returns how long to wait before the next dial. It fails
// when the phase has ended by the time it would launch.
func (p *discoveryPhase) spawnIfDue(dialErr error) (time.Duration, error) {
	if err := p.watchFailure(); err != nil {
		return 0, err
	}
	slot := p.d.slot
	now := p.d.clock.Now()
	if slot.current != nil {
		return p.schedule.next(), nil
	}
	if now.Before(slot.nextSpawnAt) {
		return slot.nextSpawnAt.Sub(now), nil
	}
	if held := slot.spawnHeldUntil(); now.Before(held) {
		return min(p.schedule.next(), held.Sub(now)), nil
	}
	// The phase can end between the last expiry check and this clock read;
	// grantBy is derived from now, so it is checked at now.
	if err := p.endedAt(now); err != nil {
		return 0, err
	}
	wait := p.schedule.next()
	slot.nextSpawnAt = now.Add(wait)
	grantBy := now.Add(min(grantBudget(p.expiries), p.deadline.Sub(now)))
	a := p.d.spawn(grantBy)
	slot.current = a
	p.owned = a
	// Registered before logging so a blocking log handler cannot delay the
	// abandon of a candidate whose phase ends meanwhile.
	p.stopAbandon = context.AfterFunc(p.phase, a.Abandon)
	p.d.logger.Debug("Shared server not reachable, spawning a candidate", "error", dialErr)
	return wait, nil
}

// endedAt reports why the phase has ended at now, or nil while it runs.
func (p *discoveryPhase) endedAt(now time.Time) error {
	if p.phase.Err() != nil {
		return context.Cause(p.phase)
	}
	if !now.Before(p.deadline) {
		return ErrConnectWaitExpired
	}
	return nil
}

// await wakes after wait, bounded by the deadline, or as soon as the attempt
// in the slot is granted or retires, or the oldest granted one exits.
func (p *discoveryPhase) await(wait time.Duration) error {
	timer := p.d.clock.After(min(wait, p.deadline.Sub(p.d.clock.Now())))
	var granted, retired <-chan struct{}
	if a := p.d.slot.current; a != nil {
		granted, retired = a.Granted(), a.Retired()
	}
	grantedExited := p.d.slot.oldestRetired()
	select {
	case <-p.phase.Done():
		return context.Cause(p.phase)
	case <-timer:
		return nil
	case <-granted:
		p.adoptGranted()
		return nil
	case <-retired:
		return p.retire()
	case <-grantedExited:
		return p.watchFailure()
	}
}

// adoptGranted moves the attempt in the slot to the watched ones once it is
// granted; an ungranted one stays.
func (p *discoveryPhase) adoptGranted() {
	a := p.d.slot.current
	if a == nil || !closed(a.Granted()) {
		return
	}
	p.release()
	p.d.slot.watch(a, p.d.clock.Now())
}

// watchFailure reports a granted attempt of the spawner that exited with an
// error. A clean exit, as after losing the lock to another shared server,
// leaves discovery going.
func (p *discoveryPhase) watchFailure() error {
	return p.failed(p.d.slot.exitFailure())
}

// failed classifies the exit error of a granted attempt; nil is a clean exit.
func (p *discoveryPhase) failed(exitErr error) error {
	if exitErr == nil {
		return nil
	}
	if p.phase.Err() != nil {
		return context.Cause(p.phase)
	}
	return sharedServerFailure(exitErr)
}

// release frees the slot and reports whether this phase had started the
// attempt that held it.
func (p *discoveryPhase) release() (Attempt, bool) {
	a := p.d.slot.current
	p.d.slot.current = nil
	if p.owned == nil {
		return a, false
	}
	p.owned = nil
	p.stopAbandon()
	return a, true
}

// retire frees the slot. An attempt that was granted and exited before the
// grant was seen is classified like a watched one; otherwise an attempt
// inherited from an earlier phase has no other effect on this one.
func (p *discoveryPhase) retire() error {
	a, owned := p.release()
	retirement := a.Retirement()
	if retirement.Reason == RetiredAfterGrant {
		return p.failed(retirement.Err)
	}
	if !owned {
		return nil
	}
	switch retirement.Reason {
	case RetiredStartFailed:
		return p.d.spawnFailure(p.phase, retirement.Err)
	case RetiredGrantExpired:
		p.expiries++
	}
	return nil
}

// abandonOwned kills the ungranted candidate this phase started. The slot
// keeps it until it retires, so later phases wait for its reap.
func (p *discoveryPhase) abandonOwned() {
	if p.owned == nil {
		return
	}
	p.stopAbandon()
	p.owned.Abandon()
}

func (d discovery) spawnFailure(phase context.Context, err error) error {
	if phase.Err() != nil {
		return context.Cause(phase)
	}
	return &connectionSetupError{cause: causeSpawn, err: fmt.Errorf("failed to spawn a shared server: %w", err)}
}

// untilAborted ends with errSessionEnded as its cause once abort closes.
func untilAborted(ctx context.Context, abort <-chan struct{}) (context.Context, context.CancelCauseFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		select {
		case <-abort:
			cancel(errSessionEnded)
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// supervise stops waiting for op once ctx ends, since op cannot be
// interrupted; op then finishes on its own and its result is dropped.
func supervise(ctx context.Context, op func() error) error {
	done := make(chan error, 1)
	go func() { done <- op() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

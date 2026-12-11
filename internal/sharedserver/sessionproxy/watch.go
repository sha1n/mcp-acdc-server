package sessionproxy

import (
	"fmt"
	"reflect"
	"time"
)

// grantedAttempt is a candidate the spawner granted, with when the grant was
// seen.
type grantedAttempt struct {
	attempt Attempt
	at      time.Time
}

// watch records a granted attempt until it exits or a session attaches. A
// granted candidate either binds, loses the lock and exits cleanly, or fails
// and exits with an error; a failure means the next candidate would fail the
// same way.
func (s *candidateSlot) watch(a Attempt, at time.Time) {
	s.granted = append(s.granted, grantedAttempt{attempt: a, at: at})
}

// attached forgets the granted attempts once a session attached, including
// one still in the slot whose grant was not seen before the dial reached it:
// a later exit of the one serving the session is a crash, not a failed start.
// An ungranted attempt stays in the slot until it is reaped.
func (s *candidateSlot) attached() {
	if s.current != nil && closed(s.current.Granted()) {
		s.current = nil
	}
	s.granted = nil
}

// retiredCases returns a select case for the retirement of every watched
// attempt.
func (s *candidateSlot) retiredCases() []reflect.SelectCase {
	cases := make([]reflect.SelectCase, 0, len(s.granted))
	for _, g := range s.granted {
		cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(g.attempt.Retired())})
	}
	return cases
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// exitFailure drops the watched attempts that have exited and returns the
// first exit error among them, or nil.
func (s *candidateSlot) exitFailure() error {
	var failure error
	live := s.granted[:0]
	for _, g := range s.granted {
		select {
		case <-g.attempt.Retired():
			if err := g.attempt.Retirement().Err; err != nil && failure == nil {
				failure = err
			}
		default:
			live = append(live, g)
		}
	}
	clear(s.granted[len(live):])
	s.granted = live
	return failure
}

// oldestRetired returns the retirement channel of the oldest watched attempt,
// or nil when none is watched. Later ones are checked on every wake.
func (s *candidateSlot) oldestRetired() <-chan struct{} {
	if len(s.granted) == 0 {
		return nil
	}
	return s.granted[0].attempt.Retired()
}

// spawnHeldUntil returns the time before which no candidate is started,
// because one granted within the last initialGrantBudget has not exited: it
// is about to bind, and another would only lose the lock to it. The hold is
// bounded so that a candidate frozen between its grant and the lock does not
// block the spawner for the rest of the connect wait.
func (s *candidateSlot) spawnHeldUntil() time.Time {
	var until time.Time
	for _, g := range s.granted {
		if end := g.at.Add(initialGrantBudget); end.After(until) {
			until = end
		}
	}
	return until
}

func sharedServerFailure(err error) error {
	return &connectionSetupError{cause: causeSharedServerFailed, err: fmt.Errorf("the shared server exited before it was ready: %w", err)}
}

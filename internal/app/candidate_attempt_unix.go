//go:build unix

package app

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/sessionproxy"
)

type attemptState int

const (
	attemptStarting attemptState = iota
	attemptPending
	attemptGranted
	attemptRetiring
	attemptRetired
)

// startCandidate launches executable as a candidate for id with the handoff
// and returns its attempt at once; the owner goroutine does the Start.
func startCandidate(executable string, args []string, id string, grantBy time.Time) *candidateAttempt {
	return startCandidateWith(executable, args, id, grantBy, attemptHooks{})
}

// startCandidateWith is startCandidate with test hooks.
func startCandidateWith(executable string, args []string, id string, grantBy time.Time, hooks attemptHooks) *candidateAttempt {
	fds, err := candidateSocketpair()
	if err != nil {
		return startFailedAttempt(fmt.Errorf("failed to create the candidate handoff: %w", err))
	}
	f := os.NewFile(uintptr(fds[0]), "candidate-handoff")
	parent, err := net.FileConn(f)
	_ = f.Close()
	if err != nil {
		_ = os.NewFile(uintptr(fds[1]), "candidate-handoff-child").Close()
		return startFailedAttempt(fmt.Errorf("failed to create the candidate handoff: %w", err))
	}
	childEnd := os.NewFile(uintptr(fds[1]), "candidate-handoff-child")

	cmd := sharedServerCommand(executable, args, id)
	cmd.ExtraFiles = make([]*os.File, handoffFD-2)
	cmd.ExtraFiles[handoffFD-3] = childEnd

	a := &candidateAttempt{
		state:   attemptStarting,
		parent:  parent,
		grantBy: grantBy,
		granted: make(chan struct{}),
		retired: make(chan struct{}),
		hooks:   hooks,
	}
	go a.run(cmd, childEnd)
	return a
}

// startFailedAttempt is an attempt that retired before any process existed.
func startFailedAttempt(err error) *candidateAttempt {
	a := &candidateAttempt{
		state:   attemptRetired,
		granted: make(chan struct{}),
		retired: make(chan struct{}),
		result:  sessionproxy.Retirement{Reason: sessionproxy.RetiredStartFailed, Err: err},
	}
	close(a.retired)
	return a
}

// candidateAttempt is a candidate owned by its spawner until it is granted.
//
// Kill is issued only under mu and only while the owner has not begun to
// wait, so it always reaches an unreaped child whose PID cannot be reused.
// Go does not order Kill against Wait on Darwin, so this ordering is the
// only guarantee.
type candidateAttempt struct {
	mu        sync.Mutex
	state     attemptState
	abandoned bool
	process   *os.Process // set under mu once Start has succeeded
	parent    net.Conn
	grantBy   time.Time
	granted   chan struct{}
	retired   chan struct{}
	result    sessionproxy.Retirement // written before retired closes
	hooks     attemptHooks            // zero value in production
}

// attemptHooks are test hooks; every one is nil in production.
type attemptHooks struct {
	now            func() time.Time                 // default time.Now
	afterStart     func()                           // after Start returns, before mu is taken
	beforeDecision func()                           // after the claim read returns, before mu is taken
	beforeGrant    func()                           // after Granted closes, before the grant is written
	wait           func() (*os.ProcessState, error) // default cmd.Wait, then cmd.ProcessState
	onKill         func()                           // after Kill is issued, under mu
}

func (a *candidateAttempt) Granted() <-chan struct{} { return a.granted }

func (a *candidateAttempt) Retired() <-chan struct{} { return a.retired }

func (a *candidateAttempt) Retirement() sessionproxy.Retirement { return a.result }

func (a *candidateAttempt) Abandon() {
	a.mu.Lock()
	switch a.state {
	case attemptStarting:
		a.abandoned = true
	case attemptPending:
		a.retireWithKill(sessionproxy.RetiredAbandoned)
	default:
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	// Unblocks the owner's claim read; the owner closes it again.
	_ = a.parent.Close()
}

// run is the owner goroutine: the only caller of Start and Wait.
func (a *candidateAttempt) run(cmd *exec.Cmd, childEnd *os.File) {
	err := cmd.Start()
	_ = childEnd.Close()
	if a.hooks.afterStart != nil {
		a.hooks.afterStart()
	}
	if err != nil {
		_ = a.parent.Close()
		a.finish(sessionproxy.Retirement{Reason: sessionproxy.RetiredStartFailed, Err: err})
		return
	}
	if a.enterPending(cmd.Process) {
		a.awaitClaim()
	}
	_ = a.parent.Close()
	a.reap(cmd)
}

// enterPending records the started process and reports whether the attempt
// still awaits its claim; an attempt abandoned during Start is killed here.
func (a *candidateAttempt) enterPending(process *os.Process) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.process = process
	if a.abandoned {
		a.retireWithKill(sessionproxy.RetiredAbandoned)
		return false
	}
	a.state = attemptPending
	return true
}

// awaitClaim reads the candidate's claim and either grants it or kills the
// candidate. The decision is taken under mu against the absolute grantBy, so
// neither a late claim nor a claim that races Abandon can win.
func (a *candidateAttempt) awaitClaim() {
	_ = a.parent.SetReadDeadline(a.grantBy)
	var claim [1]byte
	_, err := a.parent.Read(claim[:])
	if a.hooks.beforeDecision != nil {
		a.hooks.beforeDecision()
	}
	claimed := err == nil && claim[0] == handoffClaim

	a.mu.Lock()
	if a.state != attemptPending {
		a.mu.Unlock()
		return
	}
	if claimed && a.now().Before(a.grantBy) {
		a.state = attemptGranted
		close(a.granted)
		a.mu.Unlock()
		a.writeGrant()
		return
	}
	a.retireWithKill(denialReason(claimed, err))
	a.mu.Unlock()
}

func denialReason(claimed bool, readErr error) sessionproxy.RetireReason {
	if claimed || errors.Is(readErr, os.ErrDeadlineExceeded) {
		return sessionproxy.RetiredGrantExpired
	}
	return sessionproxy.RetiredDenied
}

// writeGrant never signals: a candidate whose grant write fails reads EOF
// once the parent end closes, and denies itself.
func (a *candidateAttempt) writeGrant() {
	if a.hooks.beforeGrant != nil {
		a.hooks.beforeGrant()
	}
	_ = a.parent.SetWriteDeadline(time.Now().Add(handoffExchangeCap))
	_, _ = a.parent.Write([]byte{handoffGrant})
}

// retireWithKill must be called with mu held, before the owner waits.
func (a *candidateAttempt) retireWithKill(reason sessionproxy.RetireReason) {
	a.state = attemptRetiring
	a.result.Reason = reason
	// A failed Kill leaves the owner waiting for the child to exit on its own.
	_ = a.process.Kill()
	if a.hooks.onKill != nil {
		a.hooks.onKill()
	}
}

// reap waits for the candidate. Without a ProcessState its exit is unproven,
// so the attempt never retires.
func (a *candidateAttempt) reap(cmd *exec.Cmd) {
	state, err := a.wait(cmd)
	if state == nil {
		return
	}
	a.mu.Lock()
	reason := a.result.Reason
	if a.state == attemptGranted {
		reason = sessionproxy.RetiredAfterGrant
	}
	a.mu.Unlock()
	a.finish(sessionproxy.Retirement{Reason: reason, Err: err})
}

func (a *candidateAttempt) finish(result sessionproxy.Retirement) {
	a.mu.Lock()
	a.state = attemptRetired
	a.result = result
	a.mu.Unlock()
	close(a.retired)
}

func (a *candidateAttempt) wait(cmd *exec.Cmd) (*os.ProcessState, error) {
	if a.hooks.wait != nil {
		return a.hooks.wait()
	}
	err := cmd.Wait()
	return cmd.ProcessState, err
}

func (a *candidateAttempt) now() time.Time {
	if a.hooks.now != nil {
		return a.hooks.now()
	}
	return time.Now()
}

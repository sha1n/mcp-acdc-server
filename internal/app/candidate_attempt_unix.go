//go:build unix

package app

import (
	"net"
	"os"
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
	panic("not implemented")
}

// candidateAttempt is a candidate owned by its spawner until it is granted.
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

func (a *candidateAttempt) Granted() <-chan struct{} { panic("not implemented") }

func (a *candidateAttempt) Retired() <-chan struct{} { panic("not implemented") }

func (a *candidateAttempt) Retirement() sessionproxy.Retirement { panic("not implemented") }

func (a *candidateAttempt) Abandon() { panic("not implemented") }

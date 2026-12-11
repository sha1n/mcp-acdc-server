//go:build unix

package app

import (
	"context"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

const (
	// browseSignalsModeQueued finishes with its two signal arguments both
	// queued and neither received by the handler.
	browseSignalsModeQueued = "queued"
	// browseSignalsModeCaptured finishes once the handler has received its
	// first signal argument, with its one or two further arguments queued.
	browseSignalsModeCaptured = "captured"
)

var browseSignalNames = map[string]syscall.Signal{"INT": syscall.SIGINT, "TERM": syscall.SIGTERM}

// runQueuedBrowseSignals queues signals through the beforeDrain hook, the
// only point at which no receiver can take them before finish drains them.
func runQueuedBrowseSignals(mode string, args []string, bound time.Duration) int {
	sigs := make([]os.Signal, 0, len(args))
	for _, name := range args {
		sig := browseSignalNames[name]
		if sig == 0 {
			return browseSignalsChildFailed
		}
		sigs = append(sigs, sig)
	}
	if len(sigs) < 2 {
		return browseSignalsChildFailed
	}
	// The handler's queue holds two signals, so a third would block the hook.
	queued := sigs
	if mode == browseSignalsModeCaptured {
		queued = sigs[1:]
	}
	if len(queued) > 2 {
		return browseSignalsChildFailed
	}
	first := sigs[0].(syscall.Signal)
	hooks := sharedBrowseSignalHooks{beforeDrain: func(queue chan<- os.Signal) {
		for _, sig := range queued {
			queue <- sig
		}
	}}
	ctx, finish := handleSharedBrowseSignalsWith(context.Background(), bound, hooks)
	fmt.Println(browseSignalsInstalled)
	if mode == browseSignalsModeCaptured {
		if err := syscall.Kill(os.Getpid(), first); err != nil {
			return browseSignalsChildFailed
		}
		<-ctx.Done()
		fmt.Println(browseSignalsCancelled)
	}
	finish()
	fmt.Println(browseSignalsFinished)
	return 0
}

func TestHandleSharedBrowseSignals_TheSecondOfTwoQueuedSignalsWinsAtFinish(t *testing.T) {
	orders := []struct {
		first, second string
		want          syscall.Signal
	}{
		{first: "INT", second: "TERM", want: syscall.SIGTERM},
		{first: "TERM", second: "INT", want: syscall.SIGINT},
	}
	modes := []struct {
		name string
		mode string
	}{
		{name: "both queued", mode: browseSignalsModeQueued},
		{name: "first captured by the watcher", mode: browseSignalsModeCaptured},
	}
	for _, m := range modes {
		for _, o := range orders {
			t.Run(fmt.Sprintf("%s/%s then %s", m.name, o.first, o.second), func(t *testing.T) {
				assertQueuedBrowseSignalsExitBy(t, o.want, m.mode, o.first, o.second)
			})
		}
	}
}

// A third signal queued behind the second must not displace it: the second
// signal overall decides the exit, whatever follows.
func TestHandleSharedBrowseSignals_TheSecondSignalWinsOverAThirdQueuedAtFinish(t *testing.T) {
	orders := []struct {
		first, second, third string
		want                 syscall.Signal
	}{
		{first: "INT", second: "TERM", third: "INT", want: syscall.SIGTERM},
		{first: "TERM", second: "INT", third: "TERM", want: syscall.SIGINT},
	}
	for _, o := range orders {
		t.Run(fmt.Sprintf("%s captured, then %s and %s queued", o.first, o.second, o.third), func(t *testing.T) {
			assertQueuedBrowseSignalsExitBy(t, o.want, browseSignalsModeCaptured, o.first, o.second, o.third)
		})
	}
}

func assertQueuedBrowseSignalsExitBy(t *testing.T, want syscall.Signal, mode string, signals ...string) {
	t.Helper()
	// A bound longer than the test leaves finish as the only way out.
	t.Setenv(browseSignalsBoundEnv, "10s")
	child := startBrowseSignalsChild(t, "", append([]string{mode}, signals...)...)

	state := child.awaitExit(t, browseSignalsMarkerWithin)

	child.requireSignaledBy(t, state, want)
	assert.False(t, child.printed(browseSignalsFinished), "finish returned after a signal\n%s", child.describe())
	if mode == browseSignalsModeCaptured {
		assert.True(t, child.printed(browseSignalsCancelled), "the watcher never received the first signal\n%s", child.describe())
	}
}

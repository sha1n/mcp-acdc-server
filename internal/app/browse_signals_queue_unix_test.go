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
	// first signal argument, with its second one queued.
	browseSignalsModeCaptured = "captured"
)

var browseSignalNames = map[string]syscall.Signal{"INT": syscall.SIGINT, "TERM": syscall.SIGTERM}

// runQueuedBrowseSignals queues signals through the beforeDrain hook, the
// only point at which no receiver can take them before finish drains them.
func runQueuedBrowseSignals(mode string, args []string, bound time.Duration) int {
	if len(args) != 2 {
		return browseSignalsChildFailed
	}
	first, second := browseSignalNames[args[0]], browseSignalNames[args[1]]
	if first == 0 || second == 0 {
		return browseSignalsChildFailed
	}
	queued := []os.Signal{first, second}
	if mode == browseSignalsModeCaptured {
		queued = queued[1:]
	}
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
				// A bound longer than the test leaves finish as the only way out.
				t.Setenv(browseSignalsBoundEnv, "10s")
				child := startBrowseSignalsChild(t, "", m.mode, o.first, o.second)

				state := child.awaitExit(t, browseSignalsMarkerWithin)

				child.requireSignaledBy(t, state, o.want)
				assert.False(t, child.printed(browseSignalsFinished), "finish returned after a signal\n%s", child.describe())
				if m.mode == browseSignalsModeCaptured {
					assert.True(t, child.printed(browseSignalsCancelled), "the watcher never received the first signal\n%s", child.describe())
				}
			})
		}
	}
}

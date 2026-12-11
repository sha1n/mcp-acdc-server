//go:build unix

package app

import (
	"context"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noBound keeps the cleanup bound from firing during an in-process test.
const noBound = time.Hour

const inProcessExitWithin = 5 * time.Second

// observedExit records how an in-process handler would end the process.
type observedExit struct {
	code   chan int
	raised chan syscall.Signal
}

// observeExits returns hooks whose exit ends only the calling goroutine, as
// os.Exit never returns to its caller.
func observeExits(hooks sharedBrowseSignalHooks) (sharedBrowseSignalHooks, *observedExit) {
	o := &observedExit{code: make(chan int, 4), raised: make(chan syscall.Signal, 4)}
	hooks.exit = func(code int) {
		o.code <- code
		runtime.Goexit()
	}
	hooks.raise = func(sig syscall.Signal) { o.raised <- sig }
	return hooks, o
}

func (o *observedExit) requireExit(t *testing.T, code int) {
	t.Helper()
	select {
	case got := <-o.code:
		assert.Equal(t, code, got)
	case <-time.After(inProcessExitWithin):
		t.Fatalf("the handler never exited with %d", code)
	}
}

func (o *observedExit) requireRaised(t *testing.T, sig syscall.Signal) {
	t.Helper()
	select {
	case got := <-o.raised:
		assert.Equal(t, sig, got)
	case <-time.After(inProcessExitWithin):
		t.Fatalf("the handler never re-raised %v", sig)
	}
}

func (o *observedExit) requireNothingRaised(t *testing.T) {
	t.Helper()
	select {
	case sig := <-o.raised:
		t.Fatalf("the handler re-raised %v", sig)
	default:
	}
}

// installObserved installs a handler whose exits are observed, and removes
// its registration and watcher when the test ends.
func installObserved(t *testing.T, bound time.Duration, hooks sharedBrowseSignalHooks, configure func(*sharedBrowseSignals)) (*sharedBrowseSignals, context.Context, func(), *observedExit) {
	t.Helper()
	hooks, observed := observeExits(hooks)
	h := newSharedBrowseSignals(bound, hooks)
	if configure != nil {
		configure(h)
	}
	ctx, finish := h.install(context.Background())
	t.Cleanup(func() {
		signal.Stop(h.ch)
		select {
		case <-h.stopped:
		default:
			close(h.stop)
			<-h.stopped
		}
	})
	return h, ctx, finish, observed
}

func awaitCancelled(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
	case <-time.After(inProcessExitWithin):
		t.Fatal("the handler never cancelled its context")
	}
}

func finishAsync(finish func()) <-chan struct{} {
	returned := make(chan struct{})
	go func() {
		finish()
		close(returned)
	}()
	return returned
}

func TestSharedBrowseSignals_FinishWithoutASignalReturnsAndCancels(t *testing.T) {
	_, ctx, finish, observed := installObserved(t, noBound, sharedBrowseSignalHooks{}, nil)

	finish()

	require.ErrorIs(t, ctx.Err(), context.Canceled)
	observed.requireNothingRaised(t)
	assert.Empty(t, observed.code)
}

func TestSharedBrowseSignals_FinishAfterASignalReRaisesIt(t *testing.T) {
	h, ctx, finish, observed := installObserved(t, noBound, sharedBrowseSignalHooks{}, nil)
	h.ch <- syscall.SIGTERM
	awaitCancelled(t, ctx)

	returned := finishAsync(finish)

	observed.requireRaised(t, syscall.SIGTERM)
	observed.requireExit(t, 128+int(syscall.SIGTERM))
	select {
	case <-returned:
		t.Fatal("finish returned after a signal")
	default:
	}
}

func TestSharedBrowseSignals_ASecondSignalExitsAtOnce(t *testing.T) {
	h, ctx, _, observed := installObserved(t, noBound, sharedBrowseSignalHooks{}, nil)
	h.ch <- syscall.SIGINT
	awaitCancelled(t, ctx)

	h.ch <- syscall.SIGTERM

	observed.requireRaised(t, syscall.SIGTERM)
	observed.requireExit(t, 128+int(syscall.SIGTERM))
}

func TestSharedBrowseSignals_TheCleanupBoundExitsWithoutFinish(t *testing.T) {
	h, ctx, _, observed := installObserved(t, 10*time.Millisecond, sharedBrowseSignalHooks{}, nil)

	h.ch <- syscall.SIGINT
	awaitCancelled(t, ctx)

	observed.requireRaised(t, syscall.SIGINT)
	observed.requireExit(t, 128+int(syscall.SIGINT))
}

func TestSharedBrowseSignals_ExitsWithTheStatusWhereASignalCannotEndTheProcess(t *testing.T) {
	tests := []struct {
		name      string
		hooks     sharedBrowseSignalHooks
		configure func(*sharedBrowseSignals)
	}{
		{name: "PID 1", hooks: sharedBrowseSignalHooks{pid: func() int { return 1 }}},
		{name: "ignored at start", configure: func(h *sharedBrowseSignals) { h.ignored[syscall.SIGINT] = true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, ctx, finish, observed := installObserved(t, noBound, tt.hooks, tt.configure)
			h.ch <- syscall.SIGINT
			awaitCancelled(t, ctx)

			finishAsync(finish)

			observed.requireExit(t, 128+int(syscall.SIGINT))
			observed.requireNothingRaised(t)
		})
	}
}

func TestSharedBrowseSignals_ASignalQueuedAtFinishDecidesTheExit(t *testing.T) {
	tests := []struct {
		name   string
		queued []os.Signal
		want   syscall.Signal
	}{
		{name: "one", queued: []os.Signal{syscall.SIGINT}, want: syscall.SIGINT},
		{name: "the second of two", queued: []os.Signal{syscall.SIGINT, syscall.SIGTERM}, want: syscall.SIGTERM},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hooks := sharedBrowseSignalHooks{beforeDrain: func(queue chan<- os.Signal) {
				for _, sig := range tt.queued {
					queue <- sig
				}
			}}
			_, _, finish, observed := installObserved(t, noBound, hooks, nil)

			finishAsync(finish)

			observed.requireRaised(t, tt.want)
			observed.requireExit(t, 128+int(tt.want))
		})
	}
}

func TestHandleSharedBrowseSignals_FinishWithoutASignalReturns(t *testing.T) {
	ctx, finish := HandleSharedBrowseSignals(context.Background())

	finish()

	require.ErrorIs(t, ctx.Err(), context.Canceled)
}

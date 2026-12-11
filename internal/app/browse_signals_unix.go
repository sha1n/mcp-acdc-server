//go:build unix

package app

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const (
	// sharedBrowseCleanupBound is how long a shared-mode browse waits, after
	// its first SIGINT or SIGTERM, for discovery to return before it exits
	// anyway.
	sharedBrowseCleanupBound = 500 * time.Millisecond
	// signalRedeliveryGrace is how long a re-raised signal has to end the
	// process before it exits with the conventional status instead.
	signalRedeliveryGrace = 100 * time.Millisecond
)

// HandleSharedBrowseSignals is the SharedBrowseSignals of the CLI: a first
// SIGINT or SIGTERM cancels the returned context, and the process then ends
// killed by that signal once discovery has returned, or after
// sharedBrowseCleanupBound, and at once on a second signal.
func HandleSharedBrowseSignals(ctx context.Context) (context.Context, func()) {
	return handleSharedBrowseSignals(ctx, sharedBrowseCleanupBound)
}

// sharedBrowseSignals is one installed handler. first is written only by the
// watcher goroutine and read by finish after the watcher has ended.
type sharedBrowseSignals struct {
	ch      chan os.Signal
	ignored map[os.Signal]bool
	bound   time.Duration
	cancel  context.CancelFunc
	first   os.Signal
	stop    chan struct{}
	stopped chan struct{}
}

func handleSharedBrowseSignals(ctx context.Context, bound time.Duration) (context.Context, func()) {
	h := &sharedBrowseSignals{
		ch: make(chan os.Signal, 2),
		// Notify un-ignores a signal, so an inherited ignore must be read first.
		ignored: map[os.Signal]bool{
			syscall.SIGINT:  signal.Ignored(syscall.SIGINT),
			syscall.SIGTERM: signal.Ignored(syscall.SIGTERM),
		},
		bound:   bound,
		stop:    make(chan struct{}),
		stopped: make(chan struct{}),
	}
	signal.Notify(h.ch, syscall.SIGINT, syscall.SIGTERM)
	ctx, h.cancel = context.WithCancel(ctx)
	go h.watch()
	return ctx, h.finish
}

func (h *sharedBrowseSignals) watch() {
	defer close(h.stopped)
	for {
		select {
		case sig := <-h.ch:
			h.receive(sig)
		case <-h.stop:
			return
		}
	}
}

func (h *sharedBrowseSignals) receive(sig os.Signal) {
	if h.first != nil {
		h.exitBySignal(sig)
	}
	h.first = sig
	h.cancel()
	time.AfterFunc(h.bound, func() { h.exitBySignal(sig) })
}

// finish never returns once a signal has been captured, so no ordinary
// return or error output can race the re-raised signal.
func (h *sharedBrowseSignals) finish() {
	signal.Stop(h.ch)
	close(h.stop)
	// The watcher may hold a received signal that it has not recorded yet.
	<-h.stopped
	select {
	case sig := <-h.ch:
		h.receive(sig)
	default:
	}
	if h.first != nil {
		h.exitBySignal(h.first)
	}
	h.cancel()
}

// exitBySignal ends the process killed by sig, or with 128+signo where a
// re-raised signal cannot do that: as PID 1, which the kernel shields from
// signals it does not handle, and for a signal ignored at start.
func (h *sharedBrowseSignals) exitBySignal(sig os.Signal) {
	signo := int(sig.(syscall.Signal))
	if os.Getpid() == 1 || h.ignored[sig] {
		os.Exit(128 + signo)
	}
	signal.Reset(syscall.SIGINT, syscall.SIGTERM)
	_ = syscall.Kill(os.Getpid(), sig.(syscall.Signal))
	time.Sleep(signalRedeliveryGrace)
	os.Exit(128 + signo)
}

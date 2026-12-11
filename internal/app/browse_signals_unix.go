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
	hooks   sharedBrowseSignalHooks
}

// sharedBrowseSignalHooks lets tests act at points no signal delivery can
// reach deterministically. Production uses the zero value.
type sharedBrowseSignalHooks struct {
	// beforeDrain runs in finish once notification has stopped and the
	// watcher has ended, so nothing but the drain receives what it queues.
	beforeDrain func(queue chan<- os.Signal)
}

func handleSharedBrowseSignals(ctx context.Context, bound time.Duration) (context.Context, func()) {
	return handleSharedBrowseSignalsWith(ctx, bound, sharedBrowseSignalHooks{})
}

func handleSharedBrowseSignalsWith(ctx context.Context, bound time.Duration, hooks sharedBrowseSignalHooks) (context.Context, func()) {
	h := &sharedBrowseSignals{
		ch: make(chan os.Signal, 2),
		// Notify un-ignores a signal, so an inherited ignore must be read
		// first. Go keeps an inherited ignore only for SIGHUP and SIGINT; an
		// inherited SIGTERM ignore is replaced before main and reads false.
		ignored: map[os.Signal]bool{
			syscall.SIGINT:  signal.Ignored(syscall.SIGINT),
			syscall.SIGTERM: signal.Ignored(syscall.SIGTERM),
		},
		bound:   bound,
		hooks:   hooks,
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
	if h.hooks.beforeDrain != nil {
		h.hooks.beforeDrain(h.ch)
	}
	if sig := h.decidingQueuedSignal(h.drain()); sig != nil {
		h.exitBySignal(sig)
	}
	if h.first != nil {
		h.exitBySignal(h.first)
	}
	h.cancel()
}

// drain empties the stopped channel and returns what it held, in order.
func (h *sharedBrowseSignals) drain() []os.Signal {
	var queued []os.Signal
	for {
		select {
		case sig := <-h.ch:
			queued = append(queued, sig)
		default:
			return queued
		}
	}
}

// decidingQueuedSignal picks from the drained signals the one that decides the
// exit: the second signal overall wins over any later one, and a lone signal
// decides on its own.
func (h *sharedBrowseSignals) decidingQueuedSignal(queued []os.Signal) os.Signal {
	switch {
	case len(queued) == 0:
		return nil
	case h.first != nil || len(queued) == 1:
		return queued[0]
	default:
		return queued[1]
	}
}

// exitBySignal ends the process killed by sig, or with 128+signo where a
// re-raised signal cannot do that: as PID 1, which the kernel shields from
// signals it does not handle, and for a signal ignored at start. Only SIGINT
// can be seen as ignored at start; see handleSharedBrowseSignalsWith.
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

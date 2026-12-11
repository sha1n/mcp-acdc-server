//go:build unix

package testkit

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/endpoint"
	"github.com/sha1n/mcp-acdc-server/internal/testutil/slogtext"
	"golang.org/x/sys/unix"
)

const sharedServerStartupMsg = "Starting MCP Acdc shared server"

// ServerRun is the part of a per-identity log written by one shared server
// process. Only the lock holder writes the log, so runs never interleave.
type ServerRun struct {
	PID           int
	Started       time.Time
	LastDetach    time.Time
	LingerExpired time.Time
	Linger        time.Duration
	Stopped       time.Time
	// Sessions lists the attach and detach entries in log order, as
	// "attached:<id>" and "detached:<id>".
	Sessions []string
}

// ReadServerRuns splits a shared server log into its runs.
func ReadServerRuns(logPath string) ([]ServerRun, error) {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return nil, err
	}
	records, err := slogtext.Parse(data)
	if err != nil {
		return nil, err
	}
	var runs []ServerRun
	for _, record := range records {
		if record["msg"] == sharedServerStartupMsg {
			run, err := startedRun(record)
			if err != nil {
				return nil, err
			}
			runs = append(runs, run)
			continue
		}
		if len(runs) == 0 {
			continue
		}
		if err := runs[len(runs)-1].add(record); err != nil {
			return nil, err
		}
	}
	return runs, nil
}

func startedRun(record slogtext.Record) (ServerRun, error) {
	pid, err := strconv.Atoi(record["pid"])
	if err != nil {
		return ServerRun{}, fmt.Errorf("startup entry without a pid: %v", record)
	}
	started, err := recordTime(record)
	return ServerRun{PID: pid, Started: started}, err
}

func (r *ServerRun) add(record slogtext.Record) error {
	at, err := recordTime(record)
	if err != nil {
		return err
	}
	switch record["msg"] {
	case "Session attached":
		r.Sessions = append(r.Sessions, "attached:"+record["session"])
	case "Session detached":
		r.Sessions = append(r.Sessions, "detached:"+record["session"])
		r.LastDetach = at
	case "Shared server linger expired with no session attached":
		r.LingerExpired = at
		r.Linger, err = time.ParseDuration(record["linger"])
	case "Shared server stopped":
		r.Stopped = at
	}
	return err
}

func recordTime(record slogtext.Record) (time.Time, error) {
	at, err := time.Parse(time.RFC3339Nano, record["time"])
	if err != nil {
		return time.Time{}, fmt.Errorf("log entry without a valid time: %v", record)
	}
	return at, nil
}

// lingerStart is the latest point the server's own log shows the linger
// could have been armed from.
func (r ServerRun) lingerStart() time.Time {
	if r.LastDetach.After(r.Started) {
		return r.LastDetach
	}
	return r.Started
}

// LeakReporter is the part of testing.TB the leak guard reports through.
type LeakReporter interface {
	Errorf(format string, args ...any)
}

// logRereadTick paces rereading the log while a lock is held: the lock's
// release is a kernel event, a log that grew (a startup or detach entry) is
// none without a new dependency, so the log is reread as a positive
// condition, and only the release, the holder's linger deadline or the
// watchdog ends the wait.
const logRereadTick = 20 * time.Millisecond

// CheckSharedServerLeaks waits for every shared server of this environment
// that still holds its lock to release it by its linger deadline, and reports
// one that is still alive at that deadline or that it cannot attribute; it
// never signals a process. A run's linger deadline is the latest of its
// startup and last detach entries plus its linger plus grace, its linger
// being the one of its expiry entry, and for a run without one the largest
// any launch of this environment was started with. That largest linger plus
// grace also bounds the whole check.
func (e *BinaryEnv) CheckSharedServerLeaks(r LeakReporter) {
	checkSharedServerLeaks(r, leakGuard{logDir: e.LogDir(), endpointDir: e.EndpointDir(), maxLinger: e.maxLinger(), grace: LeakGuardGrace}, e.maxLinger()+LeakGuardGrace)
}

type leakGuard struct {
	logDir, endpointDir string
	maxLinger, grace    time.Duration
	// onUnattributed, when set, is called whenever the guard starts waiting
	// on a held lock it has no live run to attribute to.
	onUnattributed func()
	// onAwaitingHolder, when set, is called once whenever the guard starts
	// waiting on a holder it attributed to a live run.
	onAwaitingHolder func()
	// onReleaseTaken, when set, is called by a blocking take of a lock on its
	// own goroutine once the take succeeded, while it still holds the lock and
	// before the guard can see the release.
	onReleaseTaken func()
	// onReleaseClosed, when set, is called by a blocking take of a lock on
	// its own goroutine once it closed its descriptor and published its
	// completion, before that goroutine ends.
	onReleaseClosed func()
	// onDeadline, when set, is called whenever a holder's linger deadline or
	// the watchdog is reached, before the guard decides whether to report.
	onDeadline func()
}

func checkSharedServerLeaks(r LeakReporter, g leakGuard, watchdog time.Duration) {
	identities, err := g.identities()
	if err != nil || len(identities) == 0 {
		reportErr(r, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), watchdog)
	defer cancel()
	var watches []*heldLockWatch
	for _, identity := range identities {
		if w := g.checkIdentity(r, identity); w != nil {
			watches = append(watches, w)
		}
	}
	g.awaitHolders(ctx, r, watches)
}

func reportErr(r LeakReporter, err error) {
	if err != nil {
		r.Errorf("leak guard: %v", err)
	}
}

// identities names every identity with a log or a lock file: a server holds
// its lock before it opens its log, so a lock file alone may be a live
// server the log does not show yet.
func (g leakGuard) identities() ([]string, error) {
	logs, err := namesWithSuffix(g.logDir, ".log")
	if err != nil {
		return nil, err
	}
	locks, err := namesWithSuffix(g.endpointDir, lockSuffix)
	if err != nil {
		return nil, err
	}
	return slices.Compact(slices.Sorted(slices.Values(append(logs, locks...)))), nil
}

// namesWithSuffix lists the names in dir ending in suffix, without it. An
// absent dir has none; every other failure to read it is an error.
func namesWithSuffix(dir, suffix string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not list %s: %w", dir, err)
	}
	var names []string
	for _, entry := range entries {
		if name, ok := strings.CutSuffix(entry.Name(), suffix); ok {
			names = append(names, name)
		}
	}
	return names, nil
}

const lockSuffix = ".lock"

// lockPath is the lock file path production's Endpoint.LockPath names. The
// guard cannot use it: an Endpoint is obtained only by OpenEndpoint, which
// creates the directory, and the guard is an observer that creates nothing.
func (g leakGuard) lockPath(identity string) (string, error) {
	if !endpoint.ValidIdentity(identity) {
		return "", fmt.Errorf("invalid shared server identity %q", identity)
	}
	return filepath.Join(g.endpointDir, identity+lockSuffix), nil
}

// checkIdentity reports the identity's late expiries and returns a watch on
// its holder if its lock is held.
func (g leakGuard) checkIdentity(r LeakReporter, identity string) *heldLockWatch {
	o, err := g.observe(identity)
	if err != nil {
		r.Errorf("leak guard: %v", err)
		return nil
	}
	g.reportLateExpiries(r, o.logPath, o.runs)
	if !o.held {
		return nil
	}
	w := &heldLockWatch{g: g, h: o.heldLock, release: awaitRelease(o.lockPath, g.onReleaseTaken, g.onReleaseClosed), unattributed: "no run of the log is live"}
	w.update(o.runs)
	return w
}

// identityObservation is an identity's lock, tried, and the runs of its log.
type identityObservation struct {
	heldLock
	held bool
	runs []ServerRun
}

// observe reads the log after trying the lock, so a run whose holder the try
// found is in what it reads, unless that holder has yet to log its startup.
func (g leakGuard) observe(identity string) (identityObservation, error) {
	logPath := filepath.Join(g.logDir, identity+".log")
	lockPath, err := g.lockPath(identity)
	if err != nil {
		return identityObservation{}, fmt.Errorf("%s: %w", logPath, err)
	}
	held, err := lockHeld(lockPath)
	if err != nil {
		return identityObservation{}, fmt.Errorf("%s: %w", logPath, err)
	}
	runs, err := readRuns(logPath)
	if err != nil {
		return identityObservation{}, err
	}
	return identityObservation{heldLock: heldLock{logPath: logPath, identity: identity, lockPath: lockPath}, held: held, runs: runs}, nil
}

// readRuns reads a log that may not exist yet: its holder opens it only after
// taking the lock.
func readRuns(logPath string) ([]ServerRun, error) {
	runs, err := ReadServerRuns(logPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", logPath, err)
	}
	return runs, nil
}

func (g leakGuard) reportLateExpiries(r LeakReporter, logPath string, runs []ServerRun) {
	for _, run := range runs {
		if !run.LingerExpired.IsZero() && run.LingerExpired.After(run.lingerStart().Add(run.Linger+g.grace)) {
			r.Errorf("leak guard: shared server %d of %s expired at %s, after its linger deadline", run.PID, logPath, run.LingerExpired.Format(time.StampMilli))
		}
	}
}

type heldLock struct {
	logPath, identity, lockPath string
}

// awaitHolders waits on every held lock at once, so that the earliest
// deadline is reported whatever the others do. A holder attributed to the
// log's live run is waited for until its linger deadline, which every reread
// of the log recomputes, and reported and left running once that passes,
// which ends the wait for all of them; any other holder is waited for under
// the watchdog. It never signals a process.
func (g leakGuard) awaitHolders(ctx context.Context, r LeakReporter, watches []*heldLockWatch) {
	stop := make(chan struct{})
	defer close(stop)
	departed := notifyDepartures(watches, stop)
	ticker := time.NewTicker(logRereadTick)
	defer ticker.Stop()
	for {
		var reported bool
		if watches, reported = settleAll(r, watches); reported || len(watches) == 0 {
			return
		}
		select {
		case <-departed:
		case <-earliestDeadline(watches):
		case <-ticker.C:
			watches = slices.DeleteFunc(watches, func(w *heldLockWatch) bool { return !w.reread(r) })
		case <-ctx.Done():
			g.reportWatchdog(r, watches)
			return
		}
	}
}

// notifyDepartures fans the releases of all watches into one channel until
// stop is closed. Its buffer holds them all, so no relay blocks on a send.
func notifyDepartures(watches []*heldLockWatch, stop <-chan struct{}) <-chan struct{} {
	departed := make(chan struct{}, len(watches))
	for _, w := range watches {
		go func() {
			select {
			case <-w.release.done:
				departed <- struct{}{}
			case <-stop:
			}
		}()
	}
	return departed
}

// settleAll drops the watches that are over, and reports whether one was
// reported past its linger deadline.
func settleAll(r LeakReporter, watches []*heldLockWatch) (remaining []*heldLockWatch, reported bool) {
	for _, w := range watches {
		switch w.settle(r) {
		case watchReported:
			return nil, true
		case watchWaiting:
			remaining = append(remaining, w)
		}
	}
	return remaining, false
}

// earliestDeadline fires at the earliest linger deadline of the attributed
// holders; with none, it is nil and never fires.
func earliestDeadline(watches []*heldLockWatch) <-chan time.Time {
	var earliest time.Time
	for _, w := range watches {
		if !w.attributed {
			continue
		}
		if d := w.deadline(); earliest.IsZero() || d.Before(earliest) {
			earliest = d
		}
	}
	if earliest.IsZero() {
		return nil
	}
	return time.After(time.Until(earliest))
}

func (g leakGuard) reportWatchdog(r LeakReporter, watches []*heldLockWatch) {
	for _, w := range watches {
		callHook(g.onDeadline)
		if w.holderRemains(r) {
			w.reportWatchdog(r)
		}
	}
}

// heldLockWatch is what awaitHolders knows of a held lock's holder.
type heldLockWatch struct {
	g       leakGuard
	h       heldLock
	release *lockRelease
	// tried is the last run attribution was decided on, proven or not.
	tried      runKey
	holder     ServerRun
	attributed bool
	// unattributed is why the holder is not attributed, for the watchdog's
	// report.
	unattributed string
}

// update attributes the holder from the runs of the latest read, keeping an
// attributed holder's latest run so a later detach entry moves its deadline.
func (w *heldLockWatch) update(runs []ServerRun) {
	if run, ok := liveRun(runs); w.attributed && ok && keyOf(run) == keyOf(w.holder) {
		w.holder = run
		return
	}
	w.attributed = false
	if run, ok, err := w.h.attribute(runs, w.tried); ok {
		w.tried = keyOf(run)
		if err == nil {
			w.holder, w.attributed = run, true
			callHook(w.g.onAwaitingHolder)
			return
		}
		w.unattributed = fmt.Sprintf("its logged pid %d, left unsignalled: %v", run.PID, err)
	}
	callHook(w.g.onUnattributed)
}

func callHook(hook func()) {
	if hook != nil {
		hook()
	}
}

type watchState int

const (
	watchWaiting watchState = iota
	watchOver
	watchReported
)

// settle decides whether the watch is over, because its holder departed, or
// was reported past its linger deadline.
func (w *heldLockWatch) settle(r LeakReporter) watchState {
	if w.departed(r) {
		return watchOver
	}
	if !w.overdue() {
		return watchWaiting
	}
	callHook(w.g.onDeadline)
	if !w.holderRemains(r) {
		return watchOver
	}
	if !w.overdue() {
		return watchWaiting
	}
	r.Errorf("leak guard: shared server %d of %s was alive after its linger deadline %s; left running", w.holder.PID, w.h.logPath, w.deadline().Format(time.StampMilli))
	return watchReported
}

func (w *heldLockWatch) overdue() bool {
	return w.attributed && !time.Now().Before(w.deadline())
}

func (w *heldLockWatch) deadline() time.Time { return w.g.lingerDeadline(w.holder) }

// departed reports whether the blocking take of the lock completed, and
// reports its error.
func (w *heldLockWatch) departed(r LeakReporter) bool {
	select {
	case <-w.release.done:
	default:
		return false
	}
	if w.release.err != nil {
		r.Errorf("leak guard: the lock of %s is held by a shared server the leak guard could not await: %v", w.h.logPath, w.release.err)
	}
	return true
}

// holderRemains confirms a timeout before it is reported: the blocking take
// can be unscheduled after the holder released, and the log can carry a
// newer detach that moves the deadline, so the release, the log and the lock
// itself are each consulted again.
func (w *heldLockWatch) holderRemains(r LeakReporter) bool {
	if w.departed(r) || !w.reread(r) {
		return false
	}
	held, released, err := w.release.lockHeld(w.h.lockPath)
	if released {
		w.departed(r)
		return false
	}
	if err != nil {
		r.Errorf("leak guard: %v", err)
		return false
	}
	return held
}

// reread updates the holder from the log, and reports whether it could.
func (w *heldLockWatch) reread(r LeakReporter) bool {
	runs, err := readRuns(w.h.logPath)
	if err != nil {
		r.Errorf("leak guard: %v", err)
		return false
	}
	w.update(runs)
	return true
}

// lingerDeadline is the latest a run may hold its lock: the linger of its
// expiry entry, or for a run without one the largest launch linger, plus
// grace, from the latest of its startup and last detach entries.
func (g leakGuard) lingerDeadline(run ServerRun) time.Time {
	linger := g.maxLinger
	if !run.LingerExpired.IsZero() {
		linger = run.Linger
	}
	return run.lingerStart().Add(linger + g.grace)
}

type runKey struct {
	pid     int
	started time.Time
}

func keyOf(run ServerRun) runKey { return runKey{pid: run.PID, started: run.Started} }

func (w *heldLockWatch) reportWatchdog(r LeakReporter) {
	if w.attributed {
		r.Errorf("leak guard: shared server %d of %s still held its lock when the leak guard's watchdog expired; left running", w.holder.PID, w.h.logPath)
		return
	}
	r.Errorf("leak guard: the lock of %s is held by a shared server that could not be attributed within the leak guard's watchdog: %s", w.h.logPath, w.unattributed)
}

// attribute decides which process holds h's lock: the log's last run, unless
// it has stopped or is the run decided before, proven by the arguments of its
// pid carrying the identity. ok reports a run to decide on; err is why that
// run is not proven the holder. A holder that has yet to log its startup
// leaves an earlier run last, which has stopped or whose pid has exited, so
// is not proven, short of the pid's reuse by a server of the same identity.
func (h heldLock) attribute(runs []ServerRun, decided runKey) (run ServerRun, ok bool, err error) {
	run, ok = liveRun(runs)
	if !ok || keyOf(run) == decided {
		return ServerRun{}, false, nil
	}
	return run, true, verifyServer(run.PID, h.identity)
}

func liveRun(runs []ServerRun) (ServerRun, bool) {
	if len(runs) == 0 || !runs[len(runs)-1].Stopped.IsZero() {
		return ServerRun{}, false
	}
	return runs[len(runs)-1], true
}

func verifyServer(pid int, identity string) error {
	args, err := processArgs(pid)
	if err != nil {
		return err
	}
	if !carriesIdentity(args, identity) {
		return fmt.Errorf("its arguments %q do not carry --shared-server-identity %s", args, identity)
	}
	return nil
}

// carriesIdentity requires every identity flag in args to name identity.
func carriesIdentity(args []string, identity string) bool {
	found := false
	for i, arg := range args {
		value, inline := strings.CutPrefix(arg, "--shared-server-identity=")
		if !inline && arg == "--shared-server-identity" {
			value, inline = "", true
			if i+1 < len(args) {
				value = args[i+1]
			}
		}
		if inline && value != identity {
			return false
		}
		found = found || inline
	}
	return found
}

// lockHeld tries the lock without blocking; closing the descriptor releases
// a lock the try took.
func lockHeld(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("could not try the lock: %w", err)
	}
	defer func() { _ = f.Close() }()
	return tryLock(int(f.Fd()), path)
}

func tryLock(fd int, path string) (bool, error) {
	err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("could not try the lock %s: %w", path, err)
	}
	return false, nil
}

// lockRelease is a blocking take of the lock, done once the holder is gone.
type lockRelease struct {
	done chan struct{}
	err  error
	// mu guards file, the waiter's descriptor until the waiter closes it. The
	// waiter sets err, clears file and closes done under mu together, so a
	// probe never sees the descriptor gone before the release is complete.
	mu   sync.Mutex
	file *os.File
}

// awaitRelease blocks on a descriptor of its own, which it closes the moment
// the call returns: a pending flock cannot be cancelled, and closing its
// descriptor from another goroutine blocks on macOS. A wait the guard stops
// waiting for therefore ends with the holder, and the lock it is then
// granted is released at once. onTaken is called once the take succeeded,
// before the descriptor is closed; onClosed once the release is complete.
func awaitRelease(path string, onTaken, onClosed func()) *lockRelease {
	l := &lockRelease{done: make(chan struct{})}
	f, err := os.Open(path)
	if err != nil {
		l.err = err
		close(l.done)
		return l
	}
	l.file = f
	fd := int(f.Fd())
	go func() {
		err := flockRetryingEINTR(fd)
		if err == nil {
			callHook(onTaken)
		}
		l.mu.Lock()
		_ = f.Close()
		l.file = nil
		l.err = err
		close(l.done)
		l.mu.Unlock()
		callHook(onClosed)
	}()
	return l
}

// lockHeld tries the lock through a duplicate of the waiter's descriptor
// while the waiter keeps it: flock belongs to the open file, so a lock the
// waiter took is not seen as held, where a descriptor of the guard's own
// opening would see it as another holder's. Once the release is complete,
// released reports it and the path is not tried: the holder departed, and a
// lock found there now would be a successor's. A pending release without a
// descriptor tries the path afresh.
func (l *lockRelease) lockHeld(path string) (held, released bool, err error) {
	fd, state, err := l.dupFile()
	switch {
	case state == releaseComplete:
		return false, true, nil
	case err != nil:
		return false, false, fmt.Errorf("could not try the lock %s: %w", path, err)
	case state == releaseUnheld:
		held, err = lockHeld(path)
		return held, false, err
	}
	defer func() { _ = unix.Close(fd) }()
	held, err = tryLock(fd, path)
	return held, false, err
}

type releaseState int

const (
	releaseDuplicated releaseState = iota
	releaseUnheld
	releaseComplete
)

// dupFile duplicates the waiter's descriptor close-on-exec, so no child
// started meanwhile inherits the open file and its lock, unless the release
// is complete or the waiter holds no descriptor.
func (l *lockRelease) dupFile() (fd int, state releaseState, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.done:
		return 0, releaseComplete, nil
	default:
	}
	if l.file == nil {
		return 0, releaseUnheld, nil
	}
	fd, err = unix.FcntlInt(l.file.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	return fd, releaseDuplicated, err
}

func flockRetryingEINTR(fd int) error {
	for {
		if err := unix.Flock(fd, unix.LOCK_EX); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

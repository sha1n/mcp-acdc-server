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
}

func checkSharedServerLeaks(r LeakReporter, g leakGuard, watchdog time.Duration) {
	identities, err := g.identities()
	if err != nil || len(identities) == 0 {
		reportErr(r, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), watchdog)
	defer cancel()
	for _, identity := range identities {
		g.checkIdentity(ctx, r, identity)
	}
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

func (g leakGuard) checkIdentity(ctx context.Context, r LeakReporter, identity string) {
	o, err := g.observe(identity)
	if err != nil {
		r.Errorf("leak guard: %v", err)
		return
	}
	g.reportLateExpiries(r, o.logPath, o.runs)
	if o.held {
		g.checkHeldLock(ctx, r, o.heldLock, o.runs)
	}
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

// checkHeldLock waits, as long as the lock stays held, for its holder to
// release it. A holder attributed to the log's live run is waited for until
// its linger deadline, which every reread of the log recomputes, and reported
// and left running once that passes; any other holder is waited for under
// the watchdog. It never signals a process.
func (g leakGuard) checkHeldLock(ctx context.Context, r LeakReporter, h heldLock, runs []ServerRun) {
	w := &heldLockWatch{g: g, h: h, release: awaitRelease(h.lockPath), unattributed: "no run of the log is live"}
	ticker := time.NewTicker(logRereadTick)
	defer ticker.Stop()
	for {
		w.update(runs)
		if w.reportOverdue(r) {
			return
		}
		var done bool
		if runs, done = w.awaitProgress(ctx, r, ticker.C); done {
			return
		}
	}
}

// heldLockWatch is what checkHeldLock knows of a held lock's holder.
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

// reportOverdue reports an attributed holder that still holds the lock at its
// linger deadline, and whether it did.
func (w *heldLockWatch) reportOverdue(r LeakReporter) bool {
	if !w.attributed {
		return false
	}
	deadline := w.g.lingerDeadline(w.holder)
	if time.Now().Before(deadline) {
		return false
	}
	select {
	case <-w.release.done:
		return false
	default:
	}
	r.Errorf("leak guard: shared server %d of %s was alive after its linger deadline %s; left running", w.holder.PID, w.h.logPath, deadline.Format(time.StampMilli))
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

// awaitProgress waits for the next of the holder's departure, the watchdog's
// expiry and a tick, after which it rereads the log.
func (w *heldLockWatch) awaitProgress(ctx context.Context, r LeakReporter, tick <-chan time.Time) ([]ServerRun, bool) {
	select {
	case <-w.release.done:
		if w.release.err != nil {
			r.Errorf("leak guard: the lock of %s is held by a shared server the leak guard could not await: %v", w.h.logPath, w.release.err)
		}
		return nil, true
	case <-ctx.Done():
		w.reportWatchdog(r)
		return nil, true
	case <-tick:
	}
	runs, err := readRuns(w.h.logPath)
	if err != nil {
		r.Errorf("leak guard: %v", err)
		return nil, true
	}
	return runs, false
}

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
	err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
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
}

// awaitRelease blocks on a descriptor of its own, which it closes the moment
// the call returns: a pending flock cannot be cancelled, and closing its
// descriptor from another goroutine blocks on macOS. A wait the guard stops
// waiting for therefore ends with the holder, and the lock it is then
// granted is released at once.
func awaitRelease(path string) *lockRelease {
	l := &lockRelease{done: make(chan struct{})}
	f, err := os.Open(path)
	if err != nil {
		l.err = err
		close(l.done)
		return l
	}
	go func() {
		defer close(l.done)
		l.err = flockRetryingEINTR(int(f.Fd()))
		_ = f.Close()
	}()
	return l
}

func flockRetryingEINTR(fd int) error {
	for {
		if err := unix.Flock(fd, unix.LOCK_EX); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

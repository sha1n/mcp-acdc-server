//go:build unix

package testkit

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/endpoint"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	fakeIdentity        = "0123456789abcdef0123456789abcdef"
	otherIdentity       = "ffffffffffffffffffffffffffffffff"
	fakeSharedServerEnv = "ACDC_TESTKIT_FAKE_SHARED_SERVER"
	fakeServerLockEnv   = "ACDC_TESTKIT_FAKE_SHARED_SERVER_LOCK"
	fakeServerLocked    = "locked"
	fakeServerLogged    = "logged"
	fakeServerStartup   = "startup "
	guardTestBudget     = 30 * time.Second
	// guardTestWatchdog is the guard's watchdog in tests whose outcome is
	// decided before it expires.
	guardTestWatchdog = 10 * time.Second
	// expiringWatchdog is the guard's watchdog in tests whose outcome is a
	// report on its expiry.
	expiringWatchdog = 2 * time.Second
	// oldHandoverBound is the one-second deadline a holder once had to log
	// its startup entry by; a healthy holder may take longer.
	oldHandoverBound = time.Second
	// promptReturn bounds what the guard does once its outcome is decided;
	// it is well short of guardTestWatchdog, so a guard that waits on for
	// the watchdog misses it.
	promptReturn = 2 * time.Second
)

type recordingReporter struct{ failures []string }

func (r *recordingReporter) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

// firstFailureReporter records failures from a guard running in the
// background and closes first on the first of them.
type firstFailureReporter struct {
	mu       sync.Mutex
	failures []string
	first    chan struct{}
}

func newFirstFailureReporter() *firstFailureReporter {
	return &firstFailureReporter{first: make(chan struct{})}
}

func (r *firstFailureReporter) Errorf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
	if len(r.failures) == 1 {
		close(r.first)
	}
}

func (r *firstFailureReporter) recorded() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.failures)
}

// TestFakeSharedServerProcess is the body of a fake shared server, not a
// test: it holds the lock named by its environment, as production does, with
// the same library, echoes stdin lines, which proves it alive, and ends at
// stdin EOF, so it ends by itself once its test lets go of it, even a crashed
// one. Told "startup <path>", it appends its startup entry to that log.
func TestFakeSharedServerProcess(t *testing.T) {
	if os.Getenv(fakeSharedServerEnv) != "1" {
		t.Skip("runs only as the fake shared server of the leak guard tests")
	}
	if path := os.Getenv(fakeServerLockEnv); path != "" {
		locked, err := flock.New(path).TryLock()
		if err != nil || !locked {
			fmt.Fprintf(os.Stderr, "fake shared server did not take %s: %v\n", path, err)
			os.Exit(2)
		}
		fmt.Println(fakeServerLocked)
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if path, ok := strings.CutPrefix(scanner.Text(), fakeServerStartup); ok {
			appendStartupEntry(path)
			continue
		}
		fmt.Println(scanner.Text())
	}
	os.Exit(0)
}

func appendStartupEntry(path string) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.WriteString(startupEntry(os.Getpid(), time.Now()))
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "fake shared server did not log its startup to %s: %v\n", path, err)
		os.Exit(2)
	}
	fmt.Println(fakeServerLogged)
}

type fakeSharedServer struct {
	pid    int
	state  *os.ProcessState
	stdin  *os.File
	stdout *os.File
	lines  *bufio.Scanner
	exited chan struct{}
}

// startFakeSharedServer starts one process, with no descendants, in its own
// process group, with args among its arguments. It returns once the process
// runs its own image. With a lockPath, it also waits until the process holds
// that lock. On Linux, cmd.Start can return before the kernel sets the new
// argument vector, so /proc/<pid>/cmdline may still read empty.
func startFakeSharedServer(t *testing.T, deadline time.Time, lockPath string, args ...string) *fakeSharedServer {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestFakeSharedServerProcess$", "--"}, args...)...)
	cmd.Env = append(os.Environ(), fakeSharedServerEnv+"=1", fakeServerLockEnv+"="+lockPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	childIn, stdin := openPipe(t)
	stdout, childOut := openPipe(t)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = childIn, childOut, os.Stderr
	require.NoError(t, cmd.Start())
	_ = childIn.Close()
	_ = childOut.Close()
	f := &fakeSharedServer{pid: cmd.Process.Pid, stdin: stdin, stdout: stdout, lines: bufio.NewScanner(stdout), exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		f.state = cmd.ProcessState
		close(f.exited)
	}()
	t.Cleanup(func() {
		_ = f.stdin.Close()
		select {
		case <-f.exited:
		case <-time.After(time.Until(deadline)):
			_ = cmd.Process.Kill()
			<-f.exited
			t.Errorf("the fake shared server did not end at stdin EOF")
		}
		_ = f.stdout.Close()
		assert.ErrorIs(t, syscall.Kill(-f.pid, 0), syscall.ESRCH, "the fake shared server left a process in its group")
	})
	if lockPath != "" {
		f.requireLine(t, deadline, fakeServerLocked)
	} else {
		f.requireAlive(t, deadline)
	}
	return f
}

func (f *fakeSharedServer) requireLine(t *testing.T, deadline time.Time, want string) {
	t.Helper()
	require.NoError(t, f.stdout.SetReadDeadline(deadline))
	require.True(t, f.lines.Scan(), "the fake shared server is gone: %v", f.lines.Err())
	require.Equal(t, want, f.lines.Text())
}

// requireAlive proves the process alive by a round trip through it.
func (f *fakeSharedServer) requireAlive(t *testing.T, deadline time.Time) {
	t.Helper()
	_, err := fmt.Fprintln(f.stdin, "ping")
	require.NoError(t, err, "the fake shared server is gone")
	f.requireLine(t, deadline, "ping")
}

// logStartup has the process log its own startup entry and returns once it
// has.
func (f *fakeSharedServer) logStartup(t *testing.T, deadline time.Time, logPath string) {
	t.Helper()
	_, err := fmt.Fprintln(f.stdin, fakeServerStartup+logPath)
	require.NoError(t, err, "the fake shared server is gone")
	f.requireLine(t, deadline, fakeServerLogged)
}

// requireEndedUnsignalled proves the process ended by itself, at stdin EOF.
func (f *fakeSharedServer) requireEndedUnsignalled(t *testing.T, deadline time.Time) {
	t.Helper()
	require.NoError(t, f.stdin.Close())
	f.requireExited(t, deadline)
	status, ok := f.state.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	assert.False(t, status.Signaled(), "the fake shared server was signalled: %v", status.Signal())
	assert.Equal(t, 0, f.state.ExitCode())
}

func (f *fakeSharedServer) requireExited(t *testing.T, deadline time.Time) {
	t.Helper()
	select {
	case <-f.exited:
	case <-time.After(time.Until(deadline)):
		t.Fatal("the fake shared server was not killed")
	}
}

// startDeadProcess returns the pid of a process that has exited and been
// reaped.
func startDeadProcess(t *testing.T, deadline time.Time) int {
	t.Helper()
	f := startFakeSharedServer(t, deadline, "")
	require.NoError(t, f.stdin.Close())
	f.requireExited(t, deadline)
	return f.pid
}

func sharedServerArgs(identity string) []string {
	return []string{"--shared-server-identity", identity, "--shared-server-linger", "1s"}
}

// guardDirs is a test's private log and endpoint directories, the lock of
// fakeIdentity at production's path among them.
type guardDirs struct {
	logDir, endpointDir, lockPath string
}

func newGuardDirs(t *testing.T) guardDirs {
	t.Helper()
	d := guardDirs{logDir: t.TempDir(), endpointDir: filepath.Join(t.TempDir(), "endpoint")}
	ep, err := endpoint.OpenEndpoint(d.endpointDir)
	require.NoError(t, err)
	d.lockPath, err = ep.LockPath(fakeIdentity)
	require.NoError(t, err)
	return d
}

// createLockFile leaves the lock file behind as a server that ended does.
func (d guardDirs) createLockFile(t *testing.T) {
	t.Helper()
	require.NoError(t, os.WriteFile(d.lockPath, nil, 0o600))
}

func (d guardDirs) logPath() string { return filepath.Join(d.logDir, fakeIdentity+".log") }

// otherLockPath is the lock of otherIdentity at production's path.
func (d guardDirs) otherLockPath(t *testing.T) string {
	t.Helper()
	ep, err := endpoint.OpenEndpoint(d.endpointDir)
	require.NoError(t, err)
	path, err := ep.LockPath(otherIdentity)
	require.NoError(t, err)
	return path
}

func (d guardDirs) writeOtherLog(t *testing.T, lines ...string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(d.logDir, otherIdentity+".log"), []byte(strings.Join(lines, "")), 0o600))
}

func (d guardDirs) writeLog(t *testing.T, lines ...string) {
	t.Helper()
	require.NoError(t, os.WriteFile(d.logPath(), []byte(strings.Join(lines, "")), 0o600))
}

func (d guardDirs) guard(maxLinger time.Duration) leakGuard {
	return leakGuard{logDir: d.logDir, endpointDir: d.endpointDir, maxLinger: maxLinger, grace: time.Second}
}

func (d guardDirs) check(t *testing.T, r LeakReporter, maxLinger time.Duration) {
	t.Helper()
	d.checkUnchanged(t, func() { checkSharedServerLeaks(r, d.guard(maxLinger), guardTestWatchdog) })
}

func (d guardDirs) checkExpiring(t *testing.T, r LeakReporter, maxLinger time.Duration) {
	t.Helper()
	d.checkUnchanged(t, func() { checkSharedServerLeaks(r, d.guard(maxLinger), expiringWatchdog) })
}

// checkUnchanged runs a guard invocation and proves it an observer: it
// creates, removes and modifies nothing in either directory.
func (d guardDirs) checkUnchanged(t *testing.T, invoke func()) {
	t.Helper()
	before := treeOf(t, d.logDir, d.endpointDir)
	invoke()
	assert.Equal(t, before, treeOf(t, d.logDir, d.endpointDir), "the leak guard changed a directory it inspects")
}

type treeEntry struct {
	mode    fs.FileMode
	size    int64
	modTime time.Time
}

// treeOf records every path under roots; an unreadable or absent root is
// recorded as such rather than failing, since several tests make one so.
func treeOf(t *testing.T, roots ...string) map[string]treeEntry {
	t.Helper()
	tree := map[string]treeEntry{}
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				tree[path] = treeEntry{mode: fs.ModeIrregular}
				return nil
			}
			info, err := entry.Info()
			require.NoError(t, err)
			tree[path] = treeEntry{mode: info.Mode(), size: info.Size(), modTime: info.ModTime()}
			return nil
		})
	}
	return tree
}

// checkInBackground runs the guard and returns once it waits on a held lock
// it has no run to attribute to; done closes when the guard returns.
func (d guardDirs) checkInBackground(t *testing.T, deadline time.Time, r LeakReporter) (done <-chan struct{}) {
	t.Helper()
	return checkWaitingInBackground(t, deadline, r, d.guard(10*time.Minute), func(g *leakGuard, waiting func()) { g.onUnattributed = waiting })
}

// checkAttributedInBackground runs the guard and returns once it waits on a
// held lock it attributed to a live run; done closes when the guard returns.
func (d guardDirs) checkAttributedInBackground(t *testing.T, deadline time.Time, r LeakReporter, maxLinger time.Duration) (done <-chan struct{}) {
	t.Helper()
	return checkWaitingInBackground(t, deadline, r, d.guard(maxLinger), func(g *leakGuard, waiting func()) { g.onAwaitingHolder = waiting })
}

// checkWaitingInBackground runs g in the background and returns once the
// callback that hook installs on g reports the guard waiting on a held lock.
func checkWaitingInBackground(t *testing.T, deadline time.Time, r LeakReporter, g leakGuard, hook func(*leakGuard, func())) (done <-chan struct{}) {
	t.Helper()
	waiting, ended := make(chan struct{}), make(chan struct{})
	hook(&g, sync.OnceFunc(func() { close(waiting) }))
	go func() {
		defer close(ended)
		checkSharedServerLeaks(r, g, guardTestWatchdog)
	}()
	t.Cleanup(func() { <-ended })
	select {
	case <-waiting:
	case <-ended:
		t.Fatal("the leak guard returned without waiting on the held lock")
	case <-time.After(time.Until(deadline)):
		t.Fatal("the leak guard did not wait on the held lock")
	}
	return ended
}

// requireAttributedWhileWaiting proves the guard attributed the holder from
// a reread of the log, and had not returned when it did.
func requireAttributedWhileWaiting(t *testing.T, deadline time.Time, attributed, done <-chan struct{}) {
	t.Helper()
	select {
	case <-attributed:
	case <-done:
		t.Fatal("the leak guard returned before attributing the holder that logged its startup")
	case <-time.After(time.Until(deadline)):
		t.Fatal("the leak guard did not attribute the holder that logged its startup")
	}
	select {
	case <-done:
		t.Fatal("the leak guard decided an outcome before the attributed holder departed")
	default:
	}
}

// requireStillWaiting proves the guard has not decided an outcome after more
// than the old handover bound.
func requireStillWaiting(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
		t.Fatal("the leak guard decided an outcome before the holder logged its startup or departed")
	case <-time.After(2 * oldHandoverBound):
	}
}

func requireDone(t *testing.T, deadline time.Time, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(time.Until(deadline)):
		t.Fatal("the leak guard did not return")
	}
}

// requireLockFree proves the guard left the lock free: it took no lock it kept.
func (d guardDirs) requireLockFree(t *testing.T) {
	t.Helper()
	lock := flock.New(d.lockPath)
	locked, err := lock.TryLock()
	require.NoError(t, err)
	require.True(t, locked, "the lock is still held")
	require.NoError(t, lock.Unlock())
}

func startupEntry(pid int, at time.Time) string {
	return fmt.Sprintf("time=%s level=INFO msg=%q version=dev pid=%d\n", at.Format(time.RFC3339Nano), sharedServerStartupMsg, pid)
}

func expiryEntry(at time.Time, linger string) string {
	return fmt.Sprintf("time=%s level=INFO msg=\"Shared server linger expired with no session attached\" linger=%s\n", at.Format(time.RFC3339Nano), linger)
}

func stoppedEntry(at time.Time) string {
	return fmt.Sprintf("time=%s level=INFO msg=\"Shared server stopped\"\n", at.Format(time.RFC3339Nano))
}

// Tests that start a holder without a lock read its arguments at once, so the
// fixture must not return before the process runs its own image. The race is
// narrow, so one attempt rarely shows it.
func TestStartFakeSharedServer_ReturnsAProcessWhoseArgumentsCarryItsIdentity(t *testing.T) {
	const attempts = 50
	for i := range attempts {
		t.Run(fmt.Sprintf("attempt %d", i), func(t *testing.T) {
			deadline := time.Now().Add(guardTestBudget)
			process := startFakeSharedServer(t, deadline, "", sharedServerArgs(fakeIdentity)...)

			require.NoError(t, verifyServer(process.pid, fakeIdentity))
		})
	}
}

// A free lock proves no server of the log alive, whatever process its pid
// names now: even one carrying the identity is neither signalled nor, though
// past the deadline, reported.
func TestCheckSharedServerLeaks_LeavesTheLoggedProcessWhenTheLockIsFree(t *testing.T) {
	deadline := time.Now().Add(guardTestBudget)
	d := newGuardDirs(t)
	d.createLockFile(t)
	process := startFakeSharedServer(t, deadline, "", sharedServerArgs(fakeIdentity)...)
	d.writeLog(t, startupEntry(process.pid, time.Now().Add(-time.Hour)))
	reporter := &recordingReporter{}

	d.check(t, reporter, time.Second)

	process.requireAlive(t, deadline)
	assert.Empty(t, reporter.failures)
	d.requireLockFree(t)
}

// The guard waits for an attributed holder inside its linger deadline to
// release its lock by itself, and never signals it.
func TestLeakGuard_WaitsForALingeringHolderAndSignalsNothing(t *testing.T) {
	for name, args := range map[string][]string{
		"its identity as a separate argument": sharedServerArgs(fakeIdentity),
		"its identity given inline":           {"--shared-server-identity=" + fakeIdentity},
	} {
		t.Run(name, func(t *testing.T) {
			deadline := time.Now().Add(guardTestBudget)
			d := newGuardDirs(t)
			holder := startFakeSharedServer(t, deadline, d.lockPath, args...)
			d.writeLog(t, startupEntry(holder.pid, time.Now()))
			reporter := &recordingReporter{}
			done := d.checkAttributedInBackground(t, deadline, reporter, 10*time.Minute)
			requireStillWaiting(t, done)

			holder.requireEndedUnsignalled(t, deadline)

			requireDone(t, deadline, done)
			assert.Empty(t, reporter.failures)
			d.requireLockFree(t)
		})
	}
}

// A holder alive at its deadline is reported and left running. The linger a
// run logged on expiry is its own and outranks the largest launch linger.
func TestLeakGuard_ReportsAHolderPastItsDeadlineAndLeavesItRunning(t *testing.T) {
	started := time.Now().Add(-time.Minute)
	for name, c := range map[string]struct {
		log       []string
		maxLinger time.Duration
	}{
		"past the largest launch linger":      {nil, time.Second},
		"past the linger of its expiry entry": {[]string{expiryEntry(started.Add(time.Second), "1s")}, 10 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			deadline := time.Now().Add(guardTestBudget)
			d := newGuardDirs(t)
			holder := startFakeSharedServer(t, deadline, d.lockPath, sharedServerArgs(fakeIdentity)...)
			d.writeLog(t, append([]string{startupEntry(holder.pid, started)}, c.log...)...)
			reporter := &recordingReporter{}

			d.check(t, reporter, c.maxLinger)

			require.Len(t, reporter.failures, 1)
			assert.Contains(t, reporter.failures[0], "alive after its linger deadline")
			assert.Contains(t, reporter.failures[0], "left running")
			holder.requireAlive(t, deadline)
		})
	}
}

// The guard returns by the earliest deadline of all held locks: an
// unattributed holder checked first must not delay the report of an
// attributed holder whose deadline has passed, nor keep the guard waiting
// after it, until the watchdog expires.
func TestLeakGuard_ReportsAnOverdueHolderWhileAnotherLockIsUnattributed(t *testing.T) {
	deadline := time.Now().Add(guardTestBudget)
	d := newGuardDirs(t)
	require.Less(t, fakeIdentity, otherIdentity, "the unattributed lock must be the one checked first")
	unattributed := startFakeSharedServer(t, deadline, d.lockPath, sharedServerArgs(fakeIdentity)...)
	overdue := startFakeSharedServer(t, deadline, d.otherLockPath(t), sharedServerArgs(otherIdentity)...)
	d.writeOtherLog(t, startupEntry(overdue.pid, time.Now().Add(-time.Minute)))
	reporter := newFirstFailureReporter()
	done := make(chan struct{})
	go func() {
		defer close(done)
		checkSharedServerLeaks(reporter, d.guard(time.Second), guardTestWatchdog)
	}()
	t.Cleanup(func() { <-done })

	select {
	case <-reporter.first:
	case <-time.After(time.Until(deadline)):
		t.Fatal("the leak guard reported nothing")
	}

	select {
	case <-done:
	case <-time.After(promptReturn):
		t.Fatal("the leak guard kept waiting after reporting the overdue holder")
	}
	held, err := lockHeld(d.lockPath)
	require.NoError(t, err)
	require.True(t, held, "the unattributed holder released its lock before the guard returned")
	failures := reporter.recorded()
	require.Len(t, failures, 1)
	require.Contains(t, failures[0], "alive after its linger deadline", "the first report is not the overdue holder's")
	assert.Contains(t, failures[0], fmt.Sprint(overdue.pid))
	overdue.requireAlive(t, deadline)
	unattributed.requireAlive(t, deadline)
	unattributed.requireEndedUnsignalled(t, deadline)
}

// A guard that returned leaves behind no goroutine of its own but the
// blocking takes of locks still held, which end with their holders.
func TestLeakGuard_LeavesOnlyItsLockWaitersOnReturn(t *testing.T) {
	for name, c := range map[string]struct {
		log       func(holderPID int) []string
		maxLinger time.Duration
		watchdog  time.Duration
	}{
		"reported past its linger deadline": {
			log:       func(pid int) []string { return []string{startupEntry(pid, time.Now().Add(-time.Minute))} },
			maxLinger: time.Second, watchdog: guardTestWatchdog,
		},
		"reported at the watchdog": {
			log:       func(int) []string { return nil },
			maxLinger: 10 * time.Minute, watchdog: expiringWatchdog,
		},
	} {
		t.Run(name, func(t *testing.T) {
			deadline := time.Now().Add(guardTestBudget)
			d := newGuardDirs(t)
			holder := startFakeSharedServer(t, deadline, d.lockPath, sharedServerArgs(fakeIdentity)...)
			if lines := c.log(holder.pid); lines != nil {
				d.writeLog(t, lines...)
			}
			reporter := &recordingReporter{}

			d.checkUnchanged(t, func() { checkSharedServerLeaks(reporter, d.guard(c.maxLinger), c.watchdog) })

			require.Len(t, reporter.failures, 1)
			assert.Empty(t, awaitStrayGuardGoroutines(promptReturn), "guard goroutines left blocked after it returned")
			holder.requireAlive(t, deadline)
		})
	}
}

// awaitStrayGuardGoroutines waits up to bound for the stray goroutines of
// the guard to end, and returns those still running.
func awaitStrayGuardGoroutines(bound time.Duration) []string {
	until := time.Now().Add(bound)
	for {
		stray := strayGuardGoroutines()
		if len(stray) == 0 || time.Now().After(until) {
			return stray
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// strayGuardGoroutines returns the stacks of the goroutines running code of
// the guard other than a blocking take of a lock.
func strayGuardGoroutines() []string {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	var stray []string
	for _, stack := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(stack, "/binary_leak_guard.go:") && !strings.Contains(stack, "unix.Flock(") && !strings.Contains(stack, "syscall.Flock(") {
			stray = append(stray, stack)
		}
	}
	return stray
}

// A holder that releases its lock as its deadline or the watchdog is reached
// departed in time: the guard reports nothing, however the release and the
// expiry are ordered against each other.
func TestLeakGuard_ReportsNothingForAHolderReleasingAtItsDeadline(t *testing.T) {
	for name, c := range map[string]struct {
		log       func(holderPID int) []string
		maxLinger time.Duration
		watchdog  time.Duration
	}{
		"at its linger deadline": {
			log:       func(pid int) []string { return []string{startupEntry(pid, time.Now().Add(-time.Minute))} },
			maxLinger: time.Second, watchdog: guardTestWatchdog,
		},
		"attributed, at the watchdog": {
			log:       func(pid int) []string { return []string{startupEntry(pid, time.Now())} },
			maxLinger: 10 * time.Minute, watchdog: expiringWatchdog,
		},
		"unattributed, at the watchdog": {
			log:       func(int) []string { return nil },
			maxLinger: 10 * time.Minute, watchdog: expiringWatchdog,
		},
	} {
		t.Run(name, func(t *testing.T) {
			deadline := time.Now().Add(guardTestBudget)
			d := newGuardDirs(t)
			holder := startFakeSharedServer(t, deadline, d.lockPath, sharedServerArgs(fakeIdentity)...)
			if lines := c.log(holder.pid); lines != nil {
				d.writeLog(t, lines...)
			}
			reporter := &recordingReporter{}
			g := d.guard(c.maxLinger)
			reached := false
			// The guard calls onDeadline on the test's goroutine, so the
			// holder has exited, releasing its lock, before the guard decides
			// whether to report, and its release waiter may not have run yet.
			g.onDeadline = func() {
				if !reached {
					reached = true
					holder.requireEndedUnsignalled(t, deadline)
				}
			}

			d.checkUnchanged(t, func() { checkSharedServerLeaks(reporter, g, c.watchdog) })

			require.True(t, reached, "the leak guard reached no deadline")
			assert.Empty(t, reporter.failures)
		})
	}
}

// The timeout decision rests on the lock itself while the release is still
// pending, and on the release once it is ready, whatever the lock shows: each
// case fixes one of them so the other cannot decide in its place.
func TestLeakGuard_DecidesATimeoutOnTheLockAndTheReleaseAlike(t *testing.T) {
	for name, c := range map[string]struct {
		logStartup   time.Duration // ago; negative for no log
		maxLinger    time.Duration
		watchdogOver bool
		releaseReady bool
		lockHeld     bool
		want         string
	}{
		"past its deadline, pending release, free lock": {logStartup: time.Minute, maxLinger: time.Second},
		"past its deadline, pending release, held lock": {logStartup: time.Minute, maxLinger: time.Second, lockHeld: true, want: "alive after its linger deadline"},
		"attributed, watchdog over, ready release":      {maxLinger: 10 * time.Minute, watchdogOver: true, releaseReady: true, lockHeld: true},
		"unattributed, watchdog over, ready release":    {logStartup: -1, maxLinger: 10 * time.Minute, watchdogOver: true, releaseReady: true, lockHeld: true},
		"unattributed, watchdog over, pending release":  {logStartup: -1, maxLinger: 10 * time.Minute, watchdogOver: true, lockHeld: true, want: "could not be attributed"},
		"attributed, watchdog over, pending, free lock": {maxLinger: 10 * time.Minute, watchdogOver: true},
		"attributed, watchdog over, pending, held lock": {maxLinger: 10 * time.Minute, watchdogOver: true, lockHeld: true, want: "watchdog expired"},
	} {
		t.Run(name, func(t *testing.T) {
			deadline := time.Now().Add(guardTestBudget)
			d := newGuardDirs(t)
			d.createLockFile(t)
			if c.lockHeld {
				startFakeSharedServer(t, deadline, d.lockPath, "--holder")
			}
			if c.logStartup >= 0 {
				logged := startFakeSharedServer(t, deadline, "", sharedServerArgs(fakeIdentity)...)
				d.writeLog(t, startupEntry(logged.pid, time.Now().Add(-c.logStartup)))
			}
			release := &lockRelease{done: make(chan struct{})}
			if c.releaseReady {
				close(release.done)
			} else {
				t.Cleanup(func() { close(release.done) })
			}
			w := &heldLockWatch{g: d.guard(c.maxLinger), h: heldLock{logPath: d.logPath(), identity: fakeIdentity, lockPath: d.lockPath}, release: release, unattributed: "no run of the log is live"}
			reporter := &recordingReporter{}
			require.True(t, w.reread(reporter))
			require.Equal(t, c.logStartup >= 0, w.attributed)
			ctx, cancel := context.WithTimeout(context.Background(), guardTestWatchdog)
			if c.watchdogOver {
				cancel()
			}
			defer cancel()

			w.g.awaitHolders(ctx, reporter, []*heldLockWatch{w})

			if c.want == "" {
				assert.Empty(t, reporter.failures)
				return
			}
			require.Len(t, reporter.failures, 1)
			assert.Contains(t, reporter.failures[0], c.want)
		})
	}
}

// pausedGuard is a guard running in the background, paused at its first
// deadline until resume is called; ended closes when it returns.
type pausedGuard struct {
	resume func()
	ended  <-chan struct{}
}

// runGuardToDeadline runs g in the background and returns once g reached its
// first deadline, so the test arranges what the guard then observes on its
// own goroutine, where it may fail. Cleanup resumes the guard, then calls
// unpin, which must release whatever a hook of g blocks on, before it awaits
// the guard's return.
func runGuardToDeadline(t *testing.T, deadline time.Time, r LeakReporter, g leakGuard, unpin func()) pausedGuard {
	t.Helper()
	reached, proceed, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(proceed) })
	g.onDeadline = sync.OnceFunc(func() {
		close(reached)
		<-proceed
	})
	go func() {
		defer close(ended)
		checkSharedServerLeaks(r, g, guardTestWatchdog)
	}()
	t.Cleanup(func() {
		resume()
		unpin()
		<-ended
	})
	select {
	case <-reached:
	case <-ended:
		t.Fatal("the leak guard returned before reaching a deadline")
	case <-time.After(time.Until(deadline)):
		t.Fatal("the leak guard reached no deadline")
	}
	return pausedGuard{resume: resume, ended: ended}
}

// requireReturnedWhilePinned proves the guard returned within promptReturn of
// resuming, while a hook still pins its waiter: a guard that awaited its own
// waiter would miss the bound.
func (p pausedGuard) requireReturnedWhilePinned(t *testing.T) {
	t.Helper()
	p.resume()
	select {
	case <-p.ended:
	case <-time.After(promptReturn):
		t.Fatal("the leak guard did not return while its own waiter was pinned")
	}
}

// pinned is a hook body that blocks its caller until unpin is called.
type pinned struct {
	reached chan struct{}
	release chan struct{}
	unpin   func()
}

func newPinned() *pinned {
	p := &pinned{reached: make(chan struct{}), release: make(chan struct{})}
	p.unpin = sync.OnceFunc(func() { close(p.release) })
	return p
}

func (p *pinned) hook() {
	close(p.reached)
	<-p.release
}

func (p *pinned) requireReached(t *testing.T, deadline time.Time, what string) {
	t.Helper()
	select {
	case <-p.reached:
	case <-time.After(time.Until(deadline)):
		t.Fatal(what)
	}
}

// The guard's own blocking take may win the lock its holder released before
// the guard tries the lock at the holder's deadline: that is the guard's own
// descriptor, not a holder, so nothing is reported, and the guard returns
// without waiting for its waiter to let go.
func TestLeakGuard_ReportsNothingWhenItsOwnWaiterHoldsTheReleasedLock(t *testing.T) {
	deadline := time.Now().Add(guardTestBudget)
	d := newGuardDirs(t)
	holder := startFakeSharedServer(t, deadline, d.lockPath, sharedServerArgs(fakeIdentity)...)
	d.writeLog(t, startupEntry(holder.pid, time.Now().Add(-time.Minute)))
	reporter := newFirstFailureReporter()
	g := d.guard(time.Second)
	taken := newPinned()
	g.onReleaseTaken = taken.hook
	before := treeOf(t, d.logDir, d.endpointDir)

	guard := runGuardToDeadline(t, deadline, reporter, g, taken.unpin)
	holder.requireEndedUnsignalled(t, deadline)
	taken.requireReached(t, deadline, "the leak guard's waiter did not take the released lock")
	guard.requireReturnedWhilePinned(t)
	taken.unpin()

	assert.Equal(t, before, treeOf(t, d.logDir, d.endpointDir), "the leak guard changed a directory it inspects")
	assert.Empty(t, reporter.recorded())
	require.Eventually(t, func() bool { held, err := lockHeld(d.lockPath); return err == nil && !held }, promptReturn, 10*time.Millisecond,
		"the leak guard kept the lock its waiter took")
}

// The guard's waiter that took the released lock and closed its descriptor
// has seen the holder depart, even when a successor locked the path before
// the guard tries it at the holder's deadline: the guard reports nothing, and
// leaves the successor running.
func TestLeakGuard_ReportsNothingWhenASuccessorLocksAfterItsWaiterLetGo(t *testing.T) {
	deadline := time.Now().Add(guardTestBudget)
	d := newGuardDirs(t)
	holder := startFakeSharedServer(t, deadline, d.lockPath, sharedServerArgs(fakeIdentity)...)
	d.writeLog(t, startupEntry(holder.pid, time.Now().Add(-time.Minute)))
	reporter := newFirstFailureReporter()
	g := d.guard(time.Second)
	closed := newPinned()
	g.onReleaseClosed = closed.hook

	guard := runGuardToDeadline(t, deadline, reporter, g, closed.unpin)
	holder.requireEndedUnsignalled(t, deadline)
	closed.requireReached(t, deadline, "the leak guard's waiter did not let go of the released lock")
	successor := startFakeSharedServer(t, deadline, d.lockPath, "--successor")
	guard.requireReturnedWhilePinned(t)
	closed.unpin()

	assert.Empty(t, reporter.recorded())
	successor.requireAlive(t, deadline)
}

// The timeout probe of a completed release reports the release and leaves
// the path untried, so a successor holding it is not mistaken for the holder.
func TestLeakGuard_ProbeOfACompletedReleaseIgnoresASuccessorOnThePath(t *testing.T) {
	deadline := time.Now().Add(guardTestBudget)
	d := newGuardDirs(t)
	d.createLockFile(t)
	release := awaitRelease(d.lockPath, nil, nil)
	select {
	case <-release.done:
	case <-time.After(time.Until(deadline)):
		require.FailNow(t, "the waiter did not take the free lock")
	}
	require.NoError(t, release.err)
	successor := startFakeSharedServer(t, deadline, d.lockPath, "--successor")
	heldBySuccessor, err := lockHeld(d.lockPath)
	require.NoError(t, err)
	require.True(t, heldBySuccessor, "the successor does not hold the lock path")

	held, released, err := release.lockHeld(d.lockPath)

	require.NoError(t, err)
	assert.True(t, released, "the probe did not report the completed release")
	assert.False(t, held, "the probe reported the successor's lock as the holder's")
	successor.requireAlive(t, deadline)
}

// A held lock is a live server: a logged pid that cannot be proven to be it
// is never signalled, and the server is reported, since it is still alive.
func TestCheckSharedServerLeaks_ReportsWithoutSignallingAHeldLockItCannotAttribute(t *testing.T) {
	for name, logged := range map[string]func(t *testing.T, deadline time.Time) (pid int, alive *fakeSharedServer){
		"the logged pid carries another identity": func(t *testing.T, deadline time.Time) (int, *fakeSharedServer) {
			p := startFakeSharedServer(t, deadline, "", sharedServerArgs(otherIdentity)...)
			return p.pid, p
		},
		"the logged pid is not a shared server": func(t *testing.T, deadline time.Time) (int, *fakeSharedServer) {
			p := startFakeSharedServer(t, deadline, "", "--x", fakeIdentity)
			return p.pid, p
		},
		"the logged pid is dead": func(t *testing.T, deadline time.Time) (int, *fakeSharedServer) {
			return startDeadProcess(t, deadline), nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			deadline := time.Now().Add(guardTestBudget)
			d := newGuardDirs(t)
			holder := startFakeSharedServer(t, deadline, d.lockPath, "--holder")
			pid, process := logged(t, deadline)
			d.writeLog(t, startupEntry(pid, time.Now()))
			reporter := &recordingReporter{}

			d.checkExpiring(t, reporter, 10*time.Minute)

			holder.requireAlive(t, deadline)
			if process != nil {
				process.requireAlive(t, deadline)
			}
			require.Len(t, reporter.failures, 1)
			assert.Contains(t, reporter.failures[0], "could not be attributed")
			assert.Contains(t, reporter.failures[0], fmt.Sprint(pid))
		})
	}
}

// A holder the log does not name as a live run, because every run of the log
// stopped or there is no log at all, is reported once the watchdog expires
// with the lock still held. A stopped last run is not attributed even when
// its pid is the holder carrying the identity: production logs its stopped
// entry before releasing the lock, so that holder may yet depart.
func TestCheckSharedServerLeaks_ReportsAHeldLockWithNoLiveRunWhenTheWatchdogExpires(t *testing.T) {
	for name, log := range map[string]func(d guardDirs, t *testing.T, holderPID int){
		"the holder's own run stopped": func(d guardDirs, t *testing.T, holderPID int) {
			d.writeLog(t, startupEntry(holderPID, time.Now()), stoppedEntry(time.Now()))
		},
		"no log": func(guardDirs, *testing.T, int) {},
	} {
		t.Run(name, func(t *testing.T) {
			deadline := time.Now().Add(guardTestBudget)
			d := newGuardDirs(t)
			holder := startFakeSharedServer(t, deadline, d.lockPath, sharedServerArgs(fakeIdentity)...)
			log(d, t, holder.pid)
			reporter := &recordingReporter{}

			d.checkExpiring(t, reporter, 10*time.Minute)

			holder.requireAlive(t, deadline)
			require.Len(t, reporter.failures, 1)
			assert.Contains(t, reporter.failures[0], "could not be attributed")
		})
	}
}

// Taking the lock and logging the startup are separate steps a healthy
// holder may be descheduled between for longer than any short bound: the
// guard waits under its watchdog and, once the log names the holder, waits
// for it to release its lock by itself.
//
// A stopped last run whose pid the holder has reused is not the holder's
// startup entry, so the guard waits for that entry rather than attribute on it.
func TestCheckSharedServerLeaks_WaitsForAHolderThatLogsItsStartupWhileTheGuardWaits(t *testing.T) {
	for name, log := range map[string]func(d guardDirs, t *testing.T, holderPID int){
		"after a stopped run of the holder's pid": func(d guardDirs, t *testing.T, holderPID int) {
			d.writeLog(t, startupEntry(holderPID, time.Now()), stoppedEntry(time.Now()))
		},
		"into a log yet to be created": func(guardDirs, *testing.T, int) {},
	} {
		t.Run(name, func(t *testing.T) {
			deadline := time.Now().Add(guardTestBudget)
			d := newGuardDirs(t)
			holder := startFakeSharedServer(t, deadline, d.lockPath, sharedServerArgs(fakeIdentity)...)
			log(d, t, holder.pid)
			reporter := &recordingReporter{}
			attributed := make(chan struct{})
			g := d.guard(10 * time.Minute)
			g.onAwaitingHolder = sync.OnceFunc(func() { close(attributed) })
			done := checkWaitingInBackground(t, deadline, reporter, g, func(g *leakGuard, waiting func()) { g.onUnattributed = waiting })
			requireStillWaiting(t, done)

			holder.logStartup(t, deadline, d.logPath())
			requireAttributedWhileWaiting(t, deadline, attributed, done)

			holder.requireEndedUnsignalled(t, deadline)

			requireDone(t, deadline, done)
			d.requireLockFree(t)
			assert.Empty(t, reporter.failures)
		})
	}
}

// A holder that departs while the guard waits for its startup entry, while
// the logged pid it could not attribute is gone, or after logging its own
// stopped entry and before releasing its lock, was no leak.
func TestCheckSharedServerLeaks_LeavesAHolderThatDepartsWhileTheGuardWaits(t *testing.T) {
	for name, log := range map[string]func(d guardDirs, t *testing.T, deadline time.Time, holderPID int){
		"no log": func(guardDirs, *testing.T, time.Time, int) {},
		"the logged pid exited": func(d guardDirs, t *testing.T, deadline time.Time, _ int) {
			d.writeLog(t, startupEntry(startDeadProcess(t, deadline), time.Now()))
		},
		"the holder's own run stopped": func(d guardDirs, t *testing.T, _ time.Time, holderPID int) {
			d.writeLog(t, startupEntry(holderPID, time.Now()), stoppedEntry(time.Now()))
		},
	} {
		t.Run(name, func(t *testing.T) {
			deadline := time.Now().Add(guardTestBudget)
			d := newGuardDirs(t)
			holder := startFakeSharedServer(t, deadline, d.lockPath, sharedServerArgs(fakeIdentity)...)
			log(d, t, deadline, holder.pid)
			reporter := &recordingReporter{}
			done := d.checkInBackground(t, deadline, reporter)
			requireStillWaiting(t, done)

			holder.requireEndedUnsignalled(t, deadline)

			requireDone(t, deadline, done)
			assert.Empty(t, reporter.failures)
		})
	}
}

func TestCheckSharedServerLeaks_ReportsALogDirectoryItCannotRead(t *testing.T) {
	deadline := time.Now().Add(guardTestBudget)
	d := newGuardDirs(t)
	holder := startFakeSharedServer(t, deadline, d.lockPath, sharedServerArgs(fakeIdentity)...)
	d.writeLog(t, startupEntry(holder.pid, time.Now()))
	require.NoError(t, os.Chmod(d.logDir, 0))
	t.Cleanup(func() { require.NoError(t, os.Chmod(d.logDir, 0o700)) })
	if _, err := os.ReadDir(d.logDir); err == nil {
		t.Skip("a mode 000 directory is readable to this user")
	}
	reporter := &recordingReporter{}

	d.check(t, reporter, 10*time.Minute)

	holder.requireAlive(t, deadline)
	require.NotEmpty(t, reporter.failures)
	assert.Contains(t, reporter.failures[0], d.logDir)
}

// With nothing else to check, an enumeration error is the only evidence the
// guard could not inspect a directory, so it must be reported as such.
func TestCheckSharedServerLeaks_ReportsADirectoryItCannotListWithNothingElseToCheck(t *testing.T) {
	for name, unreadable := range map[string]func(guardDirs) string{
		"log directory":      func(d guardDirs) string { return d.logDir },
		"endpoint directory": func(d guardDirs) string { return d.endpointDir },
	} {
		t.Run(name, func(t *testing.T) {
			d := newGuardDirs(t)
			dir := unreadable(d)
			require.NoError(t, os.Chmod(dir, 0))
			t.Cleanup(func() { require.NoError(t, os.Chmod(dir, 0o700)) })
			if _, err := os.ReadDir(dir); err == nil {
				t.Skip("a mode 000 directory is readable to this user")
			}
			reporter := &recordingReporter{}

			d.check(t, reporter, time.Minute)

			require.Len(t, reporter.failures, 1)
			assert.Contains(t, reporter.failures[0], "could not list "+dir)
		})
	}
}

func TestCheckSharedServerLeaks_NothingToCheckWithoutLogOrEndpointDirectory(t *testing.T) {
	root := t.TempDir()
	reporter := &recordingReporter{}

	checkSharedServerLeaks(reporter, leakGuard{logDir: filepath.Join(root, "logs"), endpointDir: filepath.Join(root, "endpoint"), grace: time.Second}, guardTestWatchdog)

	assert.Empty(t, reporter.failures)
	assert.NoDirExists(t, filepath.Join(root, "endpoint"))
}

func TestCheckSharedServerLeaks_ReportsAMissingLockOfALogWithoutCreatingTheEndpointDirectory(t *testing.T) {
	root := t.TempDir()
	logDir, endpointDir := filepath.Join(root, "logs"), filepath.Join(root, "endpoint")
	require.NoError(t, os.Mkdir(logDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(logDir, fakeIdentity+".log"), []byte(startupEntry(1, time.Now())), 0o600))
	before := treeOf(t, root)
	reporter := &recordingReporter{}

	checkSharedServerLeaks(reporter, leakGuard{logDir: logDir, endpointDir: endpointDir, grace: time.Second}, guardTestWatchdog)

	require.Len(t, reporter.failures, 1)
	assert.Contains(t, reporter.failures[0], "could not try the lock")
	assert.Contains(t, reporter.failures[0], endpointDir)
	assert.NoDirExists(t, endpointDir)
	assert.Equal(t, before, treeOf(t, root))
}

func TestLeakGuard_LockPathIsTheLockPathOfProduction(t *testing.T) {
	d := newGuardDirs(t)
	ep, err := endpoint.OpenEndpoint(d.endpointDir)
	require.NoError(t, err)
	for _, identity := range []string{fakeIdentity, otherIdentity, "not an identity", "../" + fakeIdentity, ""} {
		want, wantErr := ep.LockPath(identity)

		got, err := d.guard(time.Minute).lockPath(identity)

		assert.Equal(t, want, got, identity)
		assert.Equal(t, wantErr != nil, err != nil, identity)
	}
}

func TestCheckSharedServerLeaks_ReportsALockItCannotTake(t *testing.T) {
	d := newGuardDirs(t)
	d.writeLog(t, startupEntry(1, time.Now()))
	reporter := &recordingReporter{}

	d.check(t, reporter, time.Second)

	require.Len(t, reporter.failures, 1)
	assert.Contains(t, reporter.failures[0], d.lockPath)
}

func TestCheckSharedServerLeaks_ReportsALingerExpiryAfterTheDeadline(t *testing.T) {
	d := newGuardDirs(t)
	d.createLockFile(t)
	started := time.Now().Add(-time.Hour)
	d.writeLog(t, startupEntry(1, started), expiryEntry(started.Add(time.Minute), "1s"), stoppedEntry(started.Add(time.Minute)))
	reporter := &recordingReporter{}

	d.check(t, reporter, 10*time.Minute)

	require.Len(t, reporter.failures, 1)
	assert.Contains(t, reporter.failures[0], "after its linger deadline")
}

func TestLaunchLinger_IsTheLingerALaunchStartsItsServerWith(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		want time.Duration
	}{
		"no linger flag":     {[]string{"--shared-server"}, config.DefaultSharedServerLinger},
		"a separate value":   {[]string{"--shared-server-linger", "10m"}, 10 * time.Minute},
		"an inline value":    {[]string{"--shared-server-linger=2s"}, 2 * time.Second},
		"the last flag wins": {[]string{"--shared-server-linger", "10m", "--shared-server-linger=2s"}, 2 * time.Second},
		"an invalid value":   {[]string{"--shared-server-linger", "soon"}, config.DefaultSharedServerLinger},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, launchLinger(c.args))
		})
	}
}

func TestBinaryEnv_MaxLingerIsTheLargestOfItsLaunches(t *testing.T) {
	e := &BinaryEnv{}
	assert.Equal(t, config.DefaultSharedServerLinger, e.maxLinger())

	e.recordLaunch([]string{"--shared-server-linger", "10m"})
	e.recordLaunch([]string{"--shared-server-linger", "1s"})

	assert.Equal(t, 10*time.Minute, e.maxLinger())
}

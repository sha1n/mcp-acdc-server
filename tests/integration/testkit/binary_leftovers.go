//go:build unix

package testkit

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const runLeftoverTick = 100 * time.Millisecond

// suiteProcess is a running process as the leftover scans see it.
type suiteProcess struct {
	PID   int
	Argv0 string
}

var binaryCopies struct {
	mu    sync.Mutex
	paths []string
}

func recordBinaryCopy(path string) {
	binaryCopies.mu.Lock()
	defer binaryCopies.mu.Unlock()
	binaryCopies.paths = append(binaryCopies.paths, withResolved([]string{path})...)
}

// BinaryCopies returns every path UseBinaryCopy created in this process,
// including copies whose environment has since been removed.
func BinaryCopies() []string {
	binaryCopies.mu.Lock()
	defer binaryCopies.mu.Unlock()
	return slices.Clone(binaryCopies.paths)
}

// ReportSuspectedLeftovers writes one line per running process whose argv[0]
// is the acdc-mcp of another binary-tier run's build dir or environment
// copy, and returns how many it wrote. It signals nothing; a match is only
// suspected, since paths are matched by pattern.
func ReportSuspectedLeftovers(w io.Writer) (int, error) {
	return reportSuspected(w, listSuiteProcesses, suspectedPatterns())
}

// ReportRunLeftovers waits up to settle for every process whose argv[0] is
// one of binaries to end, then writes one line per process still running
// and returns how many it wrote. It signals nothing.
func ReportRunLeftovers(w io.Writer, binaries []string, settle time.Duration) (int, error) {
	return reportRun(w, listSuiteProcesses, withResolved(binaries), settle, runLeftoverTick)
}

// suspectedPatterns matches the build dirs of binary/main_test.go and the
// copies of UseBinaryCopy, whose roots NewBinaryEnv creates under /tmp.
func suspectedPatterns() []string {
	return withResolved([]string{
		filepath.Join(os.TempDir(), "acdc-binary-tier-*", "acdc-mcp"),
		"/tmp/acdc-*/b/acdc-mcp",
	})
}

// withResolved adds to paths the form of each whose directory resolves
// through a symlink (macOS: /tmp and /var live under /private), since a
// process may report either form as its argv[0].
func withResolved(paths []string) []string {
	out := slices.Clone(paths)
	for _, p := range paths {
		base := firstNonPatternDir(filepath.Dir(p))
		dir, err := filepath.EvalSymlinks(base)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			continue
		}
		if resolved := filepath.Join(dir, rel); !slices.Contains(out, resolved) {
			out = append(out, resolved)
		}
	}
	return out
}

// firstNonPatternDir returns the deepest ancestor of dir that holds no glob
// metacharacter, which is the part EvalSymlinks can resolve.
func firstNonPatternDir(dir string) string {
	for strings.ContainsAny(dir, "*?[\\") {
		dir = filepath.Dir(dir)
	}
	return dir
}

func reportSuspected(w io.Writer, list func() ([]suiteProcess, error), patterns []string) (int, error) {
	procs, err := list()
	if err != nil {
		return 0, err
	}
	matched := filterProcesses(procs, func(argv0 string) bool {
		return slices.ContainsFunc(patterns, func(pattern string) bool {
			ok, _ := filepath.Match(pattern, argv0)
			return ok
		})
	})
	return writeLeftovers(w, matched, "suspected leftover of another run")
}

func reportRun(w io.Writer, list func() ([]suiteProcess, error), binaries []string, settle, tick time.Duration) (int, error) {
	deadline := time.Now().Add(settle)
	isRunBinary := func(argv0 string) bool { return slices.Contains(binaries, argv0) }
	for {
		procs, err := list()
		if err != nil {
			return 0, err
		}
		matched := filterProcesses(procs, isRunBinary)
		if len(matched) == 0 {
			return 0, nil
		}
		if !time.Now().Before(deadline) {
			return writeLeftovers(w, matched, "leftover of this run")
		}
		time.Sleep(min(tick, time.Until(deadline)))
	}
}

// filterProcesses keeps the processes whose argv[0] matches, except this
// process, which runs the scan and is never its own leftover.
func filterProcesses(procs []suiteProcess, match func(argv0 string) bool) []suiteProcess {
	self := os.Getpid()
	var kept []suiteProcess
	for _, p := range procs {
		if p.PID != self && match(p.Argv0) {
			kept = append(kept, p)
		}
	}
	return kept
}

func writeLeftovers(w io.Writer, procs []suiteProcess, kind string) (int, error) {
	for i, p := range procs {
		if _, err := fmt.Fprintf(w, "binary tier: %s: pid %d %s (not signalled)\n", kind, p.PID, p.Argv0); err != nil {
			return i, err
		}
	}
	return len(procs), nil
}

// listSuiteProcesses lists every running process but this one with its
// argv[0]. A process whose argv cannot be read, because it ended meanwhile
// or is not readable, is skipped.
func listSuiteProcesses() ([]suiteProcess, error) {
	out, err := exec.Command("ps", "-A", "-o", "pid=").Output()
	if err != nil {
		return nil, fmt.Errorf("failed to list processes: %w", err)
	}
	self := os.Getpid()
	var procs []suiteProcess
	for _, field := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			return nil, fmt.Errorf("unexpected ps output %q: %w", field, err)
		}
		if pid == self {
			continue
		}
		args, err := processArgs(pid)
		if err != nil || len(args) == 0 {
			continue
		}
		procs = append(procs, suiteProcess{PID: pid, Argv0: args[0]})
	}
	return procs, nil
}

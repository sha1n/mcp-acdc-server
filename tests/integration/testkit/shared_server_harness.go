//go:build unix

package testkit

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/app"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/endpoint"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/sessionproxy"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
)

// SharedServerDeadline bounds every poll and wait of the in-process tier.
const SharedServerDeadline = 30 * time.Second

const pollInterval = 10 * time.Millisecond

// SharedServerHarness runs session proxies and the shared servers they spawn
// as goroutines of the test process, over a real socket and a real lock.
type SharedServerHarness struct {
	t testing.TB
	// EndpointDir is not created by the harness, so its absence stays
	// observable until a launch opens it.
	EndpointDir string
	LogDir      string
	Binary      identity.Binary
	// ViewerWindow, if set, replaces how long a viewer of a spawned shared
	// server's Web UI stays live after its last heartbeat. It is set only
	// before the first spawn.
	ViewerWindow time.Duration

	ctx     context.Context
	spawns  atomic.Int32
	builds  atomic.Int32
	exitsMu sync.Mutex
	exits   []SharedServerExit
	// buildGate runs in every build after it is counted; a non-nil error is
	// returned instead of building. It is set only before the first spawn.
	buildGate func(context.Context) error
	// receiving is installed in every build; it is set only before the
	// first spawn.
	receiving []mcp.Middleware

	candidates candidateSet
	// uiBindFailures counts the Web UI binds still to fail.
	uiBindFailures atomic.Int32

	launchesMu sync.Mutex
	launches   []*LaunchUnderTest
}

// SharedServerExit is how one spawned candidate ended.
type SharedServerExit struct {
	Built bool
	Err   error
}

// NewSharedServerHarness stops every shared server it spawned when the test
// ends and fails the test if one does not stop within SharedServerDeadline.
func NewSharedServerHarness(t testing.TB) *SharedServerHarness {
	t.Helper()
	// t.TempDir() is not used: its macOS paths exceed the socket path budget.
	base, err := os.MkdirTemp("/tmp", "acdc-ip-")
	require.NoError(t, err)
	t.Cleanup(func() { removeAll(t, base) })

	ctx, cancel := context.WithCancel(context.Background())
	h := &SharedServerHarness{
		t:           t,
		EndpointDir: filepath.Join(base, "endpoint"),
		LogDir:      t.TempDir(),
		// A stamped build keeps the identity independent of the test binary.
		Binary: identity.Binary{Version: "1.0.0-test", Build: "test"},
		ctx:    ctx,
	}
	t.Cleanup(func() {
		h.candidates.stop()
		cancel()
		h.awaitServers()
	})
	return h
}

// SharedLaunchArgs returns the arguments of a stdio launch in shared mode with
// the shortest linger the public settings allow; later arguments override.
func SharedLaunchArgs(contentDir string, extra ...string) []string {
	args := []string{
		"--content-dir", contentDir,
		"--transport", "stdio",
		"--server-mode", "shared",
		"--shared-server-linger", "1s",
		"--shared-server-connect-wait", "5s",
	}
	return append(args, extra...)
}

// Spawns counts candidates started through the spawn seam.
func (h *SharedServerHarness) Spawns() int { return int(h.spawns.Load()) }

// Builds counts candidates that won the lock and built their MCP server.
func (h *SharedServerHarness) Builds() int { return int(h.builds.Load()) }

// Eventually polls cond until it holds or SharedServerDeadline passes.
func (h *SharedServerHarness) Eventually(cond func() bool, msg string) {
	h.t.Helper()
	require.Eventually(h.t, cond, SharedServerDeadline, pollInterval, msg)
}

// Identity computes the server identity a launch with args would compute.
func (h *SharedServerHarness) Identity(args []string) string {
	h.t.Helper()
	settings, err := config.LoadSettingsWithFlags(LaunchFlags(h.t, args))
	require.NoError(h.t, err)
	id, err := identity.Compute(settings, h.Binary)
	require.NoError(h.t, err)
	return id
}

// Endpoint opens the harness endpoint directory, creating it if needed.
func (h *SharedServerHarness) Endpoint() endpoint.Endpoint {
	h.t.Helper()
	ep, err := endpoint.OpenEndpoint(h.EndpointDir)
	require.NoError(h.t, err)
	return ep
}

// EndpointDirExists reports whether any launch has created the endpoint directory.
func (h *SharedServerHarness) EndpointDirExists() bool {
	h.t.Helper()
	_, err := os.Lstat(h.EndpointDir)
	if os.IsNotExist(err) {
		return false
	}
	require.NoError(h.t, err)
	return true
}

// HoldLock takes the lock of id as a shutting-down shared server would hold
// it. The returned release is idempotent and also runs when the test ends.
func (h *SharedServerHarness) HoldLock(id string) (release func()) {
	h.t.Helper()
	lockPath, err := h.Endpoint().LockPath(id)
	require.NoError(h.t, err)
	lock := flock.New(lockPath)
	locked, err := lock.TryLock()
	require.NoError(h.t, err)
	require.True(h.t, locked, "lock of %s is already held", id)

	var once sync.Once
	release = func() {
		once.Do(func() {
			if err := lock.Unlock(); err != nil {
				h.t.Errorf("failed to release lock: %v", err)
			}
		})
	}
	h.t.Cleanup(release)
	return release
}

// SpawnSharedServer returns the spawn seam of a launch with args: like the
// production re-exec it starts the same launch plus the hidden identity flag,
// here as a goroutine running the runner. The candidate gets no handoff, so
// its attempt is granted at once and the grant deadline does not apply.
func (h *SharedServerHarness) SpawnSharedServer(args []string) func(string, time.Time) sessionproxy.Attempt {
	spawn := h.spawnCandidate(args)
	return func(id string, _ time.Time) sessionproxy.Attempt {
		end, err := spawn(id)
		if err != nil {
			return sessionproxy.FailedAttempt(err)
		}
		return harnessAttempt{end: end}
	}
}

// grantedAtStart is closed: an in-process candidate is granted at once.
var grantedAtStart = func() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

// harnessAttempt is an in-process candidate; it retires when its goroutine
// has ended.
type harnessAttempt struct {
	end *candidateEnd
}

func (harnessAttempt) Granted() <-chan struct{} { return grantedAtStart }

func (a harnessAttempt) Retired() <-chan struct{} { return a.end.ended }

func (a harnessAttempt) Retirement() sessionproxy.Retirement {
	return sessionproxy.Retirement{Reason: sessionproxy.RetiredAfterGrant, Err: a.end.exit.Err}
}

func (harnessAttempt) Abandon() {}

// AttemptStartError returns the start error of an attempt that failed to
// start, and nil for one that started.
func AttemptStartError(a sessionproxy.Attempt) error {
	select {
	case <-a.Retired():
		if r := a.Retirement(); r.Reason == sessionproxy.RetiredStartFailed {
			return r.Err
		}
	default:
	}
	return nil
}

// candidateEnd is how the one candidate it was returned for ended, once ended
// is closed; that candidate's exit is recorded before then.
type candidateEnd struct {
	ended chan struct{}
	exit  SharedServerExit
}

func (h *SharedServerHarness) spawnCandidate(args []string) func(string) (*candidateEnd, error) {
	args = slices.Clone(args)
	return func(id string) (*candidateEnd, error) {
		h.spawns.Add(1)
		flags, err := newLaunchFlags(append(slices.Clone(args), "--shared-server-identity", id))
		if err != nil {
			return nil, err
		}
		var built atomic.Bool
		params := h.sharedServerParams(&built)
		end := &candidateEnd{ended: make(chan struct{})}
		ctx, cancel := context.WithCancel(h.ctx)
		err = h.candidates.start(&runningCandidate{cancel: cancel, end: end}, func() {
			defer cancel()
			err := app.RunWithDeps(ctx, params, flags, h.Binary)
			end.exit = SharedServerExit{Built: built.Load(), Err: err}
			h.recordExit(end.exit)
			close(end.ended)
			if err != nil {
				h.t.Logf("shared server %s stopped with: %v", id, err)
			}
		})
		if err != nil {
			cancel()
			return nil, err
		}
		return end, nil
	}
}

// SessionProxyParams returns the run parameters of a launch with args whose
// spawn seam starts in-process shared servers.
func (h *SharedServerHarness) SessionProxyParams(args []string) app.RunParams {
	params := app.DefaultRunParams()
	params.EndpointDir = h.endpointDir
	params.LogDir = h.logDir
	params.SpawnSharedServer = h.SpawnSharedServer(args)
	return params
}

// SharedServerExits returns how every spawned candidate that has ended so
// far ended.
func (h *SharedServerHarness) SharedServerExits() []SharedServerExit {
	h.exitsMu.Lock()
	defer h.exitsMu.Unlock()
	return slices.Clone(h.exits)
}

// BuiltExits returns the exits of the ended candidates that won the lock and
// built. Every failed dial of a session proxy spawns a candidate, so a launch
// may add any number of candidates that lose the lock and exit cleanly.
func (h *SharedServerHarness) BuiltExits() []SharedServerExit {
	return slices.DeleteFunc(h.SharedServerExits(), func(e SharedServerExit) bool { return !e.Built })
}

func (h *SharedServerHarness) recordExit(exit SharedServerExit) {
	h.exitsMu.Lock()
	defer h.exitsMu.Unlock()
	h.exits = append(h.exits, exit)
}

func (h *SharedServerHarness) sharedServerParams(built *atomic.Bool) app.RunParams {
	params := app.DefaultRunParams()
	createServer := params.CreateServer
	params.CreateServer = func(ctx context.Context, logger *slog.Logger, settings *config.Settings, version string) (app.Components, error) {
		built.Store(true)
		h.builds.Add(1)
		if h.buildGate != nil {
			if err := h.buildGate(ctx); err != nil {
				return app.Components{}, err
			}
		}
		components, err := createServer(ctx, logger, settings, version)
		if err == nil {
			components.MCP.AddReceivingMiddleware(h.receiving...)
		}
		return components, err
	}
	params.EndpointDir = h.endpointDir
	params.LogDir = h.logDir
	params.ListenWebUI = h.listenWebUI
	params.ViewerWindow = h.ViewerWindow
	// A re-exec'd shared server has the null device as its standard streams.
	params.Stderr = io.Discard
	params.Stdin = nil
	params.Stdout = nil
	return params
}

func (h *SharedServerHarness) endpointDir() (string, error) { return h.EndpointDir, nil }

func (h *SharedServerHarness) logDir() (string, error) { return h.LogDir, nil }

func (h *SharedServerHarness) awaitServers() {
	stopped := make(chan struct{})
	go func() {
		h.candidates.awaitEnded()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(SharedServerDeadline):
		h.t.Errorf("spawned shared servers did not stop within %s", SharedServerDeadline)
	}
}

// LaunchFlags builds the flag set the binary would parse from args.
func LaunchFlags(t testing.TB, args []string) *pflag.FlagSet {
	t.Helper()
	flags, err := newLaunchFlags(args)
	require.NoError(t, err)
	return flags
}

func newLaunchFlags(args []string) (*pflag.FlagSet, error) {
	flags := pflag.NewFlagSet("acdc-mcp", pflag.ContinueOnError)
	app.RegisterFlags(flags)
	return flags, flags.Parse(args)
}

func removeAll(t testing.TB, dir string) {
	if err := os.RemoveAll(dir); err != nil {
		t.Errorf("failed to remove %s: %v", dir, err)
	}
}

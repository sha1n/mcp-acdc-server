//go:build unix

package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

const (
	// handoffCandidateChildArg makes this test binary a candidate that runs
	// RunWithDeps on its own command line.
	handoffCandidateChildArg = "-acdc-handoff-candidate-child"
	handoffSettingsMarkerEnv = "ACDC_APP_TEST_SETTINGS_MARKER"
	handoffEndpointDirEnv    = "ACDC_APP_TEST_ENDPOINT_DIR"
	handoffLogDirEnv         = "ACDC_APP_TEST_LOG_DIR"
	// handoffCandidateWatchdog ends a candidate that nothing else ended, so
	// the test can reap it with a plain Wait and never signals it
	// concurrently with that Wait.
	handoffCandidateWatchdog = 30 * time.Second
	handoffCandidateSurvived = 3
	sharedServerStartupEntry = "Starting MCP Acdc shared server"
)

func runHandoffCandidateChild(args []string) int {
	time.AfterFunc(handoffCandidateWatchdog, func() { os.Exit(handoffCandidateSurvived) })
	flags := pflag.NewFlagSet("candidate", pflag.ContinueOnError)
	RegisterFlags(flags)
	if err := flags.Parse(args); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}
	created := false
	params := RunParams{
		LoadSettings: func(flags *pflag.FlagSet) (*config.Settings, error) {
			if err := os.WriteFile(os.Getenv(handoffSettingsMarkerEnv), nil, 0o600); err != nil {
				return nil, err
			}
			return config.LoadSettingsWithFlags(flags)
		},
		ValidSettings: config.ValidateSettings,
		CreateServer:  sharedServerCreateSpy(&created),
		EndpointDir:   func() (string, error) { return os.Getenv(handoffEndpointDirEnv), nil },
		LogDir:        func() (string, error) { return os.Getenv(handoffLogDirEnv), nil },
		Stderr:        os.Stderr,
	}
	if err := RunWithDeps(context.Background(), params, flags, identity.Binary{Version: "test"}); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// candidateEnv is the content, directories and identity of one candidate.
type candidateEnv struct {
	contentDir  string
	endpointDir string
	logDir      string
	marker      string
	id          string
}

func newCandidateEnv(t *testing.T) candidateEnv {
	t.Helper()
	contentDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(contentDir, ".acdc"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(contentDir, ".acdc", "config.yaml"), []byte("server:\n  name: test\n"), 0o600))
	endpointDir, err := os.MkdirTemp("/tmp", "acdc-ho-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(endpointDir) })

	flags := pflag.NewFlagSet("identity", pflag.ContinueOnError)
	RegisterFlags(flags)
	require.NoError(t, flags.Parse([]string{"--content-dir", contentDir}))
	settings, err := config.LoadSettingsWithFlags(flags)
	require.NoError(t, err)
	id, err := identity.Compute(settings, identity.Binary{Version: "test"})
	require.NoError(t, err)

	return candidateEnv{
		contentDir:  contentDir,
		endpointDir: endpointDir,
		logDir:      t.TempDir(),
		marker:      filepath.Join(t.TempDir(), "settings-loaded"),
		id:          id,
	}
}

// args returns the command line of a handed-off candidate of env, with the
// handoff flag set to version.
func (env candidateEnv) args(version string) []string {
	return []string{"--content-dir", env.contentDir, "--shared-server-identity", env.id, "--" + sharedServerHandoffFlag + "=" + version}
}

func (env candidateEnv) lockFile() string   { return filepath.Join(env.endpointDir, env.id+".lock") }
func (env candidateEnv) socketFile() string { return filepath.Join(env.endpointDir, env.id+".sock") }
func (env candidateEnv) logFile() string    { return filepath.Join(env.logDir, env.id+".log") }

// candidateProcess is a started candidate and its captured stderr.
type candidateProcess struct {
	cmd    *exec.Cmd
	stderr *bytes.Buffer
}

// startCandidate starts the candidate with fd3, if any, as its fd 3 and
// closes the test's copy of fd3 once the candidate has it.
func startCandidate(t *testing.T, env candidateEnv, args []string, fd3 *os.File) candidateProcess {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{handoffCandidateChildArg}, args...)...)
	cmd.Env = append(os.Environ(),
		handoffSettingsMarkerEnv+"="+env.marker,
		handoffEndpointDirEnv+"="+env.endpointDir,
		handoffLogDirEnv+"="+env.logDir,
	)
	stderr := &bytes.Buffer{}
	cmd.Stderr = stderr
	if fd3 != nil {
		cmd.ExtraFiles = []*os.File{fd3}
	}
	err := cmd.Start()
	if fd3 != nil {
		require.NoError(t, fd3.Close())
	}
	require.NoError(t, err)
	return candidateProcess{cmd: cmd, stderr: stderr}
}

// wait reaps the candidate and returns its exit status.
func (p candidateProcess) wait(t *testing.T) int {
	t.Helper()
	err := p.cmd.Wait()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("waiting for the candidate failed: %v", err)
	}
	if ws, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		t.Fatalf("the candidate was killed by %v\nstderr:\n%s", ws.Signal(), p.stderr)
	}
	return p.cmd.ProcessState.ExitCode()
}

// handoffSpawnerEnd returns the candidate's end of a stream socketpair as a
// file for ExtraFiles, and the spawner's end as a conn.
func handoffSpawnerEnd(t *testing.T) (*os.File, net.Conn) {
	t.Helper()
	candidateFD, spawnerFD := streamSocketpair(t)
	return os.NewFile(uintptr(candidateFD), "handoff"), connOfFD(t, spawnerFD)
}

func TestSharedServerCandidate_ExitsSilentlyOnEOFCapOrSignalBeforeGrant(t *testing.T) {
	tests := []struct {
		name    string
		spawner func(t *testing.T, p candidateProcess, spawner net.Conn)
	}{
		{name: "spawner closes after the claim", spawner: func(t *testing.T, _ candidateProcess, spawner net.Conn) {
			require.NoError(t, spawner.Close())
		}},
		{name: "spawner answers another byte", spawner: func(t *testing.T, _ candidateProcess, spawner net.Conn) {
			_, err := spawner.Write([]byte{'X'})
			require.NoError(t, err)
		}},
		{name: "spawner stays silent past the cap", spawner: func(*testing.T, candidateProcess, net.Conn) {}},
		{name: "SIGTERM before the grant", spawner: func(t *testing.T, p candidateProcess, _ net.Conn) {
			require.NoError(t, p.cmd.Process.Signal(syscall.SIGTERM))
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newCandidateEnv(t)
			fd3, spawner := handoffSpawnerEnd(t)
			p := startCandidate(t, env, env.args(handoffProtocolVersion), fd3)

			claim := readClaim(spawner)
			if claim == handoffClaim {
				tt.spawner(t, p, spawner)
			}
			status := p.wait(t)

			require.Equal(t, handoffClaim, claim, "the candidate must claim\nstderr:\n%s", p.stderr)
			assert.Equal(t, 0, status, "stderr:\n%s", p.stderr)
			assert.Empty(t, p.stderr.String(), "a denied candidate must write nothing")
			assert.NoFileExists(t, env.lockFile())
			assert.NoFileExists(t, env.logFile())
			assert.NoFileExists(t, env.socketFile())
		})
	}
}

func TestSharedServerCandidate_RejectsABadVersionOrFdBeforeLoadingSettings(t *testing.T) {
	tests := []struct {
		name string
		// launch returns the arguments and fd 3 of the candidate.
		launch func(t *testing.T, env candidateEnv) ([]string, *os.File)
	}{
		{name: "version 2 with a valid socket", launch: func(t *testing.T, env candidateEnv) ([]string, *os.File) {
			fd3, _ := handoffSpawnerEnd(t)
			return env.args("2"), fd3
		}},
		{name: "no fd 3", launch: func(_ *testing.T, env candidateEnv) ([]string, *os.File) {
			return env.args(handoffProtocolVersion), nil
		}},
		{name: "fd 3 a pipe", launch: func(t *testing.T, env candidateEnv) ([]string, *os.File) {
			r, w, err := os.Pipe()
			require.NoError(t, err)
			t.Cleanup(func() { _ = w.Close() })
			return env.args(handoffProtocolVersion), r
		}},
		{name: "fd 3 a datagram socketpair end", launch: func(t *testing.T, env candidateEnv) ([]string, *os.File) {
			a, b := socketpairOfType(t, unix.SOCK_DGRAM)
			t.Cleanup(func() { _ = unix.Close(b) })
			return env.args(handoffProtocolVersion), os.NewFile(uintptr(a), "datagram")
		}},
		{name: "flag without identity", launch: func(t *testing.T, env candidateEnv) ([]string, *os.File) {
			fd3, _ := handoffSpawnerEnd(t)
			return []string{"--content-dir", env.contentDir, "--" + sharedServerHandoffFlag + "=" + handoffProtocolVersion}, fd3
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newCandidateEnv(t)
			args, fd3 := tt.launch(t, env)
			p := startCandidate(t, env, args, fd3)

			status := p.wait(t)

			assert.Equal(t, 1, status, "stderr:\n%s", p.stderr)
			assert.NoFileExists(t, env.marker, "settings must not be loaded")
			assert.NoFileExists(t, env.lockFile())
			assert.NoFileExists(t, env.logFile())
		})
	}
}

// awaitServingThenTerminate waits for the candidate to serve, checks its log
// and ends it with SIGTERM before it is reaped.
func awaitServingThenTerminate(t *testing.T, env candidateEnv, p candidateProcess) int {
	t.Helper()
	awaitSharedServerSocket(t, env.socketFile())
	logData, readErr := os.ReadFile(env.logFile())
	require.NoError(t, p.cmd.Process.Signal(syscall.SIGTERM))
	status := p.wait(t)
	require.NoError(t, readErr)
	assert.Contains(t, string(logData), sharedServerStartupEntry)
	return status
}

func TestSharedServerCandidate_ServesOnceGranted(t *testing.T) {
	env := newCandidateEnv(t)
	fd3, spawner := handoffSpawnerEnd(t)
	p := startCandidate(t, env, env.args(handoffProtocolVersion), fd3)

	claim := readClaim(spawner)
	if claim == handoffClaim {
		_, err := spawner.Write([]byte{handoffGrant})
		require.NoError(t, err)
	} else {
		require.NoError(t, p.cmd.Process.Signal(syscall.SIGTERM))
		p.wait(t)
		t.Fatalf("the candidate did not claim\nstderr:\n%s", p.stderr)
	}

	status := awaitServingThenTerminate(t, env, p)

	assert.Equal(t, 0, status, "stderr:\n%s", p.stderr)
}

func TestSharedServerCandidate_LegacyLaunchWithoutTheHandoffServes(t *testing.T) {
	env := newCandidateEnv(t)
	p := startCandidate(t, env, []string{"--content-dir", env.contentDir, "--shared-server-identity", env.id}, nil)

	status := awaitServingThenTerminate(t, env, p)

	assert.Equal(t, 0, status, "stderr:\n%s", p.stderr)
}

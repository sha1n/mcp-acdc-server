//go:build unix

package sharedserver

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wantPeerPID is the PID the kernel reports for the other end of a socket
// whose both ends are in this test process; it is unknown (0) on a Unix
// platform that has no peer PID lookup.
func wantPeerPID() int {
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		return os.Getpid()
	}
	return 0
}

// statusTestServer is a shared server started through Run whose build blocks
// until releaseBuild.
type statusTestServer struct {
	identity     string
	endpointDir  string
	logDir       string
	socketPath   string
	ui           *recordingUIHandler
	releaseBuild func()
	cancel       context.CancelFunc
	finished     chan struct{}
	err          error
}

func startStatusTestServer(t *testing.T, endpointDir, identity string, configure func(*Config)) *statusTestServer {
	t.Helper()
	gate := make(chan struct{})
	s := &statusTestServer{
		identity:     identity,
		endpointDir:  endpointDir,
		logDir:       filepath.Join(shortTempDir(t), "logs"),
		socketPath:   filepath.Join(endpointDir, identity+".sock"),
		ui:           &recordingUIHandler{},
		releaseBuild: sync.OnceFunc(func() { close(gate) }),
		finished:     make(chan struct{}),
	}
	cfg := Config{
		Identity:        identity,
		CurrentIdentity: func() (string, error) { return identity, nil },
		EndpointDir:     endpointDir,
		LogDir:          s.logDir,
		Linger:          time.Hour,
		UIHandler:       s.ui.build,
		Build: func(ctx context.Context, _ *slog.Logger) (*mcp.Server, func(), error) {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
			return mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0"}, nil), nil, nil
		},
	}
	if configure != nil {
		configure(&cfg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	go func() {
		defer close(s.finished)
		s.err = Run(ctx, cfg)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-s.finished:
		case <-time.After(2 * serveTestDeadline):
			t.Error("the shared server did not stop")
		}
	})
	return s
}

// startReadyStatusTestServer returns once the server reports itself ready.
func startReadyStatusTestServer(t *testing.T, endpointDir, identity string, configure func(*Config)) *statusTestServer {
	t.Helper()
	s := startStatusTestServer(t, endpointDir, identity, configure)
	s.releaseBuild()
	awaitStatus(t, s.socketPath, "the shared server never reported itself ready", func(status StatusLine) bool {
		return status.State == StatusReady
	})
	return s
}

// wait returns what Run returned.
func (s *statusTestServer) wait(t *testing.T) error {
	t.Helper()
	select {
	case <-s.finished:
		return s.err
	case <-time.After(2 * serveTestDeadline):
		t.Fatal("Run did not return")
		return nil
	}
}

func (s *statusTestServer) readLog(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.logDir, s.identity+".log"))
	require.NoError(t, err)
	return string(data)
}

// attachSession attaches a session and returns its connection, reader and
// decoded ready line.
func (s *statusTestServer) attachSession(t *testing.T) (net.Conn, *bufio.Reader, ReadyLine) {
	t.Helper()
	conn, reader := dialAcceptorTestSocket(t, s.socketPath)
	ready, err := DecodeReadyLine(readAttachTestLine(t, reader))
	require.NoError(t, err)
	return conn, reader, ready
}

var errStatusDial = errors.New("status dial failed")

// requestStatusOnce sends one status hello and returns the decoded reply and
// its raw line. Everything the server sends before it closes the connection
// must be that one line.
func requestStatusOnce(socketPath string) (StatusLine, string, error) {
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		return StatusLine{}, "", fmt.Errorf("%w: %w", errStatusDial, err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(serveTestDeadline)); err != nil {
		return StatusLine{}, "", err
	}
	hello, err := EncodeHelloLine(HelloStatus)
	if err != nil {
		return StatusLine{}, "", err
	}
	if _, err := conn.Write(hello); err != nil {
		return StatusLine{}, "", err
	}
	reply, err := io.ReadAll(conn)
	if err != nil {
		return StatusLine{}, "", fmt.Errorf("the server must close a status connection after its reply: %w", err)
	}
	line, rest, found := bytes.Cut(reply, []byte("\n"))
	if !found {
		return StatusLine{}, "", fmt.Errorf("no status line before the connection closed, got %q", reply)
	}
	if len(rest) != 0 {
		return StatusLine{}, "", fmt.Errorf("a status hello gets exactly one line, got %q after it", rest)
	}
	status, err := DecodeStatusLine(line)
	return status, string(line), err
}

// requestStatus retries only the dial, which fails until the server has bound.
func requestStatus(t *testing.T, socketPath string) (StatusLine, string) {
	t.Helper()
	deadline := time.Now().Add(serveTestDeadline)
	for {
		status, raw, err := requestStatusOnce(socketPath)
		if err == nil {
			return status, raw
		}
		if !errors.Is(err, errStatusDial) || time.Now().After(deadline) {
			require.NoError(t, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func awaitStatus(t *testing.T, socketPath, why string, satisfied func(StatusLine) bool) (StatusLine, string) {
	t.Helper()
	deadline := time.Now().Add(serveTestDeadline)
	for {
		status, raw := requestStatus(t, socketPath)
		if satisfied(status) {
			return status, raw
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s; last status line: %s", why, raw)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func clientCount(n int) func(StatusLine) bool {
	return func(status StatusLine) bool { return len(status.Clients) == n }
}

func TestRun_AStatusHelloGetsOneStatusLineAndTheConnectionCloses(t *testing.T) {
	s := startReadyStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, nil)
	conn, reader := dialRawAcceptorTestSocket(t, s.socketPath)
	hello, err := EncodeHelloLine(HelloStatus)
	require.NoError(t, err)

	_, err = conn.Write(hello)
	require.NoError(t, err)

	line, err := reader.ReadBytes('\n')
	require.NoError(t, err)
	status, err := DecodeStatusLine(line)
	require.NoError(t, err)
	assert.Equal(t, testIdentity, status.Identity)
	rest, err := io.ReadAll(reader)
	require.NoError(t, err, "the server closes a status connection after its reply")
	assert.Empty(t, rest, "a status hello gets exactly one line")
}

func TestRun_StatusIsBuildingWhileTheBuildRunsAndReadyAfter(t *testing.T) {
	s := startStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, nil)

	building, _ := requestStatus(t, s.socketPath)

	assert.Equal(t, testIdentity, building.Identity)
	assert.Equal(t, StatusBuilding, building.State, "a status hello is answered at once while the catalog is being built")

	s.releaseBuild()

	ready, _ := awaitStatus(t, s.socketPath, "the state must become ready once the build returned", func(status StatusLine) bool {
		return status.State != StatusBuilding
	})
	assert.Equal(t, StatusReady, ready.State)
	assert.Equal(t, testIdentity, ready.Identity)
}

func TestRun_StatusReportsIdentityVersionStartTimeLogPathAndSettings(t *testing.T) {
	settings := map[string]any{"content_dir": "/srv/content", "search.max_results": 10, "cross_ref": true, "search.title_boost": 2.5}
	before := time.Now()
	s := startReadyStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, func(cfg *Config) {
		cfg.Status = StatusInfo{Version: "1.2.3-test", Settings: settings}
	})
	_, _, sessionReady := s.attachSession(t)

	status, raw := requestStatus(t, s.socketPath)

	assert.Equal(t, testIdentity, status.Identity)
	assert.Equal(t, StatusReady, status.State)
	assert.Equal(t, "1.2.3-test", status.Version)
	require.NotNil(t, status.StartedAt)
	assert.False(t, status.StartedAt.Before(before.Truncate(time.Second)), "started_at %s is before the server was started at %s", status.StartedAt, before)
	assert.False(t, status.StartedAt.After(time.Now()), "started_at %s is in the future", status.StartedAt)
	assert.Regexp(t, regexp.MustCompile(`"started_at":"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z"`), raw, "started_at is a UTC RFC 3339 time")
	require.NotEmpty(t, sessionReady.Log)
	assert.Equal(t, sessionReady.Log, status.LogPath, "log_path is the log the ready line names")
	assert.Equal(t, map[string]any{
		"content_dir":        "/srv/content",
		"search.max_results": float64(10),
		"cross_ref":          true,
		"search.title_boost": 2.5,
	}, status.Settings)
	assert.Empty(t, status.UIURL, "no Web UI is running")
	assert.NotContains(t, raw, `"pid"`, "a status line carries no self-reported PID")
}

func TestRun_StatusStartTimeDoesNotChangeBetweenRequests(t *testing.T) {
	s := startStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, nil)
	building, _ := requestStatus(t, s.socketPath)
	require.NotNil(t, building.StartedAt)

	s.releaseBuild()
	ready, _ := awaitStatus(t, s.socketPath, "the shared server never reported itself ready", func(status StatusLine) bool {
		return status.State == StatusReady
	})

	require.NotNil(t, ready.StartedAt)
	assert.True(t, building.StartedAt.Equal(*ready.StartedAt), "started_at is when the acceptor started, not when the build ended")
}

func TestRun_StatusSettingsAndClientsAreEmptyButReportedWhenThereAreNone(t *testing.T) {
	s := startStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, nil)
	assertReportedEmpty := func(status StatusLine, raw string) {
		t.Helper()
		assert.NotNil(t, status.Settings, "settings are always reported")
		assert.Empty(t, status.Settings)
		assert.Contains(t, raw, `"settings":{}`)
		assert.NotNil(t, status.Clients, "clients are always reported")
		assert.Empty(t, status.Clients)
		assert.Contains(t, raw, `"clients":[]`)
	}

	building, raw := requestStatus(t, s.socketPath)
	require.Equal(t, StatusBuilding, building.State)
	assertReportedEmpty(building, raw)

	s.releaseBuild()
	ready, raw := awaitStatus(t, s.socketPath, "the shared server never reported itself ready", func(status StatusLine) bool {
		return status.State == StatusReady
	})
	assertReportedEmpty(ready, raw)
}

func TestRun_StatusReportsTheWebUIOnlyOnceABrowseStartedIt(t *testing.T) {
	settings := map[string]any{"uri_scheme": "acdc"}
	s := startReadyStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, func(cfg *Config) {
		cfg.Status = StatusInfo{Settings: settings}
	})

	before, _ := requestStatus(t, s.socketPath)
	assert.Empty(t, before.UIURL, "a status request must not start the Web UI")
	assert.Equal(t, map[string]any{"uri_scheme": "acdc"}, before.Settings, "ui.max_results is reported only while the Web UI is running")
	assert.Empty(t, s.ui.builtWith(), "a status request must not start the Web UI")

	line, _ := browse(t, s.socketPath, 7)
	browseReady, err := DecodeBrowseReadyLine(line)
	require.NoError(t, err)
	_, _ = browse(t, s.socketPath, 99)

	after, raw := requestStatus(t, s.socketPath)
	assert.Equal(t, browseReady.UIURL, after.UIURL)
	assert.Equal(t, map[string]any{"uri_scheme": "acdc", "ui.max_results": float64(7)}, after.Settings, "ui.max_results is what the Web UI was started with")
	assert.Contains(t, raw, `"ui.max_results":7`, "ui.max_results is a JSON number")
	assert.Equal(t, map[string]any{"uri_scheme": "acdc"}, settings, "the reported settings are a copy of the configured ones")
}

func TestRun_StatusReportsWhetherAViewerIsLive(t *testing.T) {
	s := startReadyStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, nil)
	line, _ := browse(t, s.socketPath, 7)
	browseReady, err := DecodeBrowseReadyLine(line)
	require.NoError(t, err)

	before, _ := requestStatus(t, s.socketPath)
	require.NotNil(t, before.ViewersLive, "the server always knows whether a viewer is live")
	assert.False(t, *before.ViewersLive)

	getBody(t, strings.TrimSuffix(browseReady.UIURL, "/ui/")+"/beat?viewer=v1")

	after, _ := requestStatus(t, s.socketPath)
	require.NotNil(t, after.ViewersLive)
	assert.True(t, *after.ViewersLive)
}

func TestRun_StatusListsEachAttachedSessionAsAClient(t *testing.T) {
	before := time.Now()
	s := startReadyStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, nil)

	firstConn, _, firstReady := s.attachSession(t)
	one, _ := awaitStatus(t, s.socketPath, "an attached session must be listed as a client", clientCount(1))
	first := one.Clients[0]
	assert.Equal(t, firstReady.Session, first.SessionID, "session_id is the id of the ready line")
	assert.Equal(t, wantPeerPID(), first.ProxyPID, "proxy_pid is the PID of the process that dialed")
	assert.Empty(t, first.HostName, "the MCP host is unknown before it initializes")
	assert.Empty(t, first.HostVersion)
	require.NotNil(t, first.AttachedAt)
	assert.False(t, first.AttachedAt.Before(before.Truncate(time.Second)))
	assert.False(t, first.AttachedAt.After(time.Now()))

	secondConn, secondReader, secondReady := s.attachSession(t)
	two, _ := awaitStatus(t, s.socketPath, "every attached session must be listed as a client", clientCount(2))
	assert.Equal(t, []string{firstReady.Session, secondReady.Session}, []string{two.Clients[0].SessionID, two.Clients[1].SessionID}, "clients are sorted by attach time")

	writeAttachTestLine(t, secondConn, attachTestInitialize)
	require.Contains(t, string(readAttachTestLine(t, secondReader)), `"id":1`)
	initialized, _ := awaitStatus(t, s.socketPath, "an initialized session must report its MCP host", func(status StatusLine) bool {
		return len(status.Clients) == 2 && status.Clients[1].HostName != ""
	})
	assert.Equal(t, "attach-test", initialized.Clients[1].HostName)
	assert.Equal(t, "1.0.0", initialized.Clients[1].HostVersion)
	assert.Equal(t, secondReady.Session, initialized.Clients[1].SessionID)
	assert.Empty(t, initialized.Clients[0].HostName, "the MCP host of one session must not leak into another")
	assert.Equal(t, firstReady.Session, initialized.Clients[0].SessionID)

	require.NoError(t, firstConn.Close())
	remaining, _ := awaitStatus(t, s.socketPath, "a detached session must disappear from the clients", clientCount(1))
	assert.Equal(t, secondReady.Session, remaining.Clients[0].SessionID)
	assert.Equal(t, "attach-test", remaining.Clients[0].HostName)

	require.NoError(t, secondConn.Close())
	none, raw := awaitStatus(t, s.socketPath, "a detached session must disappear from the clients", clientCount(0))
	assert.NotNil(t, none.Clients)
	assert.Contains(t, raw, `"clients":[]`)
}

func TestRun_ASessionStillWaitingForItsReadyLineIsNotAClient(t *testing.T) {
	s := startStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, nil)
	_, sessionReader := dialAcceptorTestSocket(t, s.socketPath)

	building, _ := requestStatus(t, s.socketPath)

	require.Equal(t, StatusBuilding, building.State)
	assert.NotNil(t, building.Clients)
	assert.Empty(t, building.Clients, "only a session that received its ready line is a client")

	s.releaseBuild()
	ready, err := DecodeReadyLine(readAttachTestLine(t, sessionReader))
	require.NoError(t, err)
	attached, _ := awaitStatus(t, s.socketPath, "the session must be listed once it got its ready line", clientCount(1))
	assert.Equal(t, ready.Session, attached.Clients[0].SessionID)
}

func TestRun_AStatusRequestIsNotAnAttachedSession(t *testing.T) {
	s := startReadyStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, nil)

	for range 3 {
		status, raw := requestStatus(t, s.socketPath)
		assert.Empty(t, status.Clients, "a status request is not a client")
		assert.NotContains(t, raw, `"session"`, "a status request gets no session id")
	}

	s.cancel()
	require.NoError(t, s.wait(t))
	assert.NotContains(t, s.readLog(t), "Session attached")
}

// A server that is probed again and again must still linger out: were a
// status request to hold or restart the linger, Run would not return while
// the requests keep coming.
func TestRun_RepeatedStatusRequestsDoNotKeepTheServerFromLingeringOut(t *testing.T) {
	s := startStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, func(cfg *Config) {
		cfg.Linger = config.MinSharedServerLinger
	})
	s.releaseBuild()
	answered := 0
	deadline := time.After(serveTestDeadline)

	for {
		select {
		case <-s.finished:
			require.NoError(t, s.err, "a linger exit is a normal return")
			assert.Positive(t, answered, "the server must have answered status requests while it lingered")
			assert.Contains(t, s.readLog(t), "Shared server linger expired with no session attached")
			return
		case <-deadline:
			t.Fatal("status requests must not keep the shared server alive")
		case <-time.After(config.MinSharedServerLinger / 10):
		}
		// The request may race the shutdown, so its errors are ignored.
		if _, _, err := requestStatusOnce(s.socketPath); err == nil {
			answered++
		}
	}
}

func TestRun_AStatusRequestLogsNothingAtInfoOrAbove(t *testing.T) {
	s := startReadyStatusTestServer(t, filepath.Join(shortTempDir(t), "ep"), testIdentity, nil)
	logged := s.readLog(t)

	for range 5 {
		requestStatus(t, s.socketPath)
	}

	// Run closes the log before it returns, so nothing can be written later.
	s.cancel()
	require.NoError(t, s.wait(t))
	final := s.readLog(t)
	require.True(t, strings.HasPrefix(final, logged))
	added := strings.Split(strings.TrimSuffix(strings.TrimPrefix(final, logged), "\n"), "\n")
	require.Len(t, added, 1, "status requests must add no log entry, got: %q", added)
	assert.Contains(t, added[0], `msg="Shared server stopped"`)
}

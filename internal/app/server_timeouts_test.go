package app

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testHeaderTimeout = 200 * time.Millisecond
	testIdleTimeout   = 200 * time.Millisecond
)

func newTimeoutTestSSEServer(t *testing.T, opts ...SSEOption) *http.Server {
	t.Helper()
	settings := &config.Settings{
		Host: "127.0.0.1",
		Port: 0,
		Auth: config.AuthSettings{Type: config.AuthTypeNone},
	}
	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0"}, nil)
	srv, err := NewSSEServer(slog.New(slog.DiscardHandler), mcpSrv, settings, opts...)
	require.NoError(t, err)
	return srv
}

// serveOnLoopback serves srv on an ephemeral loopback port and returns its
// address.
func serveOnLoopback(t *testing.T, srv *http.Server) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })
	return listener.Addr().String()
}

func TestNewSSEServer_SetsHeaderAndIdleTimeouts(t *testing.T) {
	srv := newTimeoutTestSSEServer(t)

	assert.Positive(t, srv.ReadHeaderTimeout, "ReadHeaderTimeout must bound slow header senders")
	assert.Positive(t, srv.IdleTimeout, "IdleTimeout must bound idle keep-alive connections")
}

func TestNewSSEServer_LeavesWriteTimeoutUnsetForStreams(t *testing.T) {
	srv := newTimeoutTestSSEServer(t)

	assert.Zero(t, srv.WriteTimeout, "a WriteTimeout would cut long-lived /sse streams")
	assert.Zero(t, srv.ReadTimeout, "a ReadTimeout would cut long-lived /sse streams")
}

func TestNewSSEServer_IncompleteHeaderIsDisconnected(t *testing.T) {
	srv := newTimeoutTestSSEServer(t, withHTTPTimeouts(testHeaderTimeout, testIdleTimeout))
	addr := serveOnLoopback(t, srv)

	conn, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, err = io.WriteString(conn, "GET /health HTTP/1.1\r\nHost: test\r\n")
	require.NoError(t, err)

	// Far longer than the injected header timeout; a server without one
	// keeps the connection open and the read times out instead.
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*time.Second)))
	_, err = io.ReadAll(conn)
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatalf("connection with an incomplete header was still open after 3s; header timeout %v not enforced", testHeaderTimeout)
	}
}

func TestNewSSEServer_LongLivedStreamOutlivesTimeouts(t *testing.T) {
	srv := newTimeoutTestSSEServer(t, withHTTPTimeouts(testHeaderTimeout, testIdleTimeout))
	addr := serveOnLoopback(t, srv)

	conn, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, err = io.WriteString(conn, "GET /sse HTTP/1.1\r\nHost: "+addr+"\r\nAccept: text/event-stream\r\n\r\n")
	require.NoError(t, err)

	reader := bufio.NewReader(conn)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	status, err := reader.ReadString('\n')
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(status, "HTTP/1.1 200"), "unexpected status line %q", status)
	readUntil(t, reader, "event: endpoint")

	// Stay quiet well past both injected timeouts; the stream must remain
	// open, so the next read hits the client deadline rather than EOF.
	time.Sleep(5 * testIdleTimeout)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(200*time.Millisecond)))
	for {
		_, err = reader.ReadString('\n')
		if err != nil {
			break
		}
	}
	var netErr net.Error
	require.Truef(t, errors.As(err, &netErr) && netErr.Timeout(), "stream closed by the server: %v", err)
}

func readUntil(t *testing.T, reader *bufio.Reader, prefix string) {
	t.Helper()
	for {
		line, err := reader.ReadString('\n')
		require.NoError(t, err)
		if strings.HasPrefix(line, prefix) {
			return
		}
	}
}

func TestStartForegroundUI_SetsHeaderAndIdleTimeouts(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ui := startForegroundUI(http.NotFoundHandler(), listener)
	t.Cleanup(func() { _ = ui.server.Close() })

	assert.Positive(t, ui.server.ReadHeaderTimeout)
	assert.Positive(t, ui.server.IdleTimeout, "IdleTimeout must bound idle keep-alive connections")
}

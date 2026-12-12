//go:build unix

package sharedserver

import (
	"context"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/endpoint"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// startDebugLoggedAcceptor serves an acceptor whose log records every level,
// unlike the Info level of the other hello test acceptors.
func startDebugLoggedAcceptor(t *testing.T) (string, *syncLogBuffer) {
	t.Helper()
	listener, socketPath := bindTestEndpoint(t)
	ep, err := endpoint.OpenEndpoint(filepath.Dir(socketPath))
	require.NoError(t, err)
	logs := &syncLogBuffer{}
	handler := slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})
	ctx, cancel := context.WithCancel(context.Background())
	acceptor := newSessionAcceptor(ctx, slog.New(newSessionHandler(handler)), listener, ep, testIdentity, time.Hour)
	acceptor.helloTimeout = serveTestDeadline
	acceptor.start()
	done := serveHelloTestAcceptor(acceptor)
	t.Cleanup(func() {
		cancel()
		awaitServeResult(t, done, serveTestDeadline, "acceptor did not stop")
	})
	return socketPath, logs
}

// awaitConnectionClosed reads until the server closes the connection, which
// must happen without the server sending anything.
func awaitConnectionClosed(t *testing.T, conn net.Conn) {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(serveTestDeadline)))
	received, _ := io.ReadAll(conn)
	assert.Empty(t, received, "a refused connection must not get a reply")
}

// A probe that only reads the peer PID of a server, and a peer that goes away
// before its hello, close without sending a byte; neither is worth a warning.
func TestSessionAcceptor_AConnectionClosedBeforeAnyHelloByteIsLoggedAtDebugNotWarn(t *testing.T) {
	tests := []struct {
		name  string
		close func(t *testing.T, conn *net.UnixConn)
	}{
		{name: "closed", close: func(t *testing.T, conn *net.UnixConn) { require.NoError(t, conn.Close()) }},
		{name: "write side closed", close: func(t *testing.T, conn *net.UnixConn) {
			require.NoError(t, conn.CloseWrite())
			awaitConnectionClosed(t, conn)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			socketPath, logs := startDebugLoggedAcceptor(t)
			conn, _ := dialRawAcceptorTestSocket(t, socketPath)

			tt.close(t, conn.(*net.UnixConn))

			require.Eventually(t, func() bool { return strings.Contains(logs.String(), "level=DEBUG") }, serveTestDeadline, 10*time.Millisecond,
				"a connection closed before any hello byte must be logged at Debug")
			assert.NotContains(t, logs.String(), "level=WARN")
			assert.NotContains(t, logs.String(), "level=ERROR")
			assert.NotContains(t, logs.String(), "level=INFO")
		})
	}
}

func TestSessionAcceptor_AConnectionClosedBeforeAnyHelloByteLeavesAnInfoLogEmpty(t *testing.T) {
	h := startHelloAcceptor(t, serveTestDeadline)
	silent, _ := dialRawAcceptorTestSocket(t, h.socketPath)
	require.NoError(t, silent.(*net.UnixConn).CloseWrite())
	awaitConnectionClosed(t, silent)

	// The refusal of a later malformed hello marks the point by which the
	// first connection has been handled.
	malformed, reader := dialRawAcceptorTestSocket(t, h.socketPath)
	_, err := io.WriteString(malformed, "not a hello\n")
	require.NoError(t, err)
	h.awaitRefusal(t, reader)

	assert.Equal(t, 1, strings.Count(h.logs.String(), "\n"), "only the malformed hello may be logged, got:\n%s", h.logs.String())
	assert.Equal(t, 1, strings.Count(h.logs.String(), refusedHelloLog))
}

func TestSessionAcceptor_AHelloCutShortAfterItsFirstByteStillWarns(t *testing.T) {
	tests := []struct {
		name   string
		sent   string
		reason string
	}{
		{name: "one byte", sent: "{", reason: "EOF"},
		{name: "partial status hello", sent: `{"hello":"sta`, reason: "EOF"},
		{name: "complete hello without its newline", sent: `{"hello":"status"}`, reason: "EOF"},
		{name: "empty line", sent: "\n", reason: "failed to decode hello line"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			socketPath, logs := startDebugLoggedAcceptor(t)
			conn, _ := dialRawAcceptorTestSocket(t, socketPath)

			_, err := io.WriteString(conn, tt.sent)
			require.NoError(t, err)
			require.NoError(t, conn.(*net.UnixConn).CloseWrite())
			awaitConnectionClosed(t, conn)

			require.Eventually(t, func() bool { return strings.Contains(logs.String(), refusedHelloLog) }, serveTestDeadline, 10*time.Millisecond)
			var refusal string
			for _, line := range strings.Split(logs.String(), "\n") {
				if strings.Contains(line, refusedHelloLog) {
					refusal = line
				}
			}
			assert.Contains(t, refusal, "level=WARN")
			assert.Contains(t, refusal, tt.reason)
		})
	}
}

package app

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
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

const listeningMessage = "Server listening (HTTP)"

func TestNewSSEServer_ListenAddressFromHost(t *testing.T) {
	tests := []struct {
		host     string
		wantAddr string
	}{
		{host: "127.0.0.1", wantAddr: "127.0.0.1:8080"},
		{host: "localhost", wantAddr: "localhost:8080"},
		{host: "0.0.0.0", wantAddr: "0.0.0.0:8080"},
		{host: "::1", wantAddr: "[::1]:8080"},
		{host: "[::1]", wantAddr: "[::1]:8080"},
		{host: "::", wantAddr: "[::]:8080"},
		{host: "[::]", wantAddr: "[::]:8080"},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			settings := &config.Settings{Host: tt.host, Port: 8080, Auth: config.AuthSettings{Type: config.AuthTypeNone}}
			mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0"}, nil)

			srv, err := NewSSEServer(slog.New(slog.DiscardHandler), mcpSrv, settings)

			require.NoError(t, err)
			assert.Equal(t, tt.wantAddr, srv.Addr)
		})
	}
}

// requireIPv6Loopback skips the test when the host cannot bind the IPv6
// loopback address.
func requireIPv6Loopback(t *testing.T) {
	t.Helper()
	l, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	require.NoError(t, l.Close())
}

// startSSEOnHost starts the SSE server on an ephemeral port with host as
// settings.Host and returns the base URL of the address it reports binding.
func startSSEOnHost(t *testing.T, host string) string {
	t.Helper()
	logs := &lockedBuffer{}
	settings := &config.Settings{Host: host, Port: 0, Auth: config.AuthSettings{Type: config.AuthTypeNone}}
	ctx, cancel := context.WithCancel(context.Background())
	served := startSSEForTest(ctx, slog.New(slog.NewJSONHandler(logs, nil)), settings)
	// The result is delivered twice so cleanup can still await it after a
	// readiness failure has consumed it.
	done := make(chan error, 2)
	go func() {
		err := <-served
		done <- err
		done <- err
	}()
	t.Cleanup(func() {
		cancel()
		_ = awaitSSEReturn(t, done, promptShutdown)
	})
	addr, _ := awaitListeningRecord(t, logs, done)["addr"].(string)
	base := "http://" + addr
	awaitHealthyAt(t, base, done)
	return base
}

func awaitHealthyAt(t *testing.T, base string, done <-chan error) {
	t.Helper()
	client := sseTestClient(t)
	client.Timeout = time.Second
	deadline := time.Now().Add(readyTimeout)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			require.FailNowf(t, "server returned before it was ready", "error: %v", err)
		default:
		}
		resp, err := client.Get(base + healthPath)
		if err == nil {
			_ = resp.Body.Close()
			require.Equal(t, http.StatusOK, resp.StatusCode)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.FailNow(t, "server did not become healthy", "base %s", base)
}

func TestStartSSEServer_ServesHealthOnHostForms(t *testing.T) {
	tests := []struct {
		host string
		ipv6 bool
	}{
		{host: "127.0.0.1"},
		{host: "localhost"},
		{host: "::1", ipv6: true},
		{host: "[::1]", ipv6: true},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			if tt.ipv6 {
				requireIPv6Loopback(t)
			}

			startSSEOnHost(t, tt.host)
		})
	}
}

// sseStatusWithHost opens /sse with its Host header replaced by host and
// returns the response status without reading the stream.
func sseStatusWithHost(t *testing.T, base, host string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), readyTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/sse", nil)
	require.NoError(t, err)
	req.Host = host
	resp, err := sseTestClient(t).Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestStartSSEServer_IPv6LoopbackHostFormsApplyLoopbackHostCheck(t *testing.T) {
	for _, host := range []string{"::1", "[::1]"} {
		t.Run(host, func(t *testing.T) {
			requireIPv6Loopback(t)
			base := startSSEOnHost(t, host)
			_, port, err := net.SplitHostPort(strings.TrimPrefix(base, "http://"))
			require.NoError(t, err)

			assert.Equal(t, http.StatusOK, sseStatusWithHost(t, base, "[::1]:"+port), "loopback Host")
			assert.Equal(t, http.StatusForbidden, sseStatusWithHost(t, base, "example.com"), "non-loopback Host")
		})
	}
}

// parseListeningRecords returns the JSON log records whose msg is the
// listening message.
func parseListeningRecords(logs string) ([]map[string]any, error) {
	var records []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(logs))
	for scanner.Scan() {
		var record map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			return nil, fmt.Errorf("log line %q: %w", scanner.Text(), err)
		}
		if record["msg"] == listeningMessage {
			records = append(records, record)
		}
	}
	return records, scanner.Err()
}

func listeningRecords(t *testing.T, logs string) []map[string]any {
	t.Helper()
	records, err := parseListeningRecords(logs)
	require.NoError(t, err)
	return records
}

// awaitListeningRecord polls logs on the test goroutine until the first
// listening record appears, failing if done delivers first. A nil done never
// fires.
func awaitListeningRecord(t *testing.T, logs *lockedBuffer, done <-chan error) map[string]any {
	t.Helper()
	deadline := time.Now().Add(readyTimeout)
	for time.Now().Before(deadline) {
		if records := listeningRecords(t, logs.String()); len(records) > 0 {
			return records[0]
		}
		select {
		case err := <-done:
			require.FailNowf(t, "server returned before logging that it listens", "error: %v\nlogs:\n%s", err, logs.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
	require.FailNowf(t, "no listening record", "logs:\n%s", logs.String())
	return nil
}

func TestStartSSEServer_DoesNotLogListeningWhenBindFails(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = occupied.Close() })
	occupiedPort := occupied.Addr().(*net.TCPAddr).Port

	tests := []struct {
		name string
		host string
		port int
	}{
		{name: "port in use", host: "127.0.0.1", port: occupiedPort},
		{name: "invalid address", host: "127.0.0.1", port: 70000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := &lockedBuffer{}
			logger := slog.New(slog.NewJSONHandler(logs, nil))
			settings := &config.Settings{Host: tt.host, Port: tt.port, Auth: config.AuthSettings{Type: config.AuthTypeNone}}
			mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0"}, nil)

			err := StartSSEServer(context.Background(), logger, mcpSrv, settings)

			require.ErrorContains(t, err, "failed to listen")
			assert.Empty(t, listeningRecords(t, logs.String()), "logs:\n%s", logs.String())
		})
	}
}

func TestStartSSEServer_LogsListeningOnceWithBoundAddress(t *testing.T) {
	logs := &lockedBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	settings := &config.Settings{
		Host: "127.0.0.1",
		Port: 0,
		Auth: config.AuthSettings{Type: config.AuthTypeAPIKey, APIKeys: []string{"k"}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := startSSEForTest(ctx, logger, settings)
	t.Cleanup(func() {
		cancel()
		_ = awaitSSEReturn(t, done, promptShutdown)
	})

	record := awaitListeningRecord(t, logs, nil)

	addr, _ := record["addr"].(string)
	host, port, err := net.SplitHostPort(addr)
	require.NoError(t, err, "addr %q", addr)
	assert.Equal(t, "127.0.0.1", host)
	require.NotEqual(t, "0", port, "addr must be the bound address, got %q", addr)
	assert.Equal(t, string(config.AuthTypeAPIKey), record["auth_type"])
	awaitHealthyAt(t, "http://"+addr, done)
	assert.Len(t, listeningRecords(t, logs.String()), 1, "listening must be logged once")
}

func TestStartSSEServer_LogsUnspecifiedBoundAddressForWildcardHost(t *testing.T) {
	logs := &lockedBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	settings := &config.Settings{Host: "0.0.0.0", Port: 0, Auth: config.AuthSettings{Type: config.AuthTypeNone}}
	ctx, cancel := context.WithCancel(context.Background())
	done := startSSEForTest(ctx, logger, settings)
	t.Cleanup(func() {
		cancel()
		_ = awaitSSEReturn(t, done, promptShutdown)
	})

	record := awaitListeningRecord(t, logs, nil)

	addr, _ := record["addr"].(string)
	host, port, err := net.SplitHostPort(addr)
	require.NoError(t, err, "addr %q", addr)
	// Go binds 0.0.0.0 dual-stack where IPv6 is available, so the bound
	// address reads [::]:port there and 0.0.0.0:port elsewhere.
	ip := net.ParseIP(host)
	require.NotNil(t, ip, "addr %q", addr)
	assert.True(t, ip.IsUnspecified(), "addr %q must have an unspecified host", addr)
	assert.NotEqual(t, "0", port, "addr must be the bound address, got %q", addr)
}

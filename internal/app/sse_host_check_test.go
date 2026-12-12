package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	sseHostCheckEvilHost = "evil.example"
	// hostguardForbiddenBody is what http.Error writes for hostguard's 403.
	hostguardForbiddenBody = "Forbidden\n"
	sseInitializeRequest   = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"host-check-test","version":"1.0"}}}`
)

// sseHostCheckListener is an SSE bind address and the loopback address the
// test dials it through.
type sseHostCheckListener struct {
	name string
	bind string
	dial string
	ipv6 bool
}

var (
	sseHostCheckWildcardListeners = []sseHostCheckListener{
		{name: "IPv4", bind: "0.0.0.0", dial: "127.0.0.1"},
		{name: "IPv6", bind: "::", dial: "::1", ipv6: true},
	}
	sseHostCheckLoopbackListeners = []sseHostCheckListener{
		{name: "IPv4", bind: "127.0.0.1", dial: "127.0.0.1"},
		{name: "IPv6", bind: "::1", dial: "::1", ipv6: true},
	}
)

// sdkForbiddenBody is what the go-sdk SSE handler's DNS-rebinding guard writes
// for a loopback connection whose Host is not loopback.
func sdkForbiddenBody(host string) string {
	return fmt.Sprintf("Forbidden: invalid Host header %q\n", host)
}

// startSSEOnBind serves NewSSEServer through ServeSSEServer on bind with an
// ephemeral port and returns the base URL that reaches it via l.dial.
func startSSEOnBind(t *testing.T, l sseHostCheckListener) string {
	t.Helper()
	if l.ipv6 {
		requireIPv6Loopback(t)
	}
	port := reservePortOn(t, l.bind)
	settings := &config.Settings{Host: l.bind, Port: port, Auth: config.AuthSettings{Type: config.AuthTypeNone}}
	logger := slog.New(slog.DiscardHandler)
	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0"}, nil)
	srv, err := NewSSEServer(logger, mcpSrv, settings)
	require.NoError(t, err)
	// Bracket IPv6 binds independently of how NewSSEServer formats Addr.
	srv.Addr = net.JoinHostPort(l.bind, strconv.Itoa(port))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ServeSSEServer(ctx, logger, srv) }()
	t.Cleanup(func() {
		cancel()
		_ = awaitSSEReturn(t, done, promptShutdown)
	})
	base := "http://" + net.JoinHostPort(l.dial, strconv.Itoa(port))
	awaitHealthyAt(t, base, done)
	return base
}

func reservePortOn(t *testing.T, bind string) int {
	t.Helper()
	l, err := net.Listen("tcp", net.JoinHostPort(bind, "0"))
	require.NoError(t, err)
	port := l.Addr().(*net.TCPAddr).Port
	require.NoError(t, l.Close())
	return port
}

type sseHostCheckResponse struct {
	status      int
	contentType string
	// body is the full body of a non-stream response.
	body string
	// endpoint is the message endpoint from the first SSE event of a 200
	// stream.
	endpoint string
}

// getSSEWithHost sends GET /sse with Host host. For a 200 stream it reads only
// the endpoint event and then closes the stream.
func getSSEWithHost(t *testing.T, base, host string) sseHostCheckResponse {
	t.Helper()
	got, closeStream := openSSEHostStream(t, base, host)
	closeStream()
	return got
}

// openSSEHostStream sends GET /sse with Host host. For a 200 stream it reads
// the endpoint event and leaves the stream open until closeStream is called;
// otherwise it reads the whole body.
func openSSEHostStream(t *testing.T, base, host string) (got sseHostCheckResponse, closeStream func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), readyTimeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/sse", nil)
	require.NoError(t, err)
	req.Host = host
	resp, err := sseTestClient(t).Do(req)
	if err != nil {
		cancel()
		require.NoError(t, err)
	}
	closeStream = func() {
		_ = resp.Body.Close()
		cancel()
	}
	got = sseHostCheckResponse{status: resp.StatusCode, contentType: resp.Header.Get("Content-Type")}
	if resp.StatusCode != http.StatusOK {
		defer closeStream()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		got.body = string(body)
		return got, func() {}
	}
	t.Cleanup(closeStream)
	got.endpoint = readSSEEndpoint(t, resp.Body)
	return got, closeStream
}

func readSSEEndpoint(t *testing.T, body io.Reader) string {
	t.Helper()
	scanner := bufio.NewScanner(body)
	inEndpoint := false
	for scanner.Scan() {
		line := scanner.Text()
		if line == "event: endpoint" {
			inEndpoint = true
			continue
		}
		if data, ok := strings.CutPrefix(line, "data: "); ok && inEndpoint {
			return data
		}
	}
	require.FailNow(t, "SSE stream ended without an endpoint event", "scan error: %v", scanner.Err())
	return ""
}

// openSSESession returns the message endpoint of a session opened with a
// loopback Host. The stream stays open until the test ends because the SDK
// deletes the session when its stream closes.
func openSSESession(t *testing.T, base string) string {
	t.Helper()
	got, _ := openSSEHostStream(t, base, strings.TrimPrefix(base, "http://"))
	require.Equal(t, http.StatusOK, got.status, "opening a session with a loopback Host: %s", got.body)
	require.NotEmpty(t, got.endpoint)
	return got.endpoint
}

// postMessageWithHost POSTs an initialize request to endpoint with Host host.
func postMessageWithHost(t *testing.T, base, endpoint, host string) sseHostCheckResponse {
	t.Helper()
	target := endpoint
	if !strings.HasPrefix(target, "http") {
		target = base + endpoint
	}
	ctx, cancel := context.WithTimeout(context.Background(), readyTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(sseInitializeRequest))
	require.NoError(t, err)
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	resp, err := sseTestClient(t).Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return sseHostCheckResponse{status: resp.StatusCode, contentType: resp.Header.Get("Content-Type"), body: string(body)}
}

func requireHostguardForbidden(t *testing.T, got sseHostCheckResponse) {
	t.Helper()
	assert.Equal(t, http.StatusForbidden, got.status)
	assert.Equal(t, "text/plain; charset=utf-8", got.contentType)
	assert.Equal(t, hostguardForbiddenBody, got.body)
}

func requireSDKForbidden(t *testing.T, got sseHostCheckResponse, host string) {
	t.Helper()
	assert.Equal(t, http.StatusForbidden, got.status)
	assert.Equal(t, "text/plain; charset=utf-8", got.contentType)
	assert.Equal(t, sdkForbiddenBody(host), got.body)
}

// getHealthWithHost sends GET /health with Host host and returns the status
// and body.
func getHealthWithHost(t *testing.T, base, host string) sseHostCheckResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), readyTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+healthPath, nil)
	require.NoError(t, err)
	req.Host = host
	resp, err := sseTestClient(t).Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return sseHostCheckResponse{status: resp.StatusCode, contentType: resp.Header.Get("Content-Type"), body: string(body)}
}

func TestServeSSEServer_WildcardListenerRejectsNonLoopbackHostOnStreamOverLoopback(t *testing.T) {
	for _, l := range sseHostCheckWildcardListeners {
		t.Run(l.name, func(t *testing.T) {
			base := startSSEOnBind(t, l)

			requireSDKForbidden(t, getSSEWithHost(t, base, sseHostCheckEvilHost), sseHostCheckEvilHost)
		})
	}
}

func TestServeSSEServer_WildcardListenerRejectsNonLoopbackHostOnMessageOverLoopback(t *testing.T) {
	for _, l := range sseHostCheckWildcardListeners {
		t.Run(l.name, func(t *testing.T) {
			base := startSSEOnBind(t, l)
			endpoint := openSSESession(t, base)

			requireSDKForbidden(t, postMessageWithHost(t, base, endpoint, sseHostCheckEvilHost), sseHostCheckEvilHost)
		})
	}
}

func TestServeSSEServer_WildcardListenerOpensStreamForLoopbackHost(t *testing.T) {
	for _, l := range sseHostCheckWildcardListeners {
		t.Run(l.name, func(t *testing.T) {
			base := startSSEOnBind(t, l)

			got := getSSEWithHost(t, base, strings.TrimPrefix(base, "http://"))

			require.Equal(t, http.StatusOK, got.status, "body: %q", got.body)
			assert.Equal(t, "text/event-stream", got.contentType)
			assert.NotEmpty(t, got.endpoint)
		})
	}
}

func TestServeSSEServer_WildcardListenerHealthIgnoresNonLoopbackHost(t *testing.T) {
	for _, l := range sseHostCheckWildcardListeners {
		t.Run(l.name, func(t *testing.T) {
			base := startSSEOnBind(t, l)

			got := getHealthWithHost(t, base, sseHostCheckEvilHost)

			assert.Equal(t, http.StatusOK, got.status)
			assert.Equal(t, "ok", got.body)
		})
	}
}

func TestServeSSEServer_LoopbackListenerRejectsNonLoopbackHostOnStream(t *testing.T) {
	for _, l := range sseHostCheckLoopbackListeners {
		t.Run(l.name, func(t *testing.T) {
			base := startSSEOnBind(t, l)

			requireHostguardForbidden(t, getSSEWithHost(t, base, sseHostCheckEvilHost))
		})
	}
}

func TestServeSSEServer_LoopbackListenerRejectsNonLoopbackHostOnMessage(t *testing.T) {
	for _, l := range sseHostCheckLoopbackListeners {
		t.Run(l.name, func(t *testing.T) {
			base := startSSEOnBind(t, l)
			endpoint := openSSESession(t, base)

			requireHostguardForbidden(t, postMessageWithHost(t, base, endpoint, sseHostCheckEvilHost))
		})
	}
}

func TestServeSSEServer_LoopbackListenerHealthIgnoresNonLoopbackHost(t *testing.T) {
	for _, l := range sseHostCheckLoopbackListeners {
		t.Run(l.name, func(t *testing.T) {
			base := startSSEOnBind(t, l)

			got := getHealthWithHost(t, base, sseHostCheckEvilHost)

			assert.Equal(t, http.StatusOK, got.status)
			assert.Equal(t, "ok", got.body)
		})
	}
}

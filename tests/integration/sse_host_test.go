package integration

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/app"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ipv6LoopbackPort returns a port that was free on [::1], skipping the test
// when the host cannot bind the IPv6 loopback address.
func ipv6LoopbackPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	require.NoError(t, l.Close())
	return port
}

func statusWithHost(t *testing.T, url, host string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	require.NoError(t, err)
	if host != "" {
		req.Host = host
	}
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	resp, err := (&http.Client{Transport: transport}).Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestSSEServer_IPv6LoopbackHostForms(t *testing.T) {
	for _, host := range []string{"::1", "[::1]"} {
		t.Run(host, func(t *testing.T) {
			port := ipv6LoopbackPort(t)
			base := "http://" + net.JoinHostPort("::1", strconv.Itoa(port))

			testkit.StartSSE(t, nil, &testkit.FlagOptions{Host: host, Port: port})

			assert.Equal(t, http.StatusOK, statusWithHost(t, base+"/health", ""), "/health")
			assert.Equal(t, http.StatusOK, statusWithHost(t, base+"/sse", "[::1]:"+strconv.Itoa(port)), "/sse with loopback Host")
			assert.Equal(t, http.StatusForbidden, statusWithHost(t, base+"/sse", "example.com"), "/sse with non-loopback Host")
		})
	}
}

func TestSSEServer_IPv4AndHostnameHosts(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "localhost"} {
		t.Run(host, func(t *testing.T) {
			baseURL, _ := testkit.StartSSE(t, nil, &testkit.FlagOptions{Host: host})

			assert.Equal(t, http.StatusOK, statusWithHost(t, baseURL+"/health", ""))
		})
	}
}

func TestSSEServer_BindFailureExitsWithoutListeningRecord(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = occupied.Close() })
	port := occupied.Addr().(*net.TCPAddr).Port
	flags := testkit.NewTestFlags(t, testkit.CreateTestContentDir(t, nil), &testkit.FlagOptions{Host: "127.0.0.1", Port: port})
	var stderr bytes.Buffer
	params := app.DefaultRunParams()
	params.Stderr = &stderr
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err = app.RunWithDeps(ctx, params, flags, identity.Binary{Version: "test"})

	require.ErrorContains(t, err, "failed to listen")
	require.Contains(t, stderr.String(), "Starting MCP Acdc server", "the log must be captured")
	assert.NotContains(t, stderr.String(), "Server listening (HTTP)")
}

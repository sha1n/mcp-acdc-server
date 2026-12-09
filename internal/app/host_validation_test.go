//go:build unix

package app

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var hostValidationUIPaths = []string{"/ui/", "/api/v1/config"}

// nonLoopbackHosts are Host headers a DNS-rebound page would send to a
// loopback listener.
func nonLoopbackHosts(port string) []string {
	return []string{
		"attacker.example",
		"attacker.example:" + port,
		"192.168.1.10:" + port,
		"localhost.attacker.example:" + port,
	}
}

func loopbackHosts(port string) []string {
	return []string{
		"localhost",
		"localhost:" + port,
		"127.0.0.1:" + port,
		"127.0.0.2:" + port,
		"[::1]",
		"[::1]:" + port,
	}
}

// getWithHost sends a GET to target with its Host header replaced by host and
// returns the status and body.
func getWithHost(t *testing.T, target, host string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, nil)
	require.NoError(t, err)
	req.Host = host
	client := &http.Client{Timeout: browseSessionTestWait}
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}

func requireUIRejectsNonLoopbackHosts(t *testing.T, base, port string) {
	t.Helper()
	for _, path := range hostValidationUIPaths {
		for _, host := range nonLoopbackHosts(port) {
			status, _ := getWithHost(t, base+path, host)
			assert.Equal(t, http.StatusForbidden, status, "%s with Host %q", path, host)
		}
	}
}

func requireUIServesLoopbackHosts(t *testing.T, base, port string) {
	t.Helper()
	for _, path := range hostValidationUIPaths {
		for _, host := range loopbackHosts(port) {
			status, _ := getWithHost(t, base+path, host)
			assert.Equal(t, http.StatusOK, status, "%s with Host %q", path, host)
		}
	}
}

func startLoopbackUISSEServer(t *testing.T) (base, port string) {
	t.Helper()
	settings := sseTestSettings(t)
	settings.UI.Enabled = true
	settings.UI.MaxResults = 7
	ctx, cancel := context.WithCancel(context.Background())
	done := startSSEForTest(ctx, slog.New(slog.DiscardHandler), settings, WithWebUI(stubUIBackend{}, stubUIDocuments{}))
	t.Cleanup(func() {
		cancel()
		_ = awaitSSEReturn(t, done, promptShutdown)
	})
	awaitSSEHealthy(t, settings, done)
	return sseURL(settings, ""), portOf(t, sseURL(settings, ""))
}

func portOf(t *testing.T, base string) string {
	t.Helper()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(base, "http://"))
	require.NoError(t, err)
	return port
}

func TestStartSSEServer_LoopbackListenerRejectsNonLoopbackHostOnUIRoutes(t *testing.T) {
	base, port := startLoopbackUISSEServer(t)

	requireUIRejectsNonLoopbackHosts(t, base, port)
}

func TestStartSSEServer_LoopbackListenerServesLoopbackHostOnUIRoutes(t *testing.T) {
	base, port := startLoopbackUISSEServer(t)

	requireUIServesLoopbackHosts(t, base, port)
}

func TestStartSSEServer_LoopbackListenerHealthIgnoresHost(t *testing.T) {
	base, port := startLoopbackUISSEServer(t)

	for _, host := range append(nonLoopbackHosts(port), loopbackHosts(port)...) {
		status, body := getWithHost(t, base+"/health", host)
		assert.Equal(t, http.StatusOK, status, "Host %q", host)
		assert.Equal(t, "ok", body, "Host %q", host)
	}
}

func startForegroundBrowseUI(t *testing.T) (base, port string) {
	t.Helper()
	cleanups := 0
	params := browseSessionTestParams(t, browseSessionTestSettings(t), &lockedBuffer{}, &cleanups)
	run := startBrowseSession(t, params, "--no-open")
	uiURL := strings.TrimSuffix(run.awaitURL(t), "\n")
	base = strings.TrimSuffix(uiURL, "/ui/")
	return base, portOf(t, base)
}

func TestRunBrowse_SessionModeUIRejectsNonLoopbackHost(t *testing.T) {
	base, port := startForegroundBrowseUI(t)

	requireUIRejectsNonLoopbackHosts(t, base, port)
}

func TestRunBrowse_SessionModeUIServesLoopbackHost(t *testing.T) {
	base, port := startForegroundBrowseUI(t)

	requireUIServesLoopbackHosts(t, base, port)
}

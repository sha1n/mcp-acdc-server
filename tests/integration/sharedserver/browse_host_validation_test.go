//go:build unix

package sharedserver

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"testing"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func statusWithHost(t *testing.T, target, host string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testkit.SharedServerDeadline)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	require.NoError(t, err)
	req.Host = host
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// browseUIBase cold-starts a shared server's Web UI and returns its origin
// and port.
func browseUIBase(t *testing.T) (base, port string) {
	t.Helper()
	h := testkit.NewSharedServerHarness(t)
	uiURL := requireBrowseURL(t, h.Browse(testkit.SharedLaunchArgs(newSessionProxyContentDir(t))...))
	parsed, err := url.Parse(uiURL)
	require.NoError(t, err)
	return parsed.Scheme + "://" + parsed.Host, parsed.Port()
}

func TestBrowse_WebUIRejectsNonLoopbackHost(t *testing.T) {
	base, port := browseUIBase(t)

	for _, path := range []string{"/ui/", "/api/v1/config"} {
		for _, host := range []string{"attacker.example", "attacker.example:" + port, "192.168.1.10:" + port} {
			assert.Equal(t, http.StatusForbidden, statusWithHost(t, base+path, host), "%s with Host %q", path, host)
		}
	}
}

func TestBrowse_WebUIServesLoopbackHost(t *testing.T) {
	base, port := browseUIBase(t)

	for _, path := range []string{"/ui/", "/api/v1/config"} {
		for _, host := range []string{"localhost", "localhost:" + port, "127.0.0.1:" + port, "[::1]:" + port} {
			assert.Equal(t, http.StatusOK, statusWithHost(t, base+path, host), "%s with Host %q", path, host)
		}
	}
}

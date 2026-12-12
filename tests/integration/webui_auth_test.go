package integration

import (
	"io"
	"net/http"
	"testing"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/require"
)

type webUIAuthCase struct {
	name      string
	authType  string
	flags     map[string]string
	authorize func(*http.Request)
}

func webUIAuthCases() []webUIAuthCase {
	return []webUIAuthCase{
		{
			name:      "basic",
			authType:  "basic",
			flags:     map[string]string{"auth-basic-username": "user", "auth-basic-password": "password"},
			authorize: func(r *http.Request) { r.SetBasicAuth("user", "password") },
		},
		{
			name:      "apikey",
			authType:  "apikey",
			flags:     map[string]string{"auth-api-keys": "key-A"},
			authorize: func(r *http.Request) { r.Header.Set("X-API-Key", "key-A") },
		},
	}
}

func startAuthenticatedSSE(t *testing.T, ac webUIAuthCase, uiEnabled bool) string {
	t.Helper()
	contentDir := testkit.CreateTestContentDir(t, &testkit.ContentDirOptions{Resources: webUIFixture()})
	flags := testkit.NewTestFlags(t, contentDir, &testkit.FlagOptions{AuthType: ac.authType, UIEnabled: uiEnabled})
	for name, value := range ac.flags {
		require.NoError(t, flags.Set(name, value))
	}
	env := testkit.NewTestEnv(testkit.NewACDCService("acdc", flags))
	props, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	return props["acdc.baseURL"].(string)
}

func TestWebUIAPI_DisabledRoutesBehindAuthAreUnauthorizedBeforeNotFound(t *testing.T) {
	for _, ac := range webUIAuthCases() {
		t.Run(ac.name, func(t *testing.T) {
			baseURL := startAuthenticatedSSE(t, ac, false)

			for _, path := range []string{"/ui", "/ui/", "/api/v1/config", "/api/v1/search?q=guide"} {
				require.Equal(t, http.StatusUnauthorized, doGet(t, baseURL+path, func(*http.Request) {}), "unauthenticated %s", path)
				require.Equal(t, http.StatusNotFound, doGet(t, baseURL+path, ac.authorize), "authenticated %s", path)
			}
		})
	}
}

func TestWebUIAPI_UnauthorizedIsPlainText(t *testing.T) {
	for _, ac := range webUIAuthCases() {
		t.Run(ac.name, func(t *testing.T) {
			baseURL := startAuthenticatedSSE(t, ac, true)

			for _, path := range []string{"/api/v1/config", "/api/v1/search?q=guide", "/api/v1/nope"} {
				resp, err := http.Get(baseURL + path)
				require.NoError(t, err)
				body, err := io.ReadAll(resp.Body)
				require.NoError(t, resp.Body.Close())
				require.NoError(t, err)

				require.Equal(t, http.StatusUnauthorized, resp.StatusCode, path)
				require.Equal(t, "text/plain; charset=utf-8", resp.Header.Get("Content-Type"), path)
				require.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"), path)
				require.Empty(t, resp.Header.Get("Cache-Control"), path)
				require.Equal(t, "Unauthorized\n", string(body), path)
				if ac.authType == "basic" {
					require.Equal(t, `Basic realm="Restricted"`, resp.Header.Get("WWW-Authenticate"), path)
				} else {
					require.Empty(t, resp.Header.Get("WWW-Authenticate"), path)
				}
			}
		})
	}
}

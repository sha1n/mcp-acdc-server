package hostguard

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsLoopbackHost(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"localhost", true},
		{"LOCALHOST:8080", true},
		{"127.0.0.1", true},
		{"127.0.0.2:80", true},
		{"[::1]", true},
		{"[::1]:8080", true},
		{"", false},
		{"attacker.example", false},
		{"attacker.example:8080", false},
		{"localhost.attacker.example", false},
		{"192.168.1.10:8080", false},
		{"[::2]:8080", false},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, IsLoopbackHost(tc.host), "host %q", tc.host)
	}
}

func serve(h http.Handler, path, host string) int {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestForListener_LoopbackListener(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})
	h := ForListener(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}, ok, "/health")

	assert.Equal(t, http.StatusForbidden, serve(h, "/ui/", "attacker.example"))
	assert.Equal(t, http.StatusOK, serve(h, "/ui/", "localhost:1"))
	assert.Equal(t, http.StatusOK, serve(h, "/health", "attacker.example"))
}

func TestForListener_NonLoopbackListenerUnchanged(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})
	h := ForListener(&net.TCPAddr{IP: net.IPv4zero, Port: 1}, ok)

	assert.Equal(t, http.StatusOK, serve(h, "/ui/", "attacker.example"))
}

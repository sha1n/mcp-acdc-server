// Package hostguard defends loopback-bound HTTP listeners against DNS
// rebinding by rejecting requests whose Host header does not name a loopback
// authority.
package hostguard

import (
	"net"
	"net/http"
	"slices"
	"strings"
)

// ForListener returns next guarded for a listener bound to addr. When addr is
// a loopback address, requests whose Host is not a loopback authority are
// rejected with 403 Forbidden, except those whose path is one of exemptPaths.
// For any other address next is returned unchanged. A nil next is
// http.DefaultServeMux, as in http.Server.
func ForListener(addr net.Addr, next http.Handler, exemptPaths ...string) http.Handler {
	if next == nil {
		next = http.DefaultServeMux
	}
	if !isLoopbackAddr(addr) {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsLoopbackHost(r.Host) && !slices.Contains(exemptPaths, r.URL.Path) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// IsLoopbackHost reports whether host, a Host header value with an optional
// port, names localhost or a loopback IP address.
func IsLoopbackHost(host string) bool {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	} else {
		name = strings.TrimSuffix(strings.TrimPrefix(name, "["), "]")
	}
	if strings.EqualFold(name, "localhost") {
		return true
	}
	ip := net.ParseIP(name)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackAddr(addr net.Addr) bool {
	tcp, ok := addr.(*net.TCPAddr)
	return ok && tcp.IP.IsLoopback()
}

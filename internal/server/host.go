package server

import (
	"net"
	"net/http"
	"strings"
)

// A page on another site can reach this server by DNS rebinding: its own
// name, made to resolve to 127.0.0.1, makes the server its origin, and so
// every file readable to its scripts. The browser still sends that name
// as Host, so the server answers only names it is known by: localhost, an
// IP address, which no one can rebind, and the names in ServerOptions.Hosts.

// hostname is the name in a request's Host, without the port, in lower
// case and without a final dot.
func hostname(hostport string) string {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
}

// loopback tells whether a Host names this machine only: localhost, a name
// under it, or a loopback address.
func loopback(hostport string) bool {
	host := hostname(hostport)
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// knownHost tells whether a request's Host is one the server is known by.
func (site *Site) knownHost(r *http.Request) bool {
	host := hostname(r.Host)
	switch {
	case host == "localhost", strings.HasSuffix(host, ".localhost"):
		return true
	case net.ParseIP(host) != nil:
		return true
	}
	for _, h := range site.opts.Hosts {
		if strings.EqualFold(strings.TrimSuffix(h, "."), host) {
			return true
		}
	}
	return false
}

// checkHost refuses requests by a name the server is not known by.
func (site *Site) checkHost(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !site.knownHost(r) {
			http.Error(w, "gh-mini: unknown host "+r.Host+"; open it at localhost or by an IP address", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

package cdp

import (
	"net"
	"net/http"
	"strings"
)

// checkHost rejects requests whose Host header is a domain name other than
// localhost or the configured listen host.
//
// The server has no authentication, so a web page must not be able to reach
// it. The WebSocket handshake already refuses a foreign Origin, but a page can
// point its own domain at this machine (DNS rebinding), and then Origin and
// Host agree. IP addresses are safe because they cannot be rebound. Chrome
// applies the same rule to its DevTools endpoint.
func (s *Server) checkHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostAllowed(r.Host) {
			http.Error(w, "Host header is not an IP address or localhost", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hostAllowed(hostport string) bool {
	host := hostOnly(hostport)
	if host == "" {
		return false
	}
	return net.ParseIP(host) != nil ||
		strings.EqualFold(host, "localhost") ||
		strings.EqualFold(host, hostOnly(s.addr))
}

// hostOnly strips the port and IPv6 brackets from a host[:port] string.
func hostOnly(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return strings.TrimSuffix(strings.TrimPrefix(hostport, "["), "]")
}

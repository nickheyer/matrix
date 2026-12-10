package web

import (
	"fmt"
	"net"
	"net/http"
	"strings"
)

// hostMatcher validates the Host header of incoming requests (see [Config.AllowedHosts]).
type hostMatcher struct {
	any      bool
	exact    map[string]struct{}
	suffixes []string // ".example.com" admits example.com and its subdomains
}

func newHostMatcher(entries []string) (hostMatcher, error) {
	var m hostMatcher
	for _, raw := range entries {
		entry := strings.TrimSpace(raw)
		switch {
		case entry == "*":
			m.any = true
		case strings.HasPrefix(entry, "."):
			name, ok := normalizeHost(entry[1:])
			if !ok {
				return hostMatcher{}, fmt.Errorf("web: invalid AllowedHosts entry %q", raw)
			}
			m.suffixes = append(m.suffixes, "."+name)
		default:
			name, ok := normalizeHost(entry)
			if ip := net.ParseIP(entry); ip != nil {
				name, ok = ip.String(), true // a bare IPv6 literal is fine in configuration
			}
			if !ok {
				return hostMatcher{}, fmt.Errorf("web: invalid AllowedHosts entry %q", raw)
			}
			if m.exact == nil {
				m.exact = make(map[string]struct{})
			}
			m.exact[name] = struct{}{}
		}
	}
	return m, nil
}

func (m hostMatcher) configured() bool {
	return m.any || len(m.exact) > 0 || len(m.suffixes) > 0
}

// allows reports whether r may be served. With AllowedHosts configured its Host must match an
// entry. Otherwise a request that arrived on a loopback address must name a loopback host: a
// page whose DNS name was re-pointed at 127.0.0.1 is same-origin with itself, so only the Host
// header tells it apart from the user's own browser tab.
func (m hostMatcher) allows(r *http.Request) bool {
	if m.any {
		return true
	}
	if !m.configured() && !arrivedOnLoopback(r) {
		return true
	}
	host, ok := normalizeHost(r.Host)
	if !ok {
		return false
	}
	if !m.configured() {
		return isLoopbackHost(host)
	}
	if _, ok := m.exact[host]; ok {
		return true
	}
	for _, suffix := range m.suffixes {
		if host == suffix[1:] || strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// arrivedOnLoopback reports whether the connection carrying r was accepted on a loopback
// address. It looks at the connection itself rather than at configuration, so it holds for a
// caller's own listener or http.Server as well.
func arrivedOnLoopback(r *http.Request) bool {
	addr, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if addr == nil {
		return false
	}
	var ip net.IP
	if tcp, ok := addr.(*net.TCPAddr); ok {
		ip = tcp.IP
	} else if host, _, err := net.SplitHostPort(addr.String()); err == nil {
		ip = net.ParseIP(host)
	}
	return ip != nil && ip.IsLoopback()
}

func isLoopbackHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// normalizeHost turns a Host header value (or an AllowedHosts entry) into a comparable name:
// the port is dropped, letters are lowercased, one trailing dot is removed and IP literals are
// put in canonical form. It reports false for anything that is not a well-formed host.
func normalizeHost(h string) (string, bool) {
	var host, port string
	hasPort := false
	if strings.HasPrefix(h, "[") {
		end := strings.IndexByte(h, ']')
		if end < 0 {
			return "", false
		}
		host = h[1:end]
		if rest := h[end+1:]; rest != "" {
			if rest[0] != ':' {
				return "", false
			}
			port, hasPort = rest[1:], true
		}
		ip := net.ParseIP(host)
		if ip == nil || ip.To4() != nil && !strings.Contains(host, ":") {
			return "", false // brackets are only for IPv6 literals
		}
		host = ip.String()
	} else {
		host = h
		if i := strings.LastIndexByte(h, ':'); i >= 0 {
			if strings.IndexByte(h[:i], ':') >= 0 {
				return "", false // an IPv6 literal must be bracketed
			}
			host, port, hasPort = h[:i], h[i+1:], true
		}
		host = strings.TrimSuffix(strings.ToLower(host), ".")
		if host == "" || host[0] == '.' || strings.Contains(host, "..") {
			return "", false // an empty label
		}
		for i := 0; i < len(host); i++ {
			c := host[i]
			if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '.' || c == '_') {
				return "", false
			}
		}
		if ip := net.ParseIP(host); ip != nil {
			host = ip.String()
		}
	}
	if hasPort {
		if len(port) > 5 {
			return "", false
		}
		n := 0
		for i := 0; i < len(port); i++ {
			if port[i] < '0' || port[i] > '9' {
				return "", false
			}
			n = n*10 + int(port[i]-'0')
		}
		if n > 65535 {
			return "", false
		}
	}
	return host, true
}

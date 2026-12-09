package web_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nickheyer/matrix/ext/web"
)

func hostStatus(t *testing.T, h http.Handler, host string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://placeholder/", nil)
	req.Host = host
	loopback := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
	req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, net.Addr(loopback)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// A host is well-formed only with a port in range (0-65535) and no empty label: no leading
// dot, no two dots in a row (one trailing dot is the root and is dropped). Hosts that are not
// well-formed are refused, and so are AllowedHosts entries that are not.
func TestHostPortRangeAndEmptyLabelsRefused(t *testing.T) {
	for _, allowed := range [][]string{nil, {"localhost", ".example.com"}} {
		cfg := web.DefaultConfig()
		cfg.AllowedHosts = allowed
		h, err := web.NewHandler(web.StaticHandler(hostTestApp), cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, host := range []string{
			"localhost:65536", "localhost:99999", "[::1]:65536", "127.0.0.1:70000",
			".localhost", ".localhost:8080", "app..localhost", "localhost..",
			".example.com", "a..example.com", "a.example.com..",
		} {
			if got := hostStatus(t, h, host); got != http.StatusForbidden {
				t.Errorf("AllowedHosts=%v: Host %q = %d, want 403", allowed, host, got)
			}
		}
		for _, host := range []string{"localhost:65535", "localhost:0", "localhost.", "localhost.:8080"} {
			if got := hostStatus(t, h, host); got != http.StatusOK {
				t.Errorf("AllowedHosts=%v: Host %q = %d, want 200", allowed, host, got)
			}
		}
		if allowed != nil {
			if got := hostStatus(t, h, "a.example.com."); got != http.StatusOK {
				t.Errorf("Host %q = %d, want 200", "a.example.com.", got)
			}
		}
	}

	for _, bad := range []string{"..example.com", "a..example.com", ".example..com", "example.com:65536", "example.com:99999"} {
		cfg := web.DefaultConfig()
		cfg.AllowedHosts = []string{bad}
		if _, err := web.NewHandler(web.StaticHandler(hostTestApp), cfg); err == nil {
			t.Errorf("NewHandler accepted the invalid AllowedHosts entry %q", bad)
		}
	}
	for _, good := range []string{"example.com.", ".example.com.", "example.com:443"} {
		cfg := web.DefaultConfig()
		cfg.AllowedHosts = []string{good}
		if _, err := web.NewHandler(web.StaticHandler(hostTestApp), cfg); err != nil {
			t.Errorf("NewHandler refused the AllowedHosts entry %q: %v", good, err)
		}
	}
}

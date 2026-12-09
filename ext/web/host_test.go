package web_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/web"
)

// rebindingClient sends requests for any host name to realAddr, the way a browser does once an
// attacker's DNS name re-resolves to the victim's address: the Host header (and the page's
// Origin) carry the attacker's name while the bytes reach the local server.
func rebindingClient(realAddr string) *http.Client {
	d := &net.Dialer{Timeout: 3 * time.Second}
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return d.DialContext(ctx, network, realAddr)
			},
		},
	}
}

func hostTestApp(_ *matrix.Ctx) matrix.Node { return matrix.Text("HOST_CHECK_APP") }

// fetchStatus GETs path with the given Host, delivered to realAddr.
func fetchStatus(t *testing.T, realAddr, host, path string) int {
	t.Helper()
	resp, err := rebindingClient(realAddr).Get("http://" + host + path)
	if err != nil {
		t.Fatalf("GET http://%s%s: %v", host, path, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// dialAs opens the terminal WebSocket as a page served from host would: Host and Origin both
// name host. It returns the HTTP status of a refused upgrade, or 101 for an accepted one.
func dialAs(t *testing.T, realAddr, host, origin string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opts := &websocket.DialOptions{HTTPClient: rebindingClient(realAddr)}
	if origin != "" {
		opts.HTTPHeader = http.Header{"Origin": []string{origin}}
	}
	conn, resp, err := websocket.Dial(ctx, "ws://"+host+"/ws", opts)
	if err == nil {
		_ = conn.CloseNow()
		return http.StatusSwitchingProtocols
	}
	if resp == nil {
		t.Fatalf("dial ws://%s/ws: %v", host, err)
	}
	return resp.StatusCode
}

// A user who binds the server to localhost does so precisely so that nobody else can reach
// it. A page on attacker.example whose name re-resolves to 127.0.0.1 is same-origin with
// itself (Origin and Host both say attacker.example), so the Origin check alone let it load
// the page and open a terminal session - typing into the user's application.
func TestDNSRebindingRefusedOnLoopback(t *testing.T) {
	cfg := web.DefaultConfig()
	cfg.PingInterval = -1
	h, err := web.NewHandler(web.StaticHandler(hostTestApp), cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h) // listens on 127.0.0.1
	defer func() {
		_ = h.Shutdown(context.Background())
		ts.Close()
	}()
	realAddr := ts.Listener.Addr().String()
	_, port, _ := net.SplitHostPort(realAddr)
	attacker := "attacker.example:" + port

	if got := dialAs(t, realAddr, attacker, "http://"+attacker); got != http.StatusForbidden {
		t.Fatalf("rebinding page opened a terminal session on a loopback server (status %d, want 403)", got)
	}
	for _, path := range []string{"/", "/assets/client.js"} {
		if got := fetchStatus(t, realAddr, attacker, path); got != http.StatusForbidden {
			t.Fatalf("GET %s with Host %s = %d, want 403", path, attacker, got)
		}
	}
	if n := h.ActiveSessions(); n != 0 {
		t.Fatalf("refused request left %d active sessions", n)
	}

	// The names a local user actually types keep working, with and without a port.
	for _, host := range []string{
		"localhost:" + port, "localhost", "LocalHost.:" + port, "app.localhost:" + port,
		"127.0.0.1:" + port, "127.0.0.1", "127.0.0.2:" + port,
		"[::1]:" + port, "[::1]",
	} {
		if got := fetchStatus(t, realAddr, host, "/"); got != http.StatusOK {
			t.Errorf("GET / with Host %q = %d, want 200", host, got)
		}
		if got := dialAs(t, realAddr, host, "http://"+host); got != http.StatusSwitchingProtocols {
			t.Errorf("WebSocket with Host %q = %d, want an accepted upgrade", host, got)
		}
	}
	if got := dialAs(t, realAddr, "localhost:"+port, ""); got != http.StatusSwitchingProtocols {
		t.Errorf("non-browser client (no Origin) to localhost = %d, want an accepted upgrade", got)
	}
	// Host and Origin checks compose: a loopback Host with a foreign Origin is still refused.
	if got := dialAs(t, realAddr, "localhost:"+port, "http://attacker.example:"+port); got != http.StatusForbidden {
		t.Errorf("foreign Origin to a loopback Host = %d, want 403", got)
	}
	waitUntil(t, 3*time.Second, func() bool { return h.ActiveSessions() == 0 }, "sessions did not end")
}

// lanListener reports a non-loopback local address (TEST-NET-1) for every accepted connection,
// which is what a server bound to a LAN or public interface sees; the bytes still travel over
// the loopback listener underneath.
type lanListener struct{ net.Listener }

type lanConn struct{ net.Conn }

func (c lanConn) LocalAddr() net.Addr {
	_, port, _ := net.SplitHostPort(c.Conn.LocalAddr().String())
	return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 10), Port: atoiPort(port)}
}

func (l lanListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return lanConn{c}, nil
}

func atoiPort(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

// startHostServer serves a handler built from cfg; lan makes it look bound to a non-loopback
// address.
func startHostServer(t *testing.T, cfg web.Config, lan bool) (h *web.Handler, realAddr, port string) {
	t.Helper()
	cfg.PingInterval = -1
	h, err := web.NewHandler(web.StaticHandler(hostTestApp), cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(h)
	if lan {
		ts.Listener = lanListener{ts.Listener}
	}
	ts.Start()
	t.Cleanup(func() {
		_ = h.Shutdown(context.Background())
		ts.Close()
	})
	realAddr = ts.Listener.Addr().String()
	_, port, _ = net.SplitHostPort(realAddr)
	return h, realAddr, port
}

// Without AllowedHosts a server bound to a non-loopback address keeps its previous behaviour:
// any Host is served (the Origin check still applies to the WebSocket).
func TestHostUnrestrictedOnNonLoopbackByDefault(t *testing.T) {
	_, realAddr, port := startHostServer(t, web.DefaultConfig(), true)
	for _, host := range []string{"attacker.example:" + port, "terminal.example.com", "192.0.2.10:" + port, "localhost:" + port} {
		if got := fetchStatus(t, realAddr, host, "/"); got != http.StatusOK {
			t.Errorf("GET / with Host %q on a non-loopback server = %d, want 200", host, got)
		}
		if got := dialAs(t, realAddr, host, "http://"+host); got != http.StatusSwitchingProtocols {
			t.Errorf("WebSocket with Host %q on a non-loopback server = %d, want an accepted upgrade", host, got)
		}
	}
	if got := dialAs(t, realAddr, "terminal.example.com", "http://evil.example"); got != http.StatusForbidden {
		t.Errorf("foreign Origin = %d, want 403", got)
	}

	// The same holds on a real non-loopback interface, when the machine has one.
	t.Run("real-interface", func(t *testing.T) {
		addrs, _ := net.InterfaceAddrs()
		var ip net.IP
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
				ip = n.IP
				break
			}
		}
		if ip == nil {
			t.Skip("no non-loopback IPv4 interface")
		}
		cfg := web.DefaultConfig()
		cfg.PingInterval = -1
		h, err := web.NewHandler(web.StaticHandler(hostTestApp), cfg)
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(ip.String(), "0"))
		if err != nil {
			t.Skipf("listen on %s: %v", ip, err)
		}
		srv := &http.Server{Handler: h}
		go func() { _ = srv.Serve(ln) }()
		defer func() {
			_ = h.Shutdown(context.Background())
			_ = srv.Close()
		}()
		_, p, _ := net.SplitHostPort(ln.Addr().String())
		if got := fetchStatus(t, ln.Addr().String(), "attacker.example:"+p, "/"); got != http.StatusOK {
			t.Errorf("GET / with a foreign Host on %s = %d, want 200", ip, got)
		}
	})
}

// AllowedHosts admits exactly the configured names - on loopback and non-loopback servers alike
// - and refuses everything else, page and WebSocket.
func TestAllowedHosts(t *testing.T) {
	for _, lan := range []bool{false, true} {
		name := "loopback"
		if lan {
			name = "non-loopback"
		}
		t.Run(name, func(t *testing.T) {
			cfg := web.DefaultConfig()
			cfg.AllowedHosts = []string{"Terminal.Example.com", ".apps.example.net", "[::1]"}
			_, realAddr, port := startHostServer(t, cfg, lan)

			for _, host := range []string{
				"terminal.example.com:" + port, "TERMINAL.example.com.", "terminal.example.com",
				"apps.example.net:" + port, "a.b.apps.example.net", "[::1]:" + port, "[0:0:0:0:0:0:0:1]",
			} {
				if got := fetchStatus(t, realAddr, host, "/"); got != http.StatusOK {
					t.Errorf("GET / with allowed Host %q = %d, want 200", host, got)
				}
				if got := fetchStatus(t, realAddr, host, "/assets/client.js"); got != http.StatusOK {
					t.Errorf("GET /assets/client.js with allowed Host %q = %d, want 200", host, got)
				}
				if got := dialAs(t, realAddr, host, "http://"+host); got != http.StatusSwitchingProtocols {
					t.Errorf("WebSocket with allowed Host %q = %d, want an accepted upgrade", host, got)
				}
			}
			for _, host := range []string{
				"attacker.example:" + port, "evil-terminal.example.com", "terminal.example.com.evil.example",
				"xapps.example.net", "localhost:" + port, "127.0.0.1:" + port,
			} {
				if got := fetchStatus(t, realAddr, host, "/"); got != http.StatusForbidden {
					t.Errorf("GET / with Host %q = %d, want 403", host, got)
				}
				if got := dialAs(t, realAddr, host, "http://"+host); got != http.StatusForbidden {
					t.Errorf("WebSocket with Host %q = %d, want 403", host, got)
				}
			}
			// An allowed Host does not excuse a foreign Origin.
			allowed := "terminal.example.com:" + port
			if got := dialAs(t, realAddr, allowed, "http://attacker.example:"+port); got != http.StatusForbidden {
				t.Errorf("allowed Host with a foreign Origin = %d, want 403", got)
			}
		})
	}

	cfg := web.DefaultConfig()
	cfg.AllowedHosts = []string{"*"}
	_, realAddr, port := startHostServer(t, cfg, false)
	if got := fetchStatus(t, realAddr, "attacker.example:"+port, "/"); got != http.StatusOK {
		t.Errorf(`AllowedHosts ["*"] on loopback = %d, want 200`, got)
	}

	for _, bad := range []string{"exa mple.com", "[::1", "host:port", "a:b:c", "", " "} {
		cfg := web.DefaultConfig()
		cfg.AllowedHosts = []string{bad}
		if _, err := web.NewHandler(web.StaticHandler(hostTestApp), cfg); err == nil {
			t.Errorf("NewHandler accepted the invalid AllowedHosts entry %q", bad)
		}
	}
}

// Malformed Host values are refused - never served, never a panic - both over the wire and
// when the handler is called directly.
func TestMalformedHostRefused(t *testing.T) {
	malformed := []string{
		"", "[", "[]", "[::1", "[::1]x", "[127.0.0.1]", "[::1]:99999999", "::1", "0:0::1:80",
		"localhost:port", "localhost:-1", "localhost:123456", "local host", "localhost\\", ".",
		":8080", "[fe80::1%25lo]", "localhost..", "\x00", "ä.localhost",
	}
	loopback := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}

	for _, allowed := range [][]string{nil, {"localhost", "::1"}} {
		cfg := web.DefaultConfig()
		cfg.AllowedHosts = allowed
		h, err := web.NewHandler(web.StaticHandler(hostTestApp), cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, host := range malformed {
			for _, path := range []string{"/", "/ws", "/assets/client.js"} {
				req := httptest.NewRequest(http.MethodGet, "http://placeholder"+path, nil)
				req.Host = host
				req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, net.Addr(loopback)))
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusForbidden {
					t.Errorf("AllowedHosts=%v: Host %q on %s = %d, want 403", allowed, host, path, rec.Code)
				}
			}
		}
	}

	// Over the wire: hosts that net/http lets through to the handler.
	_, realAddr, _ := startHostServer(t, web.DefaultConfig(), false)
	for _, host := range []string{"localhost:port", "localhost:-1", "[::1", "a:b:c", "localhost..", "[127.0.0.1]"} {
		conn, err := net.DialTimeout("tcp", realAddr, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: "+host+"\r\nConnection: close\r\n\r\n")
		head, _ := io.ReadAll(conn)
		_ = conn.Close()
		status := strings.SplitN(string(head), "\r\n", 2)[0]
		if !strings.Contains(status, " 403 ") && !strings.Contains(status, " 400 ") {
			t.Errorf("Host %q over the wire: %q, want 403 (or net/http's own 400)", host, status)
		}
	}
}

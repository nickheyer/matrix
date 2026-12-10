package web_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/web"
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

// Server.Shutdown used to drain HTTP first and only then tell WebSocket sessions to stop. One
// slow HTTP client (here: a request whose body never completes) therefore kept every live
// session from shutting down gracefully until the caller's deadline had already passed.
func TestServerShutdownStopsSessionsWhileHTTPDrains(t *testing.T) {
	app := func(_ *matrix.Ctx) matrix.Node { return matrix.Text("ORDER_APP") }
	cfg := web.DefaultConfig()
	cfg.PingInterval = -1
	srv, err := web.NewServer(web.StaticHandler(app), cfg)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()

	c, _, err := dialTestClient(t, "ws://"+ln.Addr().String()+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	c.waitOutputContains("ORDER_APP", 3*time.Second)

	slow, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Close()
	if _, err := io.WriteString(slow, "GET / HTTP/1.1\r\nHost: localhost\r\nContent-Length: 100\r\n\r\n0123456789"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // let the server start on that request

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	shutDone := make(chan error, 1)
	go func() { shutDone <- srv.Shutdown(ctx) }()

	start := time.Now()
	c.waitControl(func(m web.ControlMessage) bool { return m.Type == web.MsgExit }, 5*time.Second)
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("the session was only shut down after %v: it waited for an unrelated slow HTTP request", waited)
	}
	_ = slow.Close()
	<-shutDone
	if got := srv.ActiveSessions(); got != 0 {
		t.Fatalf("ActiveSessions after Shutdown = %d", got)
	}
}

func TestHTTPPagesXSSEscapingAndDisableDefaultPage(t *testing.T) {
	app := func(_ *matrix.Ctx) matrix.Node { return matrix.Text("hi") }

	cfg := web.DefaultConfig()
	cfg.PageTitle = `<script>alert("xss")</script>`
	cfg.WSPath = `ws" onerror="alert(1)`

	h, err := web.NewHandler(web.StaticHandler(app), cfg)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	// GET / returns escaped HTML page.
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	body := string(bodyBytes)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", ct)
	}
	if strings.Contains(body, `<script>alert("xss")</script>`) {
		t.Fatalf("raw XSS payload leaked into HTML: %s", body)
	}
	if !strings.Contains(body, `&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;`) {
		t.Fatalf("expected escaped PageTitle in HTML: %s", body)
	}
	if strings.Contains(body, `" onerror="`) {
		t.Fatalf("unescaped WSPath attribute breakout in HTML: %s", body)
	}
	if !strings.Contains(body, `data-ws-path="/ws&#34; onerror=&#34;alert(1)"`) {
		t.Fatalf("expected escaped WSPath attribute in HTML: %s", body)
	}

	// HEAD / and POST / behavior.
	headResp, err := http.Head(ts.URL + "/")
	if err != nil {
		t.Fatalf("HEAD /: %v", err)
	}
	headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD / status = %d, want 200", headResp.StatusCode)
	}

	postResp, err := http.Post(ts.URL+"/", "text/plain", nil)
	if err != nil {
		t.Fatalf("POST /: %v", err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST / status = %d, want 405", postResp.StatusCode)
	}

	// GET /assets/client.js serves embedded xterm.js glue.
	jsResp, err := http.Get(ts.URL + "/assets/client.js")
	if err != nil {
		t.Fatalf("GET /assets/client.js: %v", err)
	}
	jsBytes, _ := io.ReadAll(jsResp.Body)
	jsResp.Body.Close()
	jsBody := string(jsBytes)

	if jsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /assets/client.js status = %d, want 200", jsResp.StatusCode)
	}
	if ct := jsResp.Header.Get("Content-Type"); !strings.Contains(ct, "application/javascript") {
		t.Fatalf("JS Content-Type = %q, want application/javascript", ct)
	}
	for _, want := range []string{"FitAddon", "ResizeObserver", "prefers-color-scheme: dark", "navigator.clipboard.writeText", "onData", "onBinary"} {
		if !strings.Contains(jsBody, want) {
			t.Fatalf("client.js missing %q", want)
		}
	}

	// POST /assets/client.js -> 405, GET /missing -> 404.
	postJS, err := http.Post(ts.URL+"/assets/client.js", "text/plain", nil)
	if err != nil {
		t.Fatalf("POST /assets/client.js: %v", err)
	}
	postJS.Body.Close()
	if postJS.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /assets/client.js status = %d, want 405", postJS.StatusCode)
	}

	missResp, err := http.Get(ts.URL + "/nonexistent")
	if err != nil {
		t.Fatalf("GET /nonexistent: %v", err)
	}
	missResp.Body.Close()
	if missResp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /nonexistent status = %d, want 404", missResp.StatusCode)
	}

	// DisableDefaultPage returns 404 for / and /assets/client.js while keeping WS active.
	disCfg := web.DefaultConfig()
	disCfg.DisableDefaultPage = true
	h2, err := web.NewHandler(web.StaticHandler(app), disCfg)
	if err != nil {
		t.Fatalf("NewHandler(DisableDefaultPage): %v", err)
	}
	ts2 := httptest.NewServer(h2)
	defer func() {
		_ = h2.Shutdown(context.Background())
		ts2.Close()
	}()

	for _, p := range []string{"/", "/assets/client.js"} {
		r2, err := http.Get(ts2.URL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		r2.Body.Close()
		if r2.StatusCode != http.StatusNotFound {
			t.Fatalf("DisableDefaultPage GET %s = %d, want 404", p, r2.StatusCode)
		}
	}

	c, _, err := dialTestClient(t, wsURLFor(ts2.URL, "/ws"), nil)
	if err != nil {
		t.Fatalf("WS dial with DisableDefaultPage: %v", err)
	}
	c.waitOutputContains("hi", 3*time.Second)
}

func TestOriginEnforcement(t *testing.T) {
	app := func(_ *matrix.Ctx) matrix.Node { return matrix.Text("origin-ok") }

	// Strict default origin checking: reject foreign origin, accept same origin.
	h, err := web.NewHandler(web.StaticHandler(app), web.DefaultConfig())
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer func() {
		_ = h.Shutdown(context.Background())
		ts.Close()
	}()

	_, resp, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if err == nil {
		t.Fatal("expected disallowed cross-origin dial to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("disallowed origin status = %v, want 403", resp)
	}

	cSame, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{ts.URL}},
	})
	if err != nil {
		t.Fatalf("same-origin dial failed: %v", err)
	}
	cSame.waitOutputContains("origin-ok", 3*time.Second)
	cSame.close()

	// AllowedOrigins permits configured origin pattern.
	cfgAllowed := web.DefaultConfig()
	cfgAllowed.AllowedOrigins = []string{"https://app.example.com"}
	hAllowed, err := web.NewHandler(web.StaticHandler(app), cfgAllowed)
	if err != nil {
		t.Fatalf("NewHandler(AllowedOrigins): %v", err)
	}
	tsAllowed := httptest.NewServer(hAllowed)
	defer func() {
		_ = hAllowed.Shutdown(context.Background())
		tsAllowed.Close()
	}()

	cAllowed, _, err := dialTestClient(t, wsURLFor(tsAllowed.URL, "/ws"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://app.example.com"}},
	})
	if err != nil {
		t.Fatalf("allowed cross-origin dial failed: %v", err)
	}
	cAllowed.waitOutputContains("origin-ok", 3*time.Second)
	cAllowed.close()

	// InsecureSkipOriginVerify permits any origin.
	cfgInsec := web.DefaultConfig()
	cfgInsec.InsecureSkipOriginVerify = true
	hInsec, err := web.NewHandler(web.StaticHandler(app), cfgInsec)
	if err != nil {
		t.Fatalf("NewHandler(InsecureSkipOriginVerify): %v", err)
	}
	tsInsec := httptest.NewServer(hInsec)
	defer func() {
		_ = hInsec.Shutdown(context.Background())
		tsInsec.Close()
	}()

	cInsec, _, err := dialTestClient(t, wsURLFor(tsInsec.URL, "/ws"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://anywhere.invalid"}},
	})
	if err != nil {
		t.Fatalf("InsecureSkipOriginVerify dial failed: %v", err)
	}
	cInsec.waitOutputContains("origin-ok", 3*time.Second)
}

func TestMaxSessionsEnforcement(t *testing.T) {
	app := func(_ *matrix.Ctx) matrix.Node { return matrix.Text("slot-ok") }

	cfg := web.DefaultConfig()
	cfg.MaxSessions = 1
	h, err := web.NewHandler(web.StaticHandler(app), cfg)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer func() {
		_ = h.Shutdown(context.Background())
		ts.Close()
	}()

	c1, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), nil)
	if err != nil {
		t.Fatalf("first client dial: %v", err)
	}
	c1.waitOutputContains("slot-ok", 3*time.Second)
	if h.ActiveSessions() != 1 {
		t.Fatalf("ActiveSessions = %d, want 1", h.ActiveSessions())
	}

	// Second concurrent client must receive HTTP 503.
	_, resp2, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), nil)
	if err == nil {
		t.Fatal("expected second client dial to fail with 503")
	}
	if resp2 == nil || resp2.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("saturated status = %v, want 503", resp2)
	}

	// Release slot and connect a new client.
	c1.close()
	waitUntil(t, 3*time.Second, func() bool { return h.ActiveSessions() == 0 }, "expected slot release")

	c3, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), nil)
	if err != nil {
		t.Fatalf("third client dial after release: %v", err)
	}
	c3.waitOutputContains("slot-ok", 3*time.Second)
}

func TestServerShutdownAndNoGoroutineLeaks(t *testing.T) {
	// Warm up runtime and settle existing goroutines before taking baseline.
	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	baseGoroutines := runtime.NumGoroutine()

	app := func(_ *matrix.Ctx) matrix.Node { return matrix.Text("server-live") }
	cfg := web.DefaultConfig()
	cfg.Addr = "127.0.0.1:0"

	srv, err := web.NewServer(web.StaticHandler(app), cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ln)
	}()

	wsURL := "ws://" + ln.Addr().String() + "/ws"
	c1, _, err := dialTestClient(t, wsURL, nil)
	if err != nil {
		t.Fatalf("c1 dial: %v", err)
	}
	c2, _, err := dialTestClient(t, wsURL, nil)
	if err != nil {
		t.Fatalf("c2 dial: %v", err)
	}
	c1.waitOutputContains("server-live", 3*time.Second)
	c2.waitOutputContains("server-live", 3*time.Second)

	if got := srv.ActiveSessions(); got != 2 {
		t.Fatalf("ActiveSessions = %d, want 2", got)
	}

	shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer shutCancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		t.Fatalf("Server.Shutdown: %v", err)
	}

	if got := srv.ActiveSessions(); got != 0 {
		t.Fatalf("ActiveSessions after Shutdown = %d, want 0", got)
	}

	// Both clients should receive clean exit notification and close.
	c1.waitControl(func(m web.ControlMessage) bool { return m.Type == web.MsgExit }, 2*time.Second)
	c2.waitControl(func(m web.ControlMessage) bool { return m.Type == web.MsgExit }, 2*time.Second)
	_ = c1.waitClosed(2 * time.Second)
	_ = c2.waitClosed(2 * time.Second)

	select {
	case err := <-serveErrCh:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("Serve returned %v, want http.ErrServerClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not exit after Shutdown")
	}

	// Verify no goroutines leaked from server, handler, WebTerminal, or Matrix Engine.
	waitUntil(t, 2*time.Second, func() bool {
		runtime.GC()
		return runtime.NumGoroutine() <= baseGoroutines
	}, fmt.Sprintf("goroutine leak detected: baseline=%d, current=%d", baseGoroutines, runtime.NumGoroutine()))
}

func TestConfigOptionsProbeResizeOverflowAndShutdown(t *testing.T) {
	// 1. Custom BaseOptions + DisableProbe: false receives active probe and paints after DA1.
	probeCfg := web.DefaultConfig()
	probeCfg.DisableProbe = false
	probeCfg.BaseOptions = []matrix.Option{matrix.WithFPS(30)}

	hProbe, err := web.NewHandler(
		web.StaticHandler(func(_ *matrix.Ctx) matrix.Node { return matrix.Text("PROBED_OK") }),
		probeCfg,
	)
	if err != nil {
		t.Fatalf("NewHandler(probe): %v", err)
	}
	tsProbe := httptest.NewServer(hProbe)
	defer tsProbe.Close()

	cProbe, _, err := dialTestClient(t, wsURLFor(tsProbe.URL, "/ws"), nil)
	if err != nil {
		t.Fatalf("Dial probe: %v", err)
	}
	// Wait until probe query is emitted, then reply with DA1 sentinel so probe completes immediately.
	waitUntil(t, 2*time.Second, func() bool {
		return strings.Contains(cProbe.output(), term.SeqQueryDA1)
	}, "expected startup probe sequence when DisableProbe=false")
	cProbe.sendBinary([]byte("\x1b[?62;22c"))
	cProbe.waitOutputContains("PROBED_OK", 3*time.Second)
	cProbe.close()

	// Shutdown with nil ctx succeeds and subsequent upgrades fail with 503.
	if err := hProbe.Shutdown(context.TODO()); err != nil {
		t.Fatalf("Shutdown(nil): %v", err)
	}
	_, respAfterShut, err := dialTestClient(t, wsURLFor(tsProbe.URL, "/ws"), nil)
	if err == nil {
		t.Fatal("expected dial after Shutdown to fail")
	}
	if respAfterShut == nil || respAfterShut.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("post-shutdown status = %v, want 503", respAfterShut)
	}

	// 2. ListenAndServe with invalid address returns net error cleanly.
	badCfg := web.DefaultConfig()
	badCfg.Addr = "invalid::addr::999999"
	badSrv, err := web.NewServer(web.StaticHandler(func(_ *matrix.Ctx) matrix.Node { return matrix.Text("x") }), badCfg)
	if err != nil {
		t.Fatalf("NewServer(badAddr): %v", err)
	}
	if err := badSrv.ListenAndServe(); err == nil {
		t.Fatal("expected ListenAndServe with invalid Addr to return error")
	}

	// 3. Resize channel overflow coalescing keeps latest size without blocking.
	var accConn *websocket.Conn
	ready := make(chan struct{})
	tsOv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accConn = c
		close(ready)
		<-r.Context().Done()
	}))
	defer tsOv.Close()

	peerOv, _, err := dialTestClient(t, wsURLFor(tsOv.URL, "/"), nil)
	if err != nil {
		t.Fatalf("Dial overflow: %v", err)
	}
	<-ready
	wtOv, err := web.NewWebTerminal(accConn)
	if err != nil {
		t.Fatalf("NewWebTerminal: %v", err)
	}
	defer wtOv.Close()

	for i := 1; i <= 25; i++ {
		peerOv.sendControl(web.ControlMessage{Type: web.MsgResize, Cols: 80 + i, Rows: 24 + i})
	}
	waitUntil(t, 2*time.Second, func() bool {
		w, h, _ := wtOv.Size()
		return w == 105 && h == 49
	}, "expected final size 105x49 after burst resize")
	// Drain ResizeCh and verify latest resize was preserved.
	var last term.ResizeEvent
	for {
		select {
		case ev := <-wtOv.ResizeCh():
			last = ev
		default:
			goto drained
		}
	}
drained:
	if last.Width != 105 || last.Height != 49 {
		t.Fatalf("last ResizeEvent = %+v, want 105x49", last)
	}
}

func TestBaseOptionsNonNilKeepsDevToolsDisabledAndServerShutdownNil(t *testing.T) {
	sockPath := t.TempDir() + "/should-not-exist.sock"
	t.Setenv("MATRIX_DEVTOOLS_SOCK", sockPath)

	app := func(c *matrix.Ctx) matrix.Node {
		appHandle := matrix.UseApp(c)
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyF12 {
				appHandle.ToggleDevTools()
			}
		})
		return matrix.Text("BASEOPTS_SECURE")
	}

	cfg := web.DefaultConfig()
	cfg.PingInterval = -1
	// Non-nil BaseOptions must STILL keep DevTools disabled and DevToolsSock cleared.
	cfg.BaseOptions = []matrix.Option{matrix.WithFPS(30)}

	srv, err := web.NewServer(web.StaticHandler(app), cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ln)
	}()

	c, _, err := dialTestClient(t, "ws://"+ln.Addr().String()+"/ws", nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	c.waitOutputContains("BASEOPTS_SECURE", 3*time.Second)

	// Send F12 escape sequence; DevTools must remain disabled.
	c.sendBinary([]byte("\x1b[24~"))
	time.Sleep(40 * time.Millisecond)
	if strings.Contains(stripANSI(c.output()), "DevTools") {
		t.Fatalf("expected DevTools disabled when BaseOptions is non-nil, got %q", stripANSI(c.output()))
	}

	// Server.Shutdown(nil) must normalize nil context and shut down cleanly without panicking.
	if err := srv.Shutdown(context.TODO()); err != nil {
		t.Fatalf("Server.Shutdown(nil): %v", err)
	}
	if err := <-serveErrCh; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("Serve returned %v, want http.ErrServerClosed", err)
	}
	if got := srv.ActiveSessions(); got != 0 {
		t.Fatalf("ActiveSessions() = %d, want 0", got)
	}
}

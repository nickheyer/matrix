package web_test

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/web"
)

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

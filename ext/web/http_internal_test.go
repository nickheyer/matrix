package web

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
)

// After serving a request, net/http keeps the connection open for the next one. With no idle
// timeout - and the wrapped http.Server is not reachable for users to configure - it does so
// forever: any client can make one request per connection and pile up idle connections until
// the process runs out of file descriptors. (ReadHeaderTimeout only covers the first request
// of a connection.)
func TestServerClosesIdleKeepAliveConnections(t *testing.T) {
	prev := httpIdleTimeout
	httpIdleTimeout = 200 * time.Millisecond
	defer func() { httpIdleTimeout = prev }()

	app := func(_ *matrix.Ctx) matrix.Node { return matrix.Text("idle") }
	srv, err := NewServer(StaticHandler(app), DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("Serve = %v", err)
		}
	}()

	conn, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: localhost\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Close {
		t.Fatalf("unexpected response: %d close=%v", resp.StatusCode, resp.Close)
	}

	// The connection is now idle; the server must close it once the idle timeout passes.
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err = br.ReadByte()
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Fatal("idle keep-alive connection was never closed by the server")
	}
	if !errors.Is(err, io.EOF) {
		t.Fatalf("idle connection read = %v, want EOF from the server closing it", err)
	}
}

// A request whose body never arrives in full pins its connection and a server goroutine:
// net/http reads the unread rest of a small body after the handler returns, with no deadline
// unless ReadTimeout is set. ReadHeaderTimeout stops at the headers.
func TestServerDropsStalledRequestBodies(t *testing.T) {
	prev := httpReadTimeout
	httpReadTimeout = 200 * time.Millisecond
	defer func() { httpReadTimeout = prev }()

	app := func(_ *matrix.Ctx) matrix.Node { return matrix.Text("body") }
	srv, err := NewServer(StaticHandler(app), DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	conn, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: localhost\r\nContent-Length: 100\r\n\r\n0123456789"); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err = io.Copy(io.Discard, conn)
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Fatal("a request with a stalled body held its connection open indefinitely")
	}
}

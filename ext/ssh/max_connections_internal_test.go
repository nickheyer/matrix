package ssh

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
)

// At most maxRejecting connections over MaxConnections are turned away with a message at once;
// past that one is closed outright, so the rejection path cannot be used to hold resources. The
// count goes back down as rejected clients hang up.
func TestConnectionsBeingRejectedAreBounded(t *testing.T) {
	srv, err := NewServer(StaticHandler(func(*matrix.Ctx) matrix.Node { return matrix.Text("x") }), Config{
		AutoGenerateHostKey: true,
		NoClientAuth:        true,
		MaxConnections:      1,
	})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	addr := ln.Addr().String()

	dial := func() net.Conn {
		c, err := net.DialTimeout("tcp", addr, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		return c
	}
	waitFor := func(desc string, cond func() bool) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); !cond(); {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", desc)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	rejecting := func() int {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return srv.rejecting
	}
	readAll := func(c net.Conn) []byte {
		got, err := io.ReadAll(c)
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatal("server kept a rejected connection open")
		}
		return got
	}

	dial()
	waitFor("ActiveConnections() == 1", func() bool { return srv.ActiveConnections() == 1 })

	// Rejections under way whose clients neither read on nor hang up.
	lingering := make([]net.Conn, 0, maxRejecting)
	for range maxRejecting {
		c := dial()
		head := make([]byte, len("SSH-2.0-"))
		if _, err := io.ReadFull(c, head); err != nil {
			t.Fatalf("rejection %d: %v", len(lingering)+1, err)
		}
		lingering = append(lingering, c)
	}
	if n := rejecting(); n != maxRejecting {
		t.Fatalf("rejecting = %d, want %d", n, maxRejecting)
	}

	if got := readAll(dial()); len(got) != 0 {
		t.Fatalf("connection past the rejection cap received %q, want it closed outright", got)
	}

	for _, c := range lingering {
		_ = c.Close()
	}
	waitFor("rejecting == 0", func() bool { return rejecting() == 0 })
	if got := readAll(dial()); !bytes.Contains(got, []byte("too many connections")) {
		t.Fatalf("connection over the limit received %q once the earlier rejections finished, want a disconnect", got)
	}
	if n := srv.ActiveConnections(); n != 1 {
		t.Fatalf("ActiveConnections() = %d, want 1", n)
	}
}

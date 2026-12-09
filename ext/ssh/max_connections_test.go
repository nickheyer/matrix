package ssh_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/ext/ssh"
	"golang.org/x/crypto/ssh"
)

func quitOnQ(marker string) func(*matrix.Ctx) matrix.Node {
	return func(c *matrix.Ctx) matrix.Node {
		appHandle := matrix.UseApp(c)
		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			if e.Matches("q") {
				appHandle.Quit()
			}
		})
		return matrix.Text(marker)
	}
}

func dialRaw(t *testing.T, addr string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// readUntilClosed reads conn until the server ends the stream and fails the test if it is still
// open after a few seconds.
func readUntilClosed(t *testing.T, conn net.Conn, what string) []byte {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	got, err := io.ReadAll(conn)
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Fatalf("%s: server kept the connection open", what)
	}
	return got
}

// MaxConnections counts every connection from accept until it closes, so a client that has not
// finished the handshake and one that authenticated but opened no session both hold a slot. A
// connection over the limit is told why: an SSH client reports the server's disconnect reason,
// and the server ends the stream instead of leaving the client waiting.
func TestMaxConnectionsRejectsConnectionsOverLimit(t *testing.T) {
	srv, addr, _ := startTestServer(t, matrixssh.StaticHandler(quitOnQ("LIMITED"), matrix.WithoutProbe()), matrixssh.Config{
		NoClientAuth:   true,
		MaxConnections: 2,
	})

	dialRaw(t, addr) // connected, never sends its version
	idle := dialSSH(t, addr, "idle")
	defer idle.Close()
	waitForCondition(t, 3*time.Second, "ActiveConnections() == 2", func() bool { return srv.ActiveConnections() == 2 })

	client, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            "third",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         3 * time.Second,
	})
	if err == nil {
		_ = client.Close()
		t.Fatal("a third connection was accepted with MaxConnections=2")
	}
	if !strings.Contains(err.Error(), "reason 12") || !strings.Contains(err.Error(), "too many connections") {
		t.Fatalf("rejected client was not told why: %v", err)
	}

	got := readUntilClosed(t, dialRaw(t, addr), "connection over the limit")
	if !bytes.HasPrefix(got, []byte("SSH-2.0-")) || !bytes.Contains(got, []byte("too many connections")) {
		t.Fatalf("connection over the limit received %q, want the server identification and a disconnect", got)
	}
	if n := srv.ActiveConnections(); n != 2 {
		t.Fatalf("ActiveConnections() = %d after two rejections, want 2", n)
	}

	_ = idle.Close()
	waitForCondition(t, 3*time.Second, "ActiveConnections() == 1", func() bool { return srv.ActiveConnections() == 1 })
	next := dialSSH(t, addr, "next")
	_ = next.Close()
}

// Every connection gives its MaxConnections slot back however it ends: a client that hangs up
// before the handshake, one that breaks it, one that stalls past HandshakeTimeout, one
// that fails authentication, one whose session ended, one closed by IdleTimeout, and every
// connection still open when Shutdown runs.
func TestMaxConnectionsReleasesSlotOnEveryExit(t *testing.T) {
	const password = "pw"
	base := matrixssh.Config{
		MaxConnections: 1,
		PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if string(pw) == password {
				return nil, nil
			}
			return nil, errors.New("wrong password")
		},
	}
	start := func(t *testing.T, mod func(*matrixssh.Config)) (*matrixssh.Server, string) {
		t.Helper()
		cfg := base
		if mod != nil {
			mod(&cfg)
		}
		srv, addr, _ := startTestServer(t, matrixssh.StaticHandler(quitOnQ("SLOT_APP"), matrix.WithoutProbe()), cfg)
		return srv, addr
	}
	dial := func(t *testing.T, addr, pw string) (*ssh.Client, error) {
		return ssh.Dial("tcp", addr, &ssh.ClientConfig{
			User:            "slot",
			Auth:            []ssh.AuthMethod{ssh.Password(pw)},
			HostKeyCallback: ssh.InsecureIgnoreHostKey(),
			Timeout:         3 * time.Second,
		})
	}
	// The slot is free when the count is back to zero and the next client gets in.
	expectReleased := func(t *testing.T, srv *matrixssh.Server, addr string) {
		t.Helper()
		waitForCondition(t, 3*time.Second, "ActiveConnections() == 0", func() bool { return srv.ActiveConnections() == 0 })
		c, err := dial(t, addr, password)
		if err != nil {
			t.Fatalf("slot was not released: next client refused: %v", err)
		}
		_ = c.Close()
	}

	t.Run("hangs-up-before-handshake", func(t *testing.T) {
		srv, addr := start(t, nil)
		conn := dialRaw(t, addr)
		waitForCondition(t, 3*time.Second, "ActiveConnections() == 1", func() bool { return srv.ActiveConnections() == 1 })
		_ = conn.Close()
		expectReleased(t, srv, addr)
	})

	t.Run("malformed-handshake", func(t *testing.T) {
		srv, addr := start(t, nil)
		conn := dialRaw(t, addr)
		_, _ = io.WriteString(conn, "SSH-2.0-junk\r\n\xff\xff\xff\xffjunk")
		readUntilClosed(t, conn, "client sending a malformed packet")
		expectReleased(t, srv, addr)
	})

	t.Run("handshake-timeout", func(t *testing.T) {
		srv, addr := start(t, func(c *matrixssh.Config) { c.HandshakeTimeout = 100 * time.Millisecond })
		readUntilClosed(t, dialRaw(t, addr), "stalled client")
		expectReleased(t, srv, addr)
	})

	t.Run("auth-failure", func(t *testing.T) {
		srv, addr := start(t, nil)
		if c, err := dial(t, addr, "wrong"); err == nil {
			_ = c.Close()
			t.Fatal("wrong password accepted")
		}
		expectReleased(t, srv, addr)
	})

	t.Run("session-ended", func(t *testing.T) {
		srv, addr := start(t, nil)
		c, err := dial(t, addr, password)
		if err != nil {
			t.Fatal(err)
		}
		sess, err := c.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		var out syncBuffer
		sess.Stdout = &out
		in, _ := sess.StdinPipe()
		_ = sess.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
		if err := sess.Shell(); err != nil {
			t.Fatal(err)
		}
		waitForOutputContains(t, &out, "SLOT_APP", 3*time.Second)
		_, _ = io.WriteString(in, "q")
		_ = sess.Wait()
		_ = c.Close()
		expectReleased(t, srv, addr)
	})

	t.Run("idle-timeout", func(t *testing.T) {
		srv, addr := start(t, func(c *matrixssh.Config) { c.IdleTimeout = 100 * time.Millisecond })
		c, err := dial(t, addr, password)
		if err != nil {
			t.Fatal(err)
		}
		waited := make(chan struct{})
		go func() {
			_ = c.Wait()
			close(waited)
		}()
		select {
		case <-waited:
		case <-time.After(3 * time.Second):
			_ = c.Close()
			t.Fatal("IdleTimeout did not close the connection")
		}
		expectReleased(t, srv, addr)
	})

	t.Run("shutdown", func(t *testing.T) {
		srv, err := matrixssh.NewServer(matrixssh.StaticHandler(quitOnQ("SLOT_APP"), matrix.WithoutProbe()), matrixssh.Config{
			AutoGenerateHostKey: true,
			NoClientAuth:        true,
			MaxConnections:      2,
		})
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		serveErr := make(chan error, 1)
		go func() { serveErr <- srv.Serve(ln) }()
		addr := ln.Addr().String()

		dialRaw(t, addr) // still in the handshake
		c := dialSSH(t, addr, "established")
		defer c.Close()
		waitForCondition(t, 3*time.Second, "ActiveConnections() == 2", func() bool { return srv.ActiveConnections() == 2 })

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
		if n := srv.ActiveConnections(); n != 0 {
			t.Fatalf("ActiveConnections() = %d once Shutdown returned, want 0", n)
		}
		if err := <-serveErr; !errors.Is(err, matrixssh.ErrServerClosed) {
			t.Fatalf("Serve = %v, want ErrServerClosed", err)
		}
	})
}

// A connection being turned away is closed by Shutdown like any other: Shutdown does not wait
// for a client that neither reads the rejection nor hangs up.
func TestShutdownClosesConnectionsBeingRejected(t *testing.T) {
	srv, err := matrixssh.NewServer(matrixssh.StaticHandler(quitOnQ("X"), matrix.WithoutProbe()), matrixssh.Config{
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
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	addr := ln.Addr().String()

	dialRaw(t, addr)
	waitForCondition(t, 3*time.Second, "ActiveConnections() == 1", func() bool { return srv.ActiveConnections() == 1 })

	// Read the start of the rejection, then neither read on nor hang up.
	rejected := dialRaw(t, addr)
	_ = rejected.SetReadDeadline(time.Now().Add(3 * time.Second))
	head := make([]byte, len("SSH-2.0-"))
	if _, err := io.ReadFull(rejected, head); err != nil || string(head) != "SSH-2.0-" {
		t.Fatalf("connection over the limit: read %q, %v", head, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown = %v: it waited on a connection that was being rejected", err)
	}
	if err := <-serveErr; !errors.Is(err, matrixssh.ErrServerClosed) {
		t.Fatalf("Serve = %v, want ErrServerClosed", err)
	}
	rest := readUntilClosed(t, rejected, "rejected connection after Shutdown")
	if !bytes.Contains(rest, []byte("too many connections")) {
		t.Fatalf("connection over the limit received %q, want a disconnect", append(head, rest...))
	}
}

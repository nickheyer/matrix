package ssh_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/ext/ssh"
	"golang.org/x/crypto/ssh"
)

// emfileListener fails its first Accept calls with the error a TCP listener returns when the
// process has run out of file descriptors, then behaves normally.
type emfileListener struct {
	net.Listener
	failures atomic.Int32
}

func (l *emfileListener) Accept() (net.Conn, error) {
	if l.failures.Add(-1) >= 0 {
		return nil, &net.OpError{Op: "accept", Net: "tcp", Addr: l.Addr(), Err: os.NewSyscallError("accept", syscall.EMFILE)}
	}
	return l.Listener.Accept()
}

// smallBufferListener shrinks the socket buffers of accepted connections so a peer that stops
// reading back-pressures the server after a few kilobytes instead of a few megabytes.
type smallBufferListener struct {
	net.Listener
}

func (l smallBufferListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetWriteBuffer(4096)
		_ = tc.SetReadBuffer(4096)
	}
	return c, nil
}

// frozenConn is a client connection whose process can be "frozen": while frozen, nothing the
// server sends is delivered to the SSH client (as with a suspended ssh client or a laptop whose
// lid was closed), although the TCP connection itself stays established.
type frozenConn struct {
	net.Conn
	mu   sync.Mutex
	gate chan struct{}
}

func (c *frozenConn) freeze() {
	c.mu.Lock()
	if c.gate == nil {
		c.gate = make(chan struct{})
	}
	c.mu.Unlock()
}

func (c *frozenConn) thaw() {
	c.mu.Lock()
	if c.gate != nil {
		close(c.gate)
		c.gate = nil
	}
	c.mu.Unlock()
}

func (c *frozenConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	gate := c.gate
	c.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return n, err
}

func (c *frozenConn) Close() error {
	c.thaw()
	return c.Conn.Close()
}

func dialFrozen(t *testing.T, addr, user string) (*ssh.Client, *frozenConn) {
	t.Helper()
	raw, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	if tc, ok := raw.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(4096)
	}
	fc := &frozenConn{Conn: raw}
	cc, chans, reqs, err := ssh.NewClientConn(fc, addr, &ssh.ClientConfig{
		User:            user,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         3 * time.Second,
	})
	if err != nil {
		_ = raw.Close()
		t.Fatalf("ssh handshake: %v", err)
	}
	client := ssh.NewClient(cc, chans, reqs)
	t.Cleanup(func() {
		fc.thaw()
		_ = client.Close()
	})
	return client, fc
}

func serveOn(t *testing.T, srv *matrixssh.Server, ln net.Listener) <-chan error {
	t.Helper()
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	return errCh
}

// Running out of file descriptors is a transient condition (an accept burst, or a client that
// opens many connections). It must not stop the server from accepting for good: Serve has to
// back off and keep going, as net/http does.
func TestServeSurvivesTemporaryAcceptErrors(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		appHandle := matrix.UseApp(c)
		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			if e.Matches("q") {
				appHandle.Quit()
			}
		})
		return matrix.Text("STILL_SERVING")
	}
	srv, err := matrixssh.NewServer(matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{
		AutoGenerateHostKey: true,
		NoClientAuth:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := &emfileListener{Listener: inner}
	ln.failures.Store(3)
	serveErr := serveOn(t, srv, ln)

	client, err := ssh.Dial("tcp", inner.Addr().String(), &ssh.ClientConfig{
		User:            "after-emfile",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         3 * time.Second,
	})
	if err != nil {
		select {
		case serr := <-serveErr:
			t.Fatalf("Serve gave up on a transient accept error (%v); new clients are refused: %v", serr, err)
		default:
			t.Fatalf("dial after transient accept errors: %v", err)
		}
	}
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	var out syncBuffer
	sess.Stdout = &out
	in, _ := sess.StdinPipe()
	if err := sess.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := sess.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &out, "STILL_SERVING", 3*time.Second)
	_, _ = io.WriteString(in, "q")
	_ = sess.Wait()

	select {
	case serr := <-serveErr:
		t.Fatalf("Serve returned %v while it should still be serving", serr)
	default:
	}
}

// A client that connects and never completes the handshake (sends nothing, or stalls halfway
// through key exchange or authentication) must not hold its connection, goroutines and file
// descriptor forever: unauthenticated clients could exhaust the server's descriptors. Clients
// that did complete the handshake must not be affected by that deadline.
func TestHandshakeTimeoutDropsStalledClients(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		n, set := matrix.UseStateFunc(c, 0)
		appHandle := matrix.UseApp(c)
		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			switch {
			case e.Matches("k"):
				set(func(v int) int { return v + 1 })
			case e.Matches("q"):
				appHandle.Quit()
			}
		})
		// The prefix grows with n so the diff renderer re-emits the whole token.
		return matrix.Text(strings.Repeat(">", n) + fmt.Sprintf("KEYS=%d", n))
	}
	_, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{
		NoClientAuth:     true,
		HandshakeTimeout: 200 * time.Millisecond,
	})

	expectDropped := func(t *testing.T, conn net.Conn, what string) {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, err := io.Copy(io.Discard, conn)
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatalf("%s: server kept the unauthenticated connection open past the handshake timeout", what)
		}
	}

	t.Run("silent-client", func(t *testing.T) {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		expectDropped(t, conn, "client that never sends anything")
	})

	t.Run("stalled-after-version", func(t *testing.T) {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := io.WriteString(conn, "SSH-2.0-stall\r\n"); err != nil {
			t.Fatal(err)
		}
		expectDropped(t, conn, "client stalled in key exchange")
	})

	t.Run("established-session-outlives-deadline", func(t *testing.T) {
		client := dialSSH(t, addr, "long")
		defer client.Close()
		sess, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		defer sess.Close()
		var out syncBuffer
		sess.Stdout = &out
		in, _ := sess.StdinPipe()
		_ = sess.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
		if err := sess.Shell(); err != nil {
			t.Fatal(err)
		}
		waitForOutputContains(t, &out, "KEYS=0", 3*time.Second)
		time.Sleep(400 * time.Millisecond) // twice the handshake timeout
		_, _ = io.WriteString(in, "k")
		waitForOutputContains(t, &out, ">KEYS=1", 3*time.Second)
		_, _ = io.WriteString(in, "q")
		if err := sess.Wait(); err != nil {
			t.Fatalf("session after handshake deadline: %v", err)
		}
	})
}

// Environment forwarding is client-controlled. Every accepted env request is kept for the
// whole session, so without a bound a client grows the server's memory without limit before
// it even starts a shell. OpenSSH refuses env requests past 128 variables.
func TestEnvRequestsAreBounded(t *testing.T) {
	type envStats struct{ count, bytes int }
	statsCh := make(chan envStats, 1)
	handler := func(s *matrixssh.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		var st envStats
		for k, v := range s.Env {
			st.count++
			st.bytes += len(k) + len(v)
		}
		statsCh <- st
		return nil, nil
	}
	_, addr, _ := startTestServer(t, handler, matrixssh.Config{NoClientAuth: true})

	client := dialSSH(t, addr, "envflood")
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	const sent = 1000
	value := strings.Repeat("x", 4096)
	refused := 0
	for i := 0; i < sent; i++ {
		if err := sess.Setenv(fmt.Sprintf("FLOOD_%04d", i), value); err != nil {
			refused++
		}
	}
	// A client that stays within the limits must still be able to replace a variable.
	_ = sess.Setenv("FLOOD_0000", "replaced")
	if err := sess.Shell(); err != nil {
		t.Fatal(err)
	}

	var st envStats
	select {
	case st = <-statsCh:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not run")
	}
	const maxRetained = 64 << 10
	if st.bytes > maxRetained || st.count > 128 {
		t.Fatalf("server retained %d env variables (%d bytes) from %d requests (%d refused): env requests are unbounded",
			st.count, st.bytes, sent, refused)
	}
	if refused == 0 {
		t.Fatalf("all %d env requests were acknowledged although only %d variables were kept", sent, st.count)
	}
	if st.count == 0 {
		t.Fatal("no environment variable was kept at all")
	}
}

// IdleTimeout exists to reclaim sessions whose client went away. A client that stops reading
// (a suspended ssh process, a laptop that went to sleep, or a client that simply never answers)
// keeps the TCP connection up, so the session's final output and channel close are never
// taken. The session - and its MaxSessions slot - must still be released.
func TestIdleTimeoutReclaimsSessionOfUnresponsivePeer(t *testing.T) {
	quiet := func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("QUIET_APP")
	}
	streaming := func(c *matrix.Ctx) matrix.Node {
		n, set := matrix.UseStateFunc(c, 0)
		matrix.UseInterval(c, time.Millisecond, func() {
			set(func(v int) int { return v + 1 })
		})
		return matrix.Text("STREAMING_APP " + strings.Repeat(fmt.Sprintf("%06d ", n), 250))
	}

	for _, tc := range []struct {
		name   string
		app    func(*matrix.Ctx) matrix.Node
		marker string
	}{
		// The app produces nothing after its first frame: only the channel close goes unanswered.
		{"close-never-acknowledged", quiet, "QUIET_APP"},
		// The app keeps rendering: its output fills the peer's buffers and every write blocks.
		{"output-backpressure", streaming, "STREAMING_APP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ended atomic.Int32
			srv, err := matrixssh.NewServer(matrixssh.StaticHandler(tc.app, matrix.WithoutProbe()), matrixssh.Config{
				AutoGenerateHostKey: true,
				NoClientAuth:        true,
				MaxSessions:         1,
				IdleTimeout:         300 * time.Millisecond,
				OnSessionEnd:        func(*matrixssh.Session, error) { ended.Add(1) },
			})
			if err != nil {
				t.Fatal(err)
			}
			inner, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			serveOn(t, srv, smallBufferListener{inner})
			addr := inner.Addr().String()

			client, fc := dialFrozen(t, addr, "sleeper")
			sess, err := client.NewSession()
			if err != nil {
				t.Fatal(err)
			}
			var out syncBuffer
			sess.Stdout = &out
			// Keep stdin open: without a pipe the client sends EOF at once and the app quits.
			if _, err := sess.StdinPipe(); err != nil {
				t.Fatal(err)
			}
			if err := sess.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
				t.Fatal(err)
			}
			if err := sess.Shell(); err != nil {
				t.Fatal(err)
			}
			waitForOutputContains(t, &out, tc.marker, 3*time.Second)
			fc.freeze()

			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) && (srv.ActiveSessions() != 0 || ended.Load() != 1) {
				time.Sleep(10 * time.Millisecond)
			}
			if srv.ActiveSessions() != 0 || ended.Load() != 1 {
				t.Fatalf("IdleTimeout fired but the session of an unresponsive peer was never released (ActiveSessions=%d, OnSessionEnd calls=%d)",
					srv.ActiveSessions(), ended.Load())
			}

			// The slot is free again for everybody else.
			other := dialSSH(t, addr, "next")
			defer other.Close()
			s2, err := other.NewSession()
			if err != nil {
				t.Fatalf("slot of the reclaimed session was not released: %v", err)
			}
			_ = s2.Close()
		})
	}
}

// An authenticated connection (any connection, with NoClientAuth) that never opens a session
// is idle by any definition, yet with IdleTimeout configured it was kept forever: a client can
// pile up idle connections, each holding goroutines and buffers, without ever counting
// against MaxSessions.
func TestIdleTimeoutClosesConnectionsWithoutSessions(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		appHandle := matrix.UseApp(c)
		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			if e.Matches("q") {
				appHandle.Quit()
			}
		})
		return matrix.Text("CONN_IDLE_APP")
	}
	_, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{
		NoClientAuth: true,
		IdleTimeout:  200 * time.Millisecond,
	})

	waitClosed := func(t *testing.T, client *ssh.Client, what string) {
		t.Helper()
		done := make(chan struct{})
		go func() {
			_ = client.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = client.Close()
			<-done
			t.Fatalf("%s: connection was never closed despite IdleTimeout", what)
		}
	}

	t.Run("no-session-ever", func(t *testing.T) {
		client := dialSSH(t, addr, "lurker")
		waitClosed(t, client, "connection without sessions")
	})

	t.Run("after-last-session-ended", func(t *testing.T) {
		client := dialSSH(t, addr, "returning")
		sess, err := client.NewSession()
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
		waitForOutputContains(t, &out, "CONN_IDLE_APP", 3*time.Second)
		// A session that is in use keeps its connection: typing well past IdleTimeout.
		for i := 0; i < 6; i++ {
			time.Sleep(60 * time.Millisecond)
			_, _ = io.WriteString(in, "x")
		}
		_, _ = io.WriteString(in, "q")
		if err := sess.Wait(); err != nil {
			t.Fatalf("session ended with %v", err)
		}
		waitClosed(t, client, "connection whose last session ended")
	})
}

// Shutdown(ctx) promises to wait until sessions finish *or ctx expires*. A session whose
// goroutine does not return (application code that blocks, or a hook that hangs) must not keep
// Shutdown from returning once the deadline has passed.
func TestShutdownHonorsDeadlineWithStuckSession(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	doRelease := func() { releaseOnce.Do(func() { close(release) }) }
	defer doRelease()

	entered := make(chan struct{})
	var enteredOnce sync.Once
	handler := func(s *matrixssh.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		enteredOnce.Do(func() { close(entered) })
		<-release // application code that ignores s.Context
		return nil, nil
	}
	srv, err := matrixssh.NewServer(handler, matrixssh.Config{AutoGenerateHostKey: true, NoClientAuth: true})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	client := dialSSH(t, ln.Addr().String(), "stuck")
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if err := sess.Shell(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("handler not entered")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	shutDone := make(chan error, 1)
	start := time.Now()
	go func() { shutDone <- srv.Shutdown(ctx) }()

	select {
	case err := <-shutDone:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Shutdown = %v, want context.DeadlineExceeded", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Shutdown took %v with a 100ms deadline", elapsed)
		}
	case <-time.After(3 * time.Second):
		doRelease()
		<-shutDone
		t.Fatal("Shutdown ignored its deadline and blocked until the stuck session returned")
	}

	// The client is disconnected all the same.
	clientDone := make(chan struct{})
	go func() {
		_ = client.Wait()
		close(clientDone)
	}()
	select {
	case <-clientDone:
	case <-time.After(3 * time.Second):
		t.Fatal("client connection was not torn down after the Shutdown deadline")
	}
	if err := <-serveErr; !errors.Is(err, matrixssh.ErrServerClosed) {
		t.Fatalf("Serve = %v, want ErrServerClosed", err)
	}

	doRelease()
	waitForCondition(t, 3*time.Second, "stuck session to finish once released", func() bool {
		return srv.ActiveSessions() == 0
	})
}

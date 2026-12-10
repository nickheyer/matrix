package ssh_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/serve/ssh"
	"golang.org/x/crypto/ssh"
)

// Any client of a network transport (an anonymous one, with NoClientAuth) can open a bracketed
// paste and never close it. The core input parser used to append everything after ESC [ 200 ~
// to one buffer until ESC [ 201 ~ arrived, so the server process grew by every byte sent until
// it was killed - taking every other session with it. The parser now hands a large paste on in
// pieces (term.InputParser) and the engine's input queue holds the sender back.
func TestCoreUnterminatedPasteIsBounded(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node { return matrix.Text("PASTE_SINK") }
	_, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{NoClientAuth: true})

	client := dialSSH(t, addr, "paster")
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	var out syncBuffer
	sess.Stdout = &out
	in, err := sess.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := sess.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &out, "PASTE_SINK", 3*time.Second)

	heap := func() uint64 {
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return ms.HeapAlloc
	}
	before := heap()

	const sent = 64 << 20
	if _, err := io.WriteString(in, "\x1b[200~"); err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte("p"), 256<<10)
	for n := 0; n < sent; n += len(chunk) {
		if _, err := in.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	// Let the server consume what was sent (its channel window is only 2 MiB, so by now all
	// but the last window has been read by the engine).
	time.Sleep(500 * time.Millisecond)

	grown := int64(heap()) - int64(before)
	if grown > 16<<20 {
		t.Fatalf("server heap grew by %d MiB while a client streamed %d MiB into an unterminated paste: input is buffered without bound",
			grown>>20, sent>>20)
	}
}

// The engine used to read the terminal as fast as input arrived and queue every parsed event
// without limit, on the premise that a person cannot type faster than frames render. A network
// client is not a person: whenever a session's render loop fell behind (here: one slow key
// handler), the server kept draining the client and turned every input byte into a queued
// event, so memory grew with whatever the client sent. The engine's input queue is now bounded
// and holds the reader back, which closes the SSH channel window on the sender.
func TestCoreInputFloodIsBounded(t *testing.T) {
	stall := make(chan struct{})
	release := make(chan struct{})
	app := func(c *matrix.Ctx) matrix.Node {
		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			if e.Matches("b") {
				close(stall)
				<-release // one slow frame
			}
		})
		return matrix.Text("FLOOD_SINK")
	}
	_, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{NoClientAuth: true})

	client := dialSSH(t, addr, "flooder")
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	var out syncBuffer
	sess.Stdout = &out
	in, err := sess.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := sess.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &out, "FLOOD_SINK", 3*time.Second)

	heap := func() uint64 {
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return ms.HeapAlloc
	}
	_, _ = io.WriteString(in, "b")
	<-stall
	before := heap()

	// Writes that the server does not take (back-pressure) must not hang the test.
	const sent = 4 << 20
	go func() {
		chunk := bytes.Repeat([]byte("a"), 64<<10)
		for n := 0; n < sent; n += len(chunk) {
			if _, err := in.Write(chunk); err != nil {
				return
			}
		}
	}()
	time.Sleep(2 * time.Second)
	grown := int64(heap()) - int64(before)
	close(release)
	if grown > 32<<20 {
		t.Fatalf("server heap grew by %d MiB while one session's render loop was busy and its client sent %d MiB of keystrokes: input is queued without bound",
			grown>>20, sent>>20)
	}
}

func resizeViewChild(c *matrix.Ctx) matrix.Node {
	win := matrix.UseWindowSize(c)
	appHandle := matrix.UseApp(c)

	matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
		if e.Matches("q") {
			appHandle.Quit()
		}
	})

	return matrix.Text(fmt.Sprintf("SIZE=%dx%d", win.W, win.H))
}

func resizeBarrierParent(c *matrix.Ctx, readyCh chan struct{}) matrix.Node {
	var once sync.Once
	matrix.UseEffect(c, func() matrix.Cleanup {
		once.Do(func() {
			if readyCh != nil {
				close(readyCh)
			}
		})
		return nil
	}, matrix.OnMount)
	return matrix.FC0(resizeViewChild)
}

func TestIntegrationWindowChangeResize(t *testing.T) {
	readyCh := make(chan struct{})
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Memo(resizeBarrierParent, readyCh, func(_, _ chan struct{}) bool { return true })
	}

	_, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{
		NoClientAuth: true,
	})

	client := dialSSH(t, addr, "resizer")
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer session.Close()

	var stdout syncBuffer
	session.Stdout = &stdout
	stdin, err := session.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}

	if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
		t.Fatalf("RequestPty: %v", err)
	}
	if err := session.Shell(); err != nil {
		t.Fatalf("Shell: %v", err)
	}

	waitForOutputContains(t, &stdout, "SIZE=80x24", 2*time.Second)
	select {
	case <-readyCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for mount passive effects")
	}

	if err := session.WindowChange(42, 132); err != nil {
		t.Fatalf("WindowChange: %v", err)
	}
	waitForOutputContains(t, &stdout, "SIZE=132x42", 2*time.Second)

	_, _ = io.WriteString(stdin, "q")
	if err := session.Wait(); err != nil {
		t.Fatalf("session.Wait: %v", err)
	}
}

func TestIntegrationExecMiddlewareLifecycleAndUnknownRejections(t *testing.T) {
	var (
		started atomic.Bool
		ended   atomic.Bool
		endErr  atomic.Value
		mwTag   atomic.Value
	)

	mw := func(next matrixssh.Handler) matrixssh.Handler {
		return func(s *matrixssh.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
			mwTag.Store("mw-applied")
			return next(s)
		}
	}

	handler := matrixssh.Chain(func(s *matrixssh.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		return func(c *matrix.Ctx) matrix.Node {
			sess := matrixssh.UseSession(c)
			appHandle := matrix.UseApp(c)
			matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
				if e.Matches("q") {
					appHandle.Quit()
				}
			})
			return matrix.Text("CMD=" + strings.Join(sess.Command, "|"))
		}, []matrix.Option{matrix.WithoutProbe()}
	}, mw)

	_, addr, _ := startTestServer(t, handler, matrixssh.Config{
		NoClientAuth: true,
		OnSessionStart: func(s *matrixssh.Session) {
			started.Store(true)
		},
		OnSessionEnd: func(s *matrixssh.Session, err error) {
			if err != nil {
				endErr.Store(err)
			}
			ended.Store(true)
		},
	})

	client := dialSSH(t, addr, "ops")
	defer client.Close()

	// Unknown channel type must be rejected cleanly.
	if _, _, err := client.OpenChannel("direct-tcpip", []byte{}); err == nil {
		t.Fatal("expected unknown channel type to be rejected")
	}

	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer session.Close()

	// Unknown request type must be rejected cleanly.
	ok, err := session.SendRequest("x11-req", true, nil)
	if err != nil || ok {
		t.Fatalf("expected x11-req rejected (ok=false, err=nil), got ok=%v err=%v", ok, err)
	}

	var stdout syncBuffer
	session.Stdout = &stdout
	stdin, err := session.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := session.Start(`deploy --env prod "my app"`); err != nil {
		t.Fatalf("session.Start: %v", err)
	}

	waitForOutputContains(t, &stdout, "CMD=deploy|--env|prod|my app", 2*time.Second)

	// Unknown request while session is active must also be rejected cleanly.
	ok, err = session.SendRequest("unknown-active-req", true, nil)
	if err != nil || ok {
		t.Fatalf("expected active unknown request rejected, got ok=%v err=%v", ok, err)
	}

	_, _ = io.WriteString(stdin, "q")
	if err := session.Wait(); err != nil {
		t.Fatalf("session.Wait: %v", err)
	}

	waitForCondition(t, time.Second, "OnSessionEnd", func() bool { return ended.Load() })
	if !started.Load() {
		t.Fatal("expected OnSessionStart to run")
	}
	if v := mwTag.Load(); v != "mw-applied" {
		t.Fatalf("expected middleware tag, got %v", v)
	}
	if v := endErr.Load(); v != nil {
		t.Fatalf("expected nil session end error, got %v", v)
	}
}

func TestIntegrationPublicKeyAndPasswordAuth(t *testing.T) {
	allowedSigner, err := matrixssh.GenerateEd25519Signer()
	if err != nil {
		t.Fatal(err)
	}
	rejectedSigner, err := matrixssh.GenerateEd25519Signer()
	if err != nil {
		t.Fatal(err)
	}

	pubKeyCB, err := matrixssh.AuthorizedKeysCallback(ssh.MarshalAuthorizedKey(allowedSigner.PublicKey()))
	if err != nil {
		t.Fatal(err)
	}

	var (
		gotPubKey ssh.PublicKey
		gotFP     string
		mu        sync.Mutex
	)
	app := func(c *matrix.Ctx) matrix.Node {
		sess := matrixssh.UseSession(c)
		appHandle := matrix.UseApp(c)
		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			if e.Matches("q") {
				appHandle.Quit()
			}
		})
		mu.Lock()
		gotPubKey = sess.PublicKey
		if sess.Permissions != nil {
			gotFP = sess.Permissions.Extensions["pubkey-fp"]
		}
		mu.Unlock()
		return matrix.Text("AUTH_OK:" + sess.User)
	}

	_, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{
		PublicKeyCallback: pubKeyCB,
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if conn.User() == "pwuser" && string(password) == "s3cr3t" {
				return &ssh.Permissions{Extensions: map[string]string{"auth": "password"}}, nil
			}
			return nil, errors.New("bad password")
		},
		KeyboardInteractiveCallback: func(conn ssh.ConnMetadata, client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := client("test", "", []string{"PIN:"}, []bool{false})
			if err != nil || len(answers) != 1 || answers[0] != "4242" {
				return nil, errors.New("bad pin")
			}
			return nil, nil
		},
	})

	// 1. Unauthorized public key fails.
	if _, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            "keyuser",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(rejectedSigner)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}); err == nil {
		t.Fatal("expected rejected public key dial to fail")
	}

	// 2. Wrong password fails.
	if _, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            "pwuser",
		Auth:            []ssh.AuthMethod{ssh.Password("wrong")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}); err == nil {
		t.Fatal("expected wrong password dial to fail")
	}

	// 3. Authorized public key succeeds and populates Session.PublicKey & Permissions.
	cPub := dialSSH(t, addr, "keyuser", ssh.PublicKeys(allowedSigner))
	sPub, err := cPub.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var outPub syncBuffer
	sPub.Stdout = &outPub
	inPub, _ := sPub.StdinPipe()
	_ = sPub.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := sPub.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &outPub, "AUTH_OK:keyuser", 2*time.Second)
	_, _ = io.WriteString(inPub, "q")
	_ = sPub.Wait()
	_ = sPub.Close()
	_ = cPub.Close()

	mu.Lock()
	pk := gotPubKey
	fp := gotFP
	mu.Unlock()
	if pk == nil || !bytes.Equal(pk.Marshal(), allowedSigner.PublicKey().Marshal()) {
		t.Fatalf("Session.PublicKey did not match verified client key")
	}
	if fp != ssh.FingerprintSHA256(allowedSigner.PublicKey()) {
		t.Fatalf("unexpected pubkey-fp %q", fp)
	}

	// 4. Valid password succeeds.
	cPw := dialSSH(t, addr, "pwuser", ssh.Password("s3cr3t"))
	sPw, err := cPw.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var outPw syncBuffer
	sPw.Stdout = &outPw
	inPw, _ := sPw.StdinPipe()
	_ = sPw.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := sPw.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &outPw, "AUTH_OK:pwuser", 2*time.Second)
	_, _ = io.WriteString(inPw, "q")
	_ = sPw.Wait()
	_ = sPw.Close()
	_ = cPw.Close()

	// 5. Keyboard-interactive auth succeeds.
	cKI := dialSSH(t, addr, "kiuser", ssh.KeyboardInteractive(func(_, _ string, _ []string, _ []bool) ([]string, error) {
		return []string{"4242"}, nil
	}))
	sKI, err := cKI.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var outKI syncBuffer
	sKI.Stdout = &outKI
	inKI, _ := sKI.StdinPipe()
	_ = sKI.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := sKI.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &outKI, "AUTH_OK:kiuser", 2*time.Second)
	_, _ = io.WriteString(inKI, "q")
	_ = sKI.Wait()
	_ = sKI.Close()
	_ = cKI.Close()
}

func TestIntegrationMaxSessionsEnforcement(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		appHandle := matrix.UseApp(c)
		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			if e.Matches("q") {
				appHandle.Quit()
			}
		})
		return matrix.Text("ACTIVE_SESSION")
	}

	srv, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{
		NoClientAuth: true,
		MaxSessions:  2,
	})

	client := dialSSH(t, addr, "limituser")
	defer client.Close()

	openShell := func() (*ssh.Session, io.WriteCloser) {
		s, err := client.NewSession()
		if err != nil {
			t.Fatalf("NewSession: %v", err)
		}
		var out syncBuffer
		s.Stdout = &out
		in, _ := s.StdinPipe()
		if err := s.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
			t.Fatalf("RequestPty: %v", err)
		}
		if err := s.Shell(); err != nil {
			t.Fatalf("Shell: %v", err)
		}
		waitForOutputContains(t, &out, "ACTIVE_SESSION", 2*time.Second)
		return s, in
	}

	s1, in1 := openShell()
	s2, in2 := openShell()
	if got := srv.ActiveSessions(); got != 2 {
		t.Fatalf("ActiveSessions() = %d, want 2", got)
	}

	// 3rd session exceeds MaxSessions=2 and must be rejected cleanly.
	if s3, err := client.NewSession(); err == nil {
		_ = s3.Close()
		t.Fatal("expected 3rd session over MaxSessions=2 to be rejected")
	}

	// Close one session and verify slot becomes available again.
	_, _ = io.WriteString(in1, "q")
	_ = s1.Wait()
	_ = s1.Close()

	waitForCondition(t, 2*time.Second, "ActiveSessions() == 1", func() bool {
		return srv.ActiveSessions() == 1
	})

	s3, in3 := openShell()
	if got := srv.ActiveSessions(); got != 2 {
		t.Fatalf("ActiveSessions() = %d, want 2 after re-acquire", got)
	}

	_, _ = io.WriteString(in2, "q")
	_, _ = io.WriteString(in3, "q")
	_ = s2.Wait()
	_ = s3.Wait()
	_ = s2.Close()
	_ = s3.Close()
}

func TestIntegrationMultiTenantDevToolsDisabledByDefault(t *testing.T) {
	t.Setenv("MATRIX_DEVTOOLS_SOCK", "/tmp/nonexistent-matrix-devtools-test.sock")

	app := func(c *matrix.Ctx) matrix.Node {
		appHandle := matrix.UseApp(c)
		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			if e.Matches("q") {
				appHandle.Quit()
			}
		})
		// ToggleDevTools via F12 should be ignored when EnableDevTools is false; render stays clean.
		return matrix.Text("TENANT_OK")
	}

	_, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{
		NoClientAuth: true,
	})

	client := dialSSH(t, addr, "tenant")
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	var stdout syncBuffer
	session.Stdout = &stdout
	stdin, _ := session.StdinPipe()
	_ = session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &stdout, "TENANT_OK", 2*time.Second)

	// Send F12 escape sequence; DevTools must NOT open in default multi-tenant config.
	_, _ = io.WriteString(stdin, "\x1b[24~")
	time.Sleep(40 * time.Millisecond)
	if strings.Contains(stripANSI(stdout.String()), "DevTools") {
		t.Fatalf("expected DevTools to stay disabled by default, got %q", stripANSI(stdout.String()))
	}

	_, _ = io.WriteString(stdin, "q")
	_ = session.Wait()
}

func TestIntegrationAbruptDisconnectAndGracefulShutdownNoLeaks(t *testing.T) {
	// Warm up and settle baseline goroutine count before running leak-sensitive tests.
	runtime.GC()
	time.Sleep(30 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	var endedCount atomic.Int32
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("LONG_RUNNING_APP")
	}

	srv, err := matrixssh.NewServer(
		matrixssh.StaticHandler(app, matrix.WithoutProbe()),
		matrixssh.Config{
			AutoGenerateHostKey: true,
			NoClientAuth:        true,
			OnSessionEnd: func(*matrixssh.Session, error) {
				endedCount.Add(1)
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ln)
	}()

	addr := ln.Addr().String()

	// 1. Abrupt client disconnect cleans up session without leaks.
	c1 := dialSSH(t, addr, "abrupt")
	s1, err := c1.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var out1 syncBuffer
	s1.Stdout = &out1
	in1, err := s1.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = s1.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := s1.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &out1, "LONG_RUNNING_APP", 2*time.Second)

	_ = in1.Close()
	_ = s1.Close()
	_ = c1.Close()

	waitForCondition(t, 2*time.Second, "abrupt session cleanup", func() bool {
		return srv.ActiveSessions() == 0 && endedCount.Load() == 1
	})

	// 2. Graceful Shutdown while active session is connected.
	c2 := dialSSH(t, addr, "active")
	s2, err := c2.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var out2 syncBuffer
	s2.Stdout = &out2
	in2, err := s2.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = s2.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := s2.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &out2, "LONG_RUNNING_APP", 2*time.Second)

	shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer shutCancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-serveErrCh; !errors.Is(err, matrixssh.ErrServerClosed) {
		t.Fatalf("Serve returned %v, want ErrServerClosed", err)
	}
	if got := srv.ActiveSessions(); got != 0 {
		t.Fatalf("ActiveSessions after Shutdown = %d, want 0", got)
	}
	if endedCount.Load() != 2 {
		t.Fatalf("expected 2 OnSessionEnd invocations, got %d", endedCount.Load())
	}

	_ = in2.Close()
	_ = s2.Close()
	_ = c2.Close()

	waitForCondition(t, 2*time.Second, "goroutines return to baseline", func() bool {
		runtime.GC()
		return runtime.NumGoroutine() <= baseline
	})
}

func TestIntegrationIdleTimeout(t *testing.T) {
	var ended atomic.Bool
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("IDLE_WATCH")
	}

	srv, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{
		NoClientAuth: true,
		IdleTimeout:  80 * time.Millisecond,
		OnSessionEnd: func(*matrixssh.Session, error) {
			ended.Store(true)
		},
	})

	client := dialSSH(t, addr, "idleuser")
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	var stdout syncBuffer
	session.Stdout = &stdout
	stdin, _ := session.StdinPipe()
	_ = session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &stdout, "IDLE_WATCH", 2*time.Second)

	// Periodic keystrokes keep the session alive past IdleTimeout.
	for i := 0; i < 3; i++ {
		time.Sleep(45 * time.Millisecond)
		_, _ = io.WriteString(stdin, "a")
	}
	if ended.Load() {
		t.Fatal("session should remain alive while receiving input")
	}

	// Stop sending input; IdleTimeout cancels the session cleanly.
	waitForCondition(t, 2*time.Second, "idle timeout exit", func() bool {
		return ended.Load() && srv.ActiveSessions() == 0
	})
	if err := session.Wait(); err != nil {
		t.Fatalf("expected clean exit-status on idle timeout, got %v", err)
	}
}

func TestIntegrationListenAndServe(t *testing.T) {
	// Grab an ephemeral free port, release it, and immediately test ListenAndServe.
	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probeLn.Addr().String()
	_ = probeLn.Close()

	app := func(c *matrix.Ctx) matrix.Node {
		appHandle := matrix.UseApp(c)
		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			if e.Matches("q") {
				appHandle.Quit()
			}
		})
		return matrix.Text("LISTEN_AND_SERVE_OK")
	}

	srv, err := matrixssh.NewServer(matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{
		Addr:                addr,
		AutoGenerateHostKey: true,
		NoClientAuth:        true,
	})
	if err != nil {
		t.Fatal(err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()

	var client *ssh.Client
	waitForCondition(t, 2*time.Second, "ListenAndServe dial ready", func() bool {
		c, dialErr := ssh.Dial("tcp", addr, &ssh.ClientConfig{
			User:            "ls",
			HostKeyCallback: ssh.InsecureIgnoreHostKey(),
			Timeout:         500 * time.Millisecond,
		})
		if dialErr != nil {
			return false
		}
		client = c
		return true
	})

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
	waitForOutputContains(t, &out, "LISTEN_AND_SERVE_OK", 2*time.Second)
	_, _ = io.WriteString(in, "q")
	_ = sess.Wait()
	_ = sess.Close()
	_ = client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-errCh; !errors.Is(err, matrixssh.ErrServerClosed) {
		t.Fatalf("ListenAndServe returned %v, want ErrServerClosed", err)
	}
}

func TestIntegrationEdgeCasesNilRootPreShellAndRawHandshakeAbort(t *testing.T) {
	hostKey, err := matrixssh.GenerateEd25519Signer()
	if err != nil {
		t.Fatal(err)
	}

	var nilEnded atomic.Bool
	handler := func(s *matrixssh.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		if s.User == "nilroot" {
			return nil, nil
		}
		return func(c *matrix.Ctx) matrix.Node {
			win := matrix.UseWindowSize(c)
			appHandle := matrix.UseApp(c)
			matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
				if e.Matches("q") {
					appHandle.Quit()
				}
			})
			return matrix.Text(fmt.Sprintf("PRE_RESIZE=%dx%d", win.W, win.H))
		}, []matrix.Option{matrix.WithoutProbe()}
	}

	srv, addr, serveErrCh := startTestServer(t, handler, matrixssh.Config{
		HostKey:      hostKey,
		NoClientAuth: true,
		OnSessionEnd: func(s *matrixssh.Session, err error) {
			if s.User == "nilroot" && err != nil {
				nilEnded.Store(true)
			}
		},
	})

	// 1. Handler returning nil root exits cleanly with exit-status 1 (*ssh.ExitError).
	cNil := dialSSH(t, addr, "nilroot")
	sNil, err := cNil.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	inNil, _ := sNil.StdinPipe()
	// Exercise pre-shell window-change and invalid exec payload before shell.
	_ = sNil.WindowChange(28, 90)
	ok, _ := sNil.SendRequest("exec", true, []byte{0x01})
	if ok {
		t.Fatal("expected malformed exec payload to be rejected")
	}
	if err := sNil.Shell(); err != nil {
		t.Fatal(err)
	}
	waitErr := sNil.Wait()
	var exitErr *ssh.ExitError
	if !errors.As(waitErr, &exitErr) || exitErr.ExitStatus() != 1 {
		t.Fatalf("expected exit-status 1 on nil root, got %v", waitErr)
	}
	_ = inNil.Close()
	_ = sNil.Close()
	_ = cNil.Close()
	waitForCondition(t, time.Second, "nilroot OnSessionEnd", func() bool { return nilEnded.Load() })

	// 2. Client closes session BEFORE sending shell/exec.
	cPreClose := dialSSH(t, addr, "preclose")
	sPreClose, err := cPreClose.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	_ = sPreClose.WindowChange(33, 105)
	_ = sPreClose.Close()
	waitForCondition(t, time.Second, "ActiveSessions() == 0 after pre-shell close", func() bool {
		return srv.ActiveSessions() == 0
	})
	_ = cPreClose.Close()

	// 3. Raw TCP client stalled mid-handshake is aborted cleanly by Shutdown.
	rawConn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer rawConn.Close()
	time.Sleep(20 * time.Millisecond)

	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown with raw stalled conn: %v", err)
	}
	if err := <-serveErrCh; !errors.Is(err, matrixssh.ErrServerClosed) {
		t.Fatalf("Serve returned %v, want ErrServerClosed", err)
	}
}

func TestIntegrationShutdownDeadlineExpiryForcesConnectionTeardown(t *testing.T) {
	handlerEntered := make(chan struct{})
	var enteredOnce sync.Once

	handler := func(s *matrixssh.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		enteredOnce.Do(func() {
			close(handlerEntered)
		})
		// Deliberately ignore s.Context so Shutdown deadline must expire and
		// force-close the underlying SSH connection to unblock Read.
		buf := make([]byte, 16)
		for {
			if _, err := s.Terminal.Read(buf); err != nil {
				break
			}
		}
		return nil, nil
	}

	srv, err := matrixssh.NewServer(handler, matrixssh.Config{
		AutoGenerateHostKey: true,
		NoClientAuth:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ln)
	}()

	client := dialSSH(t, ln.Addr().String(), "stuck")
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	stdin, err := sess.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	if err := sess.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := sess.Shell(); err != nil {
		t.Fatal(err)
	}

	select {
	case <-handlerEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stuck session handler")
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	shutErr := srv.Shutdown(shutCtx)
	if !errors.Is(shutErr, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() = %v, want context.DeadlineExceeded", shutErr)
	}

	clientDone := make(chan error, 1)
	go func() {
		clientDone <- client.Wait()
	}()
	select {
	case <-clientDone:
	case <-time.After(2 * time.Second):
		t.Fatal("expected active SSH client connection to be forcibly torn down after Shutdown deadline")
	}

	if err := <-serveErrCh; !errors.Is(err, matrixssh.ErrServerClosed) {
		t.Fatalf("Serve returned %v, want ErrServerClosed", err)
	}
	if got := srv.ActiveSessions(); got != 0 {
		t.Fatalf("ActiveSessions() = %d, want 0", got)
	}
}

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

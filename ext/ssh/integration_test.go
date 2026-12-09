package ssh_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/ext/ssh"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"golang.org/x/crypto/ssh"
)

var ansiRegexp = regexp.MustCompile(`\x1b\[[0-9;?<>]*[a-zA-Z]|\x1b\][^\x07]*\x07|\x1b_[^\x1b]*\x1b\\|\x1bP[^\x1b]*\x1b\\`)

func stripANSI(s string) string {
	return ansiRegexp.ReplaceAllString(s, "")
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out after %v waiting for %s", timeout, desc)
}

func waitForOutputContains(t *testing.T, buf *syncBuffer, want string, timeout time.Duration) {
	t.Helper()
	waitForCondition(t, timeout, fmt.Sprintf("output containing %q", want), func() bool {
		raw := buf.String()
		return strings.Contains(raw, want) || strings.Contains(stripANSI(raw), want)
	})
}

func startTestServer(t *testing.T, handler matrixssh.Handler, cfg matrixssh.Config) (*matrixssh.Server, string, <-chan error) {
	t.Helper()
	if cfg.HostKey == nil && cfg.HostKeyPath == "" {
		cfg.AutoGenerateHostKey = true
	}
	if cfg.ProbeTimeout == 0 {
		cfg.ProbeTimeout = 20 * time.Millisecond
	}
	srv, err := matrixssh.NewServer(handler, cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	errCh := make(chan error, 1)
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		errCh <- srv.Serve(ln)
	}()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		<-doneCh
	})
	return srv, ln.Addr().String(), errCh
}

func dialSSH(t *testing.T, addr, user string, auth ...ssh.AuthMethod) *ssh.Client {
	t.Helper()
	client, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            user,
		Auth:            auth,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         3 * time.Second,
	})
	if err != nil {
		t.Fatalf("ssh.Dial(%s): %v", addr, err)
	}
	return client
}

func TestIntegrationPTYEnvShellAndSessionContext(t *testing.T) {
	var (
		capturedCaps term.Capabilities
		capsMu       sync.Mutex
	)

	app := func(c *matrix.Ctx) matrix.Node {
		sess := matrixssh.UseSession(c)
		win := matrix.UseWindowSize(c)
		appHandle := matrix.UseApp(c)

		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			if e.Matches("q") {
				appHandle.Quit()
			}
		})

		capsMu.Lock()
		if sess != nil && sess.Terminal != nil {
			capturedCaps = sess.Terminal.Capabilities()
		}
		capsMu.Unlock()

		return matrix.Text(fmt.Sprintf(
			"user=%s term=%s color=%s custom=%s size=%dx%d remote=%v",
			sess.User,
			sess.Term,
			sess.Env["COLORTERM"],
			sess.Env["MATRIX_VAR"],
			win.W, win.H,
			sess.RemoteAddr != nil,
		))
	}

	_, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithTitle("Matrix SSH Title")), matrixssh.Config{
		NoClientAuth: true,
		ProbeTimeout: matrixssh.DefaultProbeTimeout, // Exercises default 350ms probe window end-to-end
	})

	client := dialSSH(t, addr, "alice")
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

	if err := session.Setenv("COLORTERM", "truecolor"); err != nil {
		t.Fatalf("Setenv COLORTERM: %v", err)
	}
	if err := session.Setenv("MATRIX_VAR", "hello-env"); err != nil {
		t.Fatalf("Setenv MATRIX_VAR: %v", err)
	}
	if err := session.RequestPty("xterm-256color", 30, 100, ssh.TerminalModes{}); err != nil {
		t.Fatalf("RequestPty: %v", err)
	}
	if err := session.Shell(); err != nil {
		t.Fatalf("Shell: %v", err)
	}

	waitForOutputContains(t, &stdout, "user=alice term=xterm-256color color=truecolor custom=hello-env size=100x30 remote=true", 3*time.Second)

	rawOut := stdout.String()
	if !strings.Contains(rawOut, term.FormatWindowTitle("Matrix SSH Title")) {
		t.Fatalf("expected OSC 2 window title in output, got %q", rawOut)
	}
	if !strings.Contains(rawOut, term.SeqEnterAltScreen) {
		t.Fatalf("expected SeqEnterAltScreen in output")
	}

	capsMu.Lock()
	caps := capturedCaps
	capsMu.Unlock()
	if !caps.InSSH || caps.ColorProfile != style.ProfileTrueColor || caps.CellWidthPx != 8 || caps.CellHeightPx != 8 {
		t.Fatalf("unexpected captured capabilities: %+v", caps)
	}

	// Quit cleanly and verify exit-status 0 + terminal restore sequence.
	if _, err := io.WriteString(stdin, "q"); err != nil {
		t.Fatalf("write quit key: %v", err)
	}
	if err := session.Wait(); err != nil {
		t.Fatalf("expected clean exit-status 0, got %v", err)
	}
	if !strings.Contains(stdout.String(), term.SeqExitAltScreen) {
		t.Fatalf("expected SeqExitAltScreen on clean exit")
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

func TestIntegrationKeystrokeRoundTrip(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		count, updateCount := matrix.UseStateFunc(c, 0)
		appHandle := matrix.UseApp(c)

		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			switch {
			case e.Matches("k"):
				updateCount(func(n int) int { return n + 1 })
			case e.Matches("q"):
				appHandle.Quit()
			}
		})

		// Prefix grows with count so DiffRenderer emits the full COUNT=N token on every update.
		return matrix.Text(strings.Repeat(">", count) + fmt.Sprintf("COUNT=%d", count))
	}

	_, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{
		NoClientAuth: true,
	})

	client := dialSSH(t, addr, "bob")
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

	waitForOutputContains(t, &stdout, "COUNT=0", 2*time.Second)

	if _, err := io.WriteString(stdin, "kk"); err != nil {
		t.Fatalf("write keys: %v", err)
	}
	waitForOutputContains(t, &stdout, ">>COUNT=2", 2*time.Second)

	_, _ = io.WriteString(stdin, "q")
	if err := session.Wait(); err != nil {
		t.Fatalf("session.Wait: %v", err)
	}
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

func TestIntegrationStdinEOFAutoQuit(t *testing.T) {
	var ended atomic.Bool
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("EOF_AUTO_QUIT")
	}

	srv, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{
		NoClientAuth: true,
		OnSessionEnd: func(*matrixssh.Session, error) {
			ended.Store(true)
		},
	})

	client := dialSSH(t, addr, "eofuser")
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	var stdout syncBuffer
	session.Stdout = &stdout
	stdin, err := session.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &stdout, "EOF_AUTO_QUIT", 2*time.Second)

	// Closing stdin sends SSH_MSG_CHANNEL_EOF -> SSHTerminal.Read returns io.EOF -> Matrix auto-quits.
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(); err != nil {
		t.Fatalf("expected clean exit-status on stdin EOF, got %v", err)
	}
	waitForCondition(t, 2*time.Second, "session cleanup after stdin EOF", func() bool {
		return ended.Load() && srv.ActiveSessions() == 0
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

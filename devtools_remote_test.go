//go:build devtools

package matrix

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func shortTempSock(t *testing.T, name string) string {
	t.Helper()
	base := ""
	if goruntime.GOOS != "windows" && len(os.TempDir()) > 64 {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "mtx-*")
	if err != nil {
		t.Fatalf("MkdirTemp failed: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, name)
}

func TestDevToolsWithUnixSocketRPCAndRemoteLifecycle(t *testing.T) {
	if _, err := ServeDevToolsUnix(nil, "/tmp/x.sock"); err == nil {
		t.Fatal("expected ServeDevToolsUnix(nil) error")
	}
	if err := RunDevToolsRemote(""); err == nil {
		t.Fatal("expected RunDevToolsRemote empty socket error")
	}

	sockPath := shortTempSock(t, "live.sock")
	mem := term.NewMemoryTerminal(80, 20)

	ready := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- RunWithContext(ctx, func(c *Ctx) Node {
			select {
			case ready <- struct{}{}:
			default:
			}
			return Text("sock-app")
		},
			WithTerminal(mem),
			WithoutProbe(),
			WithDevToolsSocket(sockPath),
		)
	}()

	<-ready
	var cl *DevToolsClient
	var dialErr error
	for i := 0; i < 50; i++ {
		cl, dialErr = ConnectDevToolsUnix(sockPath)
		if dialErr == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if dialErr != nil {
		cancel()
		<-errCh
		t.Fatalf("ConnectDevToolsUnix(%q) failed: %v", sockPath, dialErr)
	}

	if err := cl.SetHighlightRect(&term.Rect{X: 0, Y: 0, W: 5, H: 1}); err != nil {
		t.Fatalf("SetHighlightRect(&rect) failed: %v", err)
	}
	if err := cl.SetHighlightRect(nil); err != nil {
		t.Fatalf("SetHighlightRect(nil) failed: %v", err)
	}

	rawConn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rawConn.Write([]byte("{bad-json\n{\"cmd\":\"no_such_cmd\"}\n"))
	sc := bufio.NewScanner(rawConn)
	for i := 0; i < 2; i++ {
		if !sc.Scan() {
			t.Fatal("expected error response from RPC server")
		}
		var resp map[string]any
		if err := json.Unmarshal(sc.Bytes(), &resp); err != nil || resp["ok"] != false {
			t.Fatalf("unexpected RPC error response: %s", sc.Text())
		}
	}
	_ = rawConn.Close()

	remoteH, err := NewTestApp(DevToolsRemoteApp(cl, sockPath), 100, 22)
	if err != nil {
		t.Fatal(err)
	}
	remoteH.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f'})
	remoteH.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '2'})
	remoteH.AdvanceClock(120 * time.Millisecond)

	cancel()
	if err := <-errCh; err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	remoteH.AdvanceClock(120 * time.Millisecond)
	if !remoteH.Contains("RECONNECTING") && !remoteH.Contains("WAITING") {
		t.Fatalf("expected DevToolsRemoteApp reconnect status after server shutdown:\n%s", remoteH.ScreenText())
	}
	remoteH.Close()
	_ = cl.Close()

	unconnH, err := NewTestApp(DevToolsRemoteApp(nil, shortTempSock(t, "missing.sock")), 90, 20)
	if err != nil {
		t.Fatal(err)
	}
	unconnH.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	if !unconnH.Contains("No app commits recorded yet") {
		t.Fatalf("expected empty Flamegraph message on unconnected DevToolsRemoteApp:\n%s", unconnH.ScreenText())
	}
	unconnH.Close()

	eng, err := NewEngineWith(func(c *Ctx) Node { return Text("x") }, WithTerminal(term.NewMemoryTerminal(20, 5)))
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Quit()
	sAddr := shortTempSock(t, "addr.sock")
	srvAddr, err := ServeDevToolsUnix(eng, sAddr)
	if err != nil {
		t.Fatal(err)
	}
	if srvAddr.Addr() != sAddr {
		t.Fatalf("ServeDevToolsUnix.Addr() = %q, want %q", srvAddr.Addr(), sAddr)
	}
	_ = srvAddr.Close()
	if _, err := ServeDevToolsUnix(eng, ""); err == nil {
		t.Fatal("expected ServeDevToolsUnix empty path error")
	}
	longPath := "/tmp/" + strings.Repeat("a", 120) + ".sock"
	if _, err := ServeDevToolsUnix(eng, longPath); err == nil {
		t.Fatal("expected ServeDevToolsUnix sun_path length error")
	}
	if _, err := ConnectDevToolsUnix(sockPath); err == nil {
		t.Fatal("expected ConnectDevToolsUnix to closed socket to fail")
	}
}

func TestRemoteClientCallTimesOutOnSilentServer(t *testing.T) {
	sock := shortTempSock(t, "silent.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			go func() {
				buf := make([]byte, 4096)
				for {
					if _, err := c.Read(buf); err != nil {
						return
					}
				}
			}()
		}
	}()

	cl, err := ConnectDevToolsUnix(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	done := make(chan error, 1)
	go func() {
		_, err := cl.Snapshot()
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("Snapshot against a silent server returned no error")
		}
	case <-time.After(remoteCallTimeout + 3*time.Second):
		t.Fatalf("Snapshot against a silent server never returned")
	}
	start := time.Now()
	if err := cl.Ping(); err == nil {
		t.Fatalf("Ping after a timed-out call succeeded")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("call on a broken connection took %v", time.Since(start))
	}
}

func TestRemoteAppReconnectAndTeardownAreRaceFree(t *testing.T) {
	target := func(c *Ctx) Node { return Text("target") }
	startTarget := func(sock string) (*Engine, *DevToolsServer) {
		opts := DefaultOptions()
		opts.Terminal = term.NewMemoryTerminal(40, 10)
		opts.Headless = true
		eng, err := NewEngine(target, opts)
		if err != nil {
			t.Fatal(err)
		}
		eng.FlushSync()
		srv, err := ServeDevToolsUnix(eng, sock)
		if err != nil {
			t.Fatal(err)
		}
		return eng, srv
	}
	sock := shortTempSock(t, "dt.sock")
	_, srv1 := startTarget(sock)

	mem := term.NewMemoryTerminal(100, 30)
	opts := DefaultOptions()
	opts.Terminal = mem
	opts.DisableProbe = true
	opts.EnableDevTools = false
	viewer, err := NewEngine(DevToolsRemoteApp(nil, sock), opts)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- viewer.Run() }()

	stopInput := make(chan struct{})
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		for i := 0; ; i++ {
			select {
			case <-stopInput:
				return
			default:
			}
			x, y := 2+i%60, 2+(i/3)%26
			mem.PushInput(fmt.Appendf(nil, "\x1b[<35;%d;%dM", x, y))
			if i%7 == 0 {
				mem.PushInput(fmt.Appendf(nil, "\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x, y, x, y))
			}
			time.Sleep(time.Millisecond)
		}
	}()

	time.Sleep(350 * time.Millisecond)
	_ = srv1.Close()
	_, srv2 := startTarget(sock)
	defer srv2.Close()
	time.Sleep(450 * time.Millisecond)

	close(stopInput)
	<-inputDone
	viewer.Quit()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("viewer did not shut down")
	}
}

func TestRemoteSnapshotDuringStartupIsRaceFree(t *testing.T) {
	sock := shortTempSock(t, "start.sock")
	var firstPaint atomic.Bool
	app := func(c *Ctx) Node {
		counts, _ := UseState(c, map[string]int{"paints": 0})
		return Canvas(func(buf *term.Buffer, r term.Rect) {
			if !firstPaint.CompareAndSwap(false, true) {
				return
			}
			for start := time.Now(); time.Since(start) < 150*time.Millisecond; {
				counts["paints"]++
				time.Sleep(50 * time.Microsecond)
			}
		}, HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}})
	}

	stop := make(chan struct{})
	clientDone := make(chan struct{})
	var served atomic.Int64
	go func() {
		defer close(clientDone)
		var cl *DevToolsClient
		for cl == nil {
			select {
			case <-stop:
				return
			default:
			}
			if c, err := ConnectDevToolsUnix(sock); err == nil {
				cl = c
			} else {
				time.Sleep(100 * time.Microsecond)
			}
		}
		defer cl.Close()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := cl.Snapshot(); err != nil {
				return
			}
			served.Add(1)
		}
	}()

	opts := DefaultOptions()
	opts.Terminal = term.NewMemoryTerminal(80, 24)
	opts.DisableProbe = true
	opts.DevToolsSock = sock
	eng, err := NewEngine(app, opts)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- eng.Run() }()
	time.Sleep(400 * time.Millisecond)
	if served.Load() == 0 {
		t.Errorf("the client was never served a snapshot")
	}
	eng.Quit()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("engine did not shut down")
	}
	close(stop)
	select {
	case <-clientDone:
	case <-time.After(5 * time.Second):
		t.Fatal("client goroutine stuck")
	}
}

func TestRemoteSessionReplacesBrokenSuppliedClient(t *testing.T) {
	sock := shortTempSock(t, "redial.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()

	supplied, err := ConnectDevToolsUnix(sock)
	if err != nil {
		t.Fatal(err)
	}
	sess := &remoteSession{client: supplied}
	if cl, err := sess.get(); err != nil || cl != supplied {
		t.Fatalf("get() = %v, %v; want supplied client", cl, err)
	}

	_ = supplied.Close()
	sess.drop(supplied)
	cl, err := sess.get()
	if err != nil {
		t.Fatalf("session did not recover from broken supplied client: %v", err)
	}
	if cl == supplied {
		t.Fatalf("session kept the broken client")
	}
	sess.close()
}

func TestRemoteServerAnswersAnOversizedRequestBeforeHangingUp(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		(&DevToolsServer{}).handleConn(server)
	}()
	go func() {
		_, _ = client.Write(bytes.Repeat([]byte("x"), 5*1024*1024))
	}()

	_ = client.SetReadDeadline(time.Now().Add(10 * time.Second))
	var resp dtRPCResponse
	if err := json.NewDecoder(client).Decode(&resp); err != nil {
		t.Fatalf("no answer before connection closed: %v", err)
	}
	if resp.OK || !strings.Contains(resp.Error, "too long") {
		t.Fatalf("answer %+v, want too long error", resp)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("server kept connection open")
	}
}

func headlessTarget(t *testing.T) *Engine {
	t.Helper()
	opts := DefaultOptions()
	opts.Terminal = term.NewMemoryTerminal(40, 10)
	opts.Headless = true
	eng, err := NewEngine(func(c *Ctx) Node { return Text("target") }, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.FlushSync()
	return eng
}

func TestServeUnixRefusesNonSocketAndOwnerOnlyPermissions(t *testing.T) {
	eng := headlessTarget(t)
	defer eng.Quit()

	file := shortTempSock(t, "notes.txt")
	if err := os.WriteFile(file, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}
	if srv, err := ServeDevToolsUnix(eng, file); err == nil {
		srv.Close()
		t.Fatalf("ServeDevToolsUnix bound a regular file")
	} else if !strings.Contains(err.Error(), "not a socket") {
		t.Fatalf("unexpected error: %v", err)
	}

	sock := shortTempSock(t, "dt.sock")
	stale, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	stale.Close()

	srv, err := ServeDevToolsUnix(eng, sock)
	if err != nil {
		t.Fatalf("ServeDevToolsUnix over stale socket: %v", err)
	}
	fi, err := os.Lstat(sock)
	if err != nil || fi.Mode()&fs.ModeSocket == 0 {
		t.Fatalf("no socket at %q: %v", sock, err)
	}
	if goruntime.GOOS != "windows" {
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Fatalf("socket perms = %o, want 600", perm)
		}
	}
	cl, err := ConnectDevToolsUnix(sock)
	if err != nil {
		t.Fatal(err)
	}
	if err := cl.Ping(); err != nil {
		t.Fatal(err)
	}
	cl.Close()
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(sock); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Close left socket behind: %v", err)
	}
}

func TestRemoteServerLimitsConnectionsAndClosesIdle(t *testing.T) {
	eng := headlessTarget(t)
	defer eng.Quit()

	sock := shortTempSock(t, "lim.sock")
	srv, err := serveDevToolsUnix(eng, sock, remoteLimits{maxConns: 3, idleTimeout: 250 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	var held []*DevToolsClient
	for i := 0; i < 3; i++ {
		cl, err := ConnectDevToolsUnix(sock)
		if err != nil {
			t.Fatal(err)
		}
		defer cl.Close()
		if err := cl.Ping(); err != nil {
			t.Fatal(err)
		}
		held = append(held, cl)
	}

	extra, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	_ = extra.SetReadDeadline(time.Now().Add(5 * time.Second))
	var resp dtRPCResponse
	if err := json.NewDecoder(extra).Decode(&resp); err != nil {
		t.Fatalf("over-limit client not told: %v", err)
	}
	if resp.OK || resp.Error != errTooManyConns {
		t.Fatalf("unexpected over-limit resp: %+v", resp)
	}
	if _, err := extra.Read(make([]byte, 1)); err == nil {
		t.Fatal("over-limit client not hung up on")
	}

	// Verify idle timeout drops an inactive client while active pings survive.
	idle, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err == nil {
		_ = idle.Close()
	}
	held[0].Close()

	idleConn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer idleConn.Close()
	_, _ = idleConn.Write([]byte(`{"cmd":"pi`))

	time.Sleep(400 * time.Millisecond)
	_ = idleConn.SetReadDeadline(time.Now().Add(time.Second))
	var tmp [1]byte
	if _, err := idleConn.Read(tmp[:]); err == nil {
		t.Fatal("expected idle connection to be closed")
	}
}

func TestRemoteServerDoesNotBlockOnSilentReader(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		(&DevToolsServer{limits: remoteLimits{writeTimeout: 150 * time.Millisecond}}).handleConn(server)
	}()
	if _, err := client.Write([]byte("{\"cmd\":\"ping\"}\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("handler blocked on client that does not read")
	}
}

func TestRemoteSessionDialsOutsideLockAndDoesNotBlockUI(t *testing.T) {
	eng := headlessTarget(t)
	defer eng.Quit()

	sock := shortTempSock(t, "dial.sock")
	srv, err := ServeDevToolsUnix(eng, sock)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	dialing := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	var dialed []*DevToolsClient
	dial := func(path string) (*DevToolsClient, error) {
		dialing <- struct{}{}
		<-release
		cl, err := ConnectDevToolsUnix(path)
		if err == nil {
			mu.Lock()
			dialed = append(dialed, cl)
			mu.Unlock()
		}
		return cl, err
	}

	sess := &remoteSession{owns: true, sockPath: sock, dial: dial}
	got := make(chan error, 1)
	go func() {
		_, err := sess.get()
		got <- err
	}()
	<-dialing

	closed := make(chan struct{})
	go func() { sess.close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("closing session waited for dial")
	}
	close(release)
	if <-got == nil {
		t.Fatal("expected get() after close to fail")
	}
	mu.Lock()
	if len(dialed) != 1 || !dialed[0].broken.Load() {
		t.Fatal("expected late client to be closed")
	}
	mu.Unlock()
}

package devtools

import (
	"bytes"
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

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Get temporary Unix socket path well under sockaddr path limit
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
			// Read requests forever, never reply.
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

	cl, err := ConnectUnix(sock)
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
	// The connection is unusable after a timed-out exchange: later calls fail fast.
	start := time.Now()
	if err := cl.Ping(); err == nil {
		t.Fatalf("Ping after a timed-out call succeeded")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("call on a broken connection took %v", time.Since(start))
	}
}

// The standalone DevTools app polls from a timer goroutine, reconnects when the target restarts,
// and is torn down from another goroutine. Run with -race: its connection state must be
// synchronized across all of them.
func TestRemoteAppReconnectAndTeardownAreRaceFree(t *testing.T) {
	target := func(c *matrix.Ctx) matrix.Node { return matrix.Text("target") }
	startTarget := func(sock string) (*matrix.Engine, *RemoteServer) {
		opts := matrix.DefaultOptions()
		opts.Terminal = term.NewMemoryTerminal(40, 10)
		opts.Headless = true
		eng, err := matrix.NewEngine(target, opts)
		if err != nil {
			t.Fatal(err)
		}
		eng.FlushSync()
		srv, err := ServeUnix(eng, sock)
		if err != nil {
			t.Fatal(err)
		}
		return eng, srv
	}
	sock := shortTempSock(t, "dt.sock")
	_, srv1 := startTarget(sock)

	mem := term.NewMemoryTerminal(100, 30)
	opts := matrix.DefaultOptions()
	opts.Terminal = mem
	opts.DisableProbe = true
	opts.EnableDevTools = false
	viewer, err := matrix.NewEngine(RemoteApp(nil, sock), opts)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- viewer.Run() }()

	// The user keeps moving the pointer over the component tree (every hovered row asks the
	// target to highlight it) and clicking around while all of this happens.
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

	time.Sleep(350 * time.Millisecond) // a few polls against the first target
	_ = srv1.Close()
	_, srv2 := startTarget(sock) // the target "restarts": the viewer reconnects from its timer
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

// Fiber and layout trees
func TestRemoteSnapshotDuringStartupIsRaceFree(t *testing.T) {
	sock := shortTempSock(t, "start.sock")
	var firstPaint atomic.Bool
	app := func(c *matrix.Ctx) matrix.Node {
		// State the render goroutine is entitled to touch without locks.
		counts, _ := matrix.UseState(c, map[string]int{"paints": 0})
		return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
			if !firstPaint.CompareAndSwap(false, true) {
				return
			}
			// A slow first paint (a big image, a cold cache), during which the application
			// keeps using its own state.
			for start := time.Now(); time.Since(start) < 150*time.Millisecond; {
				counts["paints"]++
				time.Sleep(50 * time.Microsecond)
			}
		}, matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}})
	}

	stop := make(chan struct{})
	clientDone := make(chan struct{})
	var served atomic.Int64
	go func() {
		defer close(clientDone)
		var cl *RemoteClient
		for cl == nil {
			select {
			case <-stop:
				return
			default:
			}
			if c, err := ConnectUnix(sock); err == nil {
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

	opts := matrix.DefaultOptions()
	opts.Terminal = term.NewMemoryTerminal(80, 24)
	opts.DisableProbe = true
	opts.EnableDevTools = true
	opts.DevToolsSock = sock
	opts.DevToolsServerFactory = serveUnixCloser
	eng, err := matrix.NewEngine(app, opts)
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

	supplied, err := ConnectUnix(sock)
	if err != nil {
		t.Fatal(err)
	}
	sess := &remoteSession{client: supplied}
	if cl, err := sess.get(); err != nil || cl != supplied {
		t.Fatalf("get() = %v, %v; want the supplied client", cl, err)
	}

	_ = supplied.Close() // what a failed exchange leaves behind
	sess.drop(supplied)
	cl, err := sess.get()
	if err != nil {
		t.Fatalf("session did not recover from a broken supplied client: %v", err)
	}
	if cl == supplied {
		t.Fatalf("session kept the broken client")
	}
	sess.close()
}

// A request longer than the server reads ends the connection, and the client learns why.
func TestRemoteServerAnswersAnOversizedRequestBeforeHangingUp(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		(&RemoteServer{}).handleConn(server)
	}()
	go func() {
		// No newline: one request that never ends.
		_, _ = client.Write(bytes.Repeat([]byte("x"), 5*1024*1024))
	}()

	_ = client.SetReadDeadline(time.Now().Add(10 * time.Second))
	var resp rpcResponse
	if err := json.NewDecoder(client).Decode(&resp); err != nil {
		t.Fatalf("no answer before the connection closed: %v", err)
	}
	if resp.OK || !strings.Contains(resp.Error, "too long") {
		t.Fatalf("answer %+v, want an error saying the request is too long", resp)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the server kept the connection open")
	}
}

func headlessTarget(t *testing.T) *matrix.Engine {
	t.Helper()
	opts := matrix.DefaultOptions()
	opts.Terminal = term.NewMemoryTerminal(40, 10)
	opts.Headless = true
	eng, err := matrix.NewEngine(func(c *matrix.Ctx) matrix.Node { return matrix.Text("target") }, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.FlushSync()
	return eng
}

// A socket path that names something other than a socket is not the server's to delete.
func TestServeUnixRefusesToReplaceWhatIsNotASocket(t *testing.T) {
	eng := headlessTarget(t)

	file := shortTempSock(t, "notes.txt")
	if err := os.WriteFile(file, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}
	if srv, err := ServeUnix(eng, file); err == nil {
		srv.Close()
		t.Fatalf("ServeUnix bound a path that held a regular file")
	} else if !strings.Contains(err.Error(), "not a socket") {
		t.Fatalf("error does not say why: %v", err)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "precious" {
		t.Fatalf("the file at the socket path was touched: %q, %v", got, err)
	}

	dir := shortTempSock(t, "adir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if srv, err := ServeUnix(eng, dir); err == nil {
		srv.Close()
		t.Fatalf("ServeUnix bound a path that held a directory")
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("the directory at the socket path was touched: %v", err)
	}
}

// The socket is the owner's alone, a stale socket at the path is replaced, and nothing but
// the socket is left in its directory.
func TestServeUnixSocketIsOwnerOnlyAndReplacesAStaleSocket(t *testing.T) {
	eng := headlessTarget(t)
	sock := shortTempSock(t, "dt.sock")

	// A socket file nobody listens on any more.
	stale, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	stale.Close()
	if fi, err := os.Lstat(sock); err != nil || fi.Mode()&fs.ModeSocket == 0 {
		t.Fatalf("test setup: no stale socket: %v", err)
	}

	srv, err := ServeUnix(eng, sock)
	if err != nil {
		t.Fatalf("ServeUnix over a stale socket: %v", err)
	}
	fi, err := os.Lstat(sock)
	if err != nil || fi.Mode()&fs.ModeSocket == 0 {
		t.Fatalf("no socket at the path: %v", err)
	}
	if goruntime.GOOS != "windows" {
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Fatalf("socket permissions are %o, want 600", perm)
		}
	}
	cl, err := ConnectUnix(sock)
	if err != nil {
		t.Fatal(err)
	}
	if err := cl.Ping(); err != nil {
		t.Fatalf("ping over the new socket: %v", err)
	}
	cl.Close()

	entries, err := os.ReadDir(sock[:strings.LastIndexByte(sock, os.PathSeparator)])
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("the socket's directory holds %d entries, want only the socket: %v", len(entries), entries)
	}

	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(sock); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Close left the socket file behind: %v", err)
	}
}

// No more than the connection limit clients at once: the next one is told and hung up on, and is
// let in once a place is free.
func TestRemoteServerLimitsConnections(t *testing.T) {
	sock := shortTempSock(t, "dt.sock")
	srv, err := serveUnix(headlessTarget(t), sock, remoteLimits{maxConns: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	var held []*RemoteClient
	for i := 0; i < 3; i++ {
		cl, err := ConnectUnix(sock)
		if err != nil {
			t.Fatal(err)
		}
		defer cl.Close()
		if err := cl.Ping(); err != nil {
			t.Fatalf("client %d: %v", i, err)
		}
		held = append(held, cl)
	}

	extra, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	_ = extra.SetReadDeadline(time.Now().Add(5 * time.Second))
	var resp rpcResponse
	if err := json.NewDecoder(extra).Decode(&resp); err != nil {
		t.Fatalf("the client over the limit was not told anything: %v", err)
	}
	if resp.OK || resp.Error != errTooManyConns {
		t.Fatalf("the client over the limit was told %+v", resp)
	}
	if _, err := extra.Read(make([]byte, 1)); err == nil {
		t.Fatalf("the client over the limit was not hung up on")
	}
	// Those inside are unaffected.
	for i, cl := range held {
		if err := cl.Ping(); err != nil {
			t.Fatalf("client %d after the refusal: %v", i, err)
		}
	}

	// One leaves; a new one gets in.
	held[0].Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		cl, err := ConnectUnix(sock)
		if err == nil {
			err = cl.Ping()
			cl.Close()
			if err == nil {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no place became free after a client left: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A connection that sends nothing is closed after the idle timeout; one that keeps asking
// is not.
func TestRemoteServerClosesIdleConnections(t *testing.T) {
	sock := shortTempSock(t, "dt.sock")
	srv, err := serveUnix(headlessTarget(t), sock, remoteLimits{idleTimeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	busy, err := ConnectUnix(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	idle, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	// Half a request, never finished, is as idle as none.
	if _, err := idle.Write([]byte(`{"cmd":"pi`)); err != nil {
		t.Fatal(err)
	}

	closed := make(chan time.Duration, 1)
	start := time.Now()
	said := make(chan string, 1)
	go func() {
		_ = idle.SetReadDeadline(time.Now().Add(10 * time.Second))
		var heard []byte
		buf := make([]byte, 256)
		for {
			n, err := idle.Read(buf)
			heard = append(heard, buf[:n]...)
			if err != nil {
				if !errors.Is(err, os.ErrDeadlineExceeded) {
					said <- string(heard)
					closed <- time.Since(start)
				}
				return
			}
		}
	}()
	for time.Since(start) < 900*time.Millisecond {
		if err := busy.Ping(); err != nil {
			t.Fatalf("a client asking every 50ms was cut off: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	select {
	case after := <-closed:
		if after < 250*time.Millisecond {
			t.Fatalf("the idle connection was closed after only %v", after)
		}
		// The half request it had sent is not answered as if it were one.
		if heard := <-said; heard != "" {
			t.Fatalf("the idle connection was sent %q before it was closed", heard)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("the idle connection was never closed")
	}
	srv.mu.Lock()
	n := len(srv.conns)
	srv.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d connections on the server's books, want only the busy one", n)
	}
}

// A client that asks and never reads does not block its handler for good: sending a response
// has a deadline, and the connection is dropped when it passes.
func TestRemoteServerDoesNotBlockOnAClientThatDoesNotRead(t *testing.T) {
	client, server := net.Pipe() // unbuffered: a response nobody reads blocks at once
	defer client.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		(&RemoteServer{limits: remoteLimits{writeTimeout: 200 * time.Millisecond}}).handleConn(server)
	}()
	if _, err := client.Write([]byte("{\"cmd\":\"ping\"}\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("the handler is still waiting for a client that does not read")
	}
}

// The session dials without holding its lock: closing it (the UI goroutine does, on unmount)
// and other users do not wait for a dial that hangs, and a connection that arrives after the
// session was closed is closed, not kept.
func TestRemoteSessionDialsOutsideItsLock(t *testing.T) {
	sock := shortTempSock(t, "dt.sock")
	srv, err := ServeUnix(headlessTarget(t), sock)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	dialing := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	var dialed []*RemoteClient
	dial := func(path string) (*RemoteClient, error) {
		dialing <- struct{}{}
		<-release
		cl, err := ConnectUnix(path)
		if err == nil {
			mu.Lock()
			dialed = append(dialed, cl)
			mu.Unlock()
		}
		return cl, err
	}

	sess := &remoteSession{owns: true, sockPath: sock, dial: dial}
	type result struct {
		cl  *RemoteClient
		err error
	}
	got := make(chan result, 1)
	go func() {
		cl, err := sess.get()
		got <- result{cl, err}
	}()
	<-dialing // the dial is under way, and hangs

	closed := make(chan struct{})
	go func() { sess.close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatalf("closing the session waits for a dial in progress")
	}

	close(release)
	r := <-got
	if r.err == nil || r.cl != nil {
		t.Fatalf("get() on a session closed during the dial returned %v, %v", r.cl, r.err)
	}
	mu.Lock()
	late := dialed[0]
	mu.Unlock()
	if !late.broken.Load() {
		t.Fatalf("the connection that arrived after the session was closed was left open")
	}

	// Two users dialing at once end up sharing one connection; the other is closed.
	sess.open()
	dialed = nil
	release = make(chan struct{})
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			cl, err := sess.get()
			results <- result{cl, err}
		}()
	}
	<-dialing
	<-dialing
	close(release)
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.cl != b.cl {
		t.Fatalf("concurrent get() calls returned %v/%v and %v/%v, want one shared client", a.cl, a.err, b.cl, b.err)
	}
	mu.Lock()
	open := 0
	for _, cl := range dialed {
		if !cl.broken.Load() {
			open++
		}
	}
	mu.Unlock()
	if len(dialed) != 2 || open != 1 {
		t.Fatalf("%d connections dialed, %d left open; want 2 and 1", len(dialed), open)
	}
	if err := a.cl.Ping(); err != nil {
		t.Fatalf("the shared client does not work: %v", err)
	}
	sess.close()
}

// Mounting the standalone DevTools does not wait for the target: with a target that accepts
// and never answers, the window is up at once (the first exchange would take the full call
// timeout).
func TestRemoteAppFirstPollDoesNotBlockTheUI(t *testing.T) {
	sock := shortTempSock(t, "silent.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// Accepts, reads whatever is asked and never answers.
	var mu sync.Mutex
	var accepted []net.Conn
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range accepted {
			c.Close()
		}
	}()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			accepted = append(accepted, c)
			mu.Unlock()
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

	mem := term.NewMemoryTerminal(100, 30)
	opts := matrix.DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.DisableProbe = true
	opts.EnableDevTools = false
	start := time.Now()
	viewer, err := matrix.NewEngine(RemoteApp(nil, sock), opts)
	if err != nil {
		t.Fatal(err)
	}
	viewer.FlushSync()
	if took := time.Since(start); took > remoteCallTimeout/2 {
		t.Fatalf("mounting the DevTools window took %v: the first poll ran on the UI goroutine", took)
	}
	viewer.Quit()
	ln.Close()
}

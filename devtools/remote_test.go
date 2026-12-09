package devtools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/runtime"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// A DevTools client attached to an application that stopped answering (paused in a debugger,
// deadlocked, suspended - exactly when one reaches for DevTools) must get an error back, not
// block forever: the standalone DevTools UI calls the client from its own UI and timer
// goroutines, and a call that never returns freezes it for good.
func TestRemoteClientCallTimesOutOnSilentServer(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "silent.sock")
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
	startTarget := func(sock string) (*runtime.Engine, *RemoteServer) {
		opts := runtime.DefaultOptions()
		opts.Terminal = term.NewMemoryTerminal(40, 10)
		opts.Headless = true
		eng, err := runtime.NewEngine(target, opts)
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
	sock := filepath.Join(t.TempDir(), "dt.sock")
	_, srv1 := startTarget(sock)

	mem := term.NewMemoryTerminal(100, 30)
	opts := runtime.DefaultOptions()
	opts.Terminal = mem
	opts.DisableProbe = true
	opts.EnableDevTools = false
	viewer, err := runtime.NewEngine(RemoteApp(nil, sock), opts)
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
			mem.PushInput([]byte(fmt.Sprintf("\x1b[<35;%d;%dM", x, y)))
			if i%7 == 0 {
				mem.PushInput([]byte(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x, y, x, y)))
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

// The Fiber and layout trees - and the state held in hooks - belong to the render goroutine. A
// DevTools client that attaches while the application is still drawing its first frame (the
// standalone DevTools window retries every 100ms, so it attaches the instant an app starts)
// must be served from snapshots the render goroutine took itself, never by walking the live
// tree and formatting live hook state from the socket goroutine. Run with -race.
func TestRemoteSnapshotDuringStartupIsRaceFree(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "start.sock")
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

	opts := runtime.DefaultOptions()
	opts.Terminal = term.NewMemoryTerminal(80, 24)
	opts.DisableProbe = true
	opts.EnableDevTools = true
	opts.DevToolsSock = sock
	opts.DevToolsServerFactory = serveUnixCloser
	eng, err := runtime.NewEngine(app, opts)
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

// A client handed to RemoteApp without a socket path breaks for good after one failed or
// timed-out exchange, like any other client. The session must replace it by dialing the socket
// it came from instead of failing every later poll.
func TestRemoteSessionReplacesBrokenSuppliedClient(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "redial.sock")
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

package web

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
)

// closeWithin runs Close and fails the test if it does not return within limit.
func closeWithin(t *testing.T, wt *WebTerminal, limit time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- wt.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Close = %v; the session is over either way", err)
		}
	case <-time.After(limit):
		t.Fatalf("Close still running after %v (write timeout %v, close grace period %v)", time.Since(start), wt.writeTimeout, closeGracePeriod)
	}
}

// The goodbye Close sends (the mode reset and the exit frame) is a courtesy to a browser that
// is still listening. When the connection is backed up - a frozen or sleeping tab with output
// still queued - Close must not wait a full write timeout for it, neither to write the
// goodbye nor for a frame that is stuck on the wire ahead of it: the goodbye and the closing
// handshake share the close grace period, then the connection is dropped.
func TestCloseIsBoundedOnABackedUpConnection(t *testing.T) {
	const writeTimeout = 30 * time.Second

	t.Run("goodbye stuck on the wire", func(t *testing.T) {
		wt, wire, _ := newStalledWireTerminal(t, WebTerminalConfig{WriteTimeout: writeTimeout})
		if err := wt.EnterRaw(); err != nil {
			t.Fatalf("EnterRaw: %v", err)
		}
		wire.hold()
		closeWithin(t, wt, 2*time.Second)
	})

	t.Run("frame stuck on the wire ahead of the goodbye", func(t *testing.T) {
		wt, wire, _ := newStalledWireTerminal(t, WebTerminalConfig{WriteTimeout: writeTimeout})
		if err := wt.EnterRaw(); err != nil {
			t.Fatalf("EnterRaw: %v", err)
		}
		wire.hold()
		go func() { _, _ = wt.Write([]byte("a frame the browser does not take")) }()
		wire.waitStalled(t)
		closeWithin(t, wt, 2*time.Second)
	})
}

// Closing a session whose browser no longer answers (a frozen or sleeping tab that never
// completes the WebSocket closing handshake) must still finish within the close grace period
// and report success: the session is closed either way. Waiting out the WebSocket library's
// own five second handshake timeout stalls engine shutdown for every such session.
func TestCloseDoesNotWaitForAnUnresponsivePeer(t *testing.T) {
	var accConn *websocket.Conn
	ready := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accConn = c
		close(ready)
		<-r.Context().Done()
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// The peer connects and then never reads, so it never answers a close frame.
	peer, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer peer.CloseNow()
	<-ready

	caps := term.Capabilities{}
	wt, err := NewWebTerminal(accConn, WebTerminalConfig{Capabilities: &caps})
	if err != nil {
		t.Fatalf("NewWebTerminal: %v", err)
	}
	if err := wt.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw: %v", err)
	}

	start := time.Now()
	err = wt.Close()
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Close reported %v for a peer that merely did not answer the closing handshake", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("Close took %v: it waited for the closing handshake instead of the %v grace period", elapsed, closeGracePeriod)
	}
}

// returnsWithin fails the test if fn does not return within limit.
func returnsWithin(t *testing.T, what string, limit time.Duration, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("%s blocked behind the reply to the client's ping", what)
	}
}

// The read loop answers a client's ping itself. While that reply is stuck on a backed-up
// connection, mode changes that have nothing to send must not wait for it: the reply holds
// no terminal mode state.
func TestPongStuckOnTheWireDoesNotHoldModeChanges(t *testing.T) {
	wt, wire, peer := newStalledWireTerminal(t, WebTerminalConfig{WriteTimeout: 30 * time.Second})
	wire.hold()
	data, err := encodeControl(ControlMessage{Type: MsgPing})
	if err != nil {
		t.Fatal(err)
	}
	peer.send(t, websocket.MessageText, data)
	wire.waitStalled(t) // the pong

	returnsWithin(t, "ApplyCapabilities outside raw mode", 2*time.Second, func() {
		caps := wt.Capabilities()
		caps.KittyKeyboard = true
		wt.ApplyCapabilities(caps)
	})
	returnsWithin(t, "Restore outside raw mode", 2*time.Second, func() { _ = wt.Restore() })
	if got := wt.Capabilities(); !got.KittyKeyboard {
		t.Error("ApplyCapabilities did not take effect")
	}
}

// stalledWire holds back what the server writes to the network, the way writes stall once a
// client stops reading and the socket buffers are full. A held write waits until the wire is
// released or its connection is closed.
type stalledWire struct {
	mu      sync.Mutex
	held    chan struct{} // non-nil while writes are held back; closed to let them through
	stalled chan []byte   // each write that is held back reports its bytes here
}

func newStalledWire() *stalledWire {
	return &stalledWire{stalled: make(chan []byte, 64)}
}

func (w *stalledWire) hold() {
	w.mu.Lock()
	if w.held == nil {
		w.held = make(chan struct{})
	}
	w.mu.Unlock()
}

func (w *stalledWire) release() {
	w.mu.Lock()
	if w.held != nil {
		close(w.held)
		w.held = nil
	}
	w.mu.Unlock()
}

// waitStalled waits until a write is held back and returns its bytes.
func (w *stalledWire) waitStalled(t *testing.T) []byte {
	t.Helper()
	select {
	case p := <-w.stalled:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("no write reached the held wire")
		return nil
	}
}

type stalledConn struct {
	net.Conn
	wire   *stalledWire
	closed chan struct{}
	once   sync.Once
}

func (c *stalledConn) Write(p []byte) (int, error) {
	c.wire.mu.Lock()
	held := c.wire.held
	c.wire.mu.Unlock()
	if held != nil {
		select {
		case c.wire.stalled <- append([]byte(nil), p...):
		default:
		}
		select {
		case <-held:
		case <-c.closed:
			return 0, net.ErrClosed
		}
	}
	return c.Conn.Write(p)
}

func (c *stalledConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

type stalledListener struct {
	net.Listener
	wire *stalledWire
}

func (l stalledListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &stalledConn{Conn: c, wire: l.wire, closed: make(chan struct{})}, nil
}

// peerMsg is one message the peer received.
type peerMsg struct {
	typ  websocket.MessageType
	data []byte
}

// recordingPeer is the browser end of the connection: it reads and records every message
// until the connection ends.
type recordingPeer struct {
	conn    *websocket.Conn
	mu      sync.Mutex
	msgs    []peerMsg
	changed chan struct{}
	done    chan struct{}
}

func (p *recordingPeer) readLoop() {
	defer close(p.done)
	for {
		typ, data, err := p.conn.Read(context.Background())
		if err != nil {
			return
		}
		p.mu.Lock()
		p.msgs = append(p.msgs, peerMsg{typ: typ, data: data})
		p.mu.Unlock()
		select {
		case p.changed <- struct{}{}:
		default:
		}
	}
}

func (p *recordingPeer) messages() []peerMsg {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]peerMsg(nil), p.msgs...)
}

// waitDone waits until the connection has ended for the peer.
func (p *recordingPeer) waitDone(t *testing.T) {
	t.Helper()
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the connection did not end for the peer")
	}
}

func (p *recordingPeer) send(t *testing.T, typ websocket.MessageType, data []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := p.conn.Write(ctx, typ, data); err != nil {
		t.Fatalf("peer write: %v", err)
	}
}

// newStalledWireTerminal connects a WebTerminal to a recording peer over a wire whose server
// side writes the test can hold back.
func newStalledWireTerminal(t *testing.T, cfg WebTerminalConfig) (*WebTerminal, *stalledWire, *recordingPeer) {
	t.Helper()
	wire := newStalledWire()
	accepted := make(chan *websocket.Conn, 1)
	stop := make(chan struct{})
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accepted <- c
		<-stop
	}))
	ts.Listener = stalledListener{Listener: ts.Listener, wire: wire}
	ts.Start()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	peer := &recordingPeer{conn: conn, changed: make(chan struct{}, 1), done: make(chan struct{})}
	go peer.readLoop()

	wt, err := NewWebTerminal(<-accepted, cfg)
	if err != nil {
		t.Fatalf("NewWebTerminal: %v", err)
	}
	t.Cleanup(func() {
		wire.release()
		_ = conn.CloseNow()
		_ = wt.conn.CloseNow()
		<-peer.done
		close(stop)
		ts.Close()
	})
	return wt, wire, peer
}

// waitBlockedIn waits until a goroutine whose stack contains fn is blocked (not running).
func waitBlockedIn(t *testing.T, fn string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	buf := make([]byte, 1<<20)
	for time.Now().Before(deadline) {
		n := runtime.Stack(buf, true)
		for _, g := range strings.Split(string(buf[:n]), "\n\n") {
			header, _, _ := strings.Cut(g, "\n")
			if !strings.Contains(g, fn) || strings.Contains(header, "[running]") || strings.Contains(header, "[runnable]") {
				continue
			}
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("no goroutine blocked in %s", fn)
}

// waitCond waits until cond holds.
func waitCond(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		runtime.Gosched()
	}
}

func TestReadDrainsBufferedChunksBeforeEOF(t *testing.T) {
	var accConn *websocket.Conn
	ready := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accConn = c
		close(ready)
		<-r.Context().Done()
	}))
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	peer, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer peer.CloseNow()
	<-ready

	wt, err := NewWebTerminal(accConn)
	if err != nil {
		t.Fatalf("NewWebTerminal: %v", err)
	}
	defer wt.Close()

	// Enqueue buffered chunks and immediately mark input closed so BOTH inCh and
	// doneCh are simultaneously ready. Read must drain every buffered byte before io.EOF.
	wt.inCh <- []byte("first-")
	wt.inCh <- []byte("second-")
	wt.inCh <- []byte("\x1b[?997;1n")
	wt.markInputClosed()

	if n, err := wt.Read(nil); err != nil || n != 0 {
		t.Fatalf("Read(nil) while buffered = (%d, %v), want (0, nil)", n, err)
	}

	var got strings.Builder
	buf := make([]byte, 4)
	for {
		n, err := wt.Read(buf)
		if n > 0 {
			got.Write(buf[:n])
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("expected io.EOF after drain, got %v", err)
			}
			break
		}
	}
	if got.String() != "first-second-\x1b[?997;1n" {
		t.Fatalf("drained bytes = %q, want %q", got.String(), "first-second-\x1b[?997;1n")
	}

	if n, err := wt.Read(nil); !errors.Is(err, io.EOF) || n != 0 {
		t.Fatalf("Read(nil) after drain = (%d, %v), want (0, io.EOF)", n, err)
	}
}

func TestEnterRawRollbackRestoreClosedAndConcurrentClose(t *testing.T) {
	var accConn *websocket.Conn
	ready := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accConn = c
		close(ready)
		<-r.Context().Done()
	}))
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	peer, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer peer.CloseNow()
	<-ready

	caps := DefaultCapabilities()
	caps.KittyKeyboard = true
	wt, err := NewWebTerminal(accConn, WebTerminalConfig{Capabilities: &caps})
	if err != nil {
		t.Fatalf("NewWebTerminal: %v", err)
	}

	// 1. Force EnterRaw's writeFrame to fail deterministically via closed conn + canceled context and verify state rollback.
	_ = accConn.CloseNow()
	wt.cancel()
	<-wt.doneCh
	if err := wt.EnterRaw(); err == nil {
		t.Fatal("expected EnterRaw write failure with closed conn and canceled context")
	}
	wt.mu.Lock()
	rolledBack := !wt.raw && !wt.kittyPushed && !wt.schemeNotifyPushed
	wt.mu.Unlock()
	if !rolledBack {
		t.Fatal("expected EnterRaw failure to roll back raw, kittyPushed, and schemeNotifyPushed")
	}
	_ = wt.Close()

	// 2. Fresh connection: verify EnterRaw, Close marking closing/closed, and Restore respecting closed.
	readyFresh := make(chan struct{})
	tsFresh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accConn = c
		close(readyFresh)
		<-r.Context().Done()
	}))
	defer tsFresh.Close()
	peerFresh, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(tsFresh.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("Dial fresh: %v", err)
	}
	defer peerFresh.CloseNow()
	<-readyFresh
	wtFresh, err := NewWebTerminal(accConn, WebTerminalConfig{Capabilities: &caps})
	if err != nil {
		t.Fatalf("NewWebTerminal fresh: %v", err)
	}
	if err := wtFresh.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw fresh failed: %v", err)
	}

	// Verify Close marks closing=true, restores/exits, sets closed=true, and Restore respects closed.
	if err := wtFresh.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	wtFresh.mu.Lock()
	if !wtFresh.closing || !wtFresh.closed {
		wtFresh.mu.Unlock()
		t.Fatalf("expected closing=true and closed=true after Close")
	}
	// Even if raw were somehow true while closed=true, Restore must respect closed and no-op.
	wtFresh.raw = true
	wtFresh.mu.Unlock()
	if err := wtFresh.Restore(); err != nil {
		t.Fatalf("Restore when closed = %v, want nil", err)
	}

	// Concurrent Close vs Write/SetTitle/CopyClipboard/EnterRaw/Restore/ApplyCapabilities race check.
	for i := 0; i < 20; i++ {
		ready2 := make(chan struct{})
		ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			accConn = c
			close(ready2)
			<-r.Context().Done()
		}))
		p2, _, dialErr := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts2.URL, "http")+"/", nil)
		if dialErr != nil {
			ts2.Close()
			t.Fatalf("Dial[%d]: %v", i, dialErr)
		}
		<-ready2
		go func() {
			for {
				if _, _, rErr := p2.Read(ctx); rErr != nil {
					return
				}
			}
		}()

		wt2, wtErr := NewWebTerminal(accConn, WebTerminalConfig{WriteTimeout: 100 * time.Millisecond})
		if wtErr != nil {
			_ = p2.CloseNow()
			ts2.Close()
			t.Fatalf("NewWebTerminal[%d]: %v", i, wtErr)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(5)
		go func() { defer wg.Done(); <-start; _ = wt2.EnterRaw() }()
		go func() {
			defer wg.Done()
			<-start
			wt2.ApplyCapabilities(term.Capabilities{KittyKeyboard: true, ColorSchemeNotify: true})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, _ = wt2.Write([]byte("X"))
			_ = wt2.SetTitle("T")
			_ = wt2.CopyClipboard("C")
		}()
		go func() { defer wg.Done(); <-start; _ = wt2.Restore() }()
		go func() { defer wg.Done(); <-start; _ = wt2.Close() }()
		close(start)
		wg.Wait()

		if err := wt2.EnterRaw(); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("iter %d: EnterRaw after Close = %v, want net.ErrClosed", i, err)
		}
		_ = p2.CloseNow()
		ts2.Close()
	}
}

func TestBuildEngineOptionsEnforcesMultiTenantDefaultsWithNonNilBaseOptions(t *testing.T) {
	t.Setenv("MATRIX_DEVTOOLS_SOCK", "/tmp/matrix-web-env-devtools.sock")

	h, err := NewHandler(StaticHandler(func(*matrix.Ctx) matrix.Node { return matrix.Text("ok") }), Config{
		BaseOptions: []matrix.Option{matrix.WithFPS(30)},
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	opts := h.buildEngineOptions(&WebTerminal{}, nil)
	if opts.EnableDevTools {
		t.Fatal("expected EnableDevTools=false even when BaseOptions is non-nil")
	}
	if opts.DevToolsSock != "" {
		t.Fatalf("expected DevToolsSock empty even with env var and non-nil BaseOptions, got %q", opts.DevToolsSock)
	}
	if opts.TargetFPS != 30 {
		t.Fatalf("expected BaseOptions WithFPS(30) preserved, got %d", opts.TargetFPS)
	}
}

// Once Close has begun, the only thing left to put on the wire is the goodbye (the mode reset
// and the exit frame). A Write that was still waiting for the connection when Close began is
// refused with net.ErrClosed instead of being sent, so no frame of output can reach the
// browser around or after the end of the session.
func TestWriteWaitingWhenCloseBeginsIsNotSent(t *testing.T) {
	wt, wire, peer := newStalledWireTerminal(t, WebTerminalConfig{})
	if err := wt.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw: %v", err)
	}

	// A title is on its way out but the connection is backed up.
	wire.hold()
	titleDone := make(chan error, 1)
	go func() { titleDone <- wt.SetTitle("held") }()
	wire.waitStalled(t)

	// A frame of output waits for the connection behind it.
	late := make(chan error, 1)
	go func() {
		_, err := wt.Write([]byte("LATE-FRAME"))
		late <- err
	}()
	waitBlockedIn(t, "web.(*WebTerminal).Write(")

	closed := make(chan error, 1)
	go func() { closed <- wt.Close() }()
	waitUntilClosing(t, wt)

	wire.release()
	if err := <-late; !errors.Is(err, net.ErrClosed) {
		t.Errorf("Write waiting when Close began = %v, want net.ErrClosed", err)
	}
	<-titleDone
	<-closed
	peer.waitDone(t)

	exitAt := -1
	for i, m := range peer.messages() {
		switch {
		case m.typ == websocket.MessageBinary && string(m.data) == "LATE-FRAME":
			t.Errorf("message %d: a frame written before Close but still waiting was sent after Close began", i)
		case m.typ == websocket.MessageText:
			if msg, err := decodeControl(m.data); err == nil && msg.Type == MsgExit {
				exitAt = i
			}
		}
	}
	if exitAt < 0 {
		t.Fatal("the peer never received the exit frame")
	}
	if n := len(peer.messages()); exitAt != n-1 {
		t.Errorf("%d message(s) followed the exit frame", n-1-exitAt)
	}
}

func waitUntilClosing(t *testing.T, wt *WebTerminal) {
	t.Helper()
	waitCond(t, "Close to begin", func() bool {
		wt.mu.Lock()
		defer wt.mu.Unlock()
		return wt.closing
	})
}

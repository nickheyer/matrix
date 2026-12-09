package web

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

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

// waitFor waits until a message received after the first skip messages satisfies pred and
// returns it.
func (p *recordingPeer) waitFor(t *testing.T, skip int, what string, pred func(peerMsg) bool) peerMsg {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	find := func() (peerMsg, bool) {
		msgs := p.messages()
		for i := skip; i < len(msgs); i++ {
			if pred(msgs[i]) {
				return msgs[i], true
			}
		}
		return peerMsg{}, false
	}
	for {
		if m, ok := find(); ok {
			return m
		}
		select {
		case <-p.changed:
		case <-p.done:
			if m, ok := find(); ok {
				return m
			}
			t.Fatalf("connection ended before the peer received %s", what)
		case <-timeout.C:
			t.Fatalf("peer did not receive %s", what)
		}
	}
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

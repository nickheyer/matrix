package web_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/web"
)

// Shutdown(ctx) documents that it "terminates all active WebSocket sessions". A session whose
// goroutine does not react to the cancelled session context (application code that keeps
// reading the terminal, or that blocks) must still be cut off once the deadline has passed,
// as the SSH server does; otherwise the client keeps a live session on a server that has
// reported itself shut down.
func TestShutdownDeadlineTearsDownSessions(t *testing.T) {
	entered := make(chan struct{})
	var once sync.Once
	fn := func(s *web.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		once.Do(func() { close(entered) })
		// Application code that ignores s.Context and keeps reading input.
		buf := make([]byte, 64)
		for {
			if _, err := s.Terminal.Read(buf); err != nil {
				break
			}
		}
		return nil, nil
	}
	cfg := web.DefaultConfig()
	cfg.PingInterval = -1
	h, err := web.NewHandler(fn, cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	c, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("handler not entered")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := h.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Shutdown took %v with a 100ms deadline", elapsed)
	}

	select {
	case <-c.doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("Shutdown deadline passed but the session's WebSocket was left open")
	}
	waitUntil(t, 3*time.Second, func() bool { return h.ActiveSessions() == 0 },
		fmt.Sprintf("session still active after forced shutdown: %d", h.ActiveSessions()))
}

// xterm.js hands a paste to onData as one string, and the shipped client sends each onData
// call as one binary WebSocket message. Pasting more than the read limit (64 KiB by default)
// therefore used to exceed the per-message limit and kill the session with status 1009. Binary
// input is a byte stream: it must be delivered whole and in order, however it is framed.
func TestLargeBinaryInputMessageIsDelivered(t *testing.T) {
	accepted := make(chan *websocket.Conn, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accepted <- c
		<-r.Context().Done()
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	peer, _, err := websocket.Dial(ctx, wsURLFor(ts.URL, "/"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.CloseNow()
	srvConn := <-accepted

	caps := term.Capabilities{}
	wt, err := web.NewWebTerminal(srvConn, web.WebTerminalConfig{Capabilities: &caps})
	if err != nil {
		t.Fatal(err)
	}
	defer wt.Close()

	paste := make([]byte, 300*1024)
	for i := range paste {
		paste[i] = 'a' + byte(i%26)
	}
	msgs := [][]byte{
		append(append([]byte("\x1b[200~"), paste...), []byte("\x1b[201~")...),
		[]byte("tail"),
	}
	go func() {
		for _, m := range msgs {
			if err := peer.Write(ctx, websocket.MessageBinary, m); err != nil {
				return
			}
		}
	}()

	want := bytes.Join(msgs, nil)
	got := make([]byte, 0, len(want))
	buf := make([]byte, 4096)
	for len(got) < len(want) {
		n, err := wt.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			t.Fatalf("Read after %d of %d input bytes: %v (a large input message killed the session)", len(got), len(want), err)
		}
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("input bytes were altered or reordered: got %d bytes, want %d", len(got), len(want))
	}
}

// Control (text) messages are decoded whole, so they stay limited: one over ReadLimit still
// ends the connection instead of being buffered.
func TestOversizedControlMessageStillRejected(t *testing.T) {
	accepted := make(chan *websocket.Conn, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accepted <- c
		<-r.Context().Done()
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	peer, _, err := websocket.Dial(ctx, wsURLFor(ts.URL, "/"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.CloseNow()
	srvConn := <-accepted

	caps := term.Capabilities{}
	wt, err := web.NewWebTerminal(srvConn, web.WebTerminalConfig{Capabilities: &caps, ReadLimit: 1024})
	if err != nil {
		t.Fatal(err)
	}
	defer wt.Close()

	big := `{"type":"clipboard","text":"` + strings.Repeat("x", 4096) + `"}`
	_ = peer.Write(ctx, websocket.MessageText, []byte(big))

	done := make(chan error, 1)
	go func() {
		_, err := wt.Read(make([]byte, 16))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Read returned data; want the connection closed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("oversized control message did not close the connection")
	}
	if _, err := wt.ReadClipboard(); err == nil {
		t.Fatal("oversized control message was applied")
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A session whose application crashes - an uncaught error panics out of the runtime - is not
// reported as a clean end: the browser gets a non-zero exit code (and no internals in the
// reason), OnSessionEnd gets an error naming the panic, and the panic still reaches the HTTP
// server, which logs it as before.
func TestCrashedSessionExitsNonZero(t *testing.T) {
	endErr := make(chan error, 1)
	cfg := web.DefaultConfig()
	cfg.PingInterval = -1
	cfg.OnSessionEnd = func(_ *web.Session, err error) { endErr <- err }
	h, err := web.NewHandler(web.StaticHandler(crashOrQuitApp), cfg)
	if err != nil {
		t.Fatal(err)
	}
	var serverLog lockedBuffer
	ts := httptest.NewUnstartedServer(h)
	ts.Config.ErrorLog = log.New(&serverLog, "", 0)
	ts.Start()
	defer ts.Close()

	c, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.waitOutputContains("CRASH_OR_QUIT", 3*time.Second)
	c.sendBinary([]byte("p"))

	exit := c.waitControl(func(m web.ControlMessage) bool { return m.Type == web.MsgExit }, 5*time.Second)
	if exit.Code == 0 {
		t.Errorf("crashed session exited with %+v, want a non-zero code", exit)
	}
	if strings.Contains(exit.Reason, "gave up") {
		t.Errorf("exit reason %q shows the panic to the browser", exit.Reason)
	}
	select {
	case err := <-endErr:
		if err == nil || !strings.Contains(err.Error(), "crash-or-quit app gave up") {
			t.Errorf("OnSessionEnd error = %v, want one naming the panic", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnSessionEnd was not called")
	}
	waitUntil(t, 5*time.Second, func() bool {
		return strings.Contains(serverLog.String(), "crash-or-quit app gave up")
	}, "the panic did not reach the HTTP server's log")
	waitUntil(t, 3*time.Second, func() bool { return h.ActiveSessions() == 0 }, "session still active")
}

// crashOrQuitApp quits on "q" and panics while rendering after "p".
func crashOrQuitApp(c *matrix.Ctx) matrix.Node {
	app := matrix.UseApp(c)
	crashed, setCrashed := matrix.UseState(c, false)
	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if ev.Key != term.KeyRune {
			return
		}
		switch ev.Rune {
		case 'q':
			app.Quit()
		case 'p':
			setCrashed(true)
		}
	})
	if crashed {
		panic("crash-or-quit app gave up")
	}
	return matrix.Text("CRASH_OR_QUIT")
}

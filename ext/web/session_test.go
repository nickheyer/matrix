package web_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/web"
	"github.com/nickheyer/matrix/term"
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

// The same through the full handler: a session survives a large paste and keeps working.
func TestLargePasteKeepsSessionAlive(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		appHandle := matrix.UseApp(c)
		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			if e.Matches("q") {
				appHandle.Quit()
			}
		})
		return matrix.Text("PASTE_TARGET")
	}
	cfg := web.DefaultConfig()
	cfg.PingInterval = -1
	h, err := web.NewHandler(web.StaticHandler(app), cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	defer func() {
		_ = h.Shutdown(context.Background())
		ts.Close()
	}()

	c, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.waitOutputContains("PASTE_TARGET", 3*time.Second)

	c.sendBinary([]byte("\x1b[200~" + strings.Repeat("pasted text ", 10000) + "\x1b[201~"))
	c.sendBinary([]byte("q"))

	exit := c.waitControl(func(m web.ControlMessage) bool { return m.Type == web.MsgExit }, 5*time.Second)
	if exit.Code != 0 {
		t.Fatalf("session exit = %+v, want a clean exit after the paste", exit)
	}
	err = c.waitClosed(3 * time.Second)
	if status := websocket.CloseStatus(err); status == websocket.StatusMessageTooBig {
		t.Fatalf("session was killed by the paste: %v", err)
	}
}

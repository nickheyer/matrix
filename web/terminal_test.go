package web_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/web"
)

func TestWebTerminalUnitAndEdgeCases(t *testing.T) {
	// Constructor validation errors.
	if _, err := web.NewWebTerminal(nil); err == nil {
		t.Fatal("NewWebTerminal(nil) should fail")
	}
	if _, err := web.NewHandler(nil, web.Config{}); err == nil {
		t.Fatal("NewHandler(nil) should fail")
	}
	if _, err := web.NewServer(nil, web.Config{}); err == nil {
		t.Fatal("NewServer(nil) should fail")
	}
	srv, err := web.NewServer(web.StaticHandler(func(_ *matrix.Ctx) matrix.Node { return matrix.Text("x") }), web.Config{})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if srv.Addr() != ":8080" || srv.Handler() == nil {
		t.Fatalf("unexpected default Server state: addr=%q handler=%v", srv.Addr(), srv.Handler())
	}
	if err := srv.Serve(nil); err == nil {
		t.Fatal("Server.Serve(nil) should fail")
	}
	_ = srv.Shutdown(context.Background())

	// UseSession outside provider / nil Ctx.
	if web.UseSession(nil) != nil {
		t.Fatal("UseSession(nil) should return nil")
	}

	// Direct WebTerminal unit tests over a real loopback websocket pair.
	var acceptedConn *websocket.Conn
	connReady := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("Accept: %v", err)
			return
		}
		acceptedConn = c
		close(connReady)
		<-r.Context().Done()
	}))
	defer ts.Close()

	peer, _, err := dialTestClient(t, wsURLFor(ts.URL, "/"), nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	<-connReady

	caps := web.DefaultCapabilities()
	caps.KittyKeyboard = true
	wt, err := web.NewWebTerminal(acceptedConn, web.WebTerminalConfig{
		Cols:         0,
		Rows:         0,
		Capabilities: &caps,
	})
	if err != nil {
		t.Fatalf("NewWebTerminal: %v", err)
	}

	if w, h, err := wt.Size(); err != nil || w != 80 || h != 24 {
		t.Fatalf("Size = (%d,%d,%v), want (80,24,nil)", w, h, err)
	}
	if wt.ColorProfile() != style.ProfileTrueColor {
		t.Fatalf("ColorProfile = %v, want ProfileTrueColor", wt.ColorProfile())
	}
	if _, err := wt.ReadClipboard(); err == nil {
		t.Fatal("ReadClipboard before copy/control should fail")
	}

	// Alt screen & EnterRaw/Restore idempotence.
	wt.SetAltScreen(false)
	if err := wt.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw: %v", err)
	}
	if err := wt.EnterRaw(); err != nil {
		t.Fatalf("second EnterRaw should be idempotent: %v", err)
	}

	// Dynamic ApplyCapabilities toggling KittyKeyboard and ColorSchemeNotify in raw mode.
	nextCaps := wt.Capabilities()
	nextCaps.CellWidthPx = 0
	nextCaps.CellHeightPx = 0
	nextCaps.TerminalName = ""
	nextCaps.KittyKeyboard = false
	nextCaps.ColorSchemeNotify = false
	wt.ApplyCapabilities(nextCaps)
	if wt.Capabilities().TerminalName != "xterm.js" {
		t.Fatalf("TerminalName should be preserved, got %q", wt.Capabilities().TerminalName)
	}

	// Re-enable to exercise both branches.
	nextCaps.KittyKeyboard = true
	nextCaps.ColorSchemeNotify = true
	wt.ApplyCapabilities(nextCaps)

	// SendTitle, CopyClipboard, SendPing, Write, partial Read.
	if err := wt.SetTitle("UnitTitle"); err != nil {
		t.Fatalf("SetTitle: %v", err)
	}
	if wt.Title() != "UnitTitle" {
		t.Fatalf("Title() = %q, want UnitTitle", wt.Title())
	}
	if err := wt.CopyClipboard("clip-val"); err != nil {
		t.Fatalf("CopyClipboard: %v", err)
	}
	if got, err := wt.ReadClipboard(); err != nil || got != "clip-val" {
		t.Fatalf("ReadClipboard = (%q,%v), want (clip-val,nil)", got, err)
	}
	if err := wt.SendPing(); err != nil {
		t.Fatalf("SendPing: %v", err)
	}
	peer.waitControl(func(m web.ControlMessage) bool { return m.Type == web.MsgPing }, 2*time.Second)

	if n, err := wt.Write(nil); err != nil || n != 0 {
		t.Fatalf("Write(nil) = (%d,%v), want (0,nil)", n, err)
	}
	if n, err := wt.Write([]byte("hello-bin")); err != nil || n != 9 {
		t.Fatalf("Write = (%d,%v), want (9,nil)", n, err)
	}
	peer.waitOutputContains("hello-bin", 2*time.Second)

	// Partial read across small buffer.
	peer.sendBinary([]byte("abcdef"))
	buf := make([]byte, 2)
	var assembled strings.Builder
	for assembled.Len() < 6 {
		n, err := wt.Read(buf)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		assembled.Write(buf[:n])
	}
	if assembled.String() != "abcdef" {
		t.Fatalf("partial Read assembled = %q, want abcdef", assembled.String())
	}
	if n, err := wt.Read(nil); err != nil || n != 0 {
		t.Fatalf("Read(nil) = (%d,%v), want (0,nil)", n, err)
	}

	// Malformed JSON and invalid resize should be ignored safely.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = peer.conn.Write(ctx, websocket.MessageText, []byte("{not-json"))
	cancel()
	peer.sendControl(web.ControlMessage{Type: web.MsgResize, Cols: 0, Rows: -1})
	peer.sendControl(web.ControlMessage{Type: web.MsgResize, Cols: 90, Rows: 30, CellWidth: 10, CellHeight: 20})

	select {
	case rs := <-wt.ResizeCh():
		if rs.Width != 90 || rs.Height != 30 {
			t.Fatalf("ResizeEvent = %+v, want 90x30", rs)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ResizeCh event")
	}
	if c := wt.Capabilities(); c.CellWidthPx != 10 || c.CellHeightPx != 20 {
		t.Fatalf("Cell px = (%d,%d), want (10,20)", c.CellWidthPx, c.CellHeightPx)
	}

	// Restore and Close.
	if err := wt.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if err := wt.Restore(); err != nil {
		t.Fatalf("second Restore should be idempotent: %v", err)
	}
	if err := wt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Operations after Close should return net.ErrClosed / io.EOF.
	if err := wt.EnterRaw(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("EnterRaw after Close = %v, want net.ErrClosed", err)
	}
	if _, err := wt.Write([]byte("x")); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Write after Close = %v, want net.ErrClosed", err)
	}
	if err := wt.SetTitle("x"); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("SetTitle after Close = %v, want net.ErrClosed", err)
	}
	if err := wt.CopyClipboard("x"); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("CopyClipboard after Close = %v, want net.ErrClosed", err)
	}
	if err := wt.SendPing(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("SendPing after Close = %v, want net.ErrClosed", err)
	}
	if err := wt.SendPong(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("SendPong after Close = %v, want net.ErrClosed", err)
	}
	if _, err := wt.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("Read after Close = %v, want io.EOF", err)
	}
}

func TestOversizedMsgResizeRejectedAndCellPxClamped(t *testing.T) {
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

	peer, _, err := dialTestClient(t, wsURLFor(ts.URL, "/"), nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	<-ready

	wt, err := web.NewWebTerminal(accConn, web.WebTerminalConfig{Cols: 5000, Rows: 5000})
	if err != nil {
		t.Fatalf("NewWebTerminal: %v", err)
	}
	defer wt.Close()

	// Constructor also bounds initial dimensions.
	if w, h, _ := wt.Size(); w != 1024 || h != 512 {
		t.Fatalf("initial clamped size = %dx%d, want 1024x512", w, h)
	}

	// Bring back to 80x24 cleanly.
	peer.sendControl(web.ControlMessage{Type: web.MsgResize, Cols: 80, Rows: 24})
	waitUntil(t, 2*time.Second, func() bool {
		w, h, _ := wt.Size()
		return w == 80 && h == 24
	}, "expected resize to 80x24")
	<-wt.ResizeCh()

	// Send oversized / int64-overflowing JSON payloads directly over WebSocket.
	rawPayloads := []string{
		`{"type":"resize","cols":3037000500,"rows":3037000500}`,
		`{"type":"resize","cols":1025,"rows":24}`,
		`{"type":"resize","cols":80,"rows":513}`,
		`{"type":"resize","cols":999999999999999999999999,"rows":24}`,
	}
	for _, raw := range rawPayloads {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := peer.conn.Write(ctx, websocket.MessageText, []byte(raw)); err != nil {
			cancel()
			t.Fatalf("write raw payload %s: %v", raw, err)
		}
		cancel()
	}

	// Send valid boundary resize with oversized cellWidth/negative cellHeight afterwards;
	// if any invalid payload had been accepted, ResizeCh or Size would show it first.
	peer.sendControl(web.ControlMessage{
		Type:       web.MsgResize,
		Cols:       120,
		Rows:       40,
		CellWidth:  4096,
		CellHeight: -10,
	})
	ev := <-wt.ResizeCh()
	if ev.Width != 120 || ev.Height != 40 {
		t.Fatalf("first valid ResizeEvent = %+v, want 120x40 (oversized resize should be ignored)", ev)
	}
	caps := wt.Capabilities()
	if caps.CellWidthPx != 256 || caps.CellHeightPx != 0 {
		t.Fatalf("clamped cell px = (%d,%d), want (256,0)", caps.CellWidthPx, caps.CellHeightPx)
	}
}

func TestSlowConsumerWriteTimeoutClosesConnection(t *testing.T) {
	srvLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srvLn.Close()

	wtCh := make(chan *web.WebTerminal, 1)
	httpSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			wt, err := web.NewWebTerminal(conn, web.WebTerminalConfig{
				WriteTimeout: 30 * time.Millisecond,
			})
			if err != nil {
				_ = conn.CloseNow()
				return
			}
			wtCh <- wt
			<-r.Context().Done()
		}),
	}
	defer httpSrv.Close()

	// Shrink TCP socket buffers on accepted connections so writes stall quickly when peer stops reading.
	smallBufLn := &smallBufListener{Listener: srvLn, bufBytes: 4096}
	go func() {
		_ = httpSrv.Serve(smallBufLn)
	}()

	dialer := &net.Dialer{Timeout: 2 * time.Second}
	clientHTTP := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				c, err := dialer.DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				if tc, ok := c.(*net.TCPConn); ok {
					_ = tc.SetReadBuffer(4096)
					_ = tc.SetWriteBuffer(4096)
				}
				return c, nil
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// Dial raw websocket.Conn and deliberately NEVER call Read on it (slow/stalled consumer).
	clientConn, _, err := websocket.Dial(ctx, "ws://"+srvLn.Addr().String()+"/", &websocket.DialOptions{
		HTTPClient: clientHTTP,
	})
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer clientConn.CloseNow()

	var wt *web.WebTerminal
	select {
	case wt = <-wtCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server WebTerminal")
	}
	defer wt.Close()

	payload := make([]byte, 64*1024)
	var writeErr error
	for i := 0; i < 64; i++ {
		if _, err := wt.Write(payload); err != nil {
			writeErr = err
			break
		}
	}
	if writeErr == nil {
		t.Fatal("expected Write to fail with WriteTimeout on slow consumer")
	}

	// WriteTimeout tears down the underlying connection so Read returns io.EOF.
	readDone := make(chan error, 1)
	go func() {
		_, err := wt.Read(make([]byte, 16))
		readDone <- err
	}()
	select {
	case rErr := <-readDone:
		if !errors.Is(rErr, io.EOF) {
			t.Fatalf("Read after WriteTimeout = %v, want io.EOF", rErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Read to return io.EOF after WriteTimeout")
	}
}

type smallBufListener struct {
	net.Listener
	bufBytes int
}

func (l *smallBufListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetWriteBuffer(l.bufBytes)
		_ = tc.SetReadBuffer(l.bufBytes)
	}
	return c, nil
}

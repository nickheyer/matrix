package web

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
)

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

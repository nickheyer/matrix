package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix/term"
)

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

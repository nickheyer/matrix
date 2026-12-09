package web

import (
	"errors"
	"net"
	"testing"

	"github.com/coder/websocket"
)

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

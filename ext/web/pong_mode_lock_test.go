package web

import (
	"testing"
	"time"

	"github.com/coder/websocket"
)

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

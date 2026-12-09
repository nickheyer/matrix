package web

import (
	"testing"
	"time"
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

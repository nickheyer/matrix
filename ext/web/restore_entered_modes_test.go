package web

import (
	"bytes"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix/term"
)

// restoreFrame calls Restore and returns the mode reset the peer received for it.
func restoreFrame(t *testing.T, wt *WebTerminal, peer *recordingPeer) string {
	t.Helper()
	before := len(peer.messages())
	if err := wt.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	m := peer.waitFor(t, before, "the mode reset", func(m peerMsg) bool {
		return m.typ == websocket.MessageBinary && bytes.Contains(m.data, []byte(term.SeqShowCursor))
	})
	return string(m.data)
}

// Restore undoes what EnterRaw switched on, not what the settings say at the time of Restore:
// a session that entered the alternate screen with mouse reporting leaves both even if the
// alternate screen was switched off or mouse support dropped from the capabilities since,
// and one that entered inline never "leaves" an alternate screen it was not on.
func TestRestoreUndoesTheModesEnterRawSwitchedOn(t *testing.T) {
	t.Run("alt screen switched off after entering", func(t *testing.T) {
		wt, _, peer := newStalledWireTerminal(t, WebTerminalConfig{})
		if err := wt.EnterRaw(); err != nil {
			t.Fatalf("EnterRaw: %v", err)
		}
		wt.SetAltScreen(false)
		seq := restoreFrame(t, wt, peer)
		if !strings.Contains(seq, term.SeqExitAltScreen) {
			t.Errorf("Restore left the browser on the alternate screen: %q", seq)
		}
		if !strings.Contains(seq, term.SeqDisableMouse) {
			t.Errorf("Restore left mouse reporting on: %q", seq)
		}
	})

	t.Run("mouse dropped from the capabilities after entering", func(t *testing.T) {
		wt, _, peer := newStalledWireTerminal(t, WebTerminalConfig{})
		if err := wt.EnterRaw(); err != nil {
			t.Fatalf("EnterRaw: %v", err)
		}
		caps := wt.Capabilities()
		caps.MouseSGR = false
		wt.ApplyCapabilities(caps)
		if seq := restoreFrame(t, wt, peer); !strings.Contains(seq, term.SeqDisableMouse) {
			t.Errorf("Restore left mouse reporting on: %q", seq)
		}
	})

	t.Run("entered inline, alt screen switched on later", func(t *testing.T) {
		wt, _, peer := newStalledWireTerminal(t, WebTerminalConfig{})
		wt.SetAltScreen(false)
		if err := wt.EnterRaw(); err != nil {
			t.Fatalf("EnterRaw: %v", err)
		}
		wt.SetAltScreen(true)
		seq := restoreFrame(t, wt, peer)
		if strings.Contains(seq, term.SeqExitAltScreen) {
			t.Errorf("Restore left an alternate screen the session never entered: %q", seq)
		}
		if strings.Contains(seq, term.SeqDisableMouse) {
			t.Errorf("Restore turned off mouse reporting the session never turned on: %q", seq)
		}
		// Entering again follows the setting of that moment.
		if err := wt.EnterRaw(); err != nil {
			t.Fatalf("EnterRaw: %v", err)
		}
		if seq := restoreFrame(t, wt, peer); !strings.Contains(seq, term.SeqExitAltScreen) {
			t.Errorf("second Restore did not leave the alternate screen: %q", seq)
		}
	})
}

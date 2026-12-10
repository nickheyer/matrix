package term

import (
	"bytes"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestModeTrackerLifecycle(t *testing.T) {
	mt := ModeTracker{AltScreen: true}
	enter := mt.BeginEnter(Capabilities{MouseSGR: true, KittyKeyboard: true, ColorSchemeNotify: true, SyncHold: true})
	for _, want := range []string{SeqEnterAltScreen, SeqHideCursor, SeqEnableBracketPaste, SeqEnableFocus, SeqEnableMouse, SeqPushKittyKeyboard, SeqEnableColorSchemeNotify} {
		if !strings.Contains(enter, want) {
			t.Fatalf("BeginEnter missing %q", want)
		}
	}

	// Dynamic capability downgrade disables Kitty + 2031 cleanly.
	downgrade := mt.SyncCapabilities(Capabilities{MouseSGR: true})
	if !strings.Contains(downgrade, SeqPopKittyKeyboard) || !strings.Contains(downgrade, SeqDisableColorSchemeNotify) {
		t.Fatalf("SyncCapabilities downgrade = %q", downgrade)
	}
	// Restore emits SyncHold end, disables mouse/focus/paste, shows cursor, exits alt screen.
	rest := mt.EndRestore(true)
	for _, want := range []string{SeqEndSyncOutput, SeqDisableMouse, SeqShowCursor, SeqExitAltScreen} {
		if !strings.Contains(rest, want) {
			t.Fatalf("EndRestore missing %q", want)
		}
	}
	if mt.EndRestore(true) != "" {
		t.Fatal("idempotent second EndRestore must return empty string")
	}
}

func TestStreamTerminalIOAndClosing(t *testing.T) {
	var mu sync.Mutex
	var out bytes.Buffer
	caps := Capabilities{
		ColorProfile:  style.ProfileTrueColor,
		MouseSGR:      true,
		KittyKeyboard: true,
		OSC52:         true,
	}
	st := NewStreamTerminal(9999, -5, caps, func(p []byte) error {
		mu.Lock()
		defer mu.Unlock()
		out.Write(p)
		return nil
	}, nil)

	w, h, err := st.Size()
	if err != nil || w != 1024 || h != 24 {
		t.Fatalf("clamped initial size = (%d, %d, %v), want (1024, 24)", w, h, err)
	}
	if err := st.EnterRaw(); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTitle("hello\nworld\x1b"); err != nil {
		t.Fatal(err)
	}
	if err := st.CopyClipboard("clip"); err != nil {
		t.Fatal(err)
	}
	st.FeedInput([]byte("abcdef"))
	var buf [3]byte
	if n, err := st.Read(buf[:]); err != nil || n != 3 || string(buf[:]) != "abc" {
		t.Fatalf("first Read = (%d, %q, %v)", n, buf[:n], err)
	}
	if n, err := st.Read(buf[:]); err != nil || n != 3 || string(buf[:]) != "def" {
		t.Fatalf("second Read = (%d, %q, %v)", n, buf[:n], err)
	}

	st.SetSize(120, 40)
	ev := <-st.ResizeCh()
	if ev.Width != 120 || ev.Height != 40 {
		t.Fatalf("resize event = %+v", ev)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Write([]byte("x")); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Write after Close = %v, want net.ErrClosed", err)
	}
	if err := st.EnterRaw(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("EnterRaw after Close = %v, want net.ErrClosed", err)
	}
	if _, err := st.Read(buf[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("Read after Close = %v, want io.EOF", err)
	}
}

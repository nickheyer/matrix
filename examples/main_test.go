package main

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
)

func TestGalleryTabsAndOverlays(t *testing.T) {
	h, err := matrix.NewTestApp(galleryApp("/widgets"), 120, 36)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Controls & Forms") {
		t.Fatalf("expected widgets tab rendered:\n%s", h.ScreenText())
	}

	// Switch across all 5 tabs via Alt+digit shortcuts.
	for _, tc := range []struct {
		key  rune
		want string
	}{
		{'2', "welcome.go"},
		{'3', "Telemetry"},
		{'4', "Canvas"},
		{'5', "Torus"},
		{'1', "Controls & Forms"},
	} {
		h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: tc.key, Mod: term.ModAlt})
		if !h.Contains(tc.want) {
			t.Fatalf("after pressing Alt+%c expected %q on screen:\n%s", tc.key, tc.want, h.ScreenText())
		}
	}

	// Cycle theme via Alt+t.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 't', Mod: term.ModAlt})
	if !h.Contains("Catppuccin") {
		t.Fatalf("expected theme switch to Catppuccin:\n%s", h.ScreenText())
	}

	// Open & dismiss HelpModal via F1 and Escape.
	h.Press(term.KeyF1)
	if !h.Contains("Keyboard Shortcuts") {
		t.Fatalf("expected HelpModal after F1:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)
	if h.Contains("Keyboard Shortcuts") {
		t.Fatalf("expected HelpModal dismissed on Escape:\n%s", h.ScreenText())
	}

	// Open & dismiss CommandPalette via Ctrl+K and Escape.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'k', Mod: term.ModCtrl})
	if !h.Contains("Command Palette") {
		t.Fatalf("expected CommandPalette after Ctrl+K:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)
	if h.Contains("Command Palette") {
		t.Fatalf("expected CommandPalette dismissed on Escape:\n%s", h.ScreenText())
	}
}

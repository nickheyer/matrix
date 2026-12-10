package keymap_test

import (
	"testing"

	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/term"
)

func TestNormalizeKeyTokenAliasesFKeysAndModifiers(t *testing.T) {
	cases := []struct {
		spec      string
		wantCanon string
		wantDisp  string
	}{
		{"f1", "f1", "F1"},
		{"f2", "f2", "F2"},
		{"f3", "f3", "F3"},
		{"f4", "f4", "F4"},
		{"f5", "f5", "F5"},
		{"f6", "f6", "F6"},
		{"f7", "f7", "F7"},
		{"f8", "f8", "F8"},
		{"f9", "f9", "F9"},
		{"f10", "f10", "F10"},
		{"f11", "f11", "F11"},
		{"f12", "f12", "F12"},
		{"esc", "esc", "Esc"},
		{"ret", "enter", "Enter"},
		{"cr", "enter", "Enter"},
		{"enter", "enter", "Enter"},
		{"tab", "tab", "Tab"},
		{"bs", "backspace", "Backspace"},
		{"bksp", "backspace", "Backspace"},
		{"backspace", "backspace", "Backspace"},
		{"spc", "space", "Space"},
		{"down", "down", "↓"},
		{"left", "left", "←"},
		{"right", "right", "→"},
		{"home", "home", "Home"},
		{"end", "end", "End"},
		{"pgup", "pgup", "PgUp"},
		{"page_up", "pgup", "PgUp"},
		{"pgdn", "pgdown", "PgDn"},
		{"pgdown", "pgdown", "PgDn"},
		{"pagedown", "pgdown", "PgDn"},
		{"page_down", "pgdown", "PgDn"},
		{"ins", "insert", "Ins"},
		{"insert", "insert", "Ins"},
		{"del", "delete", "Del"},
		{"delete", "delete", "Del"},
		{"control+meta+win+a", "ctrl+alt+super+a", "Ctrl+Alt+Super+A"},
		{"opt+cmd+b", "alt+super+b", "Alt+Super+B"},
		{"option+command+c", "alt+super+c", "Alt+Super+C"},
		{"alt+Ω", "alt+Ω", "Alt+Ω"},
		{"ä", "ä", "ä"},
	}

	for _, tc := range cases {
		seq, err := keymap.ParseSequence(tc.spec)
		if err != nil {
			t.Fatalf("ParseSequence(%q) error: %v", tc.spec, err)
		}
		if seq.Canonical() != tc.wantCanon {
			t.Errorf("ParseSequence(%q).Canonical() = %q, want %q", tc.spec, seq.Canonical(), tc.wantCanon)
		}
		if seq.Display() != tc.wantDisp {
			t.Errorf("ParseSequence(%q).Display() = %q, want %q", tc.spec, seq.Display(), tc.wantDisp)
		}
	}

	if (keymap.Sequence{}).Canonical() != "" || (keymap.Sequence{}).Display() != "" {
		t.Fatal("empty Sequence Canonical/Display should be empty")
	}

	st, err := keymap.ParseStroke("ctrl+k")
	if err != nil {
		t.Fatal(err)
	}
	if !st.Matches(term.KeyEvent{Key: term.KeyRune, Rune: 'k', Mod: term.ModCtrl}) {
		t.Fatal("Stroke.Matches should match ctrl+k")
	}
	if st.Matches(term.KeyEvent{Key: term.KeyRune, Rune: 'x', Mod: term.ModCtrl}) {
		t.Fatal("Stroke.Matches should not match ctrl+x")
	}

	// StrokeFromEvent fallback when event string is unparseable (e.g. KeyRune space).
	fb := keymap.StrokeFromEvent(term.KeyEvent{Key: term.KeyRune, Rune: ' '})
	if fb.Canonical != " " || fb.Display != " " {
		t.Fatalf("unexpected StrokeFromEvent fallback: %+v", fb)
	}

	bad := []string{"", "   ", "ctrl+", "ctrl+++", "unknown+x", "ctrl+invalidkeyname"}
	for _, tok := range bad {
		if _, err := keymap.ParseStroke(tok); err == nil {
			t.Errorf("ParseStroke(%q) expected error", tok)
		}
	}
}

// "shift+<symbol>" can never equal term.KeyEvent.String() (shift is folded into the produced
// character), so such a binding would silently never fire. It must be rejected at parse time.
func TestParseRejectsUnmatchableShiftedSymbol(t *testing.T) {
	for _, spec := range []string{"shift+?", "shift+1", "shift+/", "shift+é", "g shift+;"} {
		seq, err := keymap.ParseSequence(spec)
		if err != nil {
			continue
		}
		// Prove it is dead: no event the input parser can produce matches it.
		last := seq[len(seq)-1]
		for _, ev := range []term.KeyEvent{
			{Key: term.KeyRune, Rune: '?'}, {Key: term.KeyRune, Rune: '?', Mod: term.ModShift},
			{Key: term.KeyRune, Rune: '1', Mod: term.ModShift}, {Key: term.KeyRune, Rune: '/', Mod: term.ModShift},
			{Key: term.KeyRune, Rune: 'é', Mod: term.ModShift}, {Key: term.KeyRune, Rune: ';', Mod: term.ModShift},
		} {
			if last.Matches(ev) {
				t.Fatalf("%q unexpectedly matches %+v", spec, ev)
			}
		}
		t.Errorf("ParseSequence(%q) = %q accepted, but no key event can ever match it", spec, seq.Canonical())
	}
	// Shift remains valid with named keys, letters, and alongside other modifiers.
	for _, spec := range []string{"shift+space", "shift+tab", "shift+g", "ctrl+shift+?", "alt+shift+1"} {
		if _, err := keymap.ParseSequence(spec); err != nil {
			t.Errorf("ParseSequence(%q) unexpectedly failed: %v", spec, err)
		}
	}
}

func TestParseSequenceCanonicalizationAndErrors(t *testing.T) {
	cases := []struct {
		spec      string
		wantCanon string
		wantDisp  string
	}{
		{"ctrl+k", "ctrl+k", "Ctrl+K"},
		{"Ctrl+K", "ctrl+k", "Ctrl+K"},
		{"Alt+Ctrl+K", "ctrl+alt+k", "Ctrl+Alt+K"},
		{"g g", "g g", "g g"},
		{"G", "shift+g", "G"},
		{"shift+g", "shift+g", "G"},
		{"ctrl+x ctrl+s", "ctrl+x ctrl+s", "Ctrl+X Ctrl+S"},
		{"space f f", "space f f", "Space f f"},
		{"ctrl+shift+D", "ctrl+shift+d", "Ctrl+Shift+D"},
		{"backtab", "shift+tab", "Shift+Tab"},
		{"escape", "esc", "Esc"},
		{"return", "enter", "Enter"},
		{"pageup", "pgup", "PgUp"},
		{"+", "+", "+"},
		{"ctrl++", "ctrl++", "Ctrl++"},
		{"?", "?", "?"},
		{"up", "up", "↑"},
	}

	for _, tc := range cases {
		seq, err := keymap.ParseSequence(tc.spec)
		if err != nil {
			t.Fatalf("ParseSequence(%q) unexpected error: %v", tc.spec, err)
		}
		if seq.Canonical() != tc.wantCanon {
			t.Errorf("ParseSequence(%q).Canonical() = %q, want %q", tc.spec, seq.Canonical(), tc.wantCanon)
		}
		if seq.Display() != tc.wantDisp {
			t.Errorf("ParseSequence(%q).Display() = %q, want %q", tc.spec, seq.Display(), tc.wantDisp)
		}
	}

	bad := []string{"", "   ", "ctrl+", "bogus+k", "ctrl+notakey"}
	for _, spec := range bad {
		if _, err := keymap.ParseSequence(spec); err == nil {
			t.Errorf("ParseSequence(%q) expected error, got nil", spec)
		}
	}
}

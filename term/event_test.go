package term

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestInputParserAllKeyProtocolsAndProbeHelpers(t *testing.T) {
	var p InputParser

	// Lone ESC flush & nil feed
	if evs := p.Feed([]byte{0x1b}, false); len(evs) != 0 || !p.HasPendingEscape() {
		t.Fatal("expected pending escape after lone ESC")
	}
	if evs := p.Feed(nil, true); len(evs) != 1 || evs[0].(KeyEvent).Key != KeyEscape || p.HasPendingEscape() {
		t.Fatalf("expected KeyEscape on flush, got %#v", evs)
	}

	// Control bytes, double ESC, Alt+ctrl, Alt+space, Alt+UTF8, partial UTF-8
	ctrlStream := []byte{0x00, '\r', '\t', 0x7f, 0x01, 0x1c, 0x1b, 0x1b, 0x1b, 0x01, 0x1b, ' ', 0x1b, 0xc3, 0xa9}
	evs := p.Feed(ctrlStream, true)
	if len(evs) < 9 {
		t.Fatalf("expected control/alt events, got %#v", evs)
	}

	// Incomplete UTF-8 waits then recovers cleanly
	if evs := p.Feed([]byte{0xc3}, false); len(evs) != 0 {
		t.Fatalf("expected incomplete utf8 prefix to wait, got %#v", evs)
	}
	evs = p.Feed([]byte{'a', 'b', 'c', 'd'}, false)
	if len(evs) != 5 {
		t.Fatalf("expected invalid utf8 recovery yielding RuneError+'a','b','c','d', got %#v", evs)
	}

	// SS3 keys
	for _, b := range []byte{'A', 'B', 'C', 'D', 'H', 'F', 'P', 'Q', 'R', 'S', 'X'} {
		evs = p.Feed([]byte{'\x1b', 'O', b}, false)
		if len(evs) != 1 {
			t.Fatalf("SS3 %c failed: %#v", b, evs)
		}
	}

	// CSI keys + modifiers + tilde codes
	csiSeqs := []string{
		"\x1b[A", "\x1b[B", "\x1b[C", "\x1b[D", "\x1b[H", "\x1b[F", "\x1b[Z",
		"\x1b[P", "\x1b[Q", "\x1b[R", "\x1b[S", "\x1b[1;9A", "\x1b[1;3B",
		"\x1b[1~", "\x1b[2~", "\x1b[3~", "\x1b[4~", "\x1b[5~", "\x1b[6~", "\x1b[7~", "\x1b[8~",
		"\x1b[11~", "\x1b[12~", "\x1b[13~", "\x1b[14~", "\x1b[15~", "\x1b[17~", "\x1b[18~",
		"\x1b[19~", "\x1b[20~", "\x1b[21~", "\x1b[23~", "\x1b[24~", "\x1b[99~",
		"\x1b[O", // FocusOut
	}
	for _, seq := range csiSeqs {
		if got := p.Feed([]byte(seq), false); len(got) != 1 {
			t.Fatalf("CSI %q returned %#v", seq, got)
		}
	}

	// Kitty special keys, repeat, release (ignored), invalid
	kittySeqs := []string{
		"\x1b[9;2u", "\x1b[9;1u", "\x1b[13;1:2u", "\x1b[27u", "\x1b[32u", "\x1b[127u", "\x1b[97;1:3u", "\x1b[;u",
	}
	var kCount int
	for _, seq := range kittySeqs {
		kCount += len(p.Feed([]byte(seq), false))
	}
	if kCount != 6 {
		t.Fatalf("expected 6 kitty events (1 release ignored, 1 bad ignored), got %d", kCount)
	}

	// SGR mouse press/release/drag/move/wheel/mods/invalid
	mouseSeqs := []string{
		"\x1b[<0;1;1M", "\x1b[<1;2;2M", "\x1b[<2;3;3M", "\x1b[<3;4;4m",
		"\x1b[<32;5;5M", "\x1b[<35;6;6M", "\x1b[<64;1;1M", "\x1b[<65;1;1M",
		"\x1b[<66;1;1M", "\x1b[<67;1;1M", "\x1b[<28;1;1M", "\x1b[<;1;1M",
	}
	var mCount int
	for _, seq := range mouseSeqs {
		mCount += len(p.Feed([]byte(seq), false))
	}
	if mCount != 11 {
		t.Fatalf("expected 11 mouse events, got %d", mCount)
	}

	// Malformed CSI / OSC / DCS / APC recovery
	_ = p.Feed([]byte("\x1b["+strings.Repeat("1;", 70)+"m"), false)
	_ = p.Feed([]byte("\x1b]11;"+strings.Repeat("a", 4100)+"\x07"), false)
	_ = p.Feed([]byte("\x1bP"+strings.Repeat("a", 4100)+"\x1b\\"), false)
	_ = p.Feed([]byte("\x1b]11;abc\x1bX"), false)
	_ = p.Feed([]byte("\x1bPabc\x1bX"), false)
	_ = p.Feed([]byte("\x1b[?;u\x1b[?c\x1b[?1;$y\x1b[?997;9n\x1b[6;0;0t"), false)

	// KeyEvent.String all remaining key constants + ModSuper + isEvent markers
	allKeys := []Key{
		KeyUnknown, KeyEnter, KeyTab, KeyBackTab, KeyBackspace, KeyEscape, KeySpace,
		KeyUp, KeyDown, KeyLeft, KeyRight, KeyHome, KeyEnd, KeyPageUp, KeyPageDown,
		KeyInsert, KeyDelete, KeyF1, KeyF2, KeyF3, KeyF4, KeyF5, KeyF6,
		KeyF7, KeyF8, KeyF9, KeyF10, KeyF11, KeyF12,
	}
	for _, k := range allKeys {
		ke := KeyEvent{Key: k, Mod: ModCtrl | ModAlt | ModSuper | ModShift}
		if ke.String() == "" {
			t.Fatalf("empty String for key %d", k)
		}
		ke.isEvent()
	}
	MouseEvent{}.isEvent()
	PasteEvent{}.isEvent()
	ResizeEvent{}.isEvent()
	FocusEvent{}.isEvent()

	// Probe helpers & XTVERSION hints
	if seq := ProbeSequence(Capabilities{MouseSGR: false}); seq != "" {
		t.Fatalf("expected empty ProbeSequence for dumb terminal, got %q", seq)
	}
	fullSeq := ProbeSequence(Capabilities{MouseSGR: true, OSC8: true})
	if !strings.Contains(fullSeq, SeqQueryXTVersion) || !strings.Contains(fullSeq, SeqQueryKittyGraphics) {
		t.Fatalf("expected full ProbeSequence, got %q", fullSeq)
	}
	respEvents := []Event{
		DA1Event{}, DECRPMEvent{}, KittyKeyboardEvent{}, KittyGraphicsEvent{},
		XTVersionEvent{}, BackgroundColorEvent{}, CellSizeEvent{}, ColorSchemeEvent{},
	}
	for _, ev := range respEvents {
		ev.isEvent()
		if !IsTerminalResponseEvent(ev) {
			t.Fatalf("IsTerminalResponseEvent(%T) = false", ev)
		}
	}
	if IsTerminalResponseEvent(KeyEvent{}) || IsTerminalResponseEvent(nil) {
		t.Fatal("KeyEvent/nil should not be terminal response events")
	}

	ps := NewProbeState(Capabilities{OSC8: true, KittyKeyboard: true, KittyGraphics: true, Sixel: true})
	ps.ApplyEvent(XTVersionEvent{Name: "tmux 3.4 kitty"})
	ps.ApplyEvent(ColorSchemeEvent{Dark: true})
	ps.ApplyEvent(BackgroundColorEvent{Color: style.RGB(250, 250, 250)})
	ps.ApplyEvent(CellSizeEvent{WidthPx: 9, HeightPx: 18})
	ps.ApplyEvent(DECRPMEvent{Mode: 2026, Status: 1})
	ps.ApplyEvent(DECRPMEvent{Mode: 2031, Status: 3})
	ps.ApplyEvent(DA1Event{DeviceClass: 62, Params: []int{1, 2}}) // no 4 -> clears Sixel
	ps.ApplyEvent(ColorSchemeEvent{Dark: true})                   // post-DA1 theme change overrides OSC11!
	if consumed, _ := ps.ApplyEvent(KeyEvent{Key: KeyEnter}); consumed {
		t.Fatal("user KeyEvent should not be consumed by ProbeState")
	}
	final := ps.Finalize()
	if !final.InTmux || final.KittyKeyboard || final.KittyGraphics || final.Sixel || !final.BackgroundIsDark {
		t.Fatalf("unexpected finalized ProbeState caps: %+v", final)
	}
}

func TestKeyEventCanonicalFormattingAndMatches(t *testing.T) {
	cases := []struct {
		ev      KeyEvent
		wantStr string
		match   []string
		noMatch []string
	}{
		{
			ev:      KeyEvent{Key: KeyRune, Rune: 'g'},
			wantStr: "g",
			match:   []string{"g"},
			noMatch: []string{"G", "shift+g"},
		},
		{
			ev:      KeyEvent{Key: KeyRune, Rune: 'G'},
			wantStr: "shift+g",
			match:   []string{"G", "shift+g", "Shift+G"},
			noMatch: []string{"g"},
		},
		{
			ev:      KeyEvent{Key: KeyRune, Rune: 'G', Mod: ModShift},
			wantStr: "shift+g",
			match:   []string{"G", "shift+g"},
			noMatch: []string{"g"},
		},
		{
			ev:      KeyEvent{Key: KeyRune, Rune: 'g', Mod: ModShift},
			wantStr: "shift+g",
			match:   []string{"G", "shift+g"},
			noMatch: []string{"g"},
		},
		{
			ev:      KeyEvent{Key: KeyRune, Rune: 'D', Mod: ModCtrl | ModShift},
			wantStr: "ctrl+shift+d",
			match:   []string{"ctrl+shift+d", "Ctrl+Shift+D"},
			noMatch: []string{"ctrl+d"},
		},
		{
			ev:      KeyEvent{Key: KeyRune, Rune: '?', Mod: ModShift},
			wantStr: "?",
			match:   []string{"?"},
			noMatch: []string{"shift+?"},
		},
		{
			ev:      KeyEvent{Key: KeyBackTab, Mod: ModShift},
			wantStr: "shift+tab",
			match:   []string{"shift+tab", "Shift+Tab"},
			noMatch: []string{"tab"},
		},
	}

	for _, tc := range cases {
		if got := tc.ev.String(); got != tc.wantStr {
			t.Errorf("%+v.String() = %q, want %q", tc.ev, got, tc.wantStr)
		}
		for _, m := range tc.match {
			if !tc.ev.Matches(m) {
				t.Errorf("%+v.Matches(%q) = false, want true", tc.ev, m)
			}
		}
		for _, nm := range tc.noMatch {
			if tc.ev.Matches(nm) {
				t.Errorf("%+v.Matches(%q) = true, want false", tc.ev, nm)
			}
		}
	}
}

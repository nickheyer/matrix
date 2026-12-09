package term

import (
	"reflect"
	"testing"
)

func feedAll(data string) []Event {
	var p InputParser
	evs := p.Feed([]byte(data), false)
	return append(evs, p.Feed(nil, true)...)
}

// feedBytewise feeds data one byte per read, as a slow PTY or SSH link may deliver it.
func feedBytewise(data string) []Event {
	var p InputParser
	var evs []Event
	for i := 0; i < len(data); i++ {
		evs = append(evs, p.Feed([]byte{data[i]}, false)...)
	}
	return append(evs, p.Feed(nil, true)...)
}

func requireEvents(t *testing.T, input string, want ...Event) {
	t.Helper()
	for _, got := range [][]Event{feedAll(input), feedBytewise(input)} {
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Feed(%q) = %#v, want %#v", input, got, want)
		}
	}
}

// Key encodings of widely used terminals that are not xterm-style: the Linux virtual console
// (F1-F5 as CSI [ A..E), Konsole (SS3 with a modifier for F1-F4), rxvt-unicode (shift / ctrl
// arrows as CSI a..d / SS3 a..d, and ^ $ @ finals for ctrl / shift / ctrl+shift on tilde keys),
// and application-keypad mode (SS3 M / j..y, left behind by programs that enable DECKPAM).
func TestParserLegacyTerminalKeyVariants(t *testing.T) {
	requireEvents(t, "\x1b[[A", KeyEvent{Key: KeyF1})
	requireEvents(t, "\x1b[[E", KeyEvent{Key: KeyF5})
	requireEvents(t, "\x1bO5P", KeyEvent{Key: KeyF1, Mod: ModCtrl})
	requireEvents(t, "\x1bO2S", KeyEvent{Key: KeyF4, Mod: ModShift})
	requireEvents(t, "\x1bOa", KeyEvent{Key: KeyUp, Mod: ModCtrl})
	requireEvents(t, "\x1bOd", KeyEvent{Key: KeyLeft, Mod: ModCtrl})
	requireEvents(t, "\x1b[b", KeyEvent{Key: KeyDown, Mod: ModShift})
	requireEvents(t, "\x1b[c", KeyEvent{Key: KeyRight, Mod: ModShift})
	requireEvents(t, "\x1b[3$", KeyEvent{Key: KeyDelete, Mod: ModShift})
	requireEvents(t, "\x1b[5^", KeyEvent{Key: KeyPageUp, Mod: ModCtrl})
	requireEvents(t, "\x1b[7@", KeyEvent{Key: KeyHome, Mod: ModCtrl | ModShift})
	requireEvents(t, "\x1b[24^", KeyEvent{Key: KeyF12, Mod: ModCtrl})
	requireEvents(t, "\x1bOM", KeyEvent{Key: KeyEnter})
	requireEvents(t, "\x1bOk", KeyEvent{Key: KeyRune, Rune: '+'})
	requireEvents(t, "\x1bOq", KeyEvent{Key: KeyRune, Rune: '1'})
	requireEvents(t, "\x1bOn", KeyEvent{Key: KeyRune, Rune: '.'})

	// A DECRPM reply (intermediate '$' followed by its final) is still a reply, not a key.
	requireEvents(t, "\x1b[?2026;2$y", DECRPMEvent{Mode: 2026, Status: 2})
	// An unrecognised CSI [ form stays a single unknown key instead of typing a letter.
	requireEvents(t, "\x1b[[Zq", KeyEvent{Key: KeyUnknown}, KeyEvent{Key: KeyRune, Rune: 'Z'}, KeyEvent{Key: KeyRune, Rune: 'q'})
}

// With "option as meta" (macOS Terminal.app, iTerm2 Esc+) and in rxvt, Alt+<special key> is the
// key's own sequence prefixed with ESC. It must arrive as one Alt-modified key, not as an
// Escape press (which typically closes the active dialog) followed by the bare key.
func TestParserEscPrefixedSpecialKeysAreAlt(t *testing.T) {
	requireEvents(t, "\x1b\x1b[A", KeyEvent{Key: KeyUp, Mod: ModAlt})
	requireEvents(t, "\x1b\x1bOD", KeyEvent{Key: KeyLeft, Mod: ModAlt})
	requireEvents(t, "\x1b\x1b[5~", KeyEvent{Key: KeyPageUp, Mod: ModAlt})
	requireEvents(t, "\x1b\x1b[1;5C", KeyEvent{Key: KeyRight, Mod: ModAlt | ModCtrl})
	// Two Escape presses stay two Escape presses, and an ESC before a non-key sequence stays Escape.
	requireEvents(t, "\x1b\x1b", KeyEvent{Key: KeyEscape}, KeyEvent{Key: KeyEscape})
	requireEvents(t, "\x1b\x1b[200~hi\x1b[201~", KeyEvent{Key: KeyEscape}, PasteEvent{Text: "hi"})
	requireEvents(t, "\x1b\x1b[I", KeyEvent{Key: KeyEscape}, FocusEvent{Focused: true})
	requireEvents(t, "\x1b\x1bx", KeyEvent{Key: KeyEscape}, KeyEvent{Key: KeyRune, Rune: 'x', Mod: ModAlt})
}

// Ctrl+\ Ctrl+] Ctrl+^ Ctrl+_ arrive as 0x1c..0x1f on every legacy terminal; under the Kitty
// keyboard protocol the same chords arrive as CSI u. Both must produce the same key.
func TestParserCtrlPunctuationMatchesKittyProtocol(t *testing.T) {
	cases := []struct {
		legacy byte
		kitty  string
		name   string
	}{
		{0x1c, "\x1b[92;5u", "ctrl+\\"},
		{0x1d, "\x1b[93;5u", "ctrl+]"},
		{0x1e, "\x1b[94;5u", "ctrl+^"},
		{0x1f, "\x1b[95;5u", "ctrl+_"},
	}
	for _, tc := range cases {
		legacy := feedAll(string([]byte{tc.legacy}))
		kitty := feedAll(tc.kitty)
		if len(legacy) != 1 || len(kitty) != 1 {
			t.Fatalf("%s: legacy %#v kitty %#v", tc.name, legacy, kitty)
		}
		lk, kk := legacy[0].(KeyEvent), kitty[0].(KeyEvent)
		if lk.String() != tc.name || kk.String() != tc.name || !lk.Matches(tc.name) {
			t.Fatalf("%s: legacy %q kitty %q", tc.name, lk.String(), kk.String())
		}
	}
	// And with Alt (ESC prefix).
	requireEvents(t, "\x1b\x1d", KeyEvent{Key: KeyRune, Rune: ']', Mod: ModCtrl | ModAlt})
}

// Mouse buttons 8-11 (back/forward thumb buttons) are reported with bit 128. They must not be
// decoded as left/middle/right presses: a "back" press would click whatever is under the pointer.
func TestParserExtraMouseButtonsAreNotClicks(t *testing.T) {
	requireEvents(t, "\x1b[<128;5;3M", MouseEvent{X: 4, Y: 2, Button: MouseButton4, Action: MousePress})
	requireEvents(t, "\x1b[<128;5;3m", MouseEvent{X: 4, Y: 2, Button: MouseButton4, Action: MouseRelease})
	requireEvents(t, "\x1b[<129;5;3M", MouseEvent{X: 4, Y: 2, Button: MouseButton5, Action: MousePress})
	requireEvents(t, "\x1b[<161;5;3M", MouseEvent{X: 4, Y: 2, Button: MouseButton5, Action: MouseDrag})
	requireEvents(t, "\x1b[<130;5;3M")
	requireEvents(t, "\x1b[<131;5;3m")
}

// Terminals without SGR 1006 (the Linux console with gpm, older emulators) answer the enabled
// mouse modes with X10-encoded reports: ESC [ M Cb Cx Cy. Each report used to be decoded as an
// unknown key followed by three typed characters.
func TestParserX10MouseReports(t *testing.T) {
	x10 := func(cb, x, y int) string { return "\x1b[M" + string([]byte{byte(32 + cb), byte(33 + x), byte(33 + y)}) }
	requireEvents(t, x10(0, 10, 5), MouseEvent{X: 10, Y: 5, Button: MouseLeft, Action: MousePress})
	requireEvents(t, x10(2, 0, 0), MouseEvent{X: 0, Y: 0, Button: MouseRight, Action: MousePress})
	requireEvents(t, x10(3, 10, 5), MouseEvent{X: 10, Y: 5, Button: MouseNone, Action: MouseRelease})
	requireEvents(t, x10(32, 11, 5), MouseEvent{X: 11, Y: 5, Button: MouseLeft, Action: MouseDrag})
	requireEvents(t, x10(35, 12, 6), MouseEvent{X: 12, Y: 6, Button: MouseNone, Action: MouseMove})
	requireEvents(t, x10(64, 1, 1), MouseEvent{X: 1, Y: 1, Action: MouseWheelUp})
	requireEvents(t, x10(16, 3, 3), MouseEvent{X: 3, Y: 3, Button: MouseLeft, Action: MousePress, Mod: ModCtrl})
	requireEvents(t, x10(0, 1, 1)+"ab", MouseEvent{X: 1, Y: 1, Button: MouseLeft, Action: MousePress},
		KeyEvent{Key: KeyRune, Rune: 'a'}, KeyEvent{Key: KeyRune, Rune: 'b'})
	// Alt+[ followed by M typed by hand (nothing else arrives) is still those two keys.
	requireEvents(t, "\x1b[M", KeyEvent{Key: KeyRune, Rune: '[', Mod: ModAlt}, KeyEvent{Key: KeyRune, Rune: 'M'})
}

// Under the Kitty keyboard protocol (pushed with the disambiguate flag) keypad keys and keys
// without a legacy encoding arrive as CSI u with code points from the Unicode private use area.
// They must map to the keys they are, never be inserted into text as private-use characters.
func TestParserKittyFunctionalKeys(t *testing.T) {
	requireEvents(t, "\x1b[57414u", KeyEvent{Key: KeyEnter})                           // KP_ENTER
	requireEvents(t, "\x1b[57399u", KeyEvent{Key: KeyRune, Rune: '0'})                 // KP_0
	requireEvents(t, "\x1b[57408u", KeyEvent{Key: KeyRune, Rune: '9'})                 // KP_9
	requireEvents(t, "\x1b[57409u", KeyEvent{Key: KeyRune, Rune: '.'})                 // KP_DECIMAL
	requireEvents(t, "\x1b[57410u", KeyEvent{Key: KeyRune, Rune: '/'})                 // KP_DIVIDE
	requireEvents(t, "\x1b[57413;5u", KeyEvent{Key: KeyRune, Rune: '+', Mod: ModCtrl}) // ctrl+KP_ADD
	requireEvents(t, "\x1b[57417u", KeyEvent{Key: KeyLeft})                            // KP_LEFT
	requireEvents(t, "\x1b[57419;3u", KeyEvent{Key: KeyUp, Mod: ModAlt})               // alt+KP_UP
	requireEvents(t, "\x1b[57421u", KeyEvent{Key: KeyPageUp})                          // KP_PAGE_UP
	requireEvents(t, "\x1b[57426u", KeyEvent{Key: KeyDelete})                          // KP_DELETE
	for _, seq := range []string{"\x1b[57363u", "\x1b[57376u", "\x1b[57428u", "\x1b[57441u", "\x1b[57427u", "\x1b[0u"} {
		evs := feedAll(seq)
		if len(evs) != 1 {
			t.Fatalf("Feed(%q) = %#v", seq, evs)
		}
		if ke := evs[0].(KeyEvent); ke.Key == KeyRune {
			t.Fatalf("Feed(%q) = %#v: a functional key would be typed as text", seq, ke)
		}
	}
}

// xterm's modifyOtherKeys (a common X resource, and what tmux forwards with extended-keys)
// reports modified keys as CSI 27 ; mod ; code ~.
func TestParserModifyOtherKeys(t *testing.T) {
	requireEvents(t, "\x1b[27;5;13~", KeyEvent{Key: KeyEnter, Mod: ModCtrl})
	requireEvents(t, "\x1b[27;2;13~", KeyEvent{Key: KeyEnter, Mod: ModShift})
	requireEvents(t, "\x1b[27;5;105~", KeyEvent{Key: KeyRune, Rune: 'i', Mod: ModCtrl})
	requireEvents(t, "\x1b[27;3;127~", KeyEvent{Key: KeyBackspace, Mod: ModAlt})
	evs := feedAll("\x1b[27;6;65~")
	if len(evs) != 1 || !evs[0].(KeyEvent).Matches("ctrl+shift+a") {
		t.Fatalf("ctrl+shift+a = %#v", evs)
	}
}

// FuzzInputParserAmbiguousPrefixes checks the parser invariants (chunking never changes
// the result, Feed(nil, true) always resolves every pending escape, no nil events) on inputs
// built around the prefixes that now wait for more bytes: ESC ESC, ESC [ [, ESC [ M, and SS3
// with modifier digits.
func FuzzInputParserAmbiguousPrefixes(f *testing.F) {
	for _, s := range []string{
		"\x1b\x1b", "\x1b\x1b[", "\x1b\x1bO", "\x1b\x1b[A", "\x1b\x1b[1;5", "\x1b\x1b[[", "\x1b\x1b[M !",
		"\x1b[[", "\x1b[[A", "\x1b[[Z", "\x1b[M", "\x1b[M !!", "\x1b[M\x1b\x1b\x1b", "\x1b[M\x00\x00\x00",
		"\x1bO", "\x1bO5", "\x1bO55", "\x1bO555", "\x1bO5555P", "\x1bO5P", "\x1bO;P",
		"\x1b[3$", "\x1b[3$x", "\x1b[?3$y", "\x1b[27;5;13~", "\x1b[57414u", "\x1b[<128;1;1M",
		"\x1b\x1b[200~x\x1b[201~", "\x1c\x1d\x1e\x1f",
	} {
		f.Add(s, uint8(0))
		f.Add(s, uint8(1))
		f.Add(s, uint8(3))
		f.Add(s, uint8(255))
	}
	f.Fuzz(func(t *testing.T, data string, split uint8) {
		whole := feedAll(data)
		var p InputParser
		cut := int(split) % (len(data) + 1)
		chunked := append(p.Feed([]byte(data[:cut]), false), p.Feed([]byte(data[cut:]), false)...)
		chunked = append(chunked, p.Feed(nil, true)...)
		if p.HasPendingEscape() {
			t.Fatal("pending escape survives a flush")
		}
		bytewise := whole
		if len(data) <= 64 {
			bytewise = feedBytewise(data)
		}
		for _, evs := range [][]Event{whole, chunked, bytewise} {
			for i, ev := range evs {
				if ev == nil {
					t.Fatalf("nil event %d", i)
				}
			}
		}
		if !reflect.DeepEqual(whole, chunked) || !reflect.DeepEqual(whole, bytewise) {
			t.Fatalf("chunking changed the result:\nwhole=%#v\nchunk=%#v\nbytes=%#v", whole, chunked, bytewise)
		}
	})
}

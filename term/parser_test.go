package term

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func feedAll(data string) []Event {
	var p InputParser
	evs := p.Feed([]byte(data), false)
	return append(evs, p.Feed(nil, true)...)
}

func feedBytewise(data string) []Event {
	var p InputParser
	var evs []Event
	for i := range len(data) {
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

func describeEvents(evs []Event) string {
	var parts []string
	for _, ev := range evs {
		switch e := ev.(type) {
		case KeyEvent:
			s := fmt.Sprintf("key(%d", e.Key)
			if e.Rune != 0 {
				s += fmt.Sprintf(",%q", e.Rune)
			}
			if e.Mod != 0 {
				s += fmt.Sprintf(",mod=%d", e.Mod)
			}
			parts = append(parts, s+")")
		case PasteEvent:
			parts = append(parts, fmt.Sprintf("paste(%d)", len(e.Text)))
		default:
			parts = append(parts, fmt.Sprintf("%T", ev))
		}
	}
	return strings.Join(parts, " ")
}

// A CSI sequence that is cut short - the terminal was interrupted, bytes were lost, a user
// typed Alt+[ - ends where something that cannot be part of it begins: an ESC, a control
// byte, DEL or a non-ASCII byte. The key that follows is not eaten along with it.
func TestTruncatedCSIDoesNotSwallowFollowingKeys(t *testing.T) {
	up := KeyEvent{Key: KeyUp}
	altBracket := KeyEvent{Key: KeyRune, Rune: '[', Mod: ModAlt}
	cases := []struct {
		name  string
		input string
		want  []Event
	}{
		{"truncated CSI then arrow", "\x1b[1;5\x1b[A", []Event{up}},
		{"truncated CSI then SS3 key", "\x1b[12\x1bOP", []Event{KeyEvent{Key: KeyF1}}},
		{"truncated CSI then Enter", "\x1b[1;2\rx", []Event{KeyEvent{Key: KeyEnter}, KeyEvent{Key: KeyRune, Rune: 'x'}}},
		{"truncated CSI then Tab", "\x1b[5\t", []Event{KeyEvent{Key: KeyTab}}},
		{"truncated CSI then DEL", "\x1b[5\x7f", []Event{KeyEvent{Key: KeyBackspace}}},
		{"truncated CSI then non-ASCII text", "\x1b[1;é", []Event{KeyEvent{Key: KeyRune, Rune: 'é'}}},
		{"Alt+[ then arrow", "\x1b[\x1b[A", []Event{altBracket, up}},
		{"Alt+[ then non-ASCII text", "\x1b[é", []Event{altBracket, KeyEvent{Key: KeyRune, Rune: 'é'}}},
		{"Alt+[ then Enter", "\x1b[\r", []Event{altBracket, KeyEvent{Key: KeyEnter}}},
		{"complete sequences are untouched", "\x1b[1;5A\x1b[A", []Event{KeyEvent{Key: KeyUp, Mod: ModCtrl}, up}},
		{"intermediate bytes are still part of a sequence", "\x1b[?2026;2$y", nil},
	}
	for _, tc := range cases {
		got := feedAll(tc.input)
		if tc.want == nil {
			// Only checked for swallowing nothing visible as keys.
			for _, ev := range got {
				if _, isKey := ev.(KeyEvent); isKey {
					t.Errorf("%s: produced key events: %s", tc.name, describeEvents(got))
				}
			}
			continue
		}
		if describeEvents(got) != describeEvents(tc.want) {
			t.Errorf("%s: got %s, want %s", tc.name, describeEvents(got), describeEvents(tc.want))
		}
	}

	// The same input arriving byte by byte resolves the same way.
	if got := feedBytewise("\x1b[1;5\x1b[A"); describeEvents(got) != describeEvents([]Event{up}) {
		t.Errorf("byte by byte: got %s, want %s", describeEvents(got), describeEvents([]Event{up}))
	}
}

// CSI R is F3 with xterm-style modifiers (CSI 1 ; mod R) - and it is also the terminal's
// answer to a cursor position request (CSI row ; col R). Only the first is a key press.
func TestCursorPositionReportIsNotF3(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  []Event
	}{
		{"\x1b[R", []Event{KeyEvent{Key: KeyF3}}},
		{"\x1b[1R", []Event{KeyEvent{Key: KeyF3}}},
		{"\x1b[1;5R", []Event{KeyEvent{Key: KeyF3, Mod: ModCtrl}}},
		{"\x1b[1;2R", []Event{KeyEvent{Key: KeyF3, Mod: ModShift}}},
		{"\x1b[24;80R", nil},
		{"\x1b[2;1R", nil},
		{"\x1b[37;5Rx", []Event{KeyEvent{Key: KeyRune, Rune: 'x'}}},
	} {
		for _, got := range [][]Event{feedAll(tc.input), feedBytewise(tc.input)} {
			if describeEvents(got) != describeEvents(tc.want) {
				t.Errorf("Feed(%q) = %s, want %s", tc.input, describeEvents(got), describeEvents(tc.want))
			}
		}
	}
}

// feedChunked feeds data in pieces of n bytes.
func feedChunked(data string, n int) []Event {
	var p InputParser
	var evs []Event
	for len(data) > 0 {
		k := min(n, len(data))
		evs = append(evs, p.Feed([]byte(data[:k]), false)...)
		data = data[k:]
	}
	return append(evs, p.Feed(nil, true)...)
}

// An OSC, DCS or APC string longer than the parser is willing to hold is dropped - all of it,
// up to its terminator. What comes after the size limit used to be parsed as typed keys.
func TestOverlongStringSequenceIsDiscardedToItsTerminator(t *testing.T) {
	long := strings.Repeat("a", 3*4096+17)
	x := []Event{KeyEvent{Key: KeyRune, Rune: 'x'}}
	up := []Event{KeyEvent{Key: KeyUp}}
	cases := []struct {
		name  string
		input string
		want  []Event
	}{
		{"OSC ended by BEL", "\x1b]52;c;" + long + "\x07x", x},
		{"OSC ended by ST", "\x1b]52;c;" + long + "\x1b\\x", x},
		{"DCS ended by ST", "\x1bP>|" + long + "\x1b\\x", x},
		{"APC ended by ST", "\x1b_G" + long + "\x1b\\x", x},
		{"DCS does not end at BEL", "\x1bP" + long + "\x07" + long + "\x1b\\x", x},
		{"cut off by the next escape sequence", "\x1b]52;c;" + long + "\x1b[A", up},
		{"two in a row", "\x1b]1;" + long + "\x07\x1b_G" + long + "\x1b\\x", x},
	}
	for _, tc := range cases {
		for name, got := range map[string][]Event{
			"at once":        feedAll(tc.input),
			"byte by byte":   feedBytewise(tc.input),
			"in 1000s":       feedChunked(tc.input, 1000),
			"in 4096s":       feedChunked(tc.input, 4096),
			"in 4097s":       feedChunked(tc.input, 4097),
			"in 3 byte bits": feedChunked(tc.input, 3),
		} {
			if describeEvents(got) != describeEvents(tc.want) {
				d := describeEvents(got)
				if len(d) > 120 {
					d = d[:120] + "..."
				}
				t.Errorf("%s, fed %s: %d events (%s), want %s", tc.name, name, len(got), d, describeEvents(tc.want))
			}
		}
	}

	// A string within the limit is still parsed for what it is.
	if got := feedAll("\x1b]11;rgb:1111/2222/3333\x07"); len(got) != 1 {
		t.Fatalf("OSC 11 reply: %s", describeEvents(got))
	} else if _, ok := got[0].(BackgroundColorEvent); !ok {
		t.Fatalf("OSC 11 reply parsed as %T", got[0])
	}

	// While the rest of an overlong string is still on its way the parser holds nothing back
	// and reports no pending escape (there is nothing a flush could resolve).
	var p InputParser
	if evs := p.Feed([]byte("\x1b]52;c;"+long), false); len(evs) != 0 {
		t.Fatalf("overlong string produced events before its terminator: %s", describeEvents(evs[:min(3, len(evs))]))
	}
	if p.HasPendingEscape() {
		t.Fatalf("a string being discarded counts as a pending escape")
	}
	if len(p.buf) > 1 {
		t.Fatalf("parser retains %d bytes of a string it is discarding", len(p.buf))
	}
	if evs := p.Feed(nil, true); len(evs) != 0 {
		t.Fatalf("flush produced %s", describeEvents(evs))
	}
	if evs := p.Feed([]byte(long+"\x07y"), false); describeEvents(evs) != describeEvents([]Event{KeyEvent{Key: KeyRune, Rune: 'y'}}) {
		t.Fatalf("after the terminator: %s", describeEvents(evs[:min(3, len(evs))]))
	}
}

// A key code beyond the Unicode range must not wrap around into a valid character when it is
// narrowed to a rune (4294967361 is 1<<32 + 'A').
func TestKittyKeyCodeBeyondUnicodeIsNotText(t *testing.T) {
	for _, input := range []string{
		"\x1b[4294967361u",      // kitty keyboard protocol
		"\x1b[4294967361;5u",    // with modifiers
		"\x1b[27;5;4294967361~", // xterm modifyOtherKeys
		"\x1b[1114112u",         // utf8.MaxRune + 1
		"\x1b[9223372036854775807u",
	} {
		for _, ev := range feedAll(input) {
			ke, ok := ev.(KeyEvent)
			if !ok {
				continue
			}
			if ke.Key != KeyUnknown || ke.Rune != 0 {
				t.Errorf("Feed(%q) produced key %d rune %q, want an unknown key without text", input, ke.Key, ke.Rune)
			}
		}
	}
	if got := feedAll("\x1b[1114111u"); len(got) != 1 || got[0].(KeyEvent).Rune != 0x10FFFF {
		t.Errorf("utf8.MaxRune itself: %s", describeEvents(got))
	}
	if got := feedAll("\x1b[97u"); len(got) != 1 || got[0].(KeyEvent).Rune != 'a' {
		t.Errorf("an ordinary key code: %s", describeEvents(got))
	}
}

// A bracketed paste has no size limit of its own: the terminal - or, over SSH and the web
// transport, any remote peer - decides how much arrives before the closing marker, or whether
// one arrives at all. The parser must hand a huge paste on in pieces instead of holding all of
// it: its own memory stays bounded no matter how much is sent.
func TestUnterminatedPasteDoesNotAccumulateWithoutBound(t *testing.T) {
	var p InputParser
	if evs := p.Feed([]byte("\x1b[200~"), false); len(evs) != 0 {
		t.Fatalf("unexpected events %v", evs)
	}
	chunk := []byte(strings.Repeat("0123456789abcdef", 4096)) // 64 KiB
	total, delivered := 0, 0
	for i := 0; i < 512; i++ { // 32 MiB, never terminated
		for _, ev := range p.Feed(chunk, false) {
			pe, ok := ev.(PasteEvent)
			if !ok {
				t.Fatalf("unexpected event %T inside a paste", ev)
			}
			delivered += len(pe.Text)
		}
		total += len(chunk)
		if held := p.pasteBuf.Len() + len(p.buf); held > 2*maxPasteChunk {
			t.Fatalf("after %d bytes of an unterminated paste the parser holds %d bytes", total, held)
		}
	}
	if delivered < total-2*maxPasteChunk {
		t.Fatalf("only %d of %d pasted bytes were handed on", delivered, total)
	}
	// The end of the paste still ends it, and typing works again.
	evs := p.Feed([]byte("tail\x1b[201~x"), false)
	if len(evs) < 2 {
		t.Fatalf("after the closing marker: %d events, want the last piece(s) and a key", len(evs))
	}
	var rest strings.Builder
	for _, ev := range evs[:len(evs)-1] {
		pe, ok := ev.(PasteEvent)
		if !ok {
			t.Fatalf("unexpected event %T before the end of the paste", ev)
		}
		rest.WriteString(pe.Text)
	}
	if delivered+rest.Len() != total+len("tail") || !strings.HasSuffix(rest.String(), "tail") {
		t.Fatalf("paste delivered %d bytes in total, want %d, ending in \"tail\"", delivered+rest.Len(), total+len("tail"))
	}
	if ke, ok := evs[len(evs)-1].(KeyEvent); !ok || ke.Rune != 'x' {
		t.Fatalf("key after paste = %#v", evs[len(evs)-1])
	}
	if p.pasteBuf.Cap() > 64<<10 {
		t.Fatalf("the parser keeps a %d byte buffer after the paste ended", p.pasteBuf.Cap())
	}
}

// Pieces of a split paste join back to exactly what was pasted, never cut a UTF-8 sequence in
// two, and never separate a CR from its LF (a consumer that normalizes line endings per event
// would turn that into two line breaks).
func TestSplitPastePiecesAreSeamless(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	alphabet := []string{"a", "b", " ", "\r\n", "\r\n", "é", "日本", "👩‍💻", "\n", "\t", "x\r\ny"}
	for round := 0; round < 6; round++ {
		var sb strings.Builder
		for sb.Len() < 3*maxPasteChunk+rng.Intn(4096) {
			sb.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		want := sb.String()
		stream := []byte("\x1b[200~" + want + "\x1b[201~")

		var p InputParser
		var pieces []string
		for len(stream) > 0 {
			n := 1 + rng.Intn(70000)
			if n > len(stream) {
				n = len(stream)
			}
			for _, ev := range p.Feed(stream[:n], false) {
				pe, ok := ev.(PasteEvent)
				if !ok {
					t.Fatalf("unexpected event %T", ev)
				}
				pieces = append(pieces, pe.Text)
			}
			stream = stream[n:]
		}
		if got := strings.Join(pieces, ""); got != want {
			t.Fatalf("round %d: pieces join to %d bytes, want %d (content differs)", round, len(got), len(want))
		}
		if len(pieces) < 3 {
			t.Fatalf("round %d: a %d byte paste came as %d piece(s)", round, len(want), len(pieces))
		}
		for i, piece := range pieces {
			if !utf8.ValidString(piece) {
				t.Fatalf("round %d: piece %d is not valid UTF-8 (a character was cut in two)", round, i)
			}
			if len(piece) > maxPasteChunk {
				t.Fatalf("round %d: piece %d is %d bytes, above the %d limit", round, i, len(piece), maxPasteChunk)
			}
			if i+1 < len(pieces) && strings.HasSuffix(piece, "\r") && strings.HasPrefix(pieces[i+1], "\n") {
				t.Fatalf("round %d: CR LF split between pieces %d and %d", round, i, i+1)
			}
		}
	}
}

func TestParseDroppedPaths(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "model one.stl")
	f2 := filepath.Join(dir, "mesh.obj")
	if err := os.WriteFile(f1, []byte("solid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("v 0 0 0"), 0600); err != nil {
		t.Fatal(err)
	}
	escaped := strings.ReplaceAll(f1, " ", `\ `)
	input := escaped + " 'file://" + f2 + "' " + dir + " /nonexistent/file.glb"
	got := ParseDroppedPaths(input)
	if len(got) != 2 || got[0] != f1 || got[1] != f2 {
		t.Fatalf("ParseDroppedPaths = %v, want [%q, %q]", got, f1, f2)
	}
}

package term

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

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

// On xterm an empty pointer name is ignored, so every shape - also one without an X11 name -
// must name a pointer; elsewhere the empty name is what resets the pointer.
func TestFormatMouseShapeAlwaysNamesAPointerForXterm(t *testing.T) {
	const unknown = style.MouseShape(200)
	if got := FormatMouseShape(unknown, true); got != "\x1b]22;xterm\x1b\\" {
		t.Fatalf("unknown shape for xterm: %q, want its stock pointer by name", got)
	}
	if got := FormatMouseShape(style.MouseShapeAuto, true); got != "\x1b]22;xterm\x1b\\" {
		t.Fatalf("auto shape for xterm: %q", got)
	}
	if got := FormatMouseShape(style.MouseShapePointer, true); got != "\x1b]22;hand2\x1b\\" {
		t.Fatalf("pointer shape for xterm: %q", got)
	}
	for shape := style.MouseShapeAuto; shape <= style.MouseShapeHelp; shape++ {
		if got := FormatMouseShape(shape, true); got == "\x1b]22;\x1b\\" {
			t.Fatalf("shape %v has no X11 name: xterm would keep the previous pointer", shape)
		}
	}
	if got := FormatMouseShape(unknown, false); got != "\x1b]22;\x1b\\" {
		t.Fatalf("unknown shape elsewhere: %q, want a reset", got)
	}
	if got := FormatMouseShape(style.MouseShapeAuto, false); got != "\x1b]22;\x1b\\" {
		t.Fatalf("auto shape elsewhere: %q", got)
	}
}

// A background color reply that is not a color is no answer: it must not be taken for black
// (and with it the terminal for a dark one).
func TestParseOSC11ColorRejectsNonHexDigits(t *testing.T) {
	for _, spec := range []string{"#zzzzzz", "#ggg", "#12345x", "rgb:zz/00/00", "#12", "junk", "#zzzzzzzzzzzz"} {
		if c, ok := ParseOSC11Color(spec); ok || c.IsSet() {
			t.Errorf("ParseOSC11Color(%q) = %+v, %v; want no color", spec, c, ok)
		}
	}
	for spec, want := range map[string]style.Color{
		"#000000":            style.RGB(0, 0, 0),
		"#fff":               style.RGB(255, 255, 255),
		"rgb:1e1e/1e1e/2e2e": style.RGB(0x1e, 0x1e, 0x2e),
		"#1e1e1e1e2e2e":      style.RGB(0x1e, 0x1e, 0x2e),
	} {
		if c, ok := ParseOSC11Color(spec); !ok || c != want {
			t.Errorf("ParseOSC11Color(%q) = %+v, %v; want %+v", spec, c, ok, want)
		}
	}
}

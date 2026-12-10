package term

import "testing"

func TestConsoleRecordYieldsBytes(t *testing.T) {
	const (
		mouseEvent  = 0x0002
		resizeEvent = 0x0004
		menuEvent   = 0x0008
		focusEvent  = 0x0010
	)
	cases := []struct {
		name string
		rec  consoleInputRecord
		want bool
	}{
		{"key press with a character", consoleInputRecord{EventType: consoleKeyEvent, KeyDown: 1, UnicodeChar: 'a'}, true},
		{"escape of a VT sequence", consoleInputRecord{EventType: consoleKeyEvent, KeyDown: 1, UnicodeChar: 0x1b}, true},
		{"high surrogate", consoleInputRecord{EventType: consoleKeyEvent, KeyDown: 1, UnicodeChar: 0xD83D}, true},
		{"key release", consoleInputRecord{EventType: consoleKeyEvent, KeyDown: 0, VirtualKeyCode: 'A', UnicodeChar: 'a'}, false},
		{"modifier press", consoleInputRecord{EventType: consoleKeyEvent, KeyDown: 1, VirtualKeyCode: 0x10}, false},
		{"modifier release", consoleInputRecord{EventType: consoleKeyEvent, KeyDown: 0, VirtualKeyCode: 0x10}, false},
		{"Alt release carrying a keypad-composed character", consoleInputRecord{EventType: consoleKeyEvent, KeyDown: 0, VirtualKeyCode: consoleVKMenu, UnicodeChar: 0xE9}, true},
		{"plain Alt release", consoleInputRecord{EventType: consoleKeyEvent, KeyDown: 0, VirtualKeyCode: consoleVKMenu}, false},
		{"focus change", consoleInputRecord{EventType: focusEvent, KeyDown: 1, UnicodeChar: 'x'}, false},
		{"buffer resize", consoleInputRecord{EventType: resizeEvent, KeyDown: 1, UnicodeChar: 'x'}, false},
		{"menu", consoleInputRecord{EventType: menuEvent}, false},
		{"mouse record", consoleInputRecord{EventType: mouseEvent, KeyDown: 1, UnicodeChar: 'x'}, false},
	}
	for _, tc := range cases {
		if got := consoleRecordYieldsBytes(&tc.rec); got != tc.want {
			t.Errorf("%s: yields bytes = %v, want %v", tc.name, got, tc.want)
		}
	}
}

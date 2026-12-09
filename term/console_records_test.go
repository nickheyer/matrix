package term

import (
	"testing"
	"unsafe"
)

func TestConsoleInputRecordLayoutMatchesWin32(t *testing.T) {
	var rec consoleInputRecord
	if got := unsafe.Sizeof(rec); got != 20 {
		t.Fatalf("sizeof(INPUT_RECORD) = %d, want 20", got)
	}
	for _, f := range []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"EventType", unsafe.Offsetof(rec.EventType), 0},
		{"KeyDown", unsafe.Offsetof(rec.KeyDown), 4},
		{"RepeatCount", unsafe.Offsetof(rec.RepeatCount), 8},
		{"VirtualKeyCode", unsafe.Offsetof(rec.VirtualKeyCode), 10},
		{"VirtualScanCode", unsafe.Offsetof(rec.VirtualScanCode), 12},
		{"UnicodeChar", unsafe.Offsetof(rec.UnicodeChar), 14},
		{"ControlKeyState", unsafe.Offsetof(rec.ControlKeyState), 16},
	} {
		if f.got != f.want {
			t.Fatalf("offset of %s = %d, want %d", f.name, f.got, f.want)
		}
	}
}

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

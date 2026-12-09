package term

// Windows console input records, as far as the console backend has to understand them. The
// classification lives in a file of its own, without a build tag, so that it is compiled and
// tested on every platform; only the system calls are Windows-only.

// consoleInputRecord mirrors the Win32 INPUT_RECORD structure with its KEY_EVENT_RECORD
// member laid out (the largest member of the union, 16 bytes; the record is 20).
type consoleInputRecord struct {
	EventType       uint16
	_               uint16
	KeyDown         int32
	RepeatCount     uint16
	VirtualKeyCode  uint16
	VirtualScanCode uint16
	UnicodeChar     uint16
	ControlKeyState uint32
}

const (
	consoleKeyEvent = 0x0001 // KEY_EVENT
	consoleVKMenu   = 0x12   // VK_MENU (Alt)
)

// consoleRecordYieldsBytes reports whether a byte-level read of the console (ReadFile /
// ReadConsole, with ENABLE_VIRTUAL_TERMINAL_INPUT) returns anything for rec.
//
// The console's input handle is signalled for every record in its queue, but a byte-level
// read only ever returns characters: it silently consumes focus, menu, mouse and buffer-size
// records, key releases and keys that produce no character (a modifier on its own), and then
// keeps waiting. A reader that waits for the handle and then reads would therefore block on
// such a record until the user types something - also after it has been asked to stop.
// Records this function reports false for can be removed from the queue without losing input.
//
// A key release does carry a character in one case: a character composed on the numeric
// keypad (Alt+digits) is delivered with the release of the Alt key.
func consoleRecordYieldsBytes(rec *consoleInputRecord) bool {
	if rec.EventType != consoleKeyEvent || rec.UnicodeChar == 0 {
		return false
	}
	return rec.KeyDown != 0 || rec.VirtualKeyCode == consoleVKMenu
}

package term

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
	consoleKeyEvent = 0x0001
	consoleVKMenu   = 0x12
)

func consoleRecordYieldsBytes(rec *consoleInputRecord) bool {
	if rec.EventType != consoleKeyEvent || rec.UnicodeChar == 0 {
		return false
	}
	return rec.KeyDown != 0 || rec.VirtualKeyCode == consoleVKMenu
}

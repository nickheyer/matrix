package term

import "strings"

// Event is the sealed interface for all terminal input events.
type Event interface {
	isEvent()
}

// ModMask is a bitmask of active keyboard/mouse modifiers.
type ModMask uint8

// ModMask flags identify active keyboard or mouse modifier keys.
const (
	ModNone  ModMask = 0
	ModShift ModMask = 1 << iota
	ModAlt
	ModCtrl
	ModSuper
)

// Has reports whether all modifier bits in m are present.
func (mm ModMask) Has(m ModMask) bool { return mm&m == m }

// Key identifies a logical keyboard key.
type Key uint16

// Key constants enumerate logical keyboard keys emitted by [InputParser].
const (
	KeyUnknown Key = iota
	KeyRune
	KeyEnter
	KeyTab
	KeyBackTab
	KeyBackspace
	KeyEscape
	KeySpace
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyInsert
	KeyDelete
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
)

// KeyEvent represents a keyboard press/repeat event.
type KeyEvent struct {
	Key    Key
	Rune   rune
	Mod    ModMask
	Repeat bool
}

func (KeyEvent) isEvent() {}

// String formats the key event in canonical shortcut notation, e.g. "ctrl+k", "shift+tab", "shift+g", "f12".
// Uppercase ASCII letters ('A'-'Z') normalize to "shift+<lower>" so terminals sending either
// ('G', ModNone), ('G', ModShift), or Kitty ('g', ModShift) all match identically.
func (k KeyEvent) String() string {
	var parts []string
	if k.Mod.Has(ModCtrl) {
		parts = append(parts, "ctrl")
	}
	if k.Mod.Has(ModAlt) {
		parts = append(parts, "alt")
	}
	if k.Mod.Has(ModSuper) {
		parts = append(parts, "super")
	}

	isUpperASCII := k.Key == KeyRune && k.Rune >= 'A' && k.Rune <= 'Z'
	if k.Key != KeyBackTab {
		if isUpperASCII {
			parts = append(parts, "shift")
		} else if k.Mod.Has(ModShift) {
			if k.Key != KeyRune || (k.Rune >= 'a' && k.Rune <= 'z') || k.Mod&(ModCtrl|ModAlt|ModSuper) != 0 {
				parts = append(parts, "shift")
			}
		}
	}

	var name string
	switch k.Key {
	case KeyRune:
		if isUpperASCII {
			name = string(k.Rune + ('a' - 'A'))
		} else {
			name = string(k.Rune)
		}
	case KeyEnter:
		name = "enter"
	case KeyTab:
		name = "tab"
	case KeyBackTab:
		parts = append(parts, "shift")
		name = "tab"
	case KeyBackspace:
		name = "backspace"
	case KeyEscape:
		name = "esc"
	case KeySpace:
		name = "space"
	case KeyUp:
		name = "up"
	case KeyDown:
		name = "down"
	case KeyLeft:
		name = "left"
	case KeyRight:
		name = "right"
	case KeyHome:
		name = "home"
	case KeyEnd:
		name = "end"
	case KeyPageUp:
		name = "pgup"
	case KeyPageDown:
		name = "pgdown"
	case KeyInsert:
		name = "insert"
	case KeyDelete:
		name = "delete"
	case KeyF1:
		name = "f1"
	case KeyF2:
		name = "f2"
	case KeyF3:
		name = "f3"
	case KeyF4:
		name = "f4"
	case KeyF5:
		name = "f5"
	case KeyF6:
		name = "f6"
	case KeyF7:
		name = "f7"
	case KeyF8:
		name = "f8"
	case KeyF9:
		name = "f9"
	case KeyF10:
		name = "f10"
	case KeyF11:
		name = "f11"
	case KeyF12:
		name = "f12"
	default:
		name = "unknown"
	}
	parts = append(parts, name)
	return strings.Join(parts, "+")
}

// Matches checks whether the key event matches a canonical shortcut string.
// Single uppercase ASCII letters like "G" match "shift+g" (distinguishing "G" from "g"),
// while multi-token patterns like "Ctrl+K" or "Shift+Tab" match case-insensitively.
func (k KeyEvent) Matches(pattern string) bool {
	p := strings.TrimSpace(pattern)
	if len(p) == 1 && p[0] >= 'A' && p[0] <= 'Z' {
		return k.String() == "shift+"+string(p[0]+('a'-'A'))
	}
	return strings.EqualFold(k.String(), p)
}

// MouseButton identifies which mouse button was pressed or released.
type MouseButton uint8

// MouseButton constants identify physical mouse buttons in [MouseEvent]. Wheel rotation is
// reported as a [MouseAction], not as a button: MouseButton4 and MouseButton5 are the side
// "back" and "forward" buttons (xterm buttons 8 and 9).
const (
	MouseNone MouseButton = iota
	MouseLeft
	MouseMiddle
	MouseRight
	MouseButton4
	MouseButton5
)

// MouseAction describes what happened with the pointer.
type MouseAction uint8

// MouseAction constants describe pointer event actions in [MouseEvent].
const (
	MousePress MouseAction = iota
	MouseRelease
	MouseMove
	MouseDrag
	MouseWheelUp
	MouseWheelDown
	MouseWheelLeft
	MouseWheelRight
)

// MouseEvent represents a pointer event in 0-based terminal cell coordinates.
type MouseEvent struct {
	X, Y   int
	Button MouseButton
	Action MouseAction
	Mod    ModMask
}

func (MouseEvent) isEvent() {}

// PasteEvent carries text delivered via terminal bracketed paste mode. A very large paste (more
// than 1 MiB) arrives as several consecutive PasteEvents whose texts join to the pasted text.
type PasteEvent struct {
	Text string
}

func (PasteEvent) isEvent() {}

// ResizeEvent is emitted whenever the terminal viewport dimensions change.
type ResizeEvent struct {
	Width, Height int
	// Resumed reports that the program just got the terminal back after being suspended
	// (SIGCONT): whatever it had drawn may be gone and the cursor is wherever the shell left it.
	Resumed bool
}

func (ResizeEvent) isEvent() {}

// FocusEvent is emitted when the terminal window gains or loses OS focus.
type FocusEvent struct {
	Focused bool
}

func (FocusEvent) isEvent() {}

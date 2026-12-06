package term

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
)

// InputParser incrementally decodes raw terminal byte streams into typed Events,
// supporting UTF-8, CSI/SS3 keys, Kitty keyboard protocol, SGR 1006 mouse,
// bracketed paste, and terminal focus events.
type InputParser struct {
	buf      []byte
	inPaste  bool
	pasteBuf bytes.Buffer
}

// Feed appends raw terminal bytes and returns all complete parsed Events.
// If flushEsc is true, a trailing lone ESC byte is emitted as KeyEscape immediately.
func (p *InputParser) Feed(data []byte, flushEsc bool) []Event {
	if len(data) > 0 {
		p.buf = append(p.buf, data...)
	}
	var events []Event

	for len(p.buf) > 0 {
		// Inside bracketed paste mode: accumulate until ESC[201~
		if p.inPaste {
			endIdx := bytes.Index(p.buf, []byte("\x1b[201~"))
			if endIdx >= 0 {
				p.pasteBuf.Write(p.buf[:endIdx])
				events = append(events, PasteEvent{Text: p.pasteBuf.String()})
				p.pasteBuf.Reset()
				p.inPaste = false
				p.buf = p.buf[endIdx+6:]
				continue
			}
			// Keep up to last 5 bytes in case ESC[201~ spans reads.
			if len(p.buf) > 5 {
				cut := len(p.buf) - 5
				p.pasteBuf.Write(p.buf[:cut])
				p.buf = p.buf[cut:]
			}
			break
		}

		b := p.buf[0]
		if b == 0x1b {
			if len(p.buf) == 1 {
				if flushEsc {
					events = append(events, KeyEvent{Key: KeyEscape})
					p.buf = p.buf[:0]
				}
				break
			}
			ev, consumed, needMore := p.parseEscape(flushEsc)
			if needMore {
				break
			}
			if consumed > 0 {
				p.buf = p.buf[consumed:]
				if ev != nil {
					events = append(events, ev)
				}
				continue
			}
		}

		// Control bytes & single-byte ASCII
		if b < 0x20 || b == 0x7f {
			p.buf = p.buf[1:]
			events = append(events, parseControlByte(b))
			continue
		}

		// UTF-8 rune
		if !utf8.FullRune(p.buf) {
			if len(p.buf) < 4 {
				break
			}
			// Invalid byte sequence; discard one byte.
			p.buf = p.buf[1:]
			continue
		}
		r, size := utf8.DecodeRune(p.buf)
		p.buf = p.buf[size:]
		if r == ' ' {
			events = append(events, KeyEvent{Key: KeySpace, Rune: ' '})
		} else {
			events = append(events, KeyEvent{Key: KeyRune, Rune: r})
		}
	}

	// Compact buffer when fully consumed to prevent backing array drift.
	if len(p.buf) == 0 && cap(p.buf) > 4096 {
		p.buf = nil
	}
	return events
}

// HasPendingEscape reports whether the parser currently holds an ambiguous lone ESC
// or a 2-byte escape introducer (ESC [, ESC O, ESC ], ESC P, ESC _) that could resolve
// to an Alt+key shortcut if no follow-up protocol bytes arrive before the flush deadline.
func (p *InputParser) HasPendingEscape() bool {
	if p.inPaste {
		return false
	}
	if len(p.buf) == 1 && p.buf[0] == 0x1b {
		return true
	}
	if len(p.buf) == 2 && p.buf[0] == 0x1b {
		switch p.buf[1] {
		case '[', 'O', ']', 'P', '_':
			return true
		}
	}
	return false
}

func (p *InputParser) parseEscape(flushEsc bool) (Event, int, bool) {
	if len(p.buf) < 2 {
		return nil, 0, true
	}
	next := p.buf[1]

	// CSI: ESC [ ...
	if next == '[' {
		if len(p.buf) == 2 && flushEsc {
			return KeyEvent{Key: KeyRune, Rune: '[', Mod: ModAlt}, 2, false
		}
		return p.parseCSI()
	}

	// SS3: ESC O <final>
	if next == 'O' {
		if len(p.buf) < 3 {
			if flushEsc {
				return KeyEvent{Key: KeyRune, Rune: 'O', Mod: ModAlt}, 2, false
			}
			return nil, 0, true
		}
		ch := p.buf[2]
		return parseSS3(ch), 3, false
	}

	// OSC: ESC ] ... (BEL | ST)
	if next == ']' {
		if len(p.buf) == 2 {
			if flushEsc {
				return KeyEvent{Key: KeyRune, Rune: ']', Mod: ModAlt}, 2, false
			}
			return nil, 0, true
		}
		return p.parseOSC()
	}

	// DCS: ESC P ... ST (e.g. XTVERSION)
	if next == 'P' {
		if len(p.buf) == 2 {
			if flushEsc {
				return KeyEvent{Key: KeyRune, Rune: 'P', Mod: ModAlt}, 2, false
			}
			return nil, 0, true
		}
		return p.parseStringSequence(false)
	}

	// APC: ESC _ ... ST (e.g. Kitty Graphics responses)
	if next == '_' {
		if len(p.buf) == 2 {
			if flushEsc {
				return KeyEvent{Key: KeyRune, Rune: '_', Mod: ModAlt}, 2, false
			}
			return nil, 0, true
		}
		return p.parseStringSequence(true)
	}

	// Double ESC -> Escape key
	if next == 0x1b {
		return KeyEvent{Key: KeyEscape}, 1, false
	}

	// Alt + control/rune
	if next < 0x20 || next == 0x7f {
		ke := parseControlByte(next)
		ke.Mod |= ModAlt
		return ke, 2, false
	}
	if !utf8.FullRune(p.buf[1:]) {
		return nil, 0, true
	}
	r, sz := utf8.DecodeRune(p.buf[1:])
	if r == ' ' {
		return KeyEvent{Key: KeySpace, Rune: ' ', Mod: ModAlt}, 1 + sz, false
	}
	return KeyEvent{Key: KeyRune, Rune: r, Mod: ModAlt}, 1 + sz, false
}

func (p *InputParser) parseOSC() (Event, int, bool) {
	const maxOSCLen = 4096
	for i := 2; i < len(p.buf); i++ {
		c := p.buf[i]
		if c == 0x07 { // BEL terminator
			payload := string(p.buf[2:i])
			return parseOSCPayload(payload), i + 1, false
		}
		if c == 0x1b {
			if i+1 >= len(p.buf) {
				return nil, 0, true
			}
			if p.buf[i+1] == '\\' { // ST terminator
				payload := string(p.buf[2:i])
				return parseOSCPayload(payload), i + 2, false
			}
			// Aborted/malformed OSC followed by a new escape sequence: preserve new ESC.
			return nil, i, false
		}
		if i >= maxOSCLen {
			return nil, i, false
		}
	}
	return nil, 0, true
}

func (p *InputParser) parseStringSequence(isAPC bool) (Event, int, bool) {
	const maxSeqLen = 4096
	for i := 2; i < len(p.buf); i++ {
		if p.buf[i] == 0x1b {
			if i+1 >= len(p.buf) {
				return nil, 0, true
			}
			if p.buf[i+1] == '\\' { // ST terminator
				payload := string(p.buf[2:i])
				if isAPC {
					return parseAPCPayload(payload), i + 2, false
				}
				return parseDCSPayload(payload), i + 2, false
			}
			return nil, i, false
		}
		if i >= maxSeqLen {
			return nil, i, false
		}
	}
	return nil, 0, true
}

func parseOSCPayload(payload string) Event {
	if strings.HasPrefix(payload, "11;") {
		if c, ok := ParseOSC11Color(payload[3:]); ok {
			return BackgroundColorEvent{Color: c}
		}
	}
	return nil
}

func parseDCSPayload(payload string) Event {
	if strings.HasPrefix(payload, ">|") {
		name := strings.TrimSpace(payload[2:])
		if name != "" {
			return XTVersionEvent{Name: name}
		}
	}
	return nil
}

func parseAPCPayload(payload string) Event {
	if !strings.HasPrefix(payload, "G") {
		return nil
	}
	body := payload[1:]
	var meta, msg string
	if idx := strings.IndexByte(body, ';'); idx >= 0 {
		meta = body[:idx]
		msg = body[idx+1:]
	} else {
		meta = body
	}
	ev := KittyGraphicsEvent{
		Message: msg,
		OK:      msg == "OK",
	}
	for _, kv := range strings.Split(meta, ",") {
		if strings.HasPrefix(kv, "i=") {
			ev.ID, _ = strconv.Atoi(kv[2:])
		}
	}
	return ev
}

func (p *InputParser) parseCSI() (Event, int, bool) {
	// Scan parameter bytes (0x30-0x3F), intermediate bytes (0x20-0x2F), final byte (0x40-0x7E).
	i := 2
	for i < len(p.buf) {
		c := p.buf[i]
		if c >= 0x40 && c <= 0x7E {
			params := string(p.buf[2:i])
			final := c
			consumed := i + 1

			// Bracketed paste start: ESC[200~
			if final == '~' && params == "200" {
				p.inPaste = true
				p.pasteBuf.Reset()
				return nil, consumed, false
			}

			// Focus in / out
			if params == "" && final == 'I' {
				return FocusEvent{Focused: true}, consumed, false
			}
			if params == "" && final == 'O' {
				return FocusEvent{Focused: false}, consumed, false
			}

			// SGR 1006 Mouse: ESC [ < btn ; x ; y M/m
			if strings.HasPrefix(params, "<") && (final == 'M' || final == 'm') {
				return parseSGRMouse(params[1:], final == 'm'), consumed, false
			}

			// Primary Device Attributes (DA1): ESC [ ? Ps ; ... c
			if final == 'c' && strings.HasPrefix(params, "?") {
				return parseDA1(params[1:]), consumed, false
			}

			// DEC Mode Report (DECRPM): ESC [ ? Pm ; Ps $ y
			if final == 'y' && strings.HasPrefix(params, "?") && strings.HasSuffix(params, "$") {
				return parseDECRPM(params[1 : len(params)-1]), consumed, false
			}

			// DEC Mode 2031 Color Scheme DSR response: ESC [ ? 997 ; 1|2 n
			if final == 'n' && strings.HasPrefix(params, "?997;") {
				return parseColorSchemeDSR(params[len("?997;"):]), consumed, false
			}

			// XTWINOPS cell pixel size response: ESC [ 6 ; height ; width t
			if final == 't' && strings.HasPrefix(params, "6;") {
				return parseCellSize(params[2:]), consumed, false
			}

			// Kitty keyboard query response: ESC [ ? flags u
			if final == 'u' && strings.HasPrefix(params, "?") {
				flags, err := strconv.Atoi(params[1:])
				if err != nil {
					return nil, consumed, false
				}
				return KittyKeyboardEvent{Flags: flags}, consumed, false
			}

			// Kitty keyboard protocol: ESC [ codepoint ; modifiers u
			if final == 'u' {
				return parseKittyKey(params), consumed, false
			}

			return parseCSIKey(params, final), consumed, false
		}
		if i > 128 {
			// Malformed CSI; discard prefix.
			return nil, i, false
		}
		i++
	}
	return nil, 0, true
}

func parseControlByte(b byte) KeyEvent {
	switch b {
	case 0x00:
		return KeyEvent{Key: KeySpace, Rune: ' ', Mod: ModCtrl}
	case '\r', '\n':
		return KeyEvent{Key: KeyEnter}
	case '\t':
		return KeyEvent{Key: KeyTab}
	case 0x7f, 0x08:
		return KeyEvent{Key: KeyBackspace}
	case 0x1b:
		return KeyEvent{Key: KeyEscape}
	default:
		if b >= 1 && b <= 26 {
			r := rune('a' + b - 1)
			return KeyEvent{Key: KeyRune, Rune: r, Mod: ModCtrl}
		}
		return KeyEvent{Key: KeyUnknown}
	}
}

func parseSS3(ch byte) Event {
	switch ch {
	case 'A':
		return KeyEvent{Key: KeyUp}
	case 'B':
		return KeyEvent{Key: KeyDown}
	case 'C':
		return KeyEvent{Key: KeyRight}
	case 'D':
		return KeyEvent{Key: KeyLeft}
	case 'H':
		return KeyEvent{Key: KeyHome}
	case 'F':
		return KeyEvent{Key: KeyEnd}
	case 'P':
		return KeyEvent{Key: KeyF1}
	case 'Q':
		return KeyEvent{Key: KeyF2}
	case 'R':
		return KeyEvent{Key: KeyF3}
	case 'S':
		return KeyEvent{Key: KeyF4}
	default:
		return KeyEvent{Key: KeyUnknown}
	}
}

func decodeXtermMods(modParam int) ModMask {
	if modParam <= 1 {
		return ModNone
	}
	bits := modParam - 1
	var m ModMask
	if bits&1 != 0 {
		m |= ModShift
	}
	if bits&2 != 0 {
		m |= ModAlt
	}
	if bits&4 != 0 {
		m |= ModCtrl
	}
	if bits&8 != 0 {
		m |= ModSuper
	}
	return m
}

func parseCSIKey(params string, final byte) Event {
	var p1, p2 int
	if params != "" {
		parts := strings.Split(params, ";")
		p1, _ = strconv.Atoi(strings.Split(parts[0], ":")[0])
		if len(parts) > 1 {
			p2, _ = strconv.Atoi(strings.Split(parts[1], ":")[0])
		}
	}
	mod := decodeXtermMods(p2)

	switch final {
	case 'A':
		return KeyEvent{Key: KeyUp, Mod: mod}
	case 'B':
		return KeyEvent{Key: KeyDown, Mod: mod}
	case 'C':
		return KeyEvent{Key: KeyRight, Mod: mod}
	case 'D':
		return KeyEvent{Key: KeyLeft, Mod: mod}
	case 'H':
		return KeyEvent{Key: KeyHome, Mod: mod}
	case 'F':
		return KeyEvent{Key: KeyEnd, Mod: mod}
	case 'Z':
		return KeyEvent{Key: KeyBackTab, Mod: mod | ModShift}
	case 'P':
		return KeyEvent{Key: KeyF1, Mod: mod}
	case 'Q':
		return KeyEvent{Key: KeyF2, Mod: mod}
	case 'R':
		return KeyEvent{Key: KeyF3, Mod: mod}
	case 'S':
		return KeyEvent{Key: KeyF4, Mod: mod}
	case '~':
		switch p1 {
		case 1, 7:
			return KeyEvent{Key: KeyHome, Mod: mod}
		case 2:
			return KeyEvent{Key: KeyInsert, Mod: mod}
		case 3:
			return KeyEvent{Key: KeyDelete, Mod: mod}
		case 4, 8:
			return KeyEvent{Key: KeyEnd, Mod: mod}
		case 5:
			return KeyEvent{Key: KeyPageUp, Mod: mod}
		case 6:
			return KeyEvent{Key: KeyPageDown, Mod: mod}
		case 11:
			return KeyEvent{Key: KeyF1, Mod: mod}
		case 12:
			return KeyEvent{Key: KeyF2, Mod: mod}
		case 13:
			return KeyEvent{Key: KeyF3, Mod: mod}
		case 14:
			return KeyEvent{Key: KeyF4, Mod: mod}
		case 15:
			return KeyEvent{Key: KeyF5, Mod: mod}
		case 17:
			return KeyEvent{Key: KeyF6, Mod: mod}
		case 18:
			return KeyEvent{Key: KeyF7, Mod: mod}
		case 19:
			return KeyEvent{Key: KeyF8, Mod: mod}
		case 20:
			return KeyEvent{Key: KeyF9, Mod: mod}
		case 21:
			return KeyEvent{Key: KeyF10, Mod: mod}
		case 23:
			return KeyEvent{Key: KeyF11, Mod: mod}
		case 24:
			return KeyEvent{Key: KeyF12, Mod: mod}
		}
	}
	return KeyEvent{Key: KeyUnknown, Mod: mod}
}

func parseKittyKey(params string) Event {
	parts := strings.Split(params, ";")
	if len(parts) == 0 {
		return nil
	}
	cpPart := strings.Split(parts[0], ":")[0]
	cp, err := strconv.Atoi(cpPart)
	if err != nil {
		return nil
	}
	var mod ModMask
	repeat := false
	if len(parts) >= 2 {
		sub := strings.Split(parts[1], ":")
		modVal, _ := strconv.Atoi(sub[0])
		mod = decodeXtermMods(modVal)
		if len(sub) >= 2 {
			evType, _ := strconv.Atoi(sub[1])
			if evType == 3 {
				// Ignore key release events for now.
				return nil
			}
			repeat = evType == 2
		}
	}

	switch cp {
	case 9:
		if mod.Has(ModShift) {
			return KeyEvent{Key: KeyBackTab, Mod: mod, Repeat: repeat}
		}
		return KeyEvent{Key: KeyTab, Mod: mod, Repeat: repeat}
	case 13:
		return KeyEvent{Key: KeyEnter, Mod: mod, Repeat: repeat}
	case 27:
		return KeyEvent{Key: KeyEscape, Mod: mod, Repeat: repeat}
	case 32:
		return KeyEvent{Key: KeySpace, Rune: ' ', Mod: mod, Repeat: repeat}
	case 127, 8:
		return KeyEvent{Key: KeyBackspace, Mod: mod, Repeat: repeat}
	default:
		return KeyEvent{Key: KeyRune, Rune: rune(cp), Mod: mod, Repeat: repeat}
	}
}

func parseSGRMouse(params string, release bool) Event {
	parts := strings.Split(params, ";")
	if len(parts) < 3 {
		return nil
	}
	cb, err1 := strconv.Atoi(parts[0])
	x, err2 := strconv.Atoi(parts[1])
	y, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil
	}
	// SGR coordinates are 1-based.
	x--
	y--

	var mod ModMask
	if cb&4 != 0 {
		mod |= ModShift
	}
	if cb&8 != 0 {
		mod |= ModAlt
	}
	if cb&16 != 0 {
		mod |= ModCtrl
	}

	ev := MouseEvent{X: x, Y: y, Mod: mod}

	// Wheel events have bit 64 set.
	if cb&64 != 0 {
		switch cb & 3 {
		case 0:
			ev.Action = MouseWheelUp
		case 1:
			ev.Action = MouseWheelDown
		case 2:
			ev.Action = MouseWheelLeft
		case 3:
			ev.Action = MouseWheelRight
		}
		return ev
	}

	btnBits := cb & 3
	switch btnBits {
	case 0:
		ev.Button = MouseLeft
	case 1:
		ev.Button = MouseMiddle
	case 2:
		ev.Button = MouseRight
	case 3:
		ev.Button = MouseNone
	}

	if cb&32 != 0 {
		if ev.Button == MouseNone {
			ev.Action = MouseMove
		} else {
			ev.Action = MouseDrag
		}
	} else if release {
		ev.Action = MouseRelease
	} else {
		ev.Action = MousePress
	}
	return ev
}

func parseDA1(body string) Event {
	if body == "" {
		return nil
	}
	parts := strings.Split(body, ";")
	devClass, err := strconv.Atoi(parts[0])
	if err != nil {
		return nil
	}
	ev := DA1Event{DeviceClass: devClass}
	if len(parts) > 1 {
		ev.Params = make([]int, 0, len(parts)-1)
		for _, part := range parts[1:] {
			if part == "" {
				continue
			}
			if v, err := strconv.Atoi(part); err == nil {
				ev.Params = append(ev.Params, v)
			}
		}
	}
	return ev
}

func parseDECRPM(body string) Event {
	parts := strings.Split(body, ";")
	if len(parts) != 2 {
		return nil
	}
	mode, err1 := strconv.Atoi(parts[0])
	status, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return nil
	}
	return DECRPMEvent{Mode: mode, Status: status}
}

func parseColorSchemeDSR(val string) Event {
	switch val {
	case "1":
		return ColorSchemeEvent{Dark: true}
	case "2":
		return ColorSchemeEvent{Dark: false}
	default:
		return nil
	}
}

func parseCellSize(body string) Event {
	parts := strings.Split(body, ";")
	if len(parts) != 2 {
		return nil
	}
	h, err1 := strconv.Atoi(parts[0])
	w, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return nil
	}
	return CellSizeEvent{WidthPx: w, HeightPx: h}
}

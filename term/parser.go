package term

import (
	"bytes"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

// InputParser incrementally decodes raw terminal byte streams into typed Events,
// supporting UTF-8, CSI/SS3 keys (xterm, VT220, rxvt, Linux console, Konsole, application
// keypad), ESC-prefixed Alt, the Kitty keyboard protocol, xterm modifyOtherKeys, SGR 1006 and
// X10 mouse reports, bracketed paste, and terminal focus events.
type InputParser struct {
	buf        []byte
	inPaste    bool
	pasteBuf   bytes.Buffer
	pasteSplit bool // Part of the paste in progress has already been emitted
	// discard is set while the rest of an OSC, DCS or APC string that was too long to hold is
	// being thrown away, up to its terminator.
	discard stringDiscard
}

// stringDiscard says which kind of control string the parser is discarding the rest of.
type stringDiscard uint8

const (
	discardNone stringDiscard = iota
	discardOSC                // ends at BEL or ST
	discardDCS                // DCS or APC: ends at ST only
)

// maxStringSequence is the most of an OSC, DCS or APC string the parser holds on to while it
// waits for the terminator. No reply the parser understands is anywhere near this long; a
// longer string is discarded as it arrives.
const maxStringSequence = 4096

// stringOverflow is what parseOSC and parseStringSequence return for a string that reached
// maxStringSequence without ending; Feed then discards the rest of it.
type stringOverflow struct{ kind stringDiscard }

func (stringOverflow) isEvent() {}

// skipString consumes what b holds of a control string being discarded and reports whether
// the string ended: at its terminator (BEL for an OSC, ST for all), which is consumed, or at
// an ESC that starts something else, which is left for the parser (the string was cut off). A
// trailing ESC is left unconsumed until the byte after it says which of the two it is.
func skipString(b []byte, kind stringDiscard) (consumed int, done bool) {
	for i, c := range b {
		switch {
		case c == 0x07 && kind == discardOSC:
			return i + 1, true
		case c == 0x1b:
			if i+1 >= len(b) {
				return i, false
			}
			if b[i+1] == '\\' {
				return i + 2, true
			}
			return i, true
		}
	}
	return len(b), false
}

// maxPasteChunk is the most a single PasteEvent carries. A bracketed paste has no size limit of
// its own - the sender decides how much arrives before the closing marker, or whether one
// arrives at all - so a paste larger than this is handed on as consecutive PasteEvents instead
// of being held in memory until it ends.
const maxPasteChunk = 1 << 20

// Feed appends raw terminal bytes and returns all complete parsed Events.
// If flushEsc is true, a trailing lone ESC byte is emitted as KeyEscape immediately, and any
// other ambiguous escape prefix (see [InputParser.HasPendingEscape]) is resolved as typed keys.
func (p *InputParser) Feed(data []byte, flushEsc bool) []Event {
	if len(data) > 0 {
		p.buf = append(p.buf, data...)
	}
	var events []Event

	for len(p.buf) > 0 {
		// The rest of a control string that was too long to hold: dropped as it arrives. A
		// string has no size limit of its own, and until it ends nothing in it is input - its
		// bytes used to be handed on as typed keys from the size limit onwards.
		if p.discard != discardNone {
			n, done := skipString(p.buf, p.discard)
			p.buf = p.buf[n:]
			if done {
				p.discard = discardNone
				continue
			}
			break
		}

		// Inside bracketed paste mode: accumulate until ESC[201~
		if p.inPaste {
			endIdx := bytes.Index(p.buf, []byte("\x1b[201~"))
			if endIdx >= 0 {
				p.pasteBuf.Write(p.buf[:endIdx])
				events = p.emitPaste(events, true)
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
			events = p.emitPaste(events, false)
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
			ev, consumed, needMore := parseEscape(p.buf, flushEsc)
			if needMore {
				break
			}
			if consumed > 0 {
				p.buf = p.buf[consumed:]
				switch ev := ev.(type) {
				case nil:
				case pasteStart:
					p.inPaste = true
					p.pasteSplit = false
					p.pasteBuf.Reset()
				case stringOverflow:
					p.discard = ev.kind
				default:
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

// pasteStart is what the escape parsers return for ESC[200~; Feed then enters bracketed paste.
type pasteStart struct{}

func (pasteStart) isEvent() {}

// emitPaste hands on what has been collected of the paste in progress: every full piece of
// maxPasteChunk bytes, and at the end of the paste (final) whatever is left. Pieces join back to
// exactly the pasted bytes; a piece boundary never falls inside a UTF-8 sequence or between a CR
// and its LF.
func (p *InputParser) emitPaste(events []Event, final bool) []Event {
	for p.pasteBuf.Len() > maxPasteChunk {
		data := p.pasteBuf.Bytes()
		cut := maxPasteChunk
		for cut > maxPasteChunk-utf8.UTFMax && !utf8.RuneStart(data[cut]) {
			cut--
		}
		if !utf8.RuneStart(data[cut]) {
			cut = maxPasteChunk // not UTF-8 at all: any boundary is as good as another
		}
		if data[cut-1] == '\r' {
			cut--
		}
		events = append(events, PasteEvent{Text: string(data[:cut])})
		p.pasteBuf.Next(cut)
		p.pasteSplit = true
	}
	if !final {
		return events
	}
	if p.pasteBuf.Len() > 0 || !p.pasteSplit {
		events = append(events, PasteEvent{Text: p.pasteBuf.String()})
	}
	p.pasteSplit = false
	if p.pasteBuf.Cap() > 64<<10 {
		p.pasteBuf = bytes.Buffer{} // do not keep a large paste's buffer for the parser's lifetime
	} else {
		p.pasteBuf.Reset()
	}
	return events
}

// HasPendingEscape reports whether the parser currently holds an ambiguous escape prefix: a lone
// ESC, a 2-byte introducer (ESC [, ESC O, ESC ], ESC P, ESC _, ESC ESC), or the start of a
// sequence that a terminal sends in one piece but a user could also be typing by hand (ESC [ [,
// ESC [ M, ESC O followed by modifier digits, or any of these after an extra ESC). Such input
// resolves to Alt+key shortcuts if no follow-up protocol bytes arrive before the flush deadline.
func (p *InputParser) HasPendingEscape() bool {
	if p.inPaste || p.discard != discardNone {
		// Inside a paste, or a control string being discarded, an ESC is waiting for the
		// rest of its terminator, not for a flush to turn it into a key.
		return false
	}
	return ambiguousEscapePrefix(p.buf)
}

// maxSS3ModifierDigits bounds the modifier parameter of an SS3 key (ESC O 5 P).
const maxSS3ModifierDigits = 3

func ambiguousEscapePrefix(b []byte) bool {
	if len(b) == 0 || b[0] != 0x1b {
		return false
	}
	switch len(b) {
	case 1:
		return true
	case 2:
		switch b[1] {
		case '[', 'O', ']', 'P', '_', 0x1b:
			return true
		}
		return false
	}
	switch b[1] {
	case '[':
		switch b[2] {
		case '[':
			return len(b) == 3
		case 'M':
			return len(b) < 6
		}
	case 'O':
		return len(b)-2 <= maxSS3ModifierDigits && allDigits(b[2:])
	case 0x1b:
		return (b[2] == '[' || b[2] == 'O') && ambiguousEscapePrefix(b[1:])
	}
	return false
}

func allDigits(b []byte) bool {
	for _, c := range b {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// parseEscape decodes the escape sequence at the start of b (b[0] == ESC, len(b) >= 2). It
// returns the event (nil for a recognised sequence without one), the bytes consumed, and
// needMore when b ends inside the sequence. With flush set, ambiguous prefixes that cannot
// complete any more resolve as typed keys instead of waiting.
func parseEscape(b []byte, flush bool) (Event, int, bool) {
	if len(b) < 2 {
		return nil, 0, true
	}
	next := b[1]

	switch next {
	case '[': // CSI
		if len(b) == 2 {
			if flush {
				return KeyEvent{Key: KeyRune, Rune: '[', Mod: ModAlt}, 2, false
			}
			return nil, 0, true
		}
		return parseCSI(b, flush)
	case 'O': // SS3
		return parseSS3(b, flush)
	case ']', 'P', '_': // OSC, DCS (e.g. XTVERSION), APC (e.g. Kitty graphics replies)
		if len(b) == 2 {
			if flush {
				return KeyEvent{Key: KeyRune, Rune: rune(next), Mod: ModAlt}, 2, false
			}
			return nil, 0, true
		}
		if next == ']' {
			return parseOSC(b)
		}
		return parseStringSequence(b, next == '_')
	case 0x1b:
		return parseEscEsc(b, flush)
	}

	// Alt + control/rune
	if next < 0x20 || next == 0x7f {
		ke := parseControlByte(next)
		ke.Mod |= ModAlt
		return ke, 2, false
	}
	if !utf8.FullRune(b[1:]) {
		return nil, 0, true
	}
	r, sz := utf8.DecodeRune(b[1:])
	if r == ' ' {
		return KeyEvent{Key: KeySpace, Rune: ' ', Mod: ModAlt}, 1 + sz, false
	}
	return KeyEvent{Key: KeyRune, Rune: r, Mod: ModAlt}, 1 + sz, false
}

// parseEscEsc handles ESC ESC. Terminals sending Alt as an ESC prefix (rxvt, macOS Terminal and
// iTerm2 with option-as-meta) report Alt+<special key> as ESC followed by the key's own CSI or
// SS3 sequence; anything else is an Escape press followed by whatever comes next.
func parseEscEsc(b []byte, flush bool) (Event, int, bool) {
	if len(b) == 2 {
		if flush {
			return KeyEvent{Key: KeyEscape}, 1, false
		}
		return nil, 0, true
	}
	if b[2] != '[' && b[2] != 'O' {
		return KeyEvent{Key: KeyEscape}, 1, false
	}
	// Parse the inner sequence without flushing: a prefix completed only by the flush is a guess
	// about hand-typed keys, and then the first ESC is better reported as its own Escape press.
	ev, n, more := parseEscape(b[1:], false)
	if more {
		if flush {
			return KeyEvent{Key: KeyEscape}, 1, false
		}
		return nil, 0, true
	}
	if ke, ok := ev.(KeyEvent); ok {
		ke.Mod |= ModAlt
		return ke, 1 + n, false
	}
	return KeyEvent{Key: KeyEscape}, 1, false
}

func parseOSC(b []byte) (Event, int, bool) {
	for i := 2; i < len(b); i++ {
		c := b[i]
		if c == 0x07 { // BEL terminator
			payload := string(b[2:i])
			return parseOSCPayload(payload), i + 1, false
		}
		if c == 0x1b {
			if i+1 >= len(b) {
				return nil, 0, true
			}
			if b[i+1] == '\\' { // ST terminator
				payload := string(b[2:i])
				return parseOSCPayload(payload), i + 2, false
			}
			// Aborted/malformed OSC followed by a new escape sequence: preserve new ESC.
			return nil, i, false
		}
		if i >= maxStringSequence {
			return stringOverflow{kind: discardOSC}, i, false
		}
	}
	return nil, 0, true
}

func parseStringSequence(b []byte, isAPC bool) (Event, int, bool) {
	for i := 2; i < len(b); i++ {
		if b[i] == 0x1b {
			if i+1 >= len(b) {
				return nil, 0, true
			}
			if b[i+1] == '\\' { // ST terminator
				payload := string(b[2:i])
				if isAPC {
					return parseAPCPayload(payload), i + 2, false
				}
				return parseDCSPayload(payload), i + 2, false
			}
			return nil, i, false
		}
		if i >= maxStringSequence {
			return stringOverflow{kind: discardDCS}, i, false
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

func parseCSI(b []byte, flush bool) (Event, int, bool) {
	// Forms that a byte-wise CSI scan cannot see: the Linux console reports F1-F5 as ESC [ [ A..E
	// ('[' is formally a final byte), and terminals without SGR 1006 report the mouse as
	// ESC [ M followed by three raw bytes.
	switch b[2] {
	case '[':
		if len(b) < 4 {
			if flush {
				return KeyEvent{Key: KeyRune, Rune: '[', Mod: ModAlt}, 2, false
			}
			return nil, 0, true
		}
		if b[3] >= 'A' && b[3] <= 'E' {
			return KeyEvent{Key: KeyF1 + Key(b[3]-'A')}, 4, false
		}
	case 'M':
		if len(b) < 6 {
			if flush {
				return KeyEvent{Key: KeyRune, Rune: '[', Mod: ModAlt}, 2, false
			}
			return nil, 0, true
		}
		if b[3] >= 32 && b[4] > 32 && b[5] > 32 {
			return decodeMouse(int(b[3])-32, int(b[4])-33, int(b[5])-33, false, true), 6, false
		}
	}

	// Scan parameter bytes (0x30-0x3F), intermediate bytes (0x20-0x2F), final byte (0x40-0x7E).
	i := 2
	for i < len(b) {
		c := b[i]
		if c >= 0x40 && c <= 0x7E {
			params := string(b[2:i])
			final := c
			consumed := i + 1

			// Bracketed paste start: ESC[200~
			if final == '~' && params == "200" {
				return pasteStart{}, consumed, false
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
		if c < 0x20 || c >= 0x7f {
			// Nothing of a CSI sequence: an ESC (the next sequence has begun), another
			// control byte, DEL, or a byte of non-ASCII text. The sequence was cut short -
			// or never was one: ESC [ followed by this is Alt+[ typed by hand. Either way it
			// ends here, and what follows is parsed for what it is instead of being scanned
			// over in search of a final byte ('[' and 'O' of the next sequence are final
			// bytes, and would complete this one).
			if i == 2 {
				return KeyEvent{Key: KeyRune, Rune: '[', Mod: ModAlt}, 2, false
			}
			return nil, i, false
		}
		if c == '$' && i > 2 && allDigits(b[2:i]) {
			// rxvt reports Shift+<tilde key> with '$' in place of '~' (ESC [ 3 $). A DECRPM
			// reply carries '$' only after "?" or ";"-separated parameters.
			return parseCSIKey(string(b[2:i]), '$'), i + 1, false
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
	case 0x1c, 0x1d, 0x1e, 0x1f:
		// Ctrl+\ Ctrl+] Ctrl+^ Ctrl+_ (the Kitty protocol reports the same chords as CSI u).
		return KeyEvent{Key: KeyRune, Rune: rune(b) + 0x40, Mod: ModCtrl}
	default:
		if b >= 1 && b <= 26 {
			r := rune('a' + b - 1)
			return KeyEvent{Key: KeyRune, Rune: r, Mod: ModCtrl}
		}
		return KeyEvent{Key: KeyUnknown}
	}
}

// parseSS3 decodes ESC O [modifier] final. The modifier digits are sent by Konsole for F1-F4
// (ESC O 5 P = Ctrl+F1).
func parseSS3(b []byte, flush bool) (Event, int, bool) {
	i := 2
	for i < len(b) && b[i] >= '0' && b[i] <= '9' && i-2 < maxSS3ModifierDigits {
		i++
	}
	if i >= len(b) || (b[i] >= '0' && b[i] <= '9') {
		if i < len(b) || flush {
			// Too many digits for a modifier, or nothing followed in time: typed keys.
			return KeyEvent{Key: KeyRune, Rune: 'O', Mod: ModAlt}, 2, false
		}
		return nil, 0, true
	}
	mod := 0
	for _, c := range b[2:i] {
		mod = mod*10 + int(c-'0')
	}
	return ss3Key(b[i], decodeXtermMods(mod)), i + 1, false
}

func ss3Key(ch byte, mod ModMask) KeyEvent {
	switch ch {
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
	case 'P':
		return KeyEvent{Key: KeyF1, Mod: mod}
	case 'Q':
		return KeyEvent{Key: KeyF2, Mod: mod}
	case 'R':
		return KeyEvent{Key: KeyF3, Mod: mod}
	case 'S':
		return KeyEvent{Key: KeyF4, Mod: mod}
	// rxvt: Ctrl+arrows.
	case 'a':
		return KeyEvent{Key: KeyUp, Mod: mod | ModCtrl}
	case 'b':
		return KeyEvent{Key: KeyDown, Mod: mod | ModCtrl}
	case 'c':
		return KeyEvent{Key: KeyRight, Mod: mod | ModCtrl}
	case 'd':
		return KeyEvent{Key: KeyLeft, Mod: mod | ModCtrl}
	// Application keypad mode (DECKPAM).
	case 'M':
		return KeyEvent{Key: KeyEnter, Mod: mod}
	case 'I':
		return KeyEvent{Key: KeyTab, Mod: mod}
	case 'X':
		return KeyEvent{Key: KeyRune, Rune: '=', Mod: mod}
	}
	if ch >= 'j' && ch <= 'y' {
		return KeyEvent{Key: KeyRune, Rune: rune("*+,-./0123456789"[ch-'j']), Mod: mod}
	}
	return KeyEvent{Key: KeyUnknown, Mod: mod}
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
	var p1, p2, p3 int
	nParams := 0
	if params != "" {
		parts := strings.Split(params, ";")
		nParams = len(parts)
		p1, _ = strconv.Atoi(strings.Split(parts[0], ":")[0])
		if len(parts) > 1 {
			p2, _ = strconv.Atoi(strings.Split(parts[1], ":")[0])
		}
		if len(parts) > 2 {
			p3, _ = strconv.Atoi(strings.Split(parts[2], ":")[0])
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
		if p1 > 1 {
			// A cursor position report (CSI row ; col R), the reply to a request some other
			// part of the program made - never a key. F3 is CSI R or CSI 1 ; modifiers R.
			// (A report from row 1 cannot be told from a modified F3; xterm has the same
			// ambiguity and answers DECXCPR, with a '?', to avoid it.)
			return nil
		}
		return KeyEvent{Key: KeyF3, Mod: mod}
	case 'S':
		return KeyEvent{Key: KeyF4, Mod: mod}
	// rxvt: Shift+arrows.
	case 'a':
		return KeyEvent{Key: KeyUp, Mod: mod | ModShift}
	case 'b':
		return KeyEvent{Key: KeyDown, Mod: mod | ModShift}
	case 'c':
		return KeyEvent{Key: KeyRight, Mod: mod | ModShift}
	case 'd':
		return KeyEvent{Key: KeyLeft, Mod: mod | ModShift}
	case '~', '^', '$', '@':
		// rxvt replaces '~' with '^' (Ctrl), '$' (Shift) or '@' (Ctrl+Shift).
		switch final {
		case '^':
			mod |= ModCtrl
		case '$':
			mod |= ModShift
		case '@':
			mod |= ModCtrl | ModShift
		}
		if p1 == 27 && nParams == 3 && final == '~' {
			// xterm modifyOtherKeys: CSI 27 ; modifiers ; code ~
			return kittyKeyEvent(p3, mod, false)
		}
		if k, ok := tildeKeys[p1]; ok {
			return KeyEvent{Key: k, Mod: mod}
		}
	}
	return KeyEvent{Key: KeyUnknown, Mod: mod}
}

// tildeKeys maps the numeric parameter of CSI n ~ key reports.
var tildeKeys = map[int]Key{
	1: KeyHome, 7: KeyHome, 2: KeyInsert, 3: KeyDelete, 4: KeyEnd, 8: KeyEnd,
	5: KeyPageUp, 6: KeyPageDown,
	11: KeyF1, 12: KeyF2, 13: KeyF3, 14: KeyF4, 15: KeyF5, 17: KeyF6, 18: KeyF7,
	19: KeyF8, 20: KeyF9, 21: KeyF10, 23: KeyF11, 24: KeyF12,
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
	return kittyKeyEvent(cp, mod, repeat)
}

// Kitty keyboard protocol code points of keypad keys (KP_0 .. KP_BEGIN).
const (
	kittyKP0     = 57399
	kittyKPBegin = 57427
)

// kittyKeypadKeys maps KP_DECIMAL .. KP_BEGIN (57409 .. 57427) to the keys they stand for.
var kittyKeypadKeys = [...]KeyEvent{
	{Key: KeyRune, Rune: '.'}, {Key: KeyRune, Rune: '/'}, {Key: KeyRune, Rune: '*'},
	{Key: KeyRune, Rune: '-'}, {Key: KeyRune, Rune: '+'}, {Key: KeyEnter},
	{Key: KeyRune, Rune: '='}, {Key: KeyRune, Rune: ','},
	{Key: KeyLeft}, {Key: KeyRight}, {Key: KeyUp}, {Key: KeyDown},
	{Key: KeyPageUp}, {Key: KeyPageDown}, {Key: KeyHome}, {Key: KeyEnd},
	{Key: KeyInsert}, {Key: KeyDelete}, {Key: KeyUnknown},
}

// kittyKeyEvent maps a Kitty keyboard protocol (or modifyOtherKeys) key code to a KeyEvent.
func kittyKeyEvent(cp int, mod ModMask, repeat bool) Event {
	ke := KeyEvent{Mod: mod, Repeat: repeat}
	switch {
	case cp < 0 || cp > utf8.MaxRune:
		// Not a code point at all. Checked on the int, before anything narrows it to a rune:
		// 1<<32 + 'A' would wrap around into the letter.
		ke.Key = KeyUnknown
	case cp == 9:
		ke.Key = KeyTab
		if mod.Has(ModShift) {
			ke.Key = KeyBackTab
		}
	case cp == 13:
		ke.Key = KeyEnter
	case cp == 27:
		ke.Key = KeyEscape
	case cp == 32:
		ke.Key, ke.Rune = KeySpace, ' '
	case cp == 127 || cp == 8:
		ke.Key = KeyBackspace
	case cp >= kittyKP0 && cp < kittyKP0+10:
		ke.Key, ke.Rune = KeyRune, rune('0'+cp-kittyKP0)
	case cp >= kittyKP0+10 && cp <= kittyKPBegin:
		k := kittyKeypadKeys[cp-kittyKP0-10]
		ke.Key, ke.Rune = k.Key, k.Rune
	case cp < 0x20 || (cp >= 0x7f && cp < 0xa0) || (cp >= 0xe000 && cp <= 0xf8ff) || !utf8.ValidRune(rune(cp)):
		// Functional keys without a Key constant (F13-F35, media, lock and modifier keys, all
		// in the private use area) and code points that are not text.
		ke.Key = KeyUnknown
	default:
		ke.Key, ke.Rune = KeyRune, rune(cp)
	}
	return ke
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
	return decodeMouse(cb, x-1, y-1, release, false)
}

// decodeMouse decodes an xterm mouse button code. SGR reports name the released button and
// mark the release with a final 'm'; X10 reports mark a release with button bits 3 and do not
// say which button it was.
func decodeMouse(cb, x, y int, release, x10 bool) Event {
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

	switch {
	case cb&192 == 192 || cb < 0:
		return nil
	case cb&128 != 0:
		// Buttons 8-11: back and forward (8, 9) are reported as MouseButton4 and MouseButton5;
		// 10 and 11 have no MouseButton.
		switch cb & 3 {
		case 0:
			ev.Button = MouseButton4
		case 1:
			ev.Button = MouseButton5
		default:
			return nil
		}
	case cb&64 != 0:
		// Wheel events (buttons 4-7).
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
	default:
		switch cb & 3 {
		case 0:
			ev.Button = MouseLeft
		case 1:
			ev.Button = MouseMiddle
		case 2:
			ev.Button = MouseRight
		case 3:
			ev.Button = MouseNone
		}
	}

	switch {
	case cb&32 != 0:
		if ev.Button == MouseNone {
			ev.Action = MouseMove
		} else {
			ev.Action = MouseDrag
		}
	case release || (x10 && ev.Button == MouseNone):
		ev.Action = MouseRelease
	default:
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

// ParseDroppedPaths extracts existing file paths from pasted text delivered when files
// are dragged and dropped onto a terminal (handling shell-quoted tokens, file:// URIs,
// and leading ~ home expansion).
func ParseDroppedPaths(text string) []string {
	var out []string
	for _, word := range splitShellWords(text) {
		if u, err := url.Parse(word); err == nil && u.Scheme == "file" {
			word = u.Path
		}
		word = expandUserHome(strings.TrimSpace(word))
		if word == "" {
			continue
		}
		if info, err := os.Stat(word); err == nil && !info.IsDir() {
			out = append(out, word)
		}
	}
	return out
}

func expandUserHome(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || rest[0] == '/') {
		if home, err := os.UserHomeDir(); err == nil {
			return home + rest
		}
	}
	return path
}

func splitShellWords(text string) []string {
	var words []string
	var cur strings.Builder
	var quote rune
	started, escaped := false, false
	flush := func() {
		if started {
			words = append(words, cur.String())
		}
		cur.Reset()
		started = false
	}
	for _, r := range text {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped, started = true, true
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote, started = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush()
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	flush()
	return words
}

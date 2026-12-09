package keymap

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nickheyer/matrix/term"
)

// Stroke is a canonical single keystroke inside a key sequence (chord).
type Stroke struct {
	// Canonical matches term.KeyEvent.String() exactly (e.g. "ctrl+k", "shift+g", "esc").
	Canonical string
	// Display is a human-friendly keycap label for StatusBar, CommandPalette, and Help overlays.
	Display string
}

// Matches reports whether ev equals this canonical keystroke.
func (s Stroke) Matches(ev term.KeyEvent) bool {
	return ev.String() == s.Canonical
}

// Sequence is an ordered list of one or more keystrokes forming a binding (e.g. "g g" or "ctrl+x ctrl+s").
type Sequence []Stroke

// Canonical returns the space-separated canonical representation (e.g. "ctrl+x ctrl+s").
func (seq Sequence) Canonical() string {
	if len(seq) == 0 {
		return ""
	}
	parts := make([]string, len(seq))
	for i, s := range seq {
		parts[i] = s.Canonical
	}
	return strings.Join(parts, " ")
}

// Display returns the space-separated human-friendly representation (e.g. "Ctrl+X Ctrl+S", "g g", "G").
func (seq Sequence) Display() string {
	if len(seq) == 0 {
		return ""
	}
	parts := make([]string, len(seq))
	for i, s := range seq {
		parts[i] = s.Display
	}
	return strings.Join(parts, " ")
}

// Equal reports whether seq and other have identical canonical keystrokes.
func (seq Sequence) Equal(other Sequence) bool {
	if len(seq) != len(other) {
		return false
	}
	for i := range seq {
		if seq[i].Canonical != other[i].Canonical {
			return false
		}
	}
	return true
}

// HasPrefix reports whether seq starts with prefix (strictly or equal).
func (seq Sequence) HasPrefix(prefix Sequence) bool {
	if len(prefix) > len(seq) {
		return false
	}
	for i := range prefix {
		if seq[i].Canonical != prefix[i].Canonical {
			return false
		}
	}
	return true
}

// StrokeFromEvent converts a live term.KeyEvent into a canonical Stroke.
func StrokeFromEvent(ev term.KeyEvent) Stroke {
	canon := ev.String()
	st, err := ParseStroke(canon)
	if err != nil {
		return Stroke{Canonical: canon, Display: canon}
	}
	return st
}

// ParseSequence parses a space-separated key sequence such as "ctrl+k", "g g", "G",
// "ctrl+x ctrl+s", "shift+tab", or "?".
func ParseSequence(spec string) (Sequence, error) {
	fields := strings.Fields(spec)
	if len(fields) == 0 {
		return nil, fmt.Errorf("keymap: empty key sequence")
	}
	seq := make(Sequence, 0, len(fields))
	for _, token := range fields {
		st, err := ParseStroke(token)
		if err != nil {
			return nil, fmt.Errorf("keymap: invalid sequence %q: %w", spec, err)
		}
		seq = append(seq, st)
	}
	return seq, nil
}

// ParseStroke parses a single chord stroke token (e.g. "ctrl+shift+d", "G", "esc", "pgup", "+").
func ParseStroke(token string) (Stroke, error) {
	raw := strings.TrimSpace(token)
	if raw == "" {
		return Stroke{}, fmt.Errorf("empty key stroke")
	}

	// Single uppercase ASCII letter without modifiers (e.g. "G") normalizes to shift+g,
	// while keeping crisp uppercase display "G".
	if len(raw) == 1 && raw[0] >= 'A' && raw[0] <= 'Z' {
		lower := string(raw[0] + ('a' - 'A'))
		return Stroke{
			Canonical: "shift+" + lower,
			Display:   raw,
		}, nil
	}

	// Single literal "+" key.
	if raw == "+" {
		return Stroke{Canonical: "+", Display: "+"}, nil
	}

	// Split modifiers from the key token while preserving trailing "+" as the plus key (e.g. "ctrl++").
	var modTokens []string
	var keyToken string
	if strings.HasSuffix(raw, "++") {
		prefix := raw[:len(raw)-2]
		if prefix != "" {
			modTokens = strings.Split(prefix, "+")
		}
		keyToken = "+"
	} else {
		parts := strings.Split(raw, "+")
		if len(parts) > 1 {
			modTokens = parts[:len(parts)-1]
			keyToken = parts[len(parts)-1]
		} else {
			keyToken = parts[0]
		}
	}

	if keyToken == "" {
		return Stroke{}, fmt.Errorf("missing key name in %q", token)
	}

	var hasCtrl, hasAlt, hasSuper, hasShift bool
	for _, mt := range modTokens {
		switch strings.ToLower(strings.TrimSpace(mt)) {
		case "ctrl", "control":
			hasCtrl = true
		case "alt", "meta", "opt", "option":
			hasAlt = true
		case "super", "cmd", "command", "win":
			hasSuper = true
		case "shift":
			hasShift = true
		default:
			return Stroke{}, fmt.Errorf("unknown modifier %q in %q", mt, token)
		}
	}

	// Normalize key name and handle uppercase letter combined with modifiers (e.g. "ctrl+shift+D").
	canonKey, dispKey, extraShift, err := normalizeKeyToken(keyToken)
	if err != nil {
		return Stroke{}, fmt.Errorf("%w in %q", err, token)
	}
	if extraShift {
		hasShift = true
	}
	// term.KeyEvent.String() folds Shift into the typed character for every text key other than
	// a-z when no Ctrl/Alt/Super is held ("?" never arrives as "shift+/" or "shift+?"), so such a
	// stroke could never match. Reject it instead of compiling a binding that silently never fires.
	if hasShift && !hasCtrl && !hasAlt && !hasSuper && utf8.RuneCountInString(canonKey) == 1 &&
		(canonKey[0] < 'a' || canonKey[0] > 'z') {
		return Stroke{}, fmt.Errorf("%q can never match: Shift is folded into the typed character, bind that character instead (e.g. \"?\" rather than \"shift+/\")", token)
	}

	// Build canonical string in exact term.KeyEvent.String() order: ctrl, alt, super, shift, key.
	var canonParts []string
	var dispParts []string
	if hasCtrl {
		canonParts = append(canonParts, "ctrl")
		dispParts = append(dispParts, "Ctrl")
	}
	if hasAlt {
		canonParts = append(canonParts, "alt")
		dispParts = append(dispParts, "Alt")
	}
	if hasSuper {
		canonParts = append(canonParts, "super")
		dispParts = append(dispParts, "Super")
	}

	// For a plain Shift + single lowercase letter (no Ctrl/Alt/Super), display as uppercase letter ("G").
	if hasShift {
		canonParts = append(canonParts, "shift")
		if !hasCtrl && !hasAlt && !hasSuper && len(canonKey) == 1 && canonKey[0] >= 'a' && canonKey[0] <= 'z' {
			dispKey = strings.ToUpper(canonKey)
		} else {
			dispParts = append(dispParts, "Shift")
		}
	}

	// Display uppercase letter cleanly for Ctrl+K / Alt+X while keeping plain "g" lowercase.
	if (hasCtrl || hasAlt || hasSuper) && len(canonKey) == 1 && canonKey[0] >= 'a' && canonKey[0] <= 'z' {
		dispKey = strings.ToUpper(canonKey)
	}

	canonParts = append(canonParts, canonKey)
	dispParts = append(dispParts, dispKey)
	return Stroke{
		Canonical: strings.Join(canonParts, "+"),
		Display:   strings.Join(dispParts, "+"),
	}, nil
}

func normalizeKeyToken(tok string) (canon, display string, impliedShift bool, err error) {
	if len(tok) == 1 {
		b := tok[0]
		if b >= 'A' && b <= 'Z' {
			// When modifiers are present (e.g. "Ctrl+K" or "Alt+Ctrl+K"), letter case
			// is insensitive; Shift must be specified explicitly ("Ctrl+Shift+K").
			// Standalone uppercase letters ("G") are already handled in ParseStroke.
			lo := string(b + ('a' - 'A'))
			return lo, lo, false, nil
		}
		if b >= 0x21 && b <= 0x7E {
			return tok, tok, false, nil
		}
	}

	lower := strings.ToLower(tok)
	switch lower {
	case "enter", "return", "ret", "cr":
		return "enter", "Enter", false, nil
	case "tab":
		return "tab", "Tab", false, nil
	case "backtab":
		return "tab", "Tab", true, nil
	case "backspace", "bs", "bksp":
		return "backspace", "Backspace", false, nil
	case "esc", "escape":
		return "esc", "Esc", false, nil
	case "space", "spc":
		return "space", "Space", false, nil
	case "up":
		return "up", "↑", false, nil
	case "down":
		return "down", "↓", false, nil
	case "left":
		return "left", "←", false, nil
	case "right":
		return "right", "→", false, nil
	case "home":
		return "home", "Home", false, nil
	case "end":
		return "end", "End", false, nil
	case "pgup", "pageup", "page_up":
		return "pgup", "PgUp", false, nil
	case "pgdown", "pgdn", "pagedown", "page_down":
		return "pgdown", "PgDn", false, nil
	case "insert", "ins":
		return "insert", "Ins", false, nil
	case "delete", "del":
		return "delete", "Del", false, nil
	case "f1":
		return "f1", "F1", false, nil
	case "f2":
		return "f2", "F2", false, nil
	case "f3":
		return "f3", "F3", false, nil
	case "f4":
		return "f4", "F4", false, nil
	case "f5":
		return "f5", "F5", false, nil
	case "f6":
		return "f6", "F6", false, nil
	case "f7":
		return "f7", "F7", false, nil
	case "f8":
		return "f8", "F8", false, nil
	case "f9":
		return "f9", "F9", false, nil
	case "f10":
		return "f10", "F10", false, nil
	case "f11":
		return "f11", "F11", false, nil
	case "f12":
		return "f12", "F12", false, nil
	}

	// Single multi-byte UTF-8 rune (e.g. non-ASCII symbol).
	if utf8.RuneCountInString(tok) == 1 {
		return tok, tok, false, nil
	}

	return "", "", false, fmt.Errorf("unknown key %q", tok)
}

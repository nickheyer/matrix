package term

import (
	"strconv"
	"strings"
	"time"

	"github.com/nickheyer/matrix/graphics/kitty"
	"github.com/nickheyer/matrix/style"
)

// DefaultProbeTimeout bounds startup capability negotiation on unresponsive or high-latency terminals.
// On local terminals the DA1 sentinel typically terminates probing within 1-5ms.
const DefaultProbeTimeout = 120 * time.Millisecond

// Active terminal capability query escape sequences.
const (
	SeqQuerySyncOutput        = "\x1b[?2026$p"
	SeqQueryColorSchemeNotify = "\x1b[?2031$p"
	SeqQueryColorScheme       = "\x1b[?996n"
	SeqQueryOSC11Background   = "\x1b]11;?\x07"
	SeqQueryKittyKeyboard     = "\x1b[?u"
	SeqQueryKittyGraphics     = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\"
	SeqQueryXTVersion         = "\x1b[>0q"
	SeqQueryCellSize          = "\x1b[16t"
	SeqQueryDA1               = "\x1b[c"
)

// DA1Event is emitted when the terminal replies to Primary Device Attributes (CSI c).
type DA1Event struct {
	DeviceClass int
	Params      []int
}

func (DA1Event) isEvent() {}

// HasParam reports whether the DA1 feature parameter list contains p (e.g. 4 for Sixel).
func (e DA1Event) HasParam(p int) bool {
	for _, v := range e.Params {
		if v == p {
			return true
		}
	}
	return false
}

// DECRPMEvent is emitted in response to a DEC Mode Request (CSI ? Pm $ p -> CSI ? Pm ; Ps $ y).
// Status follows DEC STD 070: 0=unrecognized, 1=set, 2=reset, 3=permanently set, 4=permanently reset.
type DECRPMEvent struct {
	Mode   int
	Status int
}

func (DECRPMEvent) isEvent() {}

// Supported reports whether the terminal recognizes and allows toggling (or permanently enables) this mode.
func (e DECRPMEvent) Supported() bool {
	return e.Status == 1 || e.Status == 2 || e.Status == 3
}

// KittyKeyboardEvent is emitted in response to a Kitty keyboard flags query (CSI ? u).
type KittyKeyboardEvent struct {
	Flags int
}

func (KittyKeyboardEvent) isEvent() {}

// KittyGraphicsEvent is emitted in response to a Kitty graphics protocol query (APC G ... ST).
type KittyGraphicsEvent struct {
	ID      int
	Message string
	OK      bool
}

func (KittyGraphicsEvent) isEvent() {}

// XTVersionEvent is emitted in response to XTVERSION (CSI > 0 q -> DCS >| ... ST).
type XTVersionEvent struct {
	Name string
}

func (XTVersionEvent) isEvent() {}

// BackgroundColorEvent is emitted in response to an OSC 11 default background color query.
type BackgroundColorEvent struct {
	Color style.Color
}

func (BackgroundColorEvent) isEvent() {}

// CellSizeEvent is emitted in response to XTWINOPS cell pixel size query (CSI 16 t -> CSI 6 ; h ; w t).
type CellSizeEvent struct {
	WidthPx  int
	HeightPx int
}

func (CellSizeEvent) isEvent() {}

// ColorSchemeEvent is emitted by terminals supporting DEC Mode 2031 (CSI ? 997 ; 1|2 n)
// in response to CSI ? 996 n or dynamically when the terminal switches between dark and light mode.
type ColorSchemeEvent struct {
	Dark bool
}

func (ColorSchemeEvent) isEvent() {}

// IsTerminalResponseEvent reports whether ev is a protocol response rather than user input.
func IsTerminalResponseEvent(ev Event) bool {
	switch ev.(type) {
	case DA1Event, DECRPMEvent, KittyKeyboardEvent, KittyGraphicsEvent,
		XTVersionEvent, BackgroundColorEvent, CellSizeEvent, ColorSchemeEvent:
		return true
	default:
		return false
	}
}

func canProbeModernDCS(base Capabilities) bool {
	return base.OSC8 && !base.InScreen
}

func canProbeKittyGraphics(base Capabilities) bool {
	return base.OSC8 && !base.InScreen && !base.InTmux && !base.GraphicsPinned
}

// ProbeSequence constructs a DA1-fenced startup capability query batch tailored to base.
// Returns "" on dumb/non-interactive terminals so unsupported terminals never receive escape noise.
// APC/DCS probes are omitted on legacy terminals (Apple_Terminal, linux console, screen) that may
// echo unrecognized APC/DCS payloads to the screen.
func ProbeSequence(base Capabilities) string {
	if !base.MouseSGR {
		return ""
	}
	var sb strings.Builder
	sb.Grow(160)
	sb.WriteString(SeqQuerySyncOutput)
	sb.WriteString(SeqQueryColorSchemeNotify)
	sb.WriteString(SeqQueryColorScheme)
	sb.WriteString(SeqQueryOSC11Background)
	sb.WriteString(SeqQueryKittyKeyboard)
	sb.WriteString(SeqQueryCellSize)
	if canProbeModernDCS(base) {
		sb.WriteString(SeqQueryXTVersion)
	}
	if canProbeKittyGraphics(base) {
		sb.WriteString(SeqQueryKittyGraphics)
	}
	// DA1 must be last: terminals process queries FIFO, so receiving DA1 proves every
	// supported earlier query has already been answered.
	sb.WriteString(SeqQueryDA1)
	return sb.String()
}

// ProbeState tracks incremental terminal capability responses during startup negotiation
// and for late/runtime updates (such as slow SSH responses or Mode 2031 theme changes).
type ProbeState struct {
	caps           Capabilities
	probedKittyGfx bool
	sawDA1         bool
	sawSyncOut     bool
	sawKittyKbd    bool
	sawKittyGfx    bool
	sawSixel       bool
	sawOSC11       bool
	sawColorScheme bool
	sawXTVersion   bool
	sawCellSize    bool
}

// NewProbeState creates a ProbeState seeded with environment-detected base capabilities.
func NewProbeState(base Capabilities) *ProbeState {
	return &ProbeState{
		caps:           base,
		probedKittyGfx: canProbeKittyGraphics(base),
	}
}

// ApplyEvent incorporates a terminal response event into the capability state.
// Non-response events (keys, mouse, resize, paste, focus) return consumed=false so the
// caller preserves all user input. done becomes true once the DA1 fence arrives.
func (s *ProbeState) ApplyEvent(ev Event) (consumed bool, done bool) {
	switch e := ev.(type) {
	case DA1Event:
		s.sawDA1 = true
		s.caps.Probed = true
		if s.caps.GraphicsPinned {
			return true, true
		}
		if e.HasParam(4) {
			s.sawSixel = true
			s.caps.Sixel = true
		} else {
			s.caps.Sixel = false
		}
		return true, true

	case DECRPMEvent:
		s.caps.Probed = true
		switch e.Mode {
		case 2026:
			s.sawSyncOut = true
			s.caps.SyncOutput = e.Supported()
		case 2031:
			s.caps.ColorSchemeNotify = e.Supported()
		}
		return true, false

	case KittyKeyboardEvent:
		s.sawKittyKbd = true
		s.caps.Probed = true
		s.caps.KittyKeyboard = true
		return true, false

	case KittyGraphicsEvent:
		if e.ID > 0 && kitty.IsStoreImageID(uint32(e.ID)) {
			// A reply to one of the renderer's own image commands (e.g. ENOENT for a placement),
			// not an answer to the capability query: it must never switch graphics support off.
			return false, false
		}
		s.sawKittyGfx = true
		s.caps.Probed = true
		if !s.caps.GraphicsPinned {
			s.caps.KittyGraphics = e.OK
		}
		return true, false

	case XTVersionEvent:
		s.sawXTVersion = true
		s.caps.Probed = true
		s.caps.TerminalName = e.Name
		applyXTVersionHints(&s.caps, e.Name)
		return true, false

	case BackgroundColorEvent:
		s.sawOSC11 = true
		s.caps.Probed = true
		s.caps.BackgroundColor = e.Color
		s.caps.HasBackground = true
		s.caps.BackgroundIsDark = e.Color.Luminance() < 0.5
		return true, false

	case CellSizeEvent:
		if e.WidthPx > 0 && e.HeightPx > 0 {
			s.sawCellSize = true
			s.caps.Probed = true
			s.caps.CellWidthPx = e.WidthPx
			s.caps.CellHeightPx = e.HeightPx
		}
		return true, false

	case ColorSchemeEvent:
		s.sawColorScheme = true
		s.caps.Probed = true
		// During initial startup, actual OSC 11 terminal background luminance wins over
		// OS preference (e.g. dark terminal inside light OS). After DA1 completes, an
		// unsolicited Mode 2031 notification reflects a live runtime theme switch!
		if !s.sawOSC11 || s.sawDA1 {
			s.caps.HasBackground = true
			s.caps.BackgroundIsDark = e.Dark
		}
		return true, false

	default:
		return false, false
	}
}

// Finalize returns the resolved Capabilities snapshot. When DA1 was received, unanswered
// mandatory-response probes (Kitty keyboard, Kitty graphics if queried, Sixel) are cleared
// so env heuristics cannot cause false positives. Graphics protocols pinned by
// MATRIX_GRAPHICS are returned as they were pinned.
func (s *ProbeState) Finalize() Capabilities {
	caps := s.caps
	if !s.sawDA1 {
		return caps
	}
	if !s.sawKittyKbd {
		caps.KittyKeyboard = false
	}
	if caps.GraphicsPinned {
		return caps
	}
	if s.probedKittyGfx && !s.sawKittyGfx {
		caps.KittyGraphics = false
	}
	if !s.sawSixel {
		caps.Sixel = false
	}
	return caps
}

// applyXTVersionHints enriches Capabilities from XTVERSION strings (especially valuable over SSH
// where TERM_PROGRAM and terminal-specific environment variables are stripped).
func applyXTVersionHints(caps *Capabilities, name string) {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "tmux") {
		caps.InTmux = true
	}
	if strings.Contains(lower, "screen") {
		caps.InScreen = true
	}
	// The identity that answered is the terminal the output actually reaches: Konsole needs its
	// synchronized updates held open, a multiplexer in front of it does not.
	caps.SyncHold = strings.Contains(lower, "konsole") && !caps.InTmux && !caps.InScreen
	switch {
	case caps.InTmux || caps.InScreen || !caps.MouseSGR:
		// A multiplexer answers for itself and does not pass pointer shapes on.
		caps.MouseShapes = false
	case xtermVersion(lower) > 0, strings.Contains(lower, "kitty"), strings.Contains(lower, "ghostty"), strings.Contains(lower, "foot"):
		caps.MouseShapes = true
	}
	if caps.ColorProfile != style.ProfileNone {
		switch {
		case xtermVersion(lower) >= 331, // direct colour arrived with xterm patch 331
			strings.HasPrefix(lower, "tmux"), // converts to what the outer terminal supports
			strings.Contains(lower, "mintty"),
			strings.Contains(lower, "kitty"),
			strings.Contains(lower, "ghostty"),
			strings.Contains(lower, "wezterm"),
			strings.Contains(lower, "alacritty"),
			strings.Contains(lower, "foot"),
			strings.Contains(lower, "iterm"),
			strings.Contains(lower, "rio"),
			strings.Contains(lower, "contour"),
			strings.Contains(lower, "konsole"),
			strings.Contains(lower, "vte"),
			strings.Contains(lower, "vscode"),
			strings.Contains(lower, "windows terminal"):
			caps.ColorProfile = style.ProfileTrueColor
		}
	}
}

// xtermVersion returns the patch number of an XTVERSION reply from xterm itself ("XTerm(390)"),
// or 0 when the reply names another terminal.
func xtermVersion(lower string) int {
	rest, ok := strings.CutPrefix(lower, "xterm(")
	if !ok {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSuffix(rest, ")"))
	return n
}

// ParseOSC11Color parses an X11/xterm OSC 11 color payload such as
// "rgb:1a1a/1b1b/2626", "rgb:1a/1b/26", "rgb:f/0/8", "rgba:1a1a/1b1b/2626/ffff", or "#1a1b26".
func ParseOSC11Color(spec string) (style.Color, bool) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return style.NoColor, false
	}
	lower := strings.ToLower(spec)
	if strings.HasPrefix(lower, "rgb:") || strings.HasPrefix(lower, "rgba:") {
		idx := strings.IndexByte(spec, ':')
		parts := strings.Split(spec[idx+1:], "/")
		if len(parts) < 3 {
			return style.NoColor, false
		}
		r, ok1 := scaleHexChannel(parts[0])
		g, ok2 := scaleHexChannel(parts[1])
		b, ok3 := scaleHexChannel(parts[2])
		if !ok1 || !ok2 || !ok3 {
			return style.NoColor, false
		}
		return style.RGB(r, g, b), true
	}
	if strings.HasPrefix(spec, "#") {
		hex := spec[1:]
		switch len(hex) {
		case 3, 6:
			c := style.Hex(spec)
			if c.IsSet() {
				return c, true
			}
		case 12:
			r, ok1 := scaleHexChannel(hex[0:4])
			g, ok2 := scaleHexChannel(hex[4:8])
			b, ok3 := scaleHexChannel(hex[8:12])
			if ok1 && ok2 && ok3 {
				return style.RGB(r, g, b), true
			}
		}
	}
	return style.NoColor, false
}

func scaleHexChannel(s string) (uint8, bool) {
	if len(s) == 0 || len(s) > 4 {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, false
	}
	switch len(s) {
	case 1:
		return uint8(v * 0x11), true
	case 2:
		return uint8(v), true
	case 3:
		return uint8(v >> 4), true
	case 4:
		return uint8(v >> 8), true
	default:
		return 0, false
	}
}

package matrix

import (
	"strconv"
	"strings"
	"time"
)

const defaultProbeTimeout = 120 * time.Millisecond

const (
	seqQuerySyncOutput        = "\x1b[?2026$p"
	seqQueryColorSchemeNotify = "\x1b[?2031$p"
	seqQueryColorScheme       = "\x1b[?996n"
	seqQueryOSC11Background   = "\x1b]11;?\x07"
	seqQueryKittyKeyboard     = "\x1b[?u"
	seqQueryKittyGraphics     = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\"
	seqQueryXTVersion         = "\x1b[>0q"
	seqQueryCellSize          = "\x1b[16t"
	seqQueryDA1               = "\x1b[c"
	seqQueryDSRStatus         = "\x1b[5n"
)

type da1Event struct {
	DeviceClass int
	Params      []int
}

func (da1Event) isInputEvent() {}

func (e da1Event) hasParam(p int) bool {
	for _, v := range e.Params {
		if v == p {
			return true
		}
	}
	return false
}

type decrpmEvent struct {
	Mode   int
	Status int
}

func (decrpmEvent) isInputEvent() {}

func (e decrpmEvent) supported() bool {
	return e.Status == 1 || e.Status == 2 || e.Status == 3
}

type kittyKeyboardEvent struct {
	Flags int
}

func (kittyKeyboardEvent) isInputEvent() {}

type kittyGraphicsEvent struct {
	ID      int
	Message string
	OK      bool
}

func (kittyGraphicsEvent) isInputEvent() {}

type xtVersionEvent struct {
	Name string
}

func (xtVersionEvent) isInputEvent() {}

type backgroundColorEvent struct {
	Color Color
}

func (backgroundColorEvent) isInputEvent() {}

type cellSizeEvent struct {
	WidthPx  int
	HeightPx int
}

func (cellSizeEvent) isInputEvent() {}

type colorSchemeEvent struct {
	Dark bool
}

func (colorSchemeEvent) isInputEvent() {}

type dsrAckEvent struct{}

func (dsrAckEvent) isInputEvent() {}

func canProbeModernDCS(base Capabilities) bool {
	return base.OSC8 && !base.InScreen
}

func canProbeKittyGraphics(base Capabilities) bool {
	return base.OSC8 && !base.InScreen && !base.InTmux && !base.GraphicsPinned
}

func probeSequence(base Capabilities) string {
	if !base.MouseSGR {
		return ""
	}
	var sb strings.Builder
	sb.Grow(160)
	sb.WriteString(seqQuerySyncOutput)
	sb.WriteString(seqQueryColorSchemeNotify)
	sb.WriteString(seqQueryColorScheme)
	sb.WriteString(seqQueryOSC11Background)
	sb.WriteString(seqQueryKittyKeyboard)
	sb.WriteString(seqQueryCellSize)
	if canProbeModernDCS(base) {
		sb.WriteString(seqQueryXTVersion)
	}
	if canProbeKittyGraphics(base) {
		sb.WriteString(seqQueryKittyGraphics)
	}
	sb.WriteString(seqQueryDA1)
	return sb.String()
}

type probeState struct {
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

func newProbeState(base Capabilities) *probeState {
	return &probeState{
		caps:           base,
		probedKittyGfx: canProbeKittyGraphics(base),
	}
}

func (s *probeState) applyEvent(ev inputEvent) (consumed bool, done bool) {
	switch e := ev.(type) {
	case da1Event:
		s.sawDA1 = true
		s.caps.Probed = true
		if s.caps.GraphicsPinned {
			return true, true
		}
		if e.hasParam(4) {
			s.sawSixel = true
			s.caps.Sixel = true
		} else {
			s.caps.Sixel = false
		}
		return true, true

	case decrpmEvent:
		s.caps.Probed = true
		switch e.Mode {
		case 2026:
			s.sawSyncOut = true
			s.caps.SyncOutput = e.supported()
		case 2031:
			s.caps.ColorSchemeNotify = e.supported()
		}
		return true, false

	case kittyKeyboardEvent:
		s.sawKittyKbd = true
		s.caps.Probed = true
		s.caps.KittyKeyboard = true
		return true, false

	case kittyGraphicsEvent:
		if e.ID > 0 && isKittyStoreImageID(uint32(e.ID)) {
			return false, false
		}
		s.sawKittyGfx = true
		s.caps.Probed = true
		if !s.caps.GraphicsPinned {
			s.caps.KittyGraphics = e.OK
		}
		return true, false

	case xtVersionEvent:
		s.sawXTVersion = true
		s.caps.Probed = true
		s.caps.TerminalName = e.Name
		applyXTVersionHints(&s.caps, e.Name)
		return true, false

	case backgroundColorEvent:
		s.sawOSC11 = true
		s.caps.Probed = true
		s.caps.BackgroundColor = e.Color
		s.caps.HasBackground = true
		s.caps.BackgroundIsDark = e.Color.Luminance() < 0.5
		return true, false

	case cellSizeEvent:
		if e.WidthPx > 0 && e.HeightPx > 0 {
			s.sawCellSize = true
			s.caps.Probed = true
			s.caps.CellWidthPx = e.WidthPx
			s.caps.CellHeightPx = e.HeightPx
		}
		return true, false

	case colorSchemeEvent:
		s.sawColorScheme = true
		s.caps.Probed = true
		if !s.sawOSC11 || s.sawDA1 {
			s.caps.HasBackground = true
			s.caps.BackgroundIsDark = e.Dark
		}
		return true, false

	default:
		return false, false
	}
}

func (s *probeState) finalize() Capabilities {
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

func applyXTVersionHints(caps *Capabilities, name string) {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "tmux") {
		caps.InTmux = true
	}
	if strings.Contains(lower, "screen") {
		caps.InScreen = true
	}
	caps.SyncHold = strings.Contains(lower, "konsole") && !caps.InTmux && !caps.InScreen
	switch {
	case caps.InTmux || caps.InScreen || !caps.MouseSGR:
		caps.MouseShapes = false
	case xtermVersion(lower) > 0, strings.Contains(lower, "kitty"), strings.Contains(lower, "ghostty"), strings.Contains(lower, "foot"):
		caps.MouseShapes = true
	}
	if caps.ColorProfile != ProfileNone {
		switch {
		case xtermVersion(lower) >= 331,
			strings.HasPrefix(lower, "tmux"),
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
			caps.ColorProfile = ProfileTrueColor
		}
	}
}

func xtermVersion(lower string) int {
	rest, ok := strings.CutPrefix(lower, "xterm(")
	if !ok {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSuffix(rest, ")"))
	return n
}

func parseOSC11Color(spec string) (Color, bool) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return NoColor, false
	}
	lower := strings.ToLower(spec)
	if strings.HasPrefix(lower, "rgb:") || strings.HasPrefix(lower, "rgba:") {
		idx := strings.IndexByte(spec, ':')
		parts := strings.Split(spec[idx+1:], "/")
		if len(parts) < 3 {
			return NoColor, false
		}
		r, ok1 := scaleHexChannel(parts[0])
		g, ok2 := scaleHexChannel(parts[1])
		b, ok3 := scaleHexChannel(parts[2])
		if !ok1 || !ok2 || !ok3 {
			return NoColor, false
		}
		return RGB(r, g, b), true
	}
	if strings.HasPrefix(spec, "#") {
		hex := spec[1:]
		switch len(hex) {
		case 3, 6:
			c := Hex(spec)
			if c.IsSet() {
				return c, true
			}
		case 12:
			r, ok1 := scaleHexChannel(hex[0:4])
			g, ok2 := scaleHexChannel(hex[4:8])
			b, ok3 := scaleHexChannel(hex[8:12])
			if ok1 && ok2 && ok3 {
				return RGB(r, g, b), true
			}
		}
	}
	return NoColor, false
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

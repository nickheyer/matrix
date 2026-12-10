package graphics

// Mode selects how a PixelBuffer or image is rasterized to the terminal.
type Mode uint8

const (
	// ModeAuto selects the highest fidelity protocol supported by the terminal:
	// Kitty Graphics -> DEC Sixel -> HalfBlock 1x2 RGBA.
	ModeAuto Mode = iota
	// ModeHalfBlock renders 1x2 RGBA subpixels per cell using U+2580 / U+2584 (universal).
	ModeHalfBlock
	// ModeQuadrant renders 2x2 subpixels per cell using Unicode block quadrants with 2-color clustering.
	ModeQuadrant
	// ModeSextant renders 2x3 subpixels per cell using Unicode 13.0 legacy computing sextants.
	ModeSextant
	// ModeBraille renders 2x4 subpixels per cell using Unicode Braille patterns (U+2800..U+28FF).
	ModeBraille
	// ModeASCII renders 1x1 cell luminance glyphs for plain ASCII fallbacks.
	ModeASCII
	// ModeSixel renders native DEC Sixel graphics (falls back to HalfBlock if unsupported).
	ModeSixel
	// ModeKitty renders native Kitty Graphics Protocol RGBA images (falls back to Sixel -> HalfBlock if unsupported).
	ModeKitty
)

// String returns the human-readable name of the graphics mode.
func (m Mode) String() string {
	switch m {
	case ModeAuto:
		return "auto"
	case ModeHalfBlock:
		return "halfblock"
	case ModeQuadrant:
		return "quadrant"
	case ModeSextant:
		return "sextant"
	case ModeBraille:
		return "braille"
	case ModeASCII:
		return "ascii"
	case ModeSixel:
		return "sixel"
	case ModeKitty:
		return "kitty"
	default:
		return "unknown"
	}
}

// Caps describes terminal graphics protocol support and cell pixel geometry.
type Caps struct {
	Kitty        bool
	Sixel        bool
	Sextant      bool
	TrueColor    bool
	CellWidthPx  int
	CellHeightPx int
}

// ResolveMode resolves ModeAuto (and unavailable native protocols) against caps.
func ResolveMode(requested Mode, caps Caps) Mode {
	switch requested {
	case ModeAuto:
		if caps.Kitty {
			return ModeKitty
		}
		if caps.Sixel {
			return ModeSixel
		}
		return ModeHalfBlock
	case ModeKitty:
		if caps.Kitty {
			return ModeKitty
		}
		if caps.Sixel {
			return ModeSixel
		}
		return ModeHalfBlock
	case ModeSixel:
		if caps.Sixel {
			return ModeSixel
		}
		return ModeHalfBlock
	default:
		return requested
	}
}

// SubcellDimensions returns the pixel-per-cell resolution (sx, sy) for a resolved graphics mode.
// For native Kitty/Sixel modes it uses terminal cell pixel sizes, defaulting to 8x16.
func SubcellDimensions(mode Mode, caps Caps) (int, int) {
	switch mode {
	case ModeHalfBlock:
		return 1, 2
	case ModeQuadrant:
		return 2, 2
	case ModeSextant:
		return 2, 3
	case ModeBraille:
		return 2, 4
	case ModeASCII:
		return 1, 1
	case ModeKitty, ModeSixel:
		cw, ch := caps.CellWidthPx, caps.CellHeightPx
		if cw <= 0 {
			cw = 8
		}
		if ch <= 0 {
			ch = 16
		}
		return cw, ch
	default:
		return 1, 2
	}
}

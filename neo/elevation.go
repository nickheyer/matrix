package neo

// Mode selects the Neo light or dark theme polarity.
type Mode uint8

// Mode constants enumerate the supported Neo color modes.
const (
	ModeLight Mode = iota
	ModeDark
)

// String returns the CSS attribute representation of m ("light" or "dark").
func (m Mode) String() string {
	if m == ModeDark {
		return "dark"
	}
	return "light"
}

// LightSource selects the directional light origin used to compute raised/inset
// bevel highlights and cast shadows across all morphonic surfaces.
type LightSource uint8

// LightSource constants enumerate the four Neo directional light corners.
const (
	SourceTopLeft LightSource = iota
	SourceTopRight
	SourceBottomRight
	SourceBottomLeft
)

// String returns the Neo CSS source name (e.g. "top-left").
func (s LightSource) String() string {
	switch s {
	case SourceTopRight:
		return "top-right"
	case SourceBottomRight:
		return "bottom-right"
	case SourceBottomLeft:
		return "bottom-left"
	default:
		return "top-left"
	}
}

// Next returns the next [LightSource] clockwise around the viewport.
func (s LightSource) Next() LightSource {
	return LightSource((uint8(s) + 1) % 4)
}

// Angle returns the clockwise rotation angle in degrees (0, 90, 180, 270).
func (s LightSource) Angle() int {
	return int(s) * 90
}

// Transition selects the Neo theme-switch transition style.
type Transition uint8

// Transition constants enumerate the Neo transition presets.
const (
	TransitionNone Transition = iota
	TransitionSpin
	TransitionWave
	TransitionCircle
)

// String returns the Neo CSS transition identifier.
func (t Transition) String() string {
	switch t {
	case TransitionSpin:
		return "neo-spin"
	case TransitionWave:
		return "neo-wave"
	case TransitionCircle:
		return "neo-circle"
	default:
		return "none"
	}
}

// Next cycles to the next [Transition] preset.
func (t Transition) Next() Transition {
	return Transition((uint8(t) + 1) % 4)
}

// ColorRole selects a semantic Neo color token for components and surfaces.
type ColorRole uint8

// ColorRole constants enumerate the semantic Neo color roles.
const (
	ColorDefault ColorRole = iota
	ColorPrimary
	ColorSecondary
	ColorSuccess
	ColorWarning
	ColorError
)

// String returns the Neo semantic role name.
func (c ColorRole) String() string {
	switch c {
	case ColorPrimary:
		return "primary"
	case ColorSecondary:
		return "secondary"
	case ColorSuccess:
		return "success"
	case ColorWarning:
		return "warning"
	case ColorError:
		return "error"
	default:
		return "default"
	}
}

// Radius selects the Neo corner rounding preset for morphonic frames.
type Radius uint8

// Radius constants enumerate the corner rounding presets.
const (
	RadiusNM Radius = iota
	RadiusNone
	RadiusSM
	RadiusLG
	RadiusPill
)

// String returns the radius preset name.
func (r Radius) String() string {
	switch r {
	case RadiusNone:
		return "none"
	case RadiusSM:
		return "sm"
	case RadiusLG:
		return "lg"
	case RadiusPill:
		return "pill"
	default:
		return "nm"
	}
}

// RenderMode selects how morphonic surfaces and tactile controls rasterize
// directional soft shadows, rounded corners, and specular bevels.
type RenderMode uint8

// RenderMode constants enumerate the supported morphonic rendering backends.
const (
	// RenderAuto uses native pixel-shader frames when the terminal has Kitty Graphics, or
	// DEC Sixel with a cell height that is a multiple of six, and the curved Text
	// renderer otherwise.
	RenderAuto RenderMode = iota
	// RenderPixels explicitly requests native pixel-shader frames (Kitty Graphics,
	// or DEC Sixel on Sixel-only terminals), falling back to RenderText if neither
	// pixel protocol is supported.
	RenderPixels
	// RenderText uses the unified curve-first morphonic text renderer (Bezier arcs,
	// filled semicircular pill caps, zero-gap feathered half-block bevels, and OKLCH
	// anti-aliasing) with identical component proportions across every terminal.
	RenderText
)

// String returns the human-readable name of m ("auto", "pixels", or "text").
func (m RenderMode) String() string {
	switch m {
	case RenderPixels:
		return "pixels"
	case RenderText:
		return "text"
	default:
		return "auto"
	}
}

// Next cycles to the next [RenderMode] preset (auto -> pixels -> text -> auto).
func (m RenderMode) Next() RenderMode {
	return RenderMode((uint8(m) + 1) % 3)
}

// Canonical Neo elevation bounds and defaults from utils/shadow.utils.ts.
const (
	MinElevation            = -5
	MaxElevation            = 5
	MinShallowElevation     = -3
	MaxShallowElevation     = 3
	DefaultElevation        = 3
	DefaultHoverElevation   = -1
	DefaultActiveElevation  = -2
	DefaultPressedElevation = -2
)

// CoerceElevation clamps elevation v into [minV, maxV] (defaulting to [-5, +5] if bounds are zero).
func CoerceElevation(v, minV, maxV int) int {
	if minV == 0 && maxV == 0 {
		minV, maxV = MinElevation, MaxElevation
	}
	if minV > maxV {
		minV, maxV = maxV, minV
	}
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// ResolveElevation computes the effective elevation given base, hover delta, active override,
// and live hovered / active states, clamped to [-5, +5].
func ResolveElevation(base, hoverDelta, active int, hovered, activeState bool) int {
	eff := CoerceElevation(base, MinElevation, MaxElevation)
	if activeState && active != 0 {
		return CoerceElevation(active, MinElevation, MaxElevation)
	}
	if hovered && hoverDelta != 0 {
		eff = CoerceElevation(eff+hoverDelta, MinElevation, MaxElevation)
	}
	return eff
}

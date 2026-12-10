package style

import (
	"fmt"
	"math"
	"strings"
)

// ColorKind identifies how a [Color] value is represented.
type ColorKind uint8

// ColorKind constants identify the storage and encoding form of a [Color].
const (
	ColorNone ColorKind = iota
	ColorDefault
	ColorRGB
	ColorANSI256
	ColorANSI16
)

// Color represents a terminal color with an optional alpha channel for compositing.
type Color struct {
	R, G, B, A uint8
	Index      uint8
	Kind       ColorKind
}

// NoColor leaves the existing cell color untouched (transparent).
var NoColor = Color{Kind: ColorNone}

// Default resets the terminal color to the terminal emulator's default.
var Default = Color{Kind: ColorDefault, A: 255}

// RGB creates an opaque 24-bit TrueColor value.
func RGB(r, g, b uint8) Color {
	return Color{R: r, G: g, B: b, A: 255, Kind: ColorRGB}
}

// RGBA creates a 24-bit color with alpha (0 = transparent, 255 = opaque).
func RGBA(r, g, b, a uint8) Color {
	return Color{R: r, G: g, B: b, A: a, Kind: ColorRGB}
}

// ANSI256 creates an indexed 256-color value.
func ANSI256(idx uint8) Color {
	return Color{Index: idx, A: 255, Kind: ColorANSI256}
}

// ANSI16 creates a standard 16-color ANSI palette value (0..15).
func ANSI16(idx uint8) Color {
	return Color{Index: idx & 0x0F, A: 255, Kind: ColorANSI16}
}

// Hex parses #RGB, #RRGGBB, or #RRGGBBAA hex strings (with or without leading '#').
// Invalid inputs return [NoColor].
func Hex(s string) Color {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	switch len(s) {
	case 3:
		r, ok1 := hexDigit(s[0])
		g, ok2 := hexDigit(s[1])
		b, ok3 := hexDigit(s[2])
		if !ok1 || !ok2 || !ok3 {
			return NoColor
		}
		return RGB(r*17, g*17, b*17)
	case 6, 8:
		var ch [4]uint8
		ch[3] = 255
		for i := range len(s) / 2 {
			v, ok := hexByte(s[2*i], s[2*i+1])
			if !ok {
				return NoColor
			}
			ch[i] = v
		}
		return RGBA(ch[0], ch[1], ch[2], ch[3])
	default:
		return NoColor
	}
}

func hexDigit(c byte) (v uint8, ok bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

func hexByte(hi, lo byte) (v uint8, ok bool) {
	h, ok1 := hexDigit(hi)
	l, ok2 := hexDigit(lo)
	return h<<4 | l, ok1 && ok2
}

// IsSet reports whether the color is anything other than [ColorNone].
func (c Color) IsSet() bool {
	return c.Kind != ColorNone
}

// IsOpaque reports whether the color completely covers any underlying color.
func (c Color) IsOpaque() bool {
	if c.Kind == ColorNone {
		return false
	}
	if c.Kind == ColorRGB {
		return c.A == 255
	}
	return true
}

// WithAlpha returns a copy of the color with alpha set (0..255).
func (c Color) WithAlpha(a uint8) Color {
	if c.Kind == ColorNone {
		return c
	}
	r, g, b := c.ResolveRGB()
	return RGBA(r, g, b, a)
}

// ResolveRGB returns the approximate RGB triple for any [ColorKind].
func (c Color) ResolveRGB() (uint8, uint8, uint8) {
	switch c.Kind {
	case ColorRGB:
		return c.R, c.G, c.B
	case ColorANSI256:
		return ansi256ToRGB(c.Index)
	case ColorANSI16:
		return ansi16ToRGB(c.Index)
	default:
		return 0, 0, 0
	}
}

// AssumedDarkBackdrop and AssumedLightBackdrop are used by [Color.BlendOver] when the
// underlying cell has no explicit background color.
var (
	AssumedDarkBackdrop  = RGB(18, 20, 28)
	AssumedLightBackdrop = RGB(250, 250, 250)
)

// BlendOver performs Porter-Duff source-over compositing of c over dst using
// [AssumedDarkBackdrop] when dst has no explicit background.
func (c Color) BlendOver(dst Color) Color {
	return c.BlendOverBackdrop(dst, AssumedDarkBackdrop)
}

// BlendOverBackdrop performs Porter-Duff source-over compositing of c over dst, using backdrop
// when dst is [NoColor] or [Default].
func (c Color) BlendOverBackdrop(dst, backdrop Color) Color {
	if c.Kind == ColorNone {
		return dst
	}
	if c.Kind != ColorRGB || c.A == 255 {
		return c
	}
	if c.A == 0 {
		return dst
	}
	if dst.Kind == ColorNone || dst.Kind == ColorDefault {
		dst = backdrop
		if dst.Kind == ColorNone || dst.Kind == ColorDefault {
			dst = AssumedDarkBackdrop
		}
	}
	dr, dg, db := dst.ResolveRGB()
	sa := uint32(c.A)
	if dst.Kind != ColorRGB || dst.A == 255 {
		inv := 255 - sa
		return RGB(
			uint8((uint32(c.R)*sa+uint32(dr)*inv+127)/255),
			uint8((uint32(c.G)*sa+uint32(dg)*inv+127)/255),
			uint8((uint32(c.B)*sa+uint32(db)*inv+127)/255),
		)
	}
	rest := uint32(dst.A) * (255 - sa)
	outA := sa*255 + rest
	if outA == 0 {
		return NoColor
	}
	mix := func(s, d uint8) uint8 {
		return uint8((uint32(s)*sa*255 + uint32(d)*rest + outA/2) / outA)
	}
	return RGBA(mix(c.R, dr), mix(c.G, dg), mix(c.B, db), uint8((outA+127)/255))
}

// Lerp linearly interpolates between c and other by t in [0, 1].
func (c Color) Lerp(other Color, t float64) Color {
	if t <= 0 {
		return c
	}
	if t >= 1 {
		return other
	}
	r1, g1, b1 := c.ResolveRGB()
	r2, g2, b2 := other.ResolveRGB()
	a1 := c.A
	if c.Kind != ColorRGB {
		a1 = 255
	}
	a2 := other.A
	if other.Kind != ColorRGB {
		a2 = 255
	}
	return RGBA(
		uint8(math.Round(float64(r1)+float64(int(r2)-int(r1))*t)),
		uint8(math.Round(float64(g1)+float64(int(g2)-int(g1))*t)),
		uint8(math.Round(float64(b1)+float64(int(b2)-int(b1))*t)),
		uint8(math.Round(float64(a1)+float64(int(a2)-int(a1))*t)),
	)
}

// ColorRamp builds a gradient slice of steps colors interpolated across stops.
func ColorRamp(steps int, stops ...Color) []Color {
	if steps <= 0 || len(stops) == 0 {
		return nil
	}
	out := make([]Color, steps)
	if len(stops) == 1 || steps == 1 {
		for i := range out {
			out[i] = stops[0]
		}
		return out
	}
	segments := len(stops) - 1
	for i := range steps {
		pos := (float64(i) / float64(steps-1)) * float64(segments)
		idx := min(int(pos), segments-1)
		localT := pos - float64(idx)
		out[i] = stops[idx].Lerp(stops[idx+1], localT)
	}
	return out
}

// Lighten blends the color toward white by t in [0, 1].
func (c Color) Lighten(t float64) Color {
	return c.Lerp(RGB(255, 255, 255), t)
}

// Darken blends the color toward black by t in [0, 1].
func (c Color) Darken(t float64) Color {
	return c.Lerp(RGB(0, 0, 0), t)
}

// Luminance returns approximate perceptual luminance in [0, 1].
func (c Color) Luminance() float64 {
	r, g, b := c.ResolveRGB()
	return (0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)) / 255.0
}

// ContrastRatio computes the WCAG 2.1 contrast ratio (>= 1.0) between c and other.
func (c Color) ContrastRatio(other Color) float64 {
	l1 := c.relativeLuminance()
	l2 := other.relativeLuminance()
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func (c Color) relativeLuminance() float64 {
	r, g, b := c.ResolveRGB()
	lr := srgbToLinear(float64(r) / 255.0)
	lg := srgbToLinear(float64(g) / 255.0)
	lb := srgbToLinear(float64(b) / 255.0)
	return 0.2126*lr + 0.7152*lg + 0.0722*lb
}

// ToANSI256 converts an RGB color to its closest xterm-256 index.
func (c Color) ToANSI256() uint8 {
	if c.Kind == ColorANSI256 || c.Kind == ColorANSI16 {
		return c.Index
	}
	r, g, b := c.ResolveRGB()
	ri := cubeIndex(r)
	gi := cubeIndex(g)
	bi := cubeIndex(b)
	cr := cubeValue(ri)
	cg := cubeValue(gi)
	cb := cubeValue(bi)
	cubeDist := colorDistSq(r, g, b, cr, cg, cb)
	cubeIdx := uint8(16 + 36*ri + 6*gi + bi)

	weighted := 2*int(r) + 4*int(g) + 3*int(b)
	step := min(max((weighted-72+45)/90, 0), 23)
	grayIdx := uint8(232 + step)
	grayVal := uint8(8 + 10*step)
	grayDist := colorDistSq(r, g, b, grayVal, grayVal, grayVal)
	if grayDist < cubeDist {
		return grayIdx
	}
	return cubeIdx
}

// ToANSI16 converts a color to its closest standard 16-color ANSI index.
func (c Color) ToANSI16() uint8 {
	if c.Kind == ColorANSI16 {
		return c.Index
	}
	r, g, b := c.ResolveRGB()
	bestIdx := uint8(0)
	bestDist := uint32(math.MaxUint32)
	for i := range uint8(16) {
		pr, pg, pb := ansi16ToRGB(i)
		d := colorDistSq(r, g, b, pr, pg, pb)
		if d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	return bestIdx
}

// String formats the color for debugging.
func (c Color) String() string {
	switch c.Kind {
	case ColorNone:
		return "none"
	case ColorDefault:
		return "default"
	case ColorRGB:
		if c.A < 255 {
			return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
		}
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	case ColorANSI256:
		return fmt.Sprintf("ansi256(%d)", c.Index)
	case ColorANSI16:
		return fmt.Sprintf("ansi16(%d)", c.Index)
	default:
		return "unknown"
	}
}

func cubeIndex(v uint8) int {
	if v < 48 {
		return 0
	}
	if v < 115 {
		return 1
	}
	return (int(v) - 35) / 40
}

func cubeValue(i int) uint8 {
	if i <= 0 {
		return 0
	}
	return uint8(55 + i*40)
}

func colorDistSq(r1, g1, b1, r2, g2, b2 uint8) uint32 {
	dr := int32(r1) - int32(r2)
	dg := int32(g1) - int32(g2)
	db := int32(b1) - int32(b2)
	return uint32(2*dr*dr + 4*dg*dg + 3*db*db)
}

var ansi16Palette = [16][3]uint8{
	{0, 0, 0},
	{170, 0, 0},
	{0, 170, 0},
	{170, 85, 0},
	{0, 0, 170},
	{170, 0, 170},
	{0, 170, 170},
	{170, 170, 170},
	{85, 85, 85},
	{255, 85, 85},
	{85, 255, 85},
	{255, 255, 85},
	{85, 85, 255},
	{255, 85, 255},
	{85, 255, 255},
	{255, 255, 255},
}

func ansi16ToRGB(idx uint8) (uint8, uint8, uint8) {
	p := ansi16Palette[idx&0x0F]
	return p[0], p[1], p[2]
}

func ansi256ToRGB(idx uint8) (uint8, uint8, uint8) {
	if idx < 16 {
		return ansi16ToRGB(idx)
	}
	if idx >= 232 {
		v := uint8(8 + int(idx-232)*10)
		return v, v, v
	}
	n := int(idx - 16)
	r := cubeValue(n / 36)
	g := cubeValue((n % 36) / 6)
	b := cubeValue(n % 6)
	return r, g, b
}

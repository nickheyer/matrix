package style

import (
	"fmt"
	"math"
	"strings"
)

// ColorKind identifies how a Color value is represented.
type ColorKind uint8

// ColorKind constants identify the storage and encoding form of a [Color].
const (
	ColorNone ColorKind = iota
	ColorDefault
	ColorRGB
	ColorANSI256
	ColorANSI16
)

// Color represents a terminal color with optional alpha channel for compositing.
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
// Anything else - a wrong length, a character that is not a hex digit - is NoColor: a typo
// in a color must not quietly turn into opaque black.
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
		for i := 0; i < len(s)/2; i++ {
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

// hexDigit returns the value of one hex digit; ok is false for any other character.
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

// hexByte returns the value of two hex digits; ok is false unless both are hex digits.
func hexByte(hi, lo byte) (v uint8, ok bool) {
	h, ok1 := hexDigit(hi)
	l, ok2 := hexDigit(lo)
	return h<<4 | l, ok1 && ok2
}

// IsSet returns true if the color is anything other than ColorNone.
func (c Color) IsSet() bool {
	return c.Kind != ColorNone
}

// IsOpaque returns true if the color completely covers any underlying color.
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

// ResolveRGB returns the approximate RGB triple for any Color kind.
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

// The colors BlendOver assumes lie beneath everything when it is not told: a typical dark and
// a typical light terminal background. The style package cannot know what the terminal's
// default background really is; whoever does (the renderer, from the terminal's answer to an
// OSC 11 query) passes it to BlendOverBackdrop instead.
var (
	AssumedDarkBackdrop  = RGB(18, 20, 28)
	AssumedLightBackdrop = RGB(250, 250, 250)
)

// BlendOver performs Porter-Duff source-over compositing of c over dst, taking
// AssumedDarkBackdrop for what lies beneath when dst names no color of its own (see
// BlendOverBackdrop).
func (c Color) BlendOver(dst Color) Color {
	return c.BlendOverBackdrop(dst, AssumedDarkBackdrop)
}

// BlendOverBackdrop performs Porter-Duff source-over compositing of c over dst.
//
// A translucent c over an opaque dst gives the opaque mix. Over a dst that is translucent
// itself the result is translucent too: its alpha is what the two cover together, and its
// color the mix weighted by how much of each still shows, so that compositing the result over
// whatever comes next gives the same as compositing dst and then c over it. An opaque c, a
// palette color, hides dst; a fully transparent c, or no color, leaves it.
//
// When dst names no color of its own - NoColor, or Default, the terminal's default background -
// backdrop is the color that is actually there. An unset backdrop stands for
// AssumedDarkBackdrop.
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
	// Translucent over translucent. With alphas as fractions: outA = sa + da*(1-sa), and each
	// channel is (s*sa + d*da*(1-sa)) / outA. Everything below is scaled by 255.
	rest := uint32(dst.A) * (255 - sa) // dst's share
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

// ToANSI256 converts an RGB color to its closest xterm-256 index.
func (c Color) ToANSI256() uint8 {
	if c.Kind == ColorANSI256 {
		return c.Index
	}
	if c.Kind == ColorANSI16 {
		return c.Index
	}
	r, g, b := c.ResolveRGB()
	// Check grayscale ramp (232..255) vs 6x6x6 cube (16..231).
	ri := cubeIndex(r)
	gi := cubeIndex(g)
	bi := cubeIndex(b)
	cr := cubeValue(ri)
	cg := cubeValue(gi)
	cb := cubeValue(bi)
	cubeDist := colorDistSq(r, g, b, cr, cg, cb)
	cubeIdx := uint8(16 + 36*ri + 6*gi + bi)

	// The gray nearest under colorDistSq is the metric-weighted mean (2r+4g+3b)/9; round it to the
	// closest ramp step 8+10k. Pure black and white are cube entries, covered above.
	weighted := 2*int(r) + 4*int(g) + 3*int(b) // 9 x weighted mean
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
	for i := uint8(0); i < 16; i++ {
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
	// Perceptually weighted Euclidean distance.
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

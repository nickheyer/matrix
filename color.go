package matrix

import (
	"fmt"
	"math"
	"strings"
)

type colorKind uint8

const (
	colorNone colorKind = iota
	colorDefault
	colorRGB
	colorANSI256
	colorANSI16
)

// Color represents a terminal color in 24-bit RGBA, indexed ANSI-256/ANSI-16,
// or the terminal emulator's default palette slot.
type Color struct {
	R, G, B, A uint8
	Index      uint8
	kind       colorKind
}

// NoColor leaves the existing cell color untouched (transparent).
var NoColor = Color{kind: colorNone}

// DefaultColor resets the cell foreground or background to the terminal emulator's default color.
var DefaultColor = Color{kind: colorDefault, A: 255}

// RGB creates an opaque 24-bit sRGB [Color].
func RGB(r, g, b uint8) Color {
	return Color{R: r, G: g, B: b, A: 255, kind: colorRGB}
}

// RGBA creates a 24-bit sRGB [Color] with alpha (0 = transparent, 255 = opaque).
func RGBA(r, g, b, a uint8) Color {
	return Color{R: r, G: g, B: b, A: a, kind: colorRGB}
}

// ANSI256 creates an indexed xterm 256-color value.
func ANSI256(idx uint8) Color {
	return Color{Index: idx, A: 255, kind: colorANSI256}
}

// ANSI16 creates a standard 16-color ANSI palette value (0..15).
func ANSI16(idx uint8) Color {
	return Color{Index: idx & 0x0F, A: 255, kind: colorANSI16}
}

// OKLCH constructs an opaque [Color] from perceptual OKLCH coordinates:
// lightness l in [0, 1], chroma c >= 0, and hue h in degrees [0, 360).
func OKLCH(l, c, h float64) Color {
	return OKLCHA(l, c, h, 1.0)
}

// OKLCHA constructs a [Color] from perceptual OKLCH coordinates with alpha a in [0, 1].
// Out-of-gamut linear sRGB channels are clamped to [0, 1].
func OKLCHA(l, c, h, a float64) Color {
	l = clamp01(l)
	c = max(0.0, c)
	h = normHue(h)
	au := uint8(math.Round(clamp01(a) * 255.0))
	if l <= 0 {
		return RGBA(0, 0, 0, au)
	}
	if l >= 1 {
		return RGBA(255, 255, 255, au)
	}
	oa, ob := oklchToLabAB(c, h)
	lr, lg, lb := oklabToLinearSRGB(l, oa, ob)
	r := uint8(math.Round(linearToSRGB(clamp01(lr)) * 255.0))
	g := uint8(math.Round(linearToSRGB(clamp01(lg)) * 255.0))
	b := uint8(math.Round(linearToSRGB(clamp01(lb)) * 255.0))
	return RGBA(r, g, b, au)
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

// IsSet reports whether c is anything other than [NoColor].
func (c Color) IsSet() bool {
	return c.kind != colorNone
}

// IsDefault reports whether c is [DefaultColor].
func (c Color) IsDefault() bool {
	return c.kind == colorDefault
}

// IsOpaque reports whether c completely covers any underlying color.
func (c Color) IsOpaque() bool {
	if c.kind == colorNone {
		return false
	}
	if c.kind == colorRGB {
		return c.A == 255
	}
	return true
}

// WithAlpha returns a 24-bit RGBA copy of c with alpha set to a (0..255).
func (c Color) WithAlpha(a uint8) Color {
	if c.kind == colorNone {
		return c
	}
	r, g, b := c.ResolveRGB()
	return RGBA(r, g, b, a)
}

// ResolveRGB returns the 8-bit sRGB triple for c (resolving indexed ANSI palettes).
func (c Color) ResolveRGB() (uint8, uint8, uint8) {
	switch c.kind {
	case colorRGB:
		return c.R, c.G, c.B
	case colorANSI256:
		return ansi256ToRGB(c.Index)
	case colorANSI16:
		return ansi16ToRGB(c.Index)
	default:
		return 0, 0, 0
	}
}

// ToOKLCH converts c into perceptual OKLCH coordinates (l in [0, 1], ch >= 0,
// h in [0, 360), a in [0, 1]). Unset colors return all zeros.
func (c Color) ToOKLCH() (l, ch, h, a float64) {
	if !c.IsSet() {
		return 0, 0, 0, 0
	}
	r, g, b := c.ResolveRGB()
	a = 1.0
	if c.kind == colorRGB {
		a = float64(c.A) / 255.0
	}
	lr := srgbToLinear(float64(r) / 255.0)
	lg := srgbToLinear(float64(g) / 255.0)
	lb := srgbToLinear(float64(b) / 255.0)
	L, oa, ob := linearSRGBToOKLab(lr, lg, lb)
	ch = math.Hypot(oa, ob)
	if ch > 1e-7 {
		h = normHue(math.Atan2(ob, oa) * (180.0 / math.Pi))
	}
	return clamp01(L), ch, h, clamp01(a)
}

var (
	assumedDarkBackdrop  = RGB(18, 20, 28)
	assumedLightBackdrop = RGB(250, 250, 250)
)

// BlendOver performs Porter-Duff source-over compositing of c over dst, falling back
// to an assumed dark terminal backdrop when dst has no explicit RGB background.
func (c Color) BlendOver(dst Color) Color {
	return c.BlendOverBackdrop(dst, assumedDarkBackdrop)
}

// BlendOverBackdrop performs Porter-Duff source-over compositing of c over dst, using
// backdrop when dst is [NoColor] or [DefaultColor].
func (c Color) BlendOverBackdrop(dst, backdrop Color) Color {
	if c.kind == colorNone {
		return dst
	}
	if c.kind != colorRGB || c.A == 255 {
		return c
	}
	if c.A == 0 {
		return dst
	}
	if dst.kind == colorNone || dst.kind == colorDefault {
		dst = backdrop
		if dst.kind == colorNone || dst.kind == colorDefault {
			dst = assumedDarkBackdrop
		}
	}
	dr, dg, db := dst.ResolveRGB()
	sa := uint32(c.A)
	if dst.kind != colorRGB || dst.A == 255 {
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

// Lerp linearly interpolates between c and other in sRGB by t in [0, 1].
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
	if c.kind != colorRGB {
		a1 = 255
	}
	a2 := other.A
	if other.kind != colorRGB {
		a2 = 255
	}
	return RGBA(
		uint8(math.Round(float64(r1)+float64(int(r2)-int(r1))*t)),
		uint8(math.Round(float64(g1)+float64(int(g2)-int(g1))*t)),
		uint8(math.Round(float64(b1)+float64(int(b2)-int(b1))*t)),
		uint8(math.Round(float64(a1)+float64(int(a2)-int(a1))*t)),
	)
}

// LerpOKLCH interpolates between c and other in perceptual OKLCH space along the shorter hue arc.
func (c Color) LerpOKLCH(other Color, t float64) Color {
	if t <= 0 {
		return c
	}
	if t >= 1 {
		return other
	}
	l1, c1, h1, a1 := c.ToOKLCH()
	l2, c2, h2, a2 := other.ToOKLCH()
	const achromaticEps = 1e-6
	switch {
	case c1 < achromaticEps && c2 < achromaticEps:
		h1, h2 = 0, 0
	case c1 < achromaticEps:
		h1 = h2
	case c2 < achromaticEps:
		h2 = h1
	}
	dh := h2 - h1
	if dh > 180 {
		dh -= 360
	} else if dh < -180 {
		dh += 360
	}
	return OKLCHA(
		l1+(l2-l1)*t,
		c1+(c2-c1)*t,
		h1+dh*t,
		a1+(a2-a1)*t,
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

// Lighten blends c toward white by t in [0, 1].
func (c Color) Lighten(t float64) Color {
	return c.Lerp(RGB(255, 255, 255), t)
}

// Darken blends c toward black by t in [0, 1].
func (c Color) Darken(t float64) Color {
	return c.Lerp(RGB(0, 0, 0), t)
}

// Luminance returns approximate sRGB perceptual luminance in [0, 1].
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

func (c Color) toANSI256() uint8 {
	if c.kind == colorANSI256 || c.kind == colorANSI16 {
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

func (c Color) toANSI16() uint8 {
	if c.kind == colorANSI16 {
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

// String formats c as a CSS-style hex literal, ANSI palette call, "default", or "none".
func (c Color) String() string {
	switch c.kind {
	case colorNone:
		return "none"
	case colorDefault:
		return "default"
	case colorRGB:
		if c.A < 255 {
			return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
		}
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	case colorANSI256:
		return fmt.Sprintf("ansi256(%d)", c.Index)
	case colorANSI16:
		return fmt.Sprintf("ansi16(%d)", c.Index)
	default:
		return "unknown"
	}
}

func oklchToLabAB(c, h float64) (oa, ob float64) {
	if c == 0 {
		return 0, 0
	}
	if math.IsNaN(h) || math.IsInf(h, 0) {
		h = 0
	}
	rad := h * (math.Pi / 180.0)
	return c * math.Cos(rad), c * math.Sin(rad)
}

func oklabToLinearSRGB(L, a, b float64) (lr, lg, lb float64) {
	l_ := L + 0.3963377774*a + 0.2158037573*b
	m_ := L - 0.1055613458*a - 0.0638541728*b
	s_ := L - 0.0894841775*a - 1.2914855480*b

	l := l_ * l_ * l_
	m := m_ * m_ * m_
	s := s_ * s_ * s_

	lr = +4.0767416621*l - 3.3077115913*m + 0.2309699292*s
	lg = -1.2684380046*l + 2.6097574011*m - 0.3413193965*s
	lb = -0.0041960863*l - 0.7034186147*m + 1.7076147010*s
	return lr, lg, lb
}

func linearSRGBToOKLab(r, g, b float64) (L, oa, ob float64) {
	l := 0.4122214708*r + 0.5363325363*g + 0.0514459929*b
	m := 0.2119034982*r + 0.6806995451*g + 0.1073969566*b
	s := 0.0883024619*r + 0.2817188376*g + 0.6299787005*b

	l_ := math.Cbrt(l)
	m_ := math.Cbrt(m)
	s_ := math.Cbrt(s)

	L = 0.2104542553*l_ + 0.7936177850*m_ - 0.0040720468*s_
	oa = 1.9779984951*l_ - 2.4285922050*m_ + 0.4505937099*s_
	ob = 0.0259040371*l_ + 0.7827717662*m_ - 0.8086757660*s_
	return L, oa, ob
}

func linearToSRGB(c float64) float64 {
	if c <= 0.0031308 {
		return 12.92 * c
	}
	return 1.055*math.Pow(c, 1.0/2.4) - 0.055
}

func srgbToLinear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func normHue(h float64) float64 {
	if math.IsNaN(h) || math.IsInf(h, 0) {
		return 0
	}
	h = math.Mod(h, 360.0)
	if h < 0 {
		h += 360.0
	}
	if math.Abs(h-360.0) < 1e-9 {
		h = 0
	}
	return h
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

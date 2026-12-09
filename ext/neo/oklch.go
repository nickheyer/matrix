package neo

import (
	"fmt"
	"math"

	"github.com/nickheyer/matrix/style"
)

// OKLCHColor represents a perceptual color in the OKLCH color space
// (lightness L in [0, 1], chroma C >= 0, hue H in degrees [0, 360), alpha A in [0, 1]).
type OKLCHColor struct {
	L float64
	C float64
	H float64
	A float64
}

// OKLCH constructs an opaque OKLCHColor with alpha 1.0.
func OKLCH(l, c, h float64) OKLCHColor {
	return OKLCHA(l, c, h, 1.0)
}

// OKLCHA constructs an OKLCHColor with explicit alpha in [0, 1].
func OKLCHA(l, c, h, a float64) OKLCHColor {
	return OKLCHColor{
		L: clamp01(l),
		C: max(0.0, c),
		H: normHue(h),
		A: clamp01(a),
	}
}

// WithLightness returns a copy of c with lightness replaced by l (clamped to [0, 1]).
func (c OKLCHColor) WithLightness(l float64) OKLCHColor {
	c.L = clamp01(l)
	return c
}

// DeltaL returns a copy of c with lightness shifted by dl (clamped to [0, 1]),
// mirroring CSS oklch(from ... calc(l + dl) c h).
func (c OKLCHColor) DeltaL(dl float64) OKLCHColor {
	c.L = clamp01(c.L + dl)
	return c
}

// WithChroma returns a copy of c with chroma replaced by ch (clamped >= 0).
func (c OKLCHColor) WithChroma(ch float64) OKLCHColor {
	c.C = max(0.0, ch)
	return c
}

// DeltaC returns a copy of c with chroma shifted by dc (clamped >= 0).
func (c OKLCHColor) DeltaC(dc float64) OKLCHColor {
	c.C = max(0.0, c.C+dc)
	return c
}

// WithHue returns a copy of c with hue replaced by h normalized to [0, 360).
func (c OKLCHColor) WithHue(h float64) OKLCHColor {
	c.H = normHue(h)
	return c
}

// DeltaH returns a copy of c with hue rotated by dh degrees.
func (c OKLCHColor) DeltaH(dh float64) OKLCHColor {
	c.H = normHue(c.H + dh)
	return c
}

// WithAlpha returns a copy of c with alpha replaced by a (clamped to [0, 1]).
func (c OKLCHColor) WithAlpha(a float64) OKLCHColor {
	c.A = clamp01(a)
	return c
}

// ToOKLab converts c from OKLCH cylindrical coordinates to OKLab (L, a, b).
func (c OKLCHColor) ToOKLab() (l, a, b float64) {
	a, b = c.labAB()
	return c.L, a, b
}

// labAB returns the OKLab a and b axes of c. A hue that is NaN or infinite counts as 0, as CSS
// treats a missing (none) hue, so an achromatic color stays the gray its lightness names.
func (c OKLCHColor) labAB() (a, b float64) {
	if c.C == 0 {
		return 0, 0
	}
	h := c.H
	if math.IsNaN(h) || math.IsInf(h, 0) {
		h = 0
	}
	rad := h * (math.Pi / 180.0)
	return c.C * math.Cos(rad), c.C * math.Sin(rad)
}

// FromOKLab constructs an OKLCHColor from OKLab (l, a, b) and alpha.
func FromOKLab(l, a, b, alpha float64) OKLCHColor {
	ch := math.Hypot(a, b)
	h := 0.0
	if ch > 1e-7 {
		h = normHue(math.Atan2(b, a) * (180.0 / math.Pi))
	}
	return OKLCHColor{
		L: clamp01(l),
		C: ch,
		H: h,
		A: clamp01(alpha),
	}
}

// ToLinearSRGBRaw converts c to unclamped linear sRGB channels using the CSS Color 4 OKLab matrix.
func (c OKLCHColor) ToLinearSRGBRaw() (r, g, b float64) {
	L, a, bk := c.ToOKLab()
	return oklabToLinearSRGB(L, a, bk)
}

// InGamut reports whether c maps cleanly inside the [0, 1] linear sRGB cube.
func (c OKLCHColor) InGamut() bool {
	r, g, b := c.ToLinearSRGBRaw()
	const eps = -1e-6
	const hi = 1.0 + 1e-6
	return r >= eps && r <= hi && g >= eps && g <= hi && b >= eps && b <= hi
}

// ToSRGB converts c to sRGB values in [0, 1] along with alpha in [0, 1].
// Out-of-gamut colors are clipped per channel in linear sRGB, which is exactly how
// browsers paint the reference tokens (e.g. oklch(0.85 0.302 264.2) -> #64bbff).
func (c OKLCHColor) ToSRGB() (r, g, b, a float64) {
	a = clamp01(c.A)
	L := clamp01(c.L)
	if L <= 0 {
		return 0, 0, 0, a
	}
	if L >= 1 {
		return 1, 1, 1, a
	}
	oa, ob := c.labAB()
	lr, lg, lb := oklabToLinearSRGB(L, oa, ob)
	return linearToSRGB(clamp01(lr)), linearToSRGB(clamp01(lg)), linearToSRGB(clamp01(lb)), a
}

// toSRGBRaw converts c to unclamped gamma-encoded sRGB (components may fall outside
// [0, 1]). CSS color-mix() and compositing operate on these extended values and only
// clip when the result is painted.
func (c OKLCHColor) toSRGBRaw() (r, g, b, a float64) {
	a = clamp01(c.A)
	oa, ob := c.labAB()
	lr, lg, lb := oklabToLinearSRGB(c.L, oa, ob)
	return linearToSRGBExt(lr), linearToSRGBExt(lg), linearToSRGBExt(lb), a
}

// fromSRGBRaw builds an OKLCHColor from unclamped gamma-encoded sRGB components.
func fromSRGBRaw(r, g, b, a float64) OKLCHColor {
	L, oa, ob := linearSRGBToOKLab(srgbToLinearExt(r), srgbToLinearExt(g), srgbToLinearExt(b))
	return FromOKLab(L, oa, ob, a)
}

// ToStyleColor converts c to a Matrix [style.Color] (out-of-gamut channels are clipped).
func (c OKLCHColor) ToStyleColor() style.Color {
	r, g, b, a := c.ToSRGB()
	ru := uint8(math.Round(r * 255.0))
	gu := uint8(math.Round(g * 255.0))
	bu := uint8(math.Round(b * 255.0))
	au := uint8(math.Round(a * 255.0))
	if au == 255 {
		return style.RGB(ru, gu, bu)
	}
	return style.RGBA(ru, gu, bu, au)
}

// FromSRGB converts normalized sRGB channels in [0, 1] and alpha in [0, 1] to OKLCHColor.
func FromSRGB(r, g, b, a float64) OKLCHColor {
	lr := srgbToLinear(clamp01(r))
	lg := srgbToLinear(clamp01(g))
	lb := srgbToLinear(clamp01(b))
	L, oa, ob := linearSRGBToOKLab(lr, lg, lb)
	return FromOKLab(L, oa, ob, a)
}

// FromStyleColor converts a Matrix [style.Color] into OKLCHColor.
func FromStyleColor(c style.Color) OKLCHColor {
	if !c.IsSet() {
		return Transparent
	}
	r, g, b := c.ResolveRGB()
	a := 1.0
	if c.Kind == style.ColorRGB {
		a = float64(c.A) / 255.0
	}
	return FromSRGB(float64(r)/255.0, float64(g)/255.0, float64(b)/255.0, a)
}

// MixSRGB interpolates from a to b in premultiplied sRGB by ratio in [0, 1],
// mirroring CSS color-mix(in srgb, a, b <ratio*100>%): out-of-gamut inputs are mixed
// unclamped and only clipped when the result is painted.
func MixSRGB(a, b OKLCHColor, ratio float64) OKLCHColor {
	t := clamp01(ratio)
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	ar, ag, ab, aa := a.toSRGBRaw()
	br, bg, bb, ba := b.toSRGBRaw()
	return mixRawSRGB(ar, ag, ab, aa, br, bg, bb, ba, t)
}

// mixRawSRGB is the body of [MixSRGB] for 0 < t < 1, on colors already converted with
// toSRGBRaw.
func mixRawSRGB(ar, ag, ab, aa, br, bg, bb, ba, t float64) OKLCHColor {
	w1 := 1.0 - t
	w2 := t
	outA := aa*w1 + ba*w2
	if outA <= 1e-7 {
		return Transparent
	}
	outR := (ar*aa*w1 + br*ba*w2) / outA
	outG := (ag*aa*w1 + bg*ba*w2) / outA
	outB := (ab*aa*w1 + bb*ba*w2) / outA
	return fromSRGBRaw(outR, outG, outB, outA)
}

// srgbMix is [MixSRGB] for one fixed pair of colors, both converted to sRGB once: loops
// that mix the same pair at many ratios pay only for the conversion of each result.
type srgbMix struct {
	a, b           OKLCHColor
	ar, ag, ab, aa float64
	br, bg, bb, ba float64
}

func newSRGBMix(a, b OKLCHColor) srgbMix {
	m := srgbMix{a: a, b: b}
	m.ar, m.ag, m.ab, m.aa = a.toSRGBRaw()
	m.br, m.bg, m.bb, m.ba = b.toSRGBRaw()
	return m
}

// at returns MixSRGB(a, b, ratio).
func (m *srgbMix) at(ratio float64) OKLCHColor {
	t := clamp01(ratio)
	if t <= 0 {
		return m.a
	}
	if t >= 1 {
		return m.b
	}
	return mixRawSRGB(m.ar, m.ag, m.ab, m.aa, m.br, m.bg, m.bb, m.ba, t)
}

// BlendOver performs Porter-Duff source-over compositing of c over dst in sRGB space.
func (c OKLCHColor) BlendOver(dst OKLCHColor) OKLCHColor {
	if c.A >= 1.0-1e-7 {
		return c
	}
	if c.A <= 1e-7 {
		return dst
	}
	// Browsers composite the premultiplied source clamped to [0, 1] per channel: negative
	// components of an out-of-gamut color drop to zero, while a component above 1 survives
	// as long as its premultiplied value fits (so oklch(0.5 0.302 264 / 0.5) over the page
	// keeps a stronger blue than its clipped opaque form would give).
	sr, sg, sb, sa := c.toSRGBRaw()
	dr, dg, db, da := dst.toSRGBRaw()
	inv := 1.0 - sa
	outA := sa + da*inv
	if outA <= 1e-7 {
		return Transparent
	}
	outR := (clamp01(sr*sa) + dr*da*inv) / outA
	outG := (clamp01(sg*sa) + dg*da*inv) / outA
	outB := (clamp01(sb*sa) + db*da*inv) / outA
	return fromSRGBRaw(outR, outG, outB, outA)
}

// String formats c in CSS OKLCH syntax.
func (c OKLCHColor) String() string {
	return fmt.Sprintf("oklch(%.4f %.4f %.2f / %.2f)", c.L, c.C, c.H, c.A)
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

// linearToSRGBExt / srgbToLinearExt are the sign-preserving extended-range sRGB transfer
// functions CSS Color 4 uses for components outside [0, 1].
func linearToSRGBExt(c float64) float64 {
	if c < 0 {
		return -linearToSRGBExt(-c)
	}
	if c <= 0.0031308 {
		return 12.92 * c
	}
	return 1.055*math.Pow(c, 1.0/2.4) - 0.055
}

func srgbToLinearExt(c float64) float64 {
	if c < 0 {
		return -srgbToLinearExt(-c)
	}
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

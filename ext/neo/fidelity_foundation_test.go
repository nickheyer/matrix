package neo

// Fidelity tests for the foundation (color, light, elevation, shadow, surface shading)
// against the reference design system as browsers render it. Reference numbers are the
// values Chromium resolves for the compiled reference theme (CSS px at 16px/rem).

import (
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// ---------------------------------------------------------------------------------------
// helpers

func fidelityKittyCaps(cw, ch int) term.Capabilities {
	return term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: cw, CellHeightPx: ch}
}

func fidelitySixelCaps(cw, ch int) term.Capabilities {
	return term.Capabilities{ColorProfile: style.ProfileTrueColor, Sixel: true, CellWidthPx: cw, CellHeightPx: ch}
}

func resetStripCaches() {
	surfaceStripCacheMu.Lock()
	surfaceStripCache.reset()
	variedStripCache.reset()
	surfaceStripCacheMu.Unlock()
}

func rgb8(c OKLCHColor) [3]int {
	r, g, b, _ := c.ToSRGB()
	return [3]int{int(srgbFloatToByte(r)), int(srgbFloatToByte(g)), int(srgbFloatToByte(b))}
}

// over8 is c composited over bg, as 8-bit sRGB.
func over8(c, bg OKLCHColor) [3]int { return rgb8(c.BlendOver(bg)) }

func near3(a, b [3]int, tol int) bool {
	for i := range a {
		if d := a[i] - b[i]; d > tol || d < -tol {
			return false
		}
	}
	return true
}

// fidelityRaster is a surface painted into a buffer and flattened to RGB pixels: cell
// backgrounds with every image placement composited over them (straight alpha).
type fidelityRaster struct {
	buf    *term.Buffer
	cw, ch int
	w, h   int
	pix    []uint8 // RGB
}

func (r *fidelityRaster) at(x, y int) [3]int {
	o := (y*r.w + x) * 3
	return [3]int{int(r.pix[o]), int(r.pix[o+1]), int(r.pix[o+2])}
}

func flattenBuffer(buf *term.Buffer) *fidelityRaster {
	cw, ch := buf.Caps.CellWidthPx, buf.Caps.CellHeightPx
	r := &fidelityRaster{buf: buf, cw: cw, ch: ch, w: buf.Width * cw, h: buf.Height * ch}
	r.pix = make([]uint8, r.w*r.h*3)
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			cr, cg, cb := buf.At(x, y).BG.ResolveRGB()
			for py := 0; py < ch; py++ {
				for px := 0; px < cw; px++ {
					o := ((y*ch+py)*r.w + x*cw + px) * 3
					r.pix[o], r.pix[o+1], r.pix[o+2] = cr, cg, cb
				}
			}
		}
	}
	for _, pl := range buf.Images {
		pb := pl.Pixels
		if pb == nil {
			continue
		}
		tw, th := pl.Rect.W*cw, pl.Rect.H*ch
		for py := 0; py < th; py++ {
			sy := py * pb.Height / th
			for px := 0; px < tw; px++ {
				sx := px * pb.Width / tw
				so := (sy*pb.Width + sx) * 4
				a := float64(pb.Pix[so+3]) / 255.0
				o := ((pl.Rect.Y*ch+py)*r.w + pl.Rect.X*cw + px) * 3
				for k := 0; k < 3; k++ {
					r.pix[o+k] = uint8(math.Round(float64(pb.Pix[so+k])*a + float64(r.pix[o+k])*(1-a)))
				}
			}
		}
	}
	return r
}

// paintFidelity paints cfg as a w x h cell surface with a one-cell margin of page color.
func paintFidelity(w, h int, cfg SurfaceVisual, pal Palette, src LightSource, caps term.Capabilities) (*term.Buffer, term.Rect) {
	buf := term.NewBuffer(w+2, h+2)
	buf.Caps = caps
	buf.Clear(pal.BG.ToStyleColor())
	rect := term.Rect{X: 1, Y: 1, W: w, H: h}
	cfg.RenderMode = RenderPixels
	PaintSurface(buf, rect, cfg, pal, src)
	return buf, rect
}

// fidelityBody mirrors PaintSurface's halo decision.
func fidelityBody(rect term.Rect, cfg SurfaceVisual) term.Rect {
	halo := 0
	minDim := 5
	if cfg.Borderless {
		minDim = 3
	}
	if cfg.Shadow && rect.W >= minDim && rect.H >= minDim {
		halo = 1
	}
	return term.Rect{X: rect.X + halo, Y: rect.Y + halo, W: rect.W - 2*halo, H: rect.H - 2*halo}
}

// rasterStrips rasterizes a surface's perimeter strips directly, in straight-alpha or
// baked (opaque over canvas) form, at Kitty geometry.
func rasterStrips(rect term.Rect, cfg SurfaceVisual, pal Palette, src LightSource, cw, ch int, alpha bool, canvas [3]float64) []*term.PixelBuffer {
	body := fidelityBody(rect, cfg)
	ml := resolveMorphLighting(cfg, surfaceBodyColor(cfg, body, &pal), &pal, src)
	if body.H == 1 {
		return []*term.PixelBuffer{
			buildMorphCap(rect, body, cfg, ml, &pal, nil, alpha, true, canvas, false, cw, ch, cw, ch),
			buildMorphCap(rect, body, cfg, ml, &pal, nil, alpha, true, canvas, true, cw, ch, cw, ch),
		}
	}
	halo := body.X - rect.X
	geom := computeMorphPixelGeometry(rect, body, cfg, cw, ch, term.GraphicsKitty)
	geom.alpha = alpha
	ct := newMorphColorTable(cfg, ml, &pal, &geom)
	sb := stripBuilder{
		rect: rect, geom: &geom, ct: &ct, fallback: pal.BG, uniform: true, uniformRGB: canvas,
		bufCW: cw, bufCH: ch, physCW: cw, physCH: ch, spanRows: halo + 1,
	}
	n := halo + 1
	return []*term.PixelBuffer{
		sb.build(term.Rect{X: rect.X, Y: rect.Y, W: rect.W, H: n}, true),
		sb.build(term.Rect{X: rect.X, Y: rect.Y + rect.H - n, W: rect.W, H: n}, true),
		sb.build(term.Rect{X: rect.X, Y: rect.Y + n, W: n, H: rect.H - 2*n}, false),
		sb.build(term.Rect{X: rect.X + rect.W - n, Y: rect.Y + n, W: n, H: rect.H - 2*n}, false),
	}
}

func canvasOf(c OKLCHColor) [3]float64 {
	v := rgb8(c)
	return [3]float64{float64(v[0]) / 255, float64(v[1]) / 255, float64(v[2]) / 255}
}

// ---------------------------------------------------------------------------------------
// color

// Out-of-gamut colors clip per sRGB channel, as Chromium and Firefox render them.
func TestFidelityGamutClipMatchesBrowsers(t *testing.T) {
	light, dark := DefaultLightPalette(), DefaultDarkPalette()
	cases := []struct {
		name string
		got  OKLCHColor
		want [3]int
	}{
		{"light primary", light.Primary, [3]int{1, 52, 255}},
		{"light secondary", light.Secondary, [3]int{141, 0, 233}},
		{"light error", light.Error, [3]int{222, 0, 0}},
		{"light warning", light.Warning, [3]int{238, 136, 0}},
		{"light success", light.Success, [3]int{0, 128, 0}},
		{"dark primary", dark.Primary, [3]int{100, 187, 255}},
		{"dark secondary", dark.Secondary, [3]int{251, 136, 255}},
		{"dark error", dark.Error, [3]int{255, 85, 87}},
		{"dark warning", dark.Warning, [3]int{255, 185, 59}},
		{"dark success", dark.Success, [3]int{105, 208, 98}},
	}
	for _, c := range cases {
		if got := rgb8(c.got); !near3(got, c.want, 1) {
			t.Errorf("%s: got %v, browsers render %v", c.name, got, c.want)
		}
	}
	// In-gamut colors are untouched and extremes stay exact.
	if rgb8(OKLCH(1, 0.3, 40)) != [3]int{255, 255, 255} || rgb8(OKLCH(0, 0.3, 40)) != [3]int{0, 0, 0} {
		t.Error("L=1 / L=0 must map to white / black")
	}
	r, g, b, a := OKLCH(0.5, 0.302, 264.206).toSRGBRaw()
	if b <= 1 || a != 1 {
		t.Errorf("raw components of the reference blue must stay unclamped, got %.3f %.3f %.3f", r, g, b)
	}
	if er, eg, eb, _ := OKLCH(0.5, 0.302, 26.206).toSRGBRaw(); er <= 0 || eg >= 0 || eb >= 0 {
		t.Errorf("raw components of the reference red must stay unclamped, got %.3f %.3f %.3f", er, eg, eb)
	}
	if back := fromSRGBRaw(r, g, b, a); math.Abs(back.L-0.5) > 1e-6 || math.Abs(back.C-0.302) > 1e-6 {
		t.Errorf("raw round trip lost the color: %+v", back)
	}
}

// Palette tokens as browsers resolve them, composited
// over the page color where the token is translucent.
func TestFidelityPaletteTokens(t *testing.T) {
	type tok struct {
		name string
		got  OKLCHColor
		want [3]int
	}
	light, dark := DefaultLightPalette(), DefaultDarkPalette()
	for _, mode := range []struct {
		pal  Palette
		toks []tok
	}{
		{light, []tok{
			{"BGTinted", light.BGTinted, [3]int{227, 228, 234}},
			{"BGTintedHover", light.BGTintedHover, [3]int{225, 226, 233}},
			{"BackdropFilled", light.BackdropFilled, [3]int{229, 230, 236}},
			{"BorderFocused", light.BorderFocused, [3]int{99, 125, 235}},
			{"BorderDisabled", light.BorderDisabled, [3]int{213, 214, 220}},
			{"GlassBG", light.GlassBG, [3]int{228, 229, 236}},
			{"GlassBGHover", light.GlassBGHover, [3]int{226, 227, 234}},
			{"GlassBGTinted", light.GlassBGTinted, [3]int{221, 222, 228}},
			{"GlassBorder", light.GlassBorder, [3]int{223, 224, 231}},
			{"GlassBorderFlat", light.GlassBorderFlat, [3]int{197, 198, 204}},
			{"Primary50", light.Primary50, [3]int{116, 142, 252}},
			{"Error50", light.Error50, [3]int{226, 115, 119}},
			{"FGHighlightBG", light.FGHighlightBG, [3]int{214, 214, 220}},
		}},
		{dark, []tok{
			{"BGTinted", dark.BGTinted, [3]int{44, 44, 44}},
			{"BGTintedHover", dark.BGTintedHover, [3]int{46, 46, 46}},
			{"BackdropFilled", dark.BackdropFilled, [3]int{42, 42, 42}},
			{"BorderFocused", dark.BorderFocused, [3]int{87, 122, 207}},
			{"BorderDisabled", dark.BorderDisabled, [3]int{58, 59, 59}},
			{"GlassBG", dark.GlassBG, [3]int{42, 42, 42}},
			{"GlassBGHover", dark.GlassBGHover, [3]int{44, 44, 44}},
			{"GlassBGTinted", dark.GlassBGTinted, [3]int{49, 49, 49}},
			{"GlassBorder", dark.GlassBorder, [3]int{52, 52, 52}},
			{"GlassBorderFlat", dark.GlassBorderFlat, [3]int{71, 71, 72}},
			{"Primary50", dark.Primary50, [3]int{70, 113, 219}},
			{"Error50", dark.Error50, [3]int{200, 62, 63}},
			{"FGHighlightBG", dark.FGHighlightBG, [3]int{83, 83, 84}},
		}},
	} {
		for _, k := range mode.toks {
			if got := over8(k.got, mode.pal.BG); !near3(got, k.want, 2) {
				t.Errorf("%s %s: got %v over the page, browsers render %v", mode.pal.Mode, k.name, got, k.want)
			}
		}
	}

	for _, pal := range []Palette{light, dark} {
		// Contract 4: --neo-border-color-disabled is the text color at 10%.
		if pal.BorderDisabled != pal.FG.WithAlpha(0.10) {
			t.Errorf("%s BorderDisabled = %+v, want FG at 10%%", pal.Mode, pal.BorderDisabled)
		}
		// The backdrop is a fog of the page color (the terminal cannot blur).
		fog := backdropFogLight
		if pal.Mode == ModeDark {
			fog = backdropFogDark
		}
		if pal.Backdrop != pal.BG.WithAlpha(fog) {
			t.Errorf("%s Backdrop = %+v, want page color at %.2f", pal.Mode, pal.Backdrop, fog)
		}
		if pal.FilledBorder != pal.ShadowLight {
			t.Errorf("%s FilledBorder must be the light shadow color", pal.Mode)
		}
		if pal.GlassBG.A != 0.01 || pal.GlassBGHover.A != 0.02 || pal.GlassBGTinted.A != 0.05 || pal.GlassBGTintedHover.A != 0.04 {
			t.Errorf("%s glass veil alphas = %.2f %.2f %.2f %.2f", pal.Mode, pal.GlassBG.A, pal.GlassBGHover.A, pal.GlassBGTinted.A, pal.GlassBGTintedHover.A)
		}
		if pal.Error75.A != 0.75 || pal.CloseHover != pal.Error.WithAlpha(0.75) || pal.CloseFocused.A != 0.5 || pal.Close != pal.Error {
			t.Errorf("%s close / error-75 tokens drifted", pal.Mode)
		}
		for name, c := range map[string]OKLCHColor{
			"FGActive": pal.FGActive, "FGHoverActive": pal.FGHoverActive, "FGSecondaryHover": pal.FGSecondaryHover,
			"FGSecondaryHighlight": pal.FGSecondaryHighlight, "FGHighlightStrong": pal.FGHighlightStrong,
			"GlassBorderFlatHighlight": pal.GlassBorderFlatHighlight, "CloseBGHover": pal.CloseBGHover, "CloseBGFocused": pal.CloseBGFocused,
			"ErrorHighlight": pal.ErrorHighlight, "SuccessHighlight": pal.SuccessHighlight,
		} {
			if c.A <= 0 {
				t.Errorf("%s %s is unset", pal.Mode, name)
			}
		}
	}
	// color-mix(in srgb, currentcolor, white 10%) for the light theme, black 10% for dark.
	if got, want := rgb8(light.FGActive), rgb8(MixSRGB(light.FG, White, 0.10)); got != want {
		t.Errorf("light FGActive = %v, want %v", got, want)
	}
	if got, want := rgb8(dark.FGActive), rgb8(MixSRGB(dark.FG, Black, 0.10)); got != want {
		t.Errorf("dark FGActive = %v, want %v", got, want)
	}
	if OpacityDisabled != 0.8 {
		t.Errorf("OpacityDisabled = %v", OpacityDisabled)
	}
	// The matrix selection color is the reference highlight token, resolved over the page.
	if got, want := light.ToMatrixTheme().SelectionBG, light.FGHighlightBG.BlendOver(light.BG).ToStyleColor(); got != want {
		t.Errorf("SelectionBG = %+v, want %+v", got, want)
	}
}

// Interior fills and text colors per state.
func TestFidelityInteriorAndTextColors(t *testing.T) {
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		// The hover fill applies to recessed surfaces only.
		if got := SurfaceInteriorBG(SurfaceVisual{Elevation: 2, Hovered: true}, pal); got != pal.BG {
			t.Errorf("%s: a hovered raised surface must keep the page material, got %+v", pal.Mode, got)
		}
		if got := SurfaceInteriorBG(SurfaceVisual{Elevation: -1, Hovered: true}, pal); got != pal.BGHover {
			t.Errorf("%s: a hovered inset surface takes BGHover, got %+v", pal.Mode, got)
		}
		// Tint: 2% of the surface's own text color, 3% under a recessed hover.
		if got, want := SurfaceInteriorBG(SurfaceVisual{Elevation: 2, Tinted: true}, pal), pal.BGTinted; rgb8(got) != rgb8(want) {
			t.Errorf("%s: tinted = %v, want %v", pal.Mode, rgb8(got), rgb8(want))
		}
		if got, want := SurfaceInteriorBG(SurfaceVisual{Elevation: -2, Tinted: true, Hovered: true}, pal), pal.BGTintedHover; rgb8(got) != rgb8(want) {
			t.Errorf("%s: tinted hover = %v, want %v", pal.Mode, rgb8(got), rgb8(want))
		}
		if got, want := SurfaceInteriorBG(SurfaceVisual{Elevation: 2, Tinted: true, Color: ColorPrimary}, pal), MixSRGB(pal.BG, pal.Primary, 0.02); rgb8(got) != rgb8(want) {
			t.Errorf("%s: tinted primary = %v, want %v", pal.Mode, rgb8(got), rgb8(want))
		}
		// Glass is a veil of the text color: 1%, hover 2%, tinted 5%, tinted hover 4%.
		for _, g := range []struct {
			vis SurfaceVisual
			a   float64
		}{
			{SurfaceVisual{Glass: true, Elevation: 2}, 0.01},
			{SurfaceVisual{Glass: true, Elevation: 2, Hovered: true}, 0.01},
			{SurfaceVisual{Glass: true, Elevation: -2, Hovered: true}, 0.02},
			{SurfaceVisual{Glass: true, Elevation: 2, Tinted: true}, 0.05},
			{SurfaceVisual{Glass: true, Elevation: -2, Tinted: true, Active: true}, 0.04},
		} {
			got := SurfaceInteriorBG(g.vis, pal)
			if got.A != g.a || got.WithAlpha(1) != pal.FG {
				t.Errorf("%s: glass %+v = %+v, want FG at %.2f", pal.Mode, g.vis, got, g.a)
			}
		}
		if got := SurfaceInteriorBG(SurfaceVisual{Glass: true, Tinted: true, Color: ColorError}, pal); got != pal.Error.WithAlpha(0.05) {
			t.Errorf("%s: tinted glass follows the role color, got %+v", pal.Mode, got)
		}
		// Opaque panels are the page color.
		if got := SurfaceInteriorBG(SurfaceVisual{Opaque: true, Elevation: 3}, pal); got != pal.BG {
			t.Errorf("%s: opaque = %+v", pal.Mode, got)
		}

		// Text: hover is +-0.075 L on role colors, pressed mixes 10% toward white / black.
		sign := 0.075
		toward := White
		if pal.Mode == ModeDark {
			sign, toward = -0.075, Black
		}
		if got, want := SurfaceTextColor(SurfaceVisual{Color: ColorPrimary, Hovered: true}, pal), pal.Primary.DeltaL(sign).ToStyleColor(); got != want {
			t.Errorf("%s: role hover text = %+v, want %+v", pal.Mode, got, want)
		}
		if got, want := SurfaceTextColor(SurfaceVisual{Color: ColorPrimary, Hovered: true, Active: true}, pal), MixSRGB(pal.Primary, toward, 0.10).ToStyleColor(); got != want {
			t.Errorf("%s: role pressed text = %+v, want %+v", pal.Mode, got, want)
		}
		if got := SurfaceTextColor(SurfaceVisual{Active: true, Hovered: true}, pal); got != pal.FGActive.ToStyleColor() {
			t.Errorf("%s: pressed text = %+v", pal.Mode, got)
		}
		if got := SurfaceTextColor(SurfaceVisual{Hovered: true}, pal); got != pal.FGHover.ToStyleColor() {
			t.Errorf("%s: hover text = %+v", pal.Mode, got)
		}
	}
}

// ---------------------------------------------------------------------------------------
// elevation tables and geometry

// The shadow list of each state.
func TestFidelityShadowTables(t *testing.T) {
	pal := DefaultLightPalette()
	const scale = 15.0 / 16.0
	wantRaised := [6][4]float64{{}, {1.28, 3.2, 1.28, 1.6}, {1.6, 4.8, 1.6, 3.2}, {4.8, 4.8, 3.2, 3.2}, {8, 9.6, 5.6, 6.4}, {11.2, 11.2, 8.8, 11.2}}
	eq := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	f3 := func(c OKLCHColor) [3]float64 {
		r, g, b, _ := c.ToSRGB()
		return [3]float64{r, g, b}
	}
	light, dark := f3(pal.ShadowLight), f3(pal.ShadowDark)
	for n := 1; n <= MaxElevation; n++ {
		s := resolveMorphShadows(n, false, false, false, true, &pal, scale, 8, 15)
		w := wantRaised[n]
		if !eq(s[1].off, w[0]*scale) || !eq(s[1].sigma, w[1]*scale/2) || !eq(s[0].off, w[2]*scale) || !eq(s[0].sigma, w[3]*scale/2) {
			t.Errorf("raised-%d geometry = dark %.3f/%.3f light %.3f/%.3f", n, s[1].off, s[1].sigma, s[0].off, s[0].sigma)
		}
		if [3]float64{s[0].r, s[0].g, s[0].b} != light || [3]float64{s[1].r, s[1].g, s[1].b} != dark || s[0].a != 1 || s[1].a != 1 {
			t.Errorf("raised-%d colors: slot 0 must be the light shadow, slot 1 the dark one", n)
		}
		if s[2].a != 0 || s[3].a != 0 {
			t.Errorf("raised-%d must have no inset layers", n)
		}
		// Pressed only matters below zero.
		if resolveMorphShadows(n, true, false, false, true, &pal, scale, 8, 15) != s {
			t.Errorf("raised-%d: Pressed must not change a positive elevation", n)
		}

		// Convex: inner pair only; the light takes the raised dark geometry and vice versa,
		// with the 0.1rem spread in the top-left list only.
		c := resolveMorphShadows(n, false, true, false, true, &pal, scale, 8, 15)
		if c[0].a != 0 || c[1].a != 0 {
			t.Errorf("convex-%d must have no outer shadow", n)
		}
		if !eq(c[3].off, w[0]*scale) || !eq(c[3].sigma, w[1]*scale/2) || !eq(c[2].off, w[2]*scale) || !eq(c[2].sigma, w[3]*scale/2) {
			t.Errorf("convex-%d geometry = light %.3f/%.3f dark %.3f/%.3f", n, c[3].off, c[3].sigma, c[2].off, c[2].sigma)
		}
		if [3]float64{c[3].r, c[3].g, c[3].b} != light || [3]float64{c[2].r, c[2].g, c[2].b} != dark {
			t.Errorf("convex-%d: the lit inner edge must be light, the far one dark", n)
		}
		if !eq(c[3].spread, 1.6*scale) || !eq(c[2].spread, 1.6*scale) {
			t.Errorf("convex-%d top-left spread = %.3f", n, c[3].spread)
		}
		if o := resolveMorphShadows(n, false, true, false, false, &pal, scale, 8, 15); o[3].spread != 0 || o[2].spread != 0 {
			t.Errorf("convex-%d: only the top-left list has a spread", n)
		}

		// Glass raised: two dark layers, the near one 0.02rem toward the light.
		g := resolveMorphShadows(n, false, false, true, true, &pal, scale, 8, 15)
		if !eq(g[0].off, 0.32*scale) || !eq(g[0].sigma, g[1].sigma) || g[0].a != pal.GlassShadowDark.A || g[1].a != pal.GlassShadowDark.A {
			t.Errorf("glass raised-%d = %+v %+v", n, g[0], g[1])
		}

		// Inset: carved pair only, dark on the lit inner edges, deeper levels darker.
		in := resolveMorphShadows(-n, false, false, false, true, &pal, scale, 8, 15)
		if in[0].a != 0 || in[1].a != 0 || in[2].a <= 0 || in[3].a <= 0 {
			t.Errorf("inset-%d layers = %+v", n, in)
		}
		if n > 1 {
			prev := resolveMorphShadows(-(n - 1), false, false, false, true, &pal, scale, 8, 15)
			if in[3].r >= prev[3].r || in[3].a < prev[3].a {
				t.Errorf("inset-%d must be deeper than inset-%d", n, n-1)
			}
		} else if [3]float64{in[3].r, in[3].g, in[3].b} != dark || [3]float64{in[2].r, in[2].g, in[2].b} != light {
			t.Error("inset-1 uses the reference shadow colors unchanged")
		}
		// Pressed below zero is raised-N plus inset-N.
		p := resolveMorphShadows(-n, true, false, false, true, &pal, scale, 8, 15)
		if p[0] != s[0] || p[1] != s[1] || p[2] != in[2] || p[3] != in[3] {
			t.Errorf("pressed-%d must be raised-%d plus inset-%d", n, n, n)
		}
	}
	if resolveMorphShadows(0, true, true, true, true, &pal, scale, 8, 15) != (morphShadows{}) {
		t.Error("elevation 0 has no shadows")
	}
	// Dark theme: deeper insets also brighten the far lip.
	dp := DefaultDarkPalette()
	d1 := resolveMorphShadows(-1, false, false, false, true, &dp, scale, 8, 15)
	d5 := resolveMorphShadows(-5, false, false, false, true, &dp, scale, 8, 15)
	if d5[2].r <= d1[2].r || d5[3].r >= d1[3].r {
		t.Error("dark inset-5 must have a brighter far lip and a darker lit lip than inset-1")
	}
}

// Radius presets at 1rem = one cell height, capped at half the box.
func TestFidelityRadiusScale(t *testing.T) {
	for _, c := range []struct {
		r    Radius
		want float64
	}{{RadiusNone, 1.5}, {RadiusSM, 6}, {RadiusNM, 8}, {RadiusLG, 16}, {RadiusPill, 32}} {
		if got := radiusPixels(c.r, 1000, 16); got != c.want {
			t.Errorf("%v at 16px cells = %v, want %v", c.r, got, c.want)
		}
		if got := radiusPixels(c.r, 1000, 24); got != c.want*1.5 {
			t.Errorf("%v at 24px cells = %v, want %v", c.r, got, c.want*1.5)
		}
	}
	if got := radiusPixels(RadiusPill, 20, 16); got != 9.8 {
		t.Errorf("pill radius must cap at 49%% of the short side, got %v", got)
	}
	// 3-row controls honor Rounded.
	rect := term.Rect{W: 12, H: 3}
	radius := func(r Radius) float64 {
		return computeMorphPixelGeometry(rect, rect, SurfaceVisual{Elevation: 3, Rounded: r}, 8, 15, term.GraphicsKitty).radius
	}
	if !(radius(RadiusNone) < radius(RadiusSM) && radius(RadiusSM) < radius(RadiusNM) && radius(RadiusNM) < radius(RadiusLG)) {
		t.Errorf("capsule radii must follow the scale: %v %v %v %v", radius(RadiusNone), radius(RadiusSM), radius(RadiusNM), radius(RadiusLG))
	}
	// Box edges sit on whole pixels so borders stay crisp.
	for _, cell := range [][2]int{{8, 15}, {9, 18}, {10, 20}, {7, 17}} {
		for _, r := range []term.Rect{{W: 12, H: 3}, {W: 20, H: 6}} {
			for _, shadow := range []bool{false, true} {
				cfg := SurfaceVisual{Elevation: 2, Shadow: shadow}
				g := computeMorphPixelGeometry(r, fidelityBody(r, cfg), cfg, cell[0], cell[1], term.GraphicsKitty)
				if g.padX != math.Round(g.padX) || g.padY != math.Round(g.padY) || g.borderW < 1 {
					t.Errorf("cell %v rect %v: pads %.2f %.2f border %.2f", cell, r, g.padX, g.padY, g.borderW)
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------------------
// strips: alpha, containment, caching

type fidelityCase struct {
	name string
	w, h int
	cfg  SurfaceVisual
}

func fidelityCases() []fidelityCase {
	cs := []fidelityCase{
		{"flat", 14, 3, SurfaceVisual{}},
		{"flat-hover-primary", 14, 3, SurfaceVisual{Hovered: true, Color: ColorPrimary}},
		{"focus", 14, 3, SurfaceVisual{Elevation: 2, Focused: true}},
		{"pressed", 14, 3, SurfaceVisual{Elevation: -2, Pressed: true}},
		{"convex", 20, 6, SurfaceVisual{Elevation: 4, Convex: true, Shadow: true}},
		{"glass-raised", 20, 6, SurfaceVisual{Elevation: 2, Glass: true, Shadow: true}},
		{"glass-flat", 14, 3, SurfaceVisual{Glass: true, Hovered: true}},
		{"glass-inset", 14, 3, SurfaceVisual{Elevation: -2, Glass: true}},
		{"glass-focus", 14, 3, SurfaceVisual{Elevation: 2, Glass: true, Focused: true}},
		{"tinted", 14, 3, SurfaceVisual{Elevation: 3, Tinted: true, Color: ColorPrimary}},
		{"filled", 14, 3, SurfaceVisual{Elevation: 3, Filled: true, Color: ColorPrimary}},
		{"opaque", 20, 6, SurfaceVisual{Elevation: 3, Opaque: true, Shadow: true}},
		{"skeleton", 14, 3, SurfaceVisual{Skeleton: true, PulsePhase: 0.2}},
		{"pulse", 20, 6, SurfaceVisual{Elevation: 3, Shadow: true, Wave: 0.3}},
		{"coalesce", 14, 3, SurfaceVisual{Elevation: 3, Wave: 0.6, WaveCoalesce: true}},
		{"borderless-raised", 14, 3, SurfaceVisual{Elevation: 2, Borderless: true}},
		{"cap-inset", 10, 1, SurfaceVisual{Elevation: -2, Borderless: true}},
		{"cap-filled", 10, 1, SurfaceVisual{Filled: true, Color: ColorError, Rounded: RadiusPill}},
		{"cap-glass", 10, 1, SurfaceVisual{Glass: true, Tinted: true}},
	}
	for n := 1; n <= MaxElevation; n++ {
		cs = append(cs,
			fidelityCase{fmt.Sprintf("raised-%d-halo", n), 20, 6, SurfaceVisual{Elevation: n, Shadow: true}},
			fidelityCase{fmt.Sprintf("raised-%d", n), 20, 5, SurfaceVisual{Elevation: n}},
			fidelityCase{fmt.Sprintf("raised-%d-capsule", n), 14, 3, SurfaceVisual{Elevation: n}},
			fidelityCase{fmt.Sprintf("inset-%d", n), 20, 5, SurfaceVisual{Elevation: -n}},
		)
	}
	return cs
}

// Straight-alpha (Kitty) strips composited over a canvas must equal the baked (Sixel)
// strips rasterized over that canvas, within 1/255 per channel.
func TestFidelityAlphaStripsMatchBaked(t *testing.T) {
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		canvases := [][3]float64{canvasOf(pal.BG), {0.8, 0.2, 0.1}, {0.05, 0.3, 0.9}}
		for _, src := range []LightSource{SourceTopLeft, SourceTopRight, SourceBottomRight, SourceBottomLeft} {
			for _, c := range fidelityCases() {
				rect := term.Rect{X: 1, Y: 1, W: c.w, H: c.h}
				// One exception: the dark focus color is brighter than sRGB white allows at its
				// alpha (color(srgb 0.51 0.77 1.42 / 0.52)). Over an opaque body that is exact;
				// on glass the line pixel has to take extra alpha to carry it, which hides a
				// little more of what is behind that 1px line (up to 9/255 over the dark page).
				tol, cvs := 1.0, canvases
				if c.cfg.Glass && c.cfg.Focused && pal.Mode == ModeDark {
					tol, cvs = 9, canvases[:1]
				}
				alpha := rasterStrips(rect, c.cfg, pal, src, 8, 15, true, [3]float64{})
				for _, canvas := range cvs {
					baked := rasterStrips(rect, c.cfg, pal, src, 8, 15, false, canvas)
					for i := range alpha {
						a, b := alpha[i], baked[i]
						if a == nil || b == nil {
							if a != b {
								t.Fatalf("%s %s %s strip %d: nil mismatch", pal.Mode, src, c.name, i)
							}
							continue
						}
						for o := 0; o < len(a.Pix); o += 4 {
							if b.Pix[o+3] != 255 {
								t.Fatalf("%s %s: baked strips must be opaque", pal.Mode, c.name)
							}
							al := float64(a.Pix[o+3]) / 255
							for k := 0; k < 3; k++ {
								comp := math.Round(float64(a.Pix[o+k])*al + canvas[k]*255*(1-al))
								if d := comp - float64(b.Pix[o+k]); d > tol || d < -tol {
									t.Fatalf("%s %s %s strip %d px %d ch %d: alpha composite %v vs baked %d over %v",
										pal.Mode, src, c.name, i, o/4, k, comp, b.Pix[o+k], canvas)
								}
							}
						}
					}
				}
			}
		}
	}
}

// The outer shadow (and pulse wave) stays inside the cells the surface owns and tapers to
// zero at the strip edge: the outermost pixels of every strip add nothing.
func TestFidelityShadowTapersToZeroAtStripEdge(t *testing.T) {
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		for _, src := range []LightSource{SourceTopLeft, SourceBottomRight} {
			for _, c := range fidelityCases() {
				if c.h == 1 {
					continue
				}
				buf, rect := paintFidelity(c.w, c.h, c.cfg, pal, src, fidelityKittyCaps(8, 15))
				if len(buf.Images) == 0 {
					t.Fatalf("%s: no strips", c.name)
				}
				x0, y0 := rect.X*8, rect.Y*15
				x1, y1 := (rect.X+rect.W)*8-1, (rect.Y+rect.H)*15-1
				for _, pl := range buf.Images {
					pb := pl.Pixels
					for py := 0; py < pb.Height; py++ {
						for px := 0; px < pb.Width; px++ {
							gx, gy := pl.Rect.X*8+px, pl.Rect.Y*15+py
							if gx != x0 && gx != x1 && gy != y0 && gy != y1 {
								continue
							}
							if a := pb.Pix[(py*pb.Width+px)*4+3]; a > 1 {
								t.Fatalf("%s %s %s: alpha %d at the surface edge (%d,%d)", pal.Mode, src, c.name, a, gx-x0, gy-y0)
							}
						}
					}
				}
			}
		}
	}
}

// Whatever is behind a raised surface's halo stays visible: the strips are independent of
// the background, the cells they cover are left alone, and both colors of a two-color
// backdrop show through the shadow.
func TestFidelityHaloIsSeeThrough(t *testing.T) {
	pal := DefaultLightPalette()
	left, right := style.RGB(200, 40, 40), style.RGB(40, 60, 200)
	paint := func() *term.Buffer {
		buf := term.NewBuffer(24, 9)
		buf.Caps = fidelityKittyCaps(8, 15)
		for y := 0; y < buf.Height; y++ {
			for x := 0; x < buf.Width; x++ {
				bg := left
				if x >= 12 {
					bg = right
				}
				buf.SetCell(x, y, term.Cell{Rune: 'x', Width: 1, FG: style.RGB(255, 255, 255), BG: bg})
			}
		}
		PaintSurface(buf, term.Rect{X: 2, Y: 1, W: 20, H: 7}, SurfaceVisual{Elevation: 4, Shadow: true, Opaque: true, RenderMode: RenderPixels}, pal, SourceTopLeft)
		return buf
	}
	buf := paint()
	if len(buf.Images) != 4 {
		t.Fatalf("expected 4 strips, got %d", len(buf.Images))
	}
	// Halo and ring cells keep their content; only the cells left to text are filled.
	for y := 1; y < 8; y++ {
		for x := 2; x < 22; x++ {
			c := buf.At(x, y)
			interior := x >= 4 && x < 20 && y >= 3 && y < 6
			want := left
			if x >= 12 {
				want = right
			}
			if interior {
				if c.BG != pal.BG.ToStyleColor() || c.Rune != ' ' {
					t.Fatalf("interior cell (%d,%d) = %+v, want the page-colored fill", x, y, c)
				}
			} else if c.BG != want {
				t.Fatalf("strip-covered cell (%d,%d) = %+v, want its background untouched", x, y, c)
			}
		}
	}
	// Through the halo both backdrop colors remain: the shadow only darkens them.
	r := flattenBuffer(buf)
	l, rr := r.at(6*8+4, 6*15+11), r.at(18*8+4, 6*15+11) // just below the box, cast side
	if !(l[0] > l[2]+20 && rr[2] > rr[0]+20) {
		t.Fatalf("halo must show red on the left and blue on the right, got %v and %v", l, rr)
	}
	// ...and the shadow is there: the light theme's pale shadow color lifts both.
	if !(l[1] > 80 && rr[1] > 80) {
		t.Fatalf("the cast shadow must tint the backdrop, got %v and %v", l, rr)
	}
	// Inside the box the body is opaque.
	if got := r.at(12*8, 2*15+12); !near3(got, rgb8(pal.BG), 1) {
		t.Fatalf("box interior over the ring cells = %v, want the page color %v", got, rgb8(pal.BG))
	}
	// One raster serves every background.
	plain := term.NewBuffer(24, 9)
	plain.Caps = fidelityKittyCaps(8, 15)
	plain.Clear(pal.BG.ToStyleColor())
	PaintSurface(plain, term.Rect{X: 2, Y: 1, W: 20, H: 7}, SurfaceVisual{Elevation: 4, Shadow: true, Opaque: true, RenderMode: RenderPixels}, pal, SourceTopLeft)
	for i := range buf.Images {
		if buf.Images[i].Pixels != plain.Images[i].Pixels || buf.Images[i].Hash != plain.Images[i].Hash {
			t.Fatalf("strip %d was rasterized again for a different background", i)
		}
	}
}

// Strips are cached: identical inputs give byte-identical pixels, and every shading input
// is part of the key.
func TestFidelityStripCacheKeyCoversEveryInput(t *testing.T) {
	pal := DefaultLightPalette()
	caps := fidelityKittyCaps(8, 15)
	strips := func(cfg SurfaceVisual) []term.ImagePlacement {
		buf, _ := paintFidelity(16, 5, cfg, pal, SourceTopLeft, caps)
		return buf.Images
	}
	base := SurfaceVisual{Elevation: 3, Shadow: true}

	resetStripCaches()
	first := strips(base)
	again := strips(base)
	for i := range first {
		if first[i].Pixels != again[i].Pixels || first[i].Hash != again[i].Hash {
			t.Fatalf("strip %d: a repeated paint must reuse the cached raster", i)
		}
	}
	saved := make([][]uint8, len(first))
	for i := range first {
		saved[i] = append([]uint8(nil), first[i].Pixels.Pix...)
	}
	resetStripCaches()
	fresh := strips(base)
	for i := range fresh {
		if fresh[i].Pixels == first[i].Pixels {
			t.Fatalf("strip %d: cache was not cleared", i)
		}
		if string(fresh[i].Pixels.Pix) != string(saved[i]) || fresh[i].Hash != first[i].Hash {
			t.Fatalf("strip %d: identical inputs must produce byte-identical pixels", i)
		}
	}

	differs := func(name string, a, b SurfaceVisual) {
		t.Helper()
		x, y := strips(a), strips(b)
		same := len(x) == len(y)
		for i := 0; same && i < len(x); i++ {
			same = string(x[i].Pixels.Pix) == string(y[i].Pixels.Pix)
		}
		if same {
			t.Errorf("%s: the two visuals share strips", name)
		}
	}
	wave := base
	wave.Wave = 0.3
	differs("Wave", base, wave)
	coal := wave
	coal.WaveCoalesce = true
	differs("WaveCoalesce", wave, coal)
	wave2 := wave
	wave2.Wave = 0.5
	differs("Wave phase", wave, wave2)
	rest := SurfaceVisual{Elevation: 2, Shadow: true, Wave: 0.3, waveElev: 3}
	rest2 := rest
	rest2.waveElev = 5
	differs("waveElev", rest, rest2)
	opaque := base
	opaque.Opaque = true
	differs("Opaque", base, opaque)
	from := SurfaceVisual{Elevation: 1, Shadow: true}
	tw := base
	tw.tweenFrom, tw.tweenT = &from, 0.5
	differs("tween", base, tw)
	tw2 := tw
	tw2.tweenT = 2.0 / 3.0
	differs("tween progress", tw, tw2)
	from2 := SurfaceVisual{Elevation: 5, Shadow: true}
	tw3 := tw
	tw3.tweenFrom = &from2
	differs("tween origin", tw, tw3)
	sk := SurfaceVisual{Skeleton: true, Shadow: true}
	sk2 := sk
	sk2.PulsePhase = 0.4
	differs("PulsePhase", sk, sk2)

	// Phases are quantized so repeated cycles land on the same rasters.
	q1, q2 := wave, wave
	q1.Wave, q2.Wave = 0.3, 0.3004
	a, b := strips(q1), strips(q2)
	for i := range a {
		if a[i].Pixels != b[i].Pixels {
			t.Fatalf("strip %d: phases within one quantum must share a raster", i)
		}
	}
	if quantizeWave(0) != 0 || quantizeWave(1) != 1 || quantizeWave(1.25) != 0.25 || quantizeWave(0.0001) != 1 {
		t.Errorf("quantizeWave: %v %v %v %v", quantizeWave(0), quantizeWave(1), quantizeWave(1.25), quantizeWave(0.0001))
	}
}

// Sixel has no alpha: strips are composited over the background cells they cover and
// cached by a hash of exactly those cells, in a bounded cache.
func TestFidelityVariedBackgroundStripCache(t *testing.T) {
	pal := DefaultLightPalette()
	rect := term.Rect{X: 2, Y: 1, W: 12, H: 6}
	cfg := SurfaceVisual{Elevation: 3, Shadow: true, RenderMode: RenderPixels}
	paintAt := func(rect term.Rect, cfg SurfaceVisual, mut func(buf *term.Buffer)) *term.Buffer {
		buf := term.NewBuffer(16, 8)
		buf.Caps = fidelitySixelCaps(9, 18)
		for y := 0; y < buf.Height; y++ {
			for x := 0; x < buf.Width; x++ {
				buf.SetCell(x, y, term.Cell{Rune: ' ', Width: 1, BG: style.RGB(uint8(40+x*8), uint8(60+y*10), 120)})
			}
		}
		if mut != nil {
			mut(buf)
		}
		PaintSurface(buf, rect, cfg, pal, SourceTopLeft)
		return buf
	}
	paint := func(mut func(buf *term.Buffer)) *term.Buffer { return paintAt(rect, cfg, mut) }
	entries := func() (int, int) {
		surfaceStripCacheMu.RLock()
		defer surfaceStripCacheMu.RUnlock()
		return len(variedStripCache.m), variedStripCache.bytes
	}

	resetStripCaches()
	b1 := paint(nil)
	if len(b1.Images) != 4 {
		t.Fatalf("expected 4 Sixel strips, got %d", len(b1.Images))
	}
	if n, bytes := entries(); n != 1 || bytes <= 0 {
		t.Fatalf("first paint over a varied backdrop must add one entry, have %d (%d bytes)", n, bytes)
	}
	b2 := paint(nil)
	if n, _ := entries(); n != 1 {
		t.Fatalf("a repeated paint must hit the cache, have %d entries", n)
	}
	for i := range b1.Images {
		if b1.Images[i].Hash != b2.Images[i].Hash || string(b1.Images[i].Pixels.Pix) != string(b2.Images[i].Pixels.Pix) {
			t.Fatalf("strip %d: cached paint differs from the first one", i)
		}
	}
	// A cell the strips do not read is not part of the key...
	paint(func(buf *term.Buffer) {
		buf.SetCell(8, 4, term.Cell{Rune: ' ', Width: 1, BG: style.RGB(1, 2, 3)})
	})
	if n, _ := entries(); n != 1 {
		t.Fatalf("an interior cell must not change the key, have %d entries", n)
	}
	// ...and each one they do read is.
	for i, p := range [][2]int{{2, 1}, {13, 1}, {7, 2}, {2, 4}, {3, 4}, {12, 3}, {13, 6}, {9, 5}} {
		b := paint(func(buf *term.Buffer) {
			buf.SetCell(p[0], p[1], term.Cell{Rune: ' ', Width: 1, BG: style.RGB(250, 250, 0)})
		})
		if n, _ := entries(); n != 2+i {
			t.Fatalf("perimeter cell %v must change the key: have %d entries, want %d", p, n, 2+i)
		}
		same := true
		for k := range b.Images {
			same = same && b.Images[k].Hash == b1.Images[k].Hash
		}
		if same {
			t.Fatalf("perimeter cell %v changed but the strips did not", p)
		}
	}
	// The hash covers the cap cells of a 1-row surface too.
	capSnap := func(l, mid, r style.Color) *bgSnapshot {
		s := &bgSnapshot{}
		s.addInline(0, 0, l)
		s.addInline(2, 0, mid)
		s.addInline(5, 0, r)
		return s
	}
	h1 := hashPerimeterBG(term.Rect{W: 6, H: 1}, term.Rect{W: 6, H: 1}, capSnap(style.RGB(1, 1, 1), style.NoColor, style.RGB(2, 2, 2)), pal.BG)
	h2 := hashPerimeterBG(term.Rect{W: 6, H: 1}, term.Rect{W: 6, H: 1}, capSnap(style.RGB(1, 1, 1), style.NoColor, style.RGB(3, 2, 2)), pal.BG)
	h3 := hashPerimeterBG(term.Rect{W: 6, H: 1}, term.Rect{W: 6, H: 1}, capSnap(style.RGB(1, 1, 1), style.RGB(9, 9, 9), style.RGB(2, 2, 2)), pal.BG)
	if h1 == h2 || h1 != h3 {
		t.Fatal("1-row hash must cover exactly the two cap cells")
	}

	// Bounded by entry count and by bytes. Each backdrop here is a new entry; the smallest
	// surface with strips keeps the churn cheap.
	resetStripCaches()
	small3 := term.Rect{X: 2, Y: 1, W: 3, H: 3}
	for i := 0; i < maxVariedStripCacheEntries*3; i++ {
		b := paintAt(small3, SurfaceVisual{Elevation: 3, RenderMode: RenderPixels}, func(buf *term.Buffer) {
			buf.SetCell(2, 1, term.Cell{Rune: ' ', Width: 1, BG: style.RGB(uint8(i), uint8(i>>8), 7)})
		})
		if len(b.Images) != 4 {
			t.Fatalf("expected 4 Sixel strips on the 3x3 surface, got %d", len(b.Images))
		}
		if n, bytes := entries(); n > maxVariedStripCacheEntries || bytes > maxVariedStripCacheBytes || bytes <= 0 {
			t.Fatalf("after %d backdrops the cache holds %d entries, %d bytes", i+1, n, bytes)
		}
	}
	big := surfaceStripSet{strips: [4]cachedPixelStrip{{pb: term.NewPixelBuffer(2048, 2048)}}}
	before, _ := entries()
	putCachedSurfaceStrips(surfaceStripCacheKey{rectW: 999}, big)
	if after, _ := entries(); after != before {
		t.Fatal("a raster larger than a quarter of the byte budget must not be cached")
	}
	if _, ok := getCachedSurfaceStrips(surfaceStripCacheKey{rectW: 999}); ok {
		t.Fatal("the oversized raster was cached")
	}
	resetStripCaches()
	key := surfaceStripCacheKey{rectW: 998}
	small := surfaceStripSet{strips: [4]cachedPixelStrip{{pb: term.NewPixelBuffer(4, 4)}}}
	_, b0 := entries()
	putCachedSurfaceStrips(key, small)
	putCachedSurfaceStrips(key, small)
	if _, b1 := entries(); b1-b0 != small.byteSize() {
		t.Fatalf("replacing an entry must not double-count its bytes: %d", b1-b0)
	}
	// The main cache is bounded the same way.
	for i := 0; i < maxSurfaceStripCacheEntries+8; i++ {
		putCachedSurfaceStrips(surfaceStripCacheKey{rectW: 5000 + i, uniform: true}, small)
	}
	mid := surfaceStripSet{strips: [4]cachedPixelStrip{{pb: term.NewPixelBuffer(1024, 1024)}}}
	for i := 0; i < 40; i++ {
		putCachedSurfaceStrips(surfaceStripCacheKey{rectW: 9000 + i, uniform: true}, mid)
	}
	surfaceStripCacheMu.RLock()
	n, bytes := len(surfaceStripCache.m), surfaceStripCache.bytes
	surfaceStripCacheMu.RUnlock()
	if n > maxSurfaceStripCacheEntries || bytes > maxSurfaceStripCacheBytes || bytes <= 0 {
		t.Fatalf("main cache grew to %d entries, %d bytes", n, bytes)
	}
	resetStripCaches()
}

// ---------------------------------------------------------------------------------------
// individual looks

// Flat borders and the focus outline are a 1px line at full token strength.
func TestFidelityBorderAndFocusLine(t *testing.T) {
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		edge := func(cfg SurfaceVisual) (line, inside, outside [3]int) {
			buf, rect := paintFidelity(20, 5, cfg, pal, SourceTopLeft, fidelityKittyCaps(8, 15))
			r := flattenBuffer(buf)
			g := computeMorphPixelGeometry(rect, rect, cfg, 8, 15, term.GraphicsKitty)
			x := rect.X*8 + 80
			y := rect.Y*15 + int(g.padY)
			return r.at(x, y), r.at(x, y+1), r.at(x, y-1)
		}
		check := func(name string, cfg SurfaceVisual, want OKLCHColor) {
			t.Helper()
			line, inside, outside := edge(cfg)
			if w := over8(want, pal.BG); !near3(line, w, 1) {
				t.Errorf("%s %s: border line = %v, want %v", pal.Mode, name, line, w)
			}
			bg := rgb8(pal.BG)
			if !near3(inside, bg, 1) {
				t.Errorf("%s %s: the line must be exactly 1px, got %v inside it", pal.Mode, name, inside)
			}
			if cfg.Elevation == 0 && !near3(outside, bg, 1) {
				t.Errorf("%s %s: the line must be exactly 1px, got %v outside it", pal.Mode, name, outside)
			}
		}
		check("flat", SurfaceVisual{}, pal.FG.WithAlpha(pal.Border.A))
		check("flat hover", SurfaceVisual{Hovered: true}, pal.FG.WithAlpha(pal.BorderHighlight.A))
		check("flat role", SurfaceVisual{Color: ColorPrimary}, pal.Primary.WithAlpha(pal.Border.A))
		check("focus", SurfaceVisual{Elevation: 2, Focused: true}, pal.BorderFocused)
		check("focus borderless", SurfaceVisual{Elevation: 2, Focused: true, Borderless: true}, pal.BorderFocused)

		// Raised / inset surfaces have no line; borderless flat surfaces draw nothing at all.
		line, inside, _ := edge(SurfaceVisual{Elevation: 3})
		if line != inside {
			t.Errorf("%s: a raised surface must not draw a border line (%v vs %v)", pal.Mode, line, inside)
		}
		if buf, _ := paintFidelity(20, 5, SurfaceVisual{Borderless: true}, pal, SourceTopLeft, fidelityKittyCaps(8, 15)); len(buf.Images) != 0 {
			t.Errorf("%s: a flat borderless surface must draw nothing", pal.Mode)
		}

		// Glass and opaque panels carry the hairline on the two lit sides only.
		for _, c := range []struct {
			cfg  SurfaceVisual
			want OKLCHColor
		}{
			{SurfaceVisual{Elevation: 2, Glass: true}, pal.GlassBorder},
			{SurfaceVisual{Elevation: 3, Opaque: true}, pal.FilledBorder},
		} {
			for _, src := range []LightSource{SourceTopLeft, SourceBottomRight} {
				rect := term.Rect{X: 1, Y: 1, W: 20, H: 5}
				g := computeMorphPixelGeometry(rect, rect, c.cfg, 8, 15, term.GraphicsKitty)
				ml := resolveMorphLighting(c.cfg, SurfaceInteriorBG(c.cfg, pal), &pal, src)
				ct := newMorphColorTable(c.cfg, ml, &pal, &g)
				if ct.rimMode != rimLit || math.Abs(ct.rimA-c.want.A) > 1e-9 {
					t.Fatalf("%s %+v: rim mode %d alpha %.3f", pal.Mode, c.cfg, ct.rimMode, ct.rimA)
				}
				top := litSideWeight(0, -1, ct.lx, ct.ly)
				bottom := litSideWeight(0, 1, ct.lx, ct.ly)
				leftW := litSideWeight(-1, 0, ct.lx, ct.ly)
				rightW := litSideWeight(1, 0, ct.lx, ct.ly)
				if src == SourceTopLeft && (top != 1 || leftW != 1 || bottom != 0 || rightW != 0) {
					t.Errorf("top-left light: lit sides = T%v L%v B%v R%v", top, leftW, bottom, rightW)
				}
				if src == SourceBottomRight && (top != 0 || leftW != 0 || bottom != 1 || rightW != 1) {
					t.Errorf("bottom-right light: lit sides = T%v L%v B%v R%v", top, leftW, bottom, rightW)
				}
			}
		}
		if w := litSideWeight(-0.7071, -0.7071, -0.7071, -0.7071); w != 1 {
			t.Errorf("lit corner weight = %v", w)
		}
		if w := litSideWeight(0.7071, -0.7071, -0.7071, -0.7071); w <= 0 || w >= 1 {
			t.Errorf("the hairline must end with a short blend at the far corner, got %v", w)
		}
	}
}

// Convex is an inner bevel only, bright on the lit inner edge.
func TestFidelityConvexIsInnerOnly(t *testing.T) {
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		cfg := SurfaceVisual{Elevation: 4, Convex: true, Shadow: true}
		buf, rect := paintFidelity(20, 7, cfg, pal, SourceTopLeft, fidelityKittyCaps(8, 15))
		body := fidelityBody(rect, cfg)
		g := computeMorphPixelGeometry(rect, body, cfg, 8, 15, term.GraphicsKitty)
		// Nothing is drawn outside the box.
		for _, pl := range buf.Images {
			pb := pl.Pixels
			for py := 0; py < pb.Height; py++ {
				for px := 0; px < pb.Width; px++ {
					x := float64((pl.Rect.X-rect.X)*8+px) + 0.5
					y := float64((pl.Rect.Y-rect.Y)*15+py) + 0.5
					if sdRoundedBox(x, y, g.cx, g.cy, g.hx, g.hy, g.radius) > 1 && pb.Pix[(py*pb.Width+px)*4+3] != 0 {
						t.Fatalf("%s: convex drew outside its box at (%v,%v)", pal.Mode, x, y)
					}
				}
			}
		}
		r := flattenBuffer(buf)
		bg := rgb8(pal.BG)
		x := rect.X*8 + 80
		lit := r.at(x, rect.Y*15+int(g.padY)+1)
		far := r.at(x, (rect.Y+rect.H)*15-int(g.padY)-2)
		seam := r.at(x, rect.Y*15+2*15-1)
		if !(lit[0] > bg[0]+4 && far[0] < bg[0]-4) {
			t.Errorf("%s: convex lips = lit %v far %v around page %v", pal.Mode, lit, far, bg)
		}
		if !near3(seam, bg, 1) {
			t.Errorf("%s: the bevel must fade out before the text cells, got %v at the seam", pal.Mode, seam)
		}
	}
}

// The skeleton is a rounded slab inside the surface box, pulsing on the
// reference curve.
func TestFidelitySkeleton(t *testing.T) {
	for _, c := range []struct{ phase, want float64 }{
		{0, 1}, {0.2, 0.75}, {0.4, 0.5}, {0.6, 0.75}, {0.8, 1}, {0.9, 1}, {1, 1}, {1.4, 0.5}, {-0.6, 0.5},
	} {
		if got := skeletonPulseOpacity(c.phase); math.Abs(got-c.want) > 1e-6 {
			t.Errorf("skeleton opacity at %.2f = %.4f, want %.2f", c.phase, got, c.want)
		}
	}
	// cubic-bezier(0.4, 0, 0.6, 1): slow start, slow end.
	if e := cubicBezierEase(0.25, 0.4, 0, 0.6, 1); e >= 0.25 || e <= 0 {
		t.Errorf("ease at 0.25 = %v", e)
	}
	if cubicBezierEase(-1, 0.4, 0, 0.6, 1) != 0 || cubicBezierEase(2, 0.4, 0, 0.6, 1) != 1 {
		t.Error("easing must clamp outside [0, 1]")
	}

	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		rest := SurfaceInteriorBG(SurfaceVisual{Skeleton: true}, pal)
		dim := SurfaceInteriorBG(SurfaceVisual{Skeleton: true, PulsePhase: 0.4}, pal)
		if want := pal.Skeleton.BlendOver(pal.BG); rgb8(rest) != rgb8(want) {
			t.Errorf("%s: resting slab = %v, want %v", pal.Mode, rgb8(rest), rgb8(want))
		}
		if want := pal.Skeleton.WithAlpha(pal.Skeleton.A * 0.5).BlendOver(pal.BG); rgb8(dim) != rgb8(want) {
			t.Errorf("%s: slab at the pulse minimum = %v, want %v", pal.Mode, rgb8(dim), rgb8(want))
		}
		if g := SurfaceInteriorBG(SurfaceVisual{Skeleton: true, Glass: true}, pal); rgb8(g) != rgb8(pal.GlassSkeleton.BlendOver(pal.BG)) {
			t.Errorf("%s: glass slab = %v", pal.Mode, rgb8(g))
		}
		// Children are hidden: text takes the slab color.
		if got := SurfaceTextColor(SurfaceVisual{Skeleton: true, PulsePhase: 0.4}, pal); got != dim.ToStyleColor() {
			t.Errorf("%s: skeleton text = %+v, want the slab color", pal.Mode, got)
		}

		for _, size := range [][2]int{{14, 3}, {20, 6}} {
			cfg := SurfaceVisual{Skeleton: true, Elevation: 3, Focused: true}
			buf, rect := paintFidelity(size[0], size[1], cfg, pal, SourceTopLeft, fidelityKittyCaps(8, 15))
			if len(buf.Images) != 4 {
				t.Fatalf("%s %v: skeleton must draw its rounded box, got %d strips", pal.Mode, size, len(buf.Images))
			}
			r := flattenBuffer(buf)
			g := computeMorphPixelGeometry(rect, rect, cfg, 8, 15, term.GraphicsKitty)
			slab, bg := rgb8(rest), rgb8(pal.BG)
			if got := r.at(rect.X*8, rect.Y*15); !near3(got, bg, 1) {
				t.Errorf("%s %v: the rect corner must stay page-colored, got %v", pal.Mode, size, got)
			}
			if got := r.at(rect.X*8+int(g.padX), rect.Y*15+int(g.padY)); !near3(got, bg, 1) {
				t.Errorf("%s %v: the slab corner must be rounded, got %v", pal.Mode, size, got)
			}
			// No relief, border or focus line: the box edge is slab color straight away.
			if got := r.at(rect.X*8+60, rect.Y*15+int(g.padY)); !near3(got, slab, 1) {
				t.Errorf("%s %v: slab edge = %v, want %v", pal.Mode, size, got, slab)
			}
			if got := r.at(rect.X*8+60, rect.Y*15+int(g.padY)-1); !near3(got, bg, 1) {
				t.Errorf("%s %v: a skeleton has no shadow, got %v outside", pal.Mode, size, got)
			}
		}
	}

	// Text fallback: a solid rounded block.
	pal := DefaultLightPalette()
	buf := term.NewBuffer(16, 5)
	buf.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor}
	buf.Clear(pal.BG.ToStyleColor())
	PaintSurface(buf, term.Rect{X: 1, Y: 1, W: 14, H: 3}, SurfaceVisual{Skeleton: true}, pal, SourceTopLeft)
	if got := buf.At(8, 2).BG; got != SurfaceInteriorBG(SurfaceVisual{Skeleton: true}, pal).ToStyleColor() {
		t.Errorf("text-mode skeleton fill = %+v", got)
	}
}

// Borderless removes the border line, never the relief.
func TestFidelityBorderlessKeepsRelief(t *testing.T) {
	pal := DefaultLightPalette()
	caps := fidelityKittyCaps(8, 15)

	// 3+ rows: the full relief, identical to the bordered surface (raised has no line).
	a, _ := paintFidelity(14, 3, SurfaceVisual{Elevation: 2, Borderless: true}, pal, SourceTopLeft, caps)
	b, _ := paintFidelity(14, 3, SurfaceVisual{Elevation: 2}, pal, SourceTopLeft, caps)
	if len(a.Images) != 4 {
		t.Fatalf("borderless raised 3-row surface: %d strips, want 4", len(a.Images))
	}
	for i := range a.Images {
		if string(a.Images[i].Pixels.Pix) != string(b.Images[i].Pixels.Pix) {
			t.Fatalf("strip %d: borderless must not change the relief of a raised surface", i)
		}
	}
	// ...but it does remove the flat border.
	flat, _ := paintFidelity(14, 3, SurfaceVisual{Borderless: true}, pal, SourceTopLeft, caps)
	if len(flat.Images) != 0 {
		t.Fatal("borderless flat surface must draw nothing")
	}
	// Two rows have no room for relief.
	two, _ := paintFidelity(14, 2, SurfaceVisual{Elevation: -2, Borderless: true}, pal, SourceTopLeft, caps)
	if len(two.Images) != 0 || two.At(5, 1).BG != pal.BG.ToStyleColor() {
		t.Fatal("a 2-row borderless surface stays untouched")
	}

	// 1 row: a recessed chip is a flat well with rounded caps; elevation -2 equals BGInset.
	for _, e := range []int{-1, -2, -3, -5} {
		cfg := SurfaceVisual{Elevation: e, Borderless: true, Hovered: true}
		buf, rect := paintFidelity(10, 1, cfg, pal, SourceTopLeft, caps)
		if len(buf.Images) != 2 {
			t.Fatalf("1-row inset %d: %d caps, want 2", e, len(buf.Images))
		}
		want := surfaceWellTone(e, &pal).ToStyleColor()
		if got := buf.At(rect.X+4, rect.Y).BG; got != want {
			t.Fatalf("1-row inset %d fill = %+v, want %+v", e, got, want)
		}
		if got := buf.At(rect.X, rect.Y).BG; got != pal.BG.ToStyleColor() {
			t.Fatalf("1-row inset %d: the cap cell must keep what is behind it, got %+v", e, got)
		}
		r := flattenBuffer(buf)
		if got := r.at(rect.X*8+7, rect.Y*15+7); !near3(got, rgb8(surfaceWellTone(e, &pal)), 12) {
			t.Fatalf("1-row inset %d: cap center = %v", e, got)
		}
		if got := r.at(rect.X*8, rect.Y*15); !near3(got, rgb8(pal.BG), 1) {
			t.Fatalf("1-row inset %d: cap corner must be clear, got %v", e, got)
		}
	}
	darkPal := DefaultDarkPalette()
	if rgb8(surfaceWellTone(-2, &pal)) != rgb8(pal.BGInset) || rgb8(surfaceWellTone(-2, &darkPal)) != rgb8(darkPal.BGInset) {
		t.Error("well tone at -2 must equal BGInset")
	}
	if !(rgb8(surfaceWellTone(-1, &pal))[0] > rgb8(surfaceWellTone(-3, &pal))[0]) {
		t.Error("deeper wells must be darker")
	}
	one, _ := paintFidelity(10, 1, SurfaceVisual{Elevation: 2, Borderless: true}, pal, SourceTopLeft, caps)
	if len(one.Images) != 0 || one.At(5, 1).BG != pal.BG.ToStyleColor() {
		t.Fatal("a 1-row raised borderless chip has no room for relief and stays untouched")
	}

	// Layout: a borderless surface with an elevation reserves the ring its relief needs.
	pad := computeSurfaceFramePadding(SurfaceProps{Elevation: 2, Borderless: true}, SurfaceVisual{Elevation: 2, Borderless: true}, term.Rect{})
	if pad.Top != 1 || pad.Bottom != 1 || pad.Left != 1 || pad.Right != 1 {
		t.Fatalf("borderless raised frame padding = %+v, want a 1-cell ring", pad)
	}
	pad = computeSurfaceFramePadding(SurfaceProps{Hover: -1, Borderless: true, Padding: style.PadXY(2, 0)}, SurfaceVisual{Borderless: true}, term.Rect{})
	if pad.Top != 1 || pad.Bottom != 1 || pad.Left != 2 || pad.Right != 2 {
		t.Fatalf("existing padding must host the ring: %+v", pad)
	}
	pad = computeSurfaceFramePadding(SurfaceProps{Borderless: true}, SurfaceVisual{Borderless: true}, term.Rect{})
	if pad.Top != 0 || pad.Left != 0 {
		t.Fatalf("a borderless surface with no elevation reserves nothing: %+v", pad)
	}
	pad = computeSurfaceFramePadding(SurfaceProps{Active: -2, Borderless: true, Height: style.Cells(1)}, SurfaceVisual{Borderless: true}, term.Rect{})
	if pad.Top != 0 || pad.Left != 0 {
		t.Fatalf("an explicit 1-row chip stays inline: %+v", pad)
	}
}

// Contract 1: Wave / WaveCoalesce render the reference pulse and coalesce shadow waves.
func TestFidelityWaves(t *testing.T) {
	// Keyframes (styles/mixin.scss): pulse scale 1 -> 2 linear, opacity 0 -> 1 at 25% -> 0;
	// coalesce scale 2 -> 1 and opacity 0 -> 1 at 75% -> 0, eased out.
	for _, c := range []struct{ p, grow, alpha float64 }{{0, 0, 0}, {0.125, 0.125, 0.5}, {0.25, 0.25, 1}, {0.625, 0.625, 0.5}, {1, 1, 0}} {
		if g, a := wavePulse(c.p); math.Abs(g-c.grow) > 1e-9 || math.Abs(a-c.alpha) > 1e-9 {
			t.Errorf("pulse(%v) = %v, %v", c.p, g, a)
		}
	}
	if g, a := waveCoalesce(0); g != 1 || a != 0 {
		t.Errorf("coalesce(0) = %v, %v", g, a)
	}
	if g, a := waveCoalesce(0.75); g <= 0 || g >= 0.25 || math.Abs(a-1) > 1e-9 {
		t.Errorf("coalesce(0.75) = %v, %v", g, a)
	}
	if g, a := waveCoalesce(1); g != 0 || a != 0 {
		t.Errorf("coalesce(1) = %v, %v", g, a)
	}
	if g, _ := waveCoalesce(0.5); g >= 0.5 {
		t.Errorf("coalesce must ease out (ahead of linear), got grow %v at 0.5", g)
	}

	pal := DefaultLightPalette()
	rect := term.Rect{X: 1, Y: 1, W: 20, H: 7}
	var geom morphPixelGeometry
	table := func(cfg SurfaceVisual) morphColorTable {
		body := fidelityBody(rect, cfg)
		geom = computeMorphPixelGeometry(rect, body, cfg, 8, 15, term.GraphicsKitty)
		return newMorphColorTable(cfg, resolveMorphLighting(cfg, pal.BG, &pal, SourceTopLeft), &pal, &geom)
	}
	if ct := table(SurfaceVisual{Elevation: 3, Shadow: true}); ct.nWaves != 0 {
		t.Fatal("Wave 0 must draw no wave")
	}
	// Two waves half a cycle apart, carrying the resting raised shadow.
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	ct := table(SurfaceVisual{Elevation: 3, Shadow: true, Wave: 0.3})
	rest := resolveMorphShadows(3, false, false, false, true, &pal, 15.0/16.0, 8, 15)
	if ct.nWaves != 2 {
		t.Fatalf("pulse at 0.3: %d waves", ct.nWaves)
	}
	for k, phase := range []float64{0.3, 0.8} {
		_, alpha := wavePulse(phase)
		for i := 0; i < 2; i++ {
			w := ct.wave[k][i]
			if w.r != rest[i].r || w.g != rest[i].g || w.b != rest[i].b || !near(w.a, rest[i].a*alpha) {
				t.Fatalf("wave %d layer %d = %+v, want the resting layer %+v at opacity %.3f", k, i, w, rest[i], alpha)
			}
		}
		// The box travels through the room the surface owns, per axis, stopping 2.5px short.
		if gx, gy := ct.waveHX[k]-geom.hx, ct.waveHY[k]-geom.hy; !near(gx, phase*(geom.padX-waveEdgeClearPx)) || !near(gy, phase*(geom.padY-waveEdgeClearPx)) {
			t.Fatalf("wave %d grew by %.3f, %.3f", k, gx, gy)
		}
	}
	// The shadow copy scales with the wave where the room beyond the box allows (the tall
	// axis of the halo) and is squeezed where it does not.
	if w := ct.wave[0][1]; !near(w.sy, rest[1].sigma*1.3) || !near(w.vy, rest[1].off*1.3) || w.sx >= w.sy || w.vx >= w.vy || w.vx <= 0 {
		t.Fatalf("wave shadow at scale 1.3 = %+v (resting %+v)", w, rest[1])
	}
	// A hovered / pressed button keeps pulsing with its resting shadow.
	ct = table(SurfaceVisual{Elevation: -2, Wave: 0.3, waveElev: 3})
	if ct.nWaves != 2 || ct.wave[0][1].r != rest[1].r || ct.wave[0][1].a <= 0 || ct.outer[1].a != 0 {
		t.Fatal("the wave must carry the resting elevation, not the pressed one")
	}
	if ct := table(SurfaceVisual{Elevation: -2, Wave: 0.3}); ct.nWaves != 0 {
		t.Fatal("a recessed surface with no raised resting state has no wave")
	}
	if ct := table(SurfaceVisual{Elevation: 3, Wave: 0.3, Skeleton: true}); ct.nWaves != 0 {
		t.Fatal("skeletons do not pulse shadows")
	}
	// The wave is visible beyond the resting shadow and differs between pulse and coalesce.
	sum := func(cfg SurfaceVisual) (n int) {
		buf, _ := paintFidelity(20, 7, cfg, pal, SourceTopLeft, fidelityKittyCaps(8, 15))
		for _, pl := range buf.Images {
			for o := 3; o < len(pl.Pixels.Pix); o += 4 {
				if pl.Pixels.Pix[o] > 0 && pl.Pixels.Pix[o] < 255 {
					n += int(pl.Pixels.Pix[o])
				}
			}
		}
		return n
	}
	still := sum(SurfaceVisual{Elevation: 3, Shadow: true})
	pulse := sum(SurfaceVisual{Elevation: 3, Shadow: true, Wave: 0.25})
	coal := sum(SurfaceVisual{Elevation: 3, Shadow: true, Wave: 0.25, WaveCoalesce: true})
	if !(pulse > still && coal != pulse && coal > still) {
		t.Fatalf("shadow mass: still %d, pulse %d, coalesce %d", still, pulse, coal)
	}
}

// ---------------------------------------------------------------------------------------
// state transitions

func TestFidelityStateTransitionMachine(t *testing.T) {
	rest := SurfaceVisual{Elevation: 3}
	hover := SurfaceVisual{Elevation: 2, Hovered: true}
	press := SurfaceVisual{Elevation: -2, Hovered: true, Active: true}

	var st surfaceTween
	if v := st.advance(rest, 0, true); v.tweenFrom != nil {
		t.Fatal("the first render has nothing to transition from")
	}
	// 0.3s ease-out in six 50ms steps; the first frame already shows progress.
	v := st.advance(hover, 0, true)
	if v.tweenFrom == nil || *v.tweenFrom != rest || v.tweenT != 1.0/6 || v.Elevation != 2 {
		t.Fatalf("hover start = from %+v t %v", v.tweenFrom, v.tweenT)
	}
	if again := st.advance(hover, 0, true); again.tweenT != v.tweenT {
		t.Fatal("a re-render without a tick must not advance the transition")
	}
	for tick := 1; tick <= 4; tick++ {
		if v = st.advance(hover, tick, true); math.Abs(v.tweenT-float64(tick+1)/6) > 1e-9 {
			t.Fatalf("tick %d: t = %v", tick, v.tweenT)
		}
	}
	if v = st.advance(hover, 5, true); v.tweenFrom != nil || st.step != st.steps {
		t.Fatal("the transition must settle after 5 intervals")
	}
	if v = st.advance(hover, 9, true); v.tweenFrom != nil {
		t.Fatal("a settled surface stays settled")
	}
	// Pressing is 0.15s: three steps.
	v = st.advance(press, 9, true)
	if v.tweenFrom == nil || *v.tweenFrom != hover || v.tweenT != 1.0/3 {
		t.Fatalf("press start = %+v %v", v.tweenFrom, v.tweenT)
	}
	// Released mid-flight: head back from the mirrored position.
	v = st.advance(hover, 9, true)
	if v.tweenFrom == nil || *v.tweenFrom != press || math.Abs(v.tweenT-2.0/3) > 1e-9 {
		t.Fatalf("reversal = %+v %v", v.tweenFrom, v.tweenT)
	}
	if v = st.advance(hover, 10, true); v.tweenFrom != nil {
		t.Fatal("the reversed transition must settle one step later")
	}
	// Retargeted early: still leaving the old origin.
	st.advance(rest, 10, true)
	v = st.advance(press, 10, true)
	if v.tweenFrom == nil || *v.tweenFrom != hover || v.tweenT != 1.0/3 {
		t.Fatalf("early retarget = %+v %v", v.tweenFrom, v.tweenT)
	}
	// Several ticks between renders are all accounted for.
	st = surfaceTween{}
	st.advance(rest, 0, true)
	st.advance(hover, 0, true)
	if v = st.advance(hover, 3, true); math.Abs(v.tweenT-4.0/6) > 1e-9 {
		t.Fatalf("skipped ticks: t = %v", v.tweenT)
	}
	// Late retarget: the new transition starts from the state nearly reached.
	v = st.advance(rest, 3, true)
	if v.tweenFrom == nil || *v.tweenFrom != hover {
		t.Fatalf("late retarget = %+v", v.tweenFrom)
	}
	// The text fallback, restyled surfaces and skeletons switch at once.
	st = surfaceTween{}
	st.advance(rest, 0, false)
	if v = st.advance(hover, 0, false); v.tweenFrom != nil {
		t.Fatal("no transition without pixel strips")
	}
	st.advance(rest, 0, true)
	glass := hover
	glass.Glass = true
	if v = st.advance(glass, 0, true); v.tweenFrom != nil {
		t.Fatal("a restyled surface must switch at once")
	}
	bg := OKLCH(0.5, 0.1, 20)
	bg2 := bg
	if !surfaceTweenable(SurfaceVisual{CustomBG: &bg}, SurfaceVisual{CustomBG: &bg2}) || surfaceTweenable(SurfaceVisual{CustomBG: &bg}, SurfaceVisual{}) {
		t.Fatal("custom colors compare by value")
	}
	// Animation phases are not state changes.
	st = surfaceTween{}
	st.advance(SurfaceVisual{Elevation: 3, Wave: 0.1}, 0, true)
	if v = st.advance(SurfaceVisual{Elevation: 3, Wave: 0.2}, 0, true); v.tweenFrom != nil || v.Wave != 0.2 {
		t.Fatal("a wave phase change must not start a transition")
	}
}

func TestFidelityStateTransitionShading(t *testing.T) {
	pal := DefaultLightPalette()
	a := resolveMorphShadows(3, false, false, false, true, &pal, 1, 8, 16)
	b := resolveMorphShadows(-2, false, false, false, true, &pal, 1, 8, 16)
	if lerpMorphShadows(a, b, 0) != a || lerpMorphShadows(a, b, 1) != b {
		t.Fatal("interpolation endpoints must be exact")
	}
	// A missing entry is a transparent zero-size shadow: geometry and alpha grow together,
	// the color is the visible one.
	mid := lerpMorphShadows(a, b, 0.5)
	if mid[1].a != 0.5 || mid[1].off != a[1].off/2 || mid[1].r != a[1].r || mid[3].a != b[3].a/2 || mid[3].r != b[3].r {
		t.Fatalf("midpoint = %+v", mid)
	}
	if z := lerpMorphShadows(morphShadows{}, morphShadows{}, 0.5); z != (morphShadows{}) {
		t.Fatal("nothing interpolates to nothing")
	}

	caps := fidelityKittyCaps(8, 15)
	px := func(cfg SurfaceVisual) *fidelityRaster {
		buf, _ := paintFidelity(14, 3, cfg, pal, SourceTopLeft, caps)
		return flattenBuffer(buf)
	}
	// Mid-transition frames lie between their endpoints.
	from := SurfaceVisual{Elevation: 3}
	to := SurfaceVisual{Elevation: 1, Hovered: true}
	mv := to
	mv.tweenFrom, mv.tweenT = &from, 0.5
	r0, r1, rm := px(from), px(to), px(mv)
	x, y := 9*8, 15+15*3-5 // in the cast shadow under the capsule
	if !(rm.at(x, y)[0] > r0.at(x, y)[0] && rm.at(x, y)[0] < r1.at(x, y)[0]) {
		t.Fatalf("shadow mid-transition %v must lie between %v and %v", rm.at(x, y), r0.at(x, y), r1.at(x, y))
	}
	// The focus line and a flat border fade in and out.
	focusTo := SurfaceVisual{Elevation: 2, Focused: true}
	fv := focusTo
	fv.tweenFrom, fv.tweenT = &SurfaceVisual{Elevation: 2}, 0.5
	g := computeMorphPixelGeometry(term.Rect{X: 1, Y: 1, W: 14, H: 3}, term.Rect{X: 1, Y: 1, W: 14, H: 3}, focusTo, 8, 15, term.GraphicsKitty)
	ly := 15 + int(g.padY)
	full, half, none := px(focusTo).at(60, ly), px(fv).at(60, ly), px(SurfaceVisual{Elevation: 2}).at(60, ly)
	if !(half[0] < none[0] && half[0] > full[0]) {
		t.Fatalf("focus line mid-transition %v must lie between %v and %v", half, none, full)
	}
	out := SurfaceVisual{Elevation: 2}
	out.tweenFrom, out.tweenT = &focusTo, 0.5
	if got := px(out).at(60, ly); !(got[0] < none[0] && got[0] > full[0]) {
		t.Fatalf("focus line fading out = %v", got)
	}
	flatTo := SurfaceVisual{}
	fl := flatTo
	fl.tweenFrom, fl.tweenT = &SurfaceVisual{Elevation: 2}, 0.5
	if lineHalf, lineFull := px(fl).at(60, ly), px(flatTo).at(60, ly); !(lineHalf[0] > lineFull[0] && lineHalf[0] < rgb8(pal.BG)[0]) {
		t.Fatalf("flat border fading in = %v (full %v)", lineHalf, lineFull)
	}
	gone := SurfaceVisual{Elevation: 2}
	gone.tweenFrom, gone.tweenT = &flatTo, 0.5
	if got := px(gone).at(60, ly); !(got[0] < rgb8(pal.BG)[0]) {
		t.Fatalf("flat border fading out = %v", got)
	}

	// A borderless chip fades its well in over whatever is behind it, and back out.
	chipFrom := SurfaceVisual{Borderless: true}
	chipTo := SurfaceVisual{Borderless: true, Elevation: -2, Hovered: true}
	in := chipTo
	in.tweenFrom, in.tweenT = &chipFrom, 0.5
	bufIn, rect := paintFidelity(10, 1, in, pal, SourceTopLeft, caps)
	well, page := rgb8(surfaceWellTone(-2, &pal)), rgb8(pal.BG)
	mr, _, _ := bufIn.At(rect.X+4, rect.Y).BG.ResolveRGB()
	if !(int(mr) < page[0] && int(mr) > well[0]) || len(bufIn.Images) != 2 {
		t.Fatalf("well fading in = %d between %d and %d, %d caps", mr, well[0], page[0], len(bufIn.Images))
	}
	outv := chipFrom
	outv.tweenFrom, outv.tweenT = &chipTo, 0.5
	bufOut, _ := paintFidelity(10, 1, outv, pal, SourceTopLeft, caps)
	or, _, _ := bufOut.At(rect.X+4, rect.Y).BG.ResolveRGB()
	if !(int(or) < page[0] && int(or) > well[0]) || len(bufOut.Images) != 2 {
		t.Fatalf("well fading out = %d, %d caps", or, len(bufOut.Images))
	}
	// A 3-row borderless control keeps its ring while the relief fades out.
	ringOut := SurfaceVisual{Borderless: true}
	ringOut.tweenFrom, ringOut.tweenT = &SurfaceVisual{Borderless: true, Elevation: -1}, 0.5
	if b, _ := paintFidelity(14, 3, ringOut, pal, SourceTopLeft, caps); len(b.Images) != 4 {
		t.Fatalf("relief fading out on a borderless control: %d strips", len(b.Images))
	}

	// The text fallback and finished transitions ignore the origin.
	txt := term.NewBuffer(16, 5)
	txt.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor}
	txt.Clear(pal.BG.ToStyleColor())
	ref := term.NewBuffer(16, 5)
	ref.Caps = txt.Caps
	ref.Clear(pal.BG.ToStyleColor())
	PaintSurface(txt, term.Rect{X: 1, Y: 1, W: 14, H: 3}, mv, pal, SourceTopLeft)
	PaintSurface(ref, term.Rect{X: 1, Y: 1, W: 14, H: 3}, to, pal, SourceTopLeft)
	for i := range txt.Cells {
		if txt.Cells[i] != ref.Cells[i] {
			t.Fatal("text mode must paint the target state at once")
		}
	}
	done := to
	done.tweenFrom, done.tweenT = &from, 1
	if a, b := px(done), px(to); string(a.pix) != string(b.pix) {
		t.Fatal("a finished transition paints the target state")
	}
}

// End to end: a hovered surface animates in pixel mode, settles, and then the screen is
// idle; without pixels it switches at once.
func TestFidelityStateTransitionRuns(t *testing.T) {
	type probe struct {
		strips int
		sig    uint64 // strips and cell backgrounds of the frame
		images uint64 // strips only
	}
	imageSig := func(images []term.ImagePlacement) uint64 {
		var s uint64 = 1469598103934665603
		for _, pl := range images {
			s = (s ^ pl.Hash) * 1099511628211
		}
		return s
	}
	run := func(kitty bool) (*matrixtest.Harness, *term.MemoryTerminal, func(bool), *probe) {
		var setHover func(bool)
		p := &probe{}
		app := func(c *matrix.Ctx) matrix.Node {
			hovered, set := matrix.UseState(c, false)
			setHover = set
			return ThemeProvider(
				ThemeProviderProps{InitialMode: ModeLight, InitialRenderMode: RenderPixels},
				matrix.Box(matrix.HostProps{Style: style.Style{Padding: style.Pad(1)}},
					Surface(SurfaceProps{Elevation: 3, Hover: -1, Hovered: hovered, Width: style.Cells(14), Height: style.Cells(3)},
						matrix.Text("Button")),
					// Painted after the surface: records what the frame holds.
					matrix.Canvas(func(buf *term.Buffer, _ term.Rect) {
						p.strips = len(buf.Images)
						p.images = imageSig(buf.Images)
						p.sig = p.images
						for _, c := range buf.Cells {
							r, g, b := c.BG.ResolveRGB()
							fr, fg, fb := c.FG.ResolveRGB()
							p.sig = (p.sig ^ uint64(r)<<16 ^ uint64(g)<<8 ^ uint64(b)) * 1099511628211
							p.sig = (p.sig ^ uint64(c.Rune)<<24 ^ uint64(fr)<<16 ^ uint64(fg)<<8 ^ uint64(fb)) * 1099511628211
						}
					}, matrix.HostProps{Style: style.Style{Width: style.Cells(1), Height: style.Cells(1), PointerEvents: style.PointerNone}}),
				),
			)
		}
		mem := term.NewMemoryTerminal(30, 8)
		caps := mem.Capabilities()
		caps.KittyGraphics = kitty
		caps.CellWidthPx, caps.CellHeightPx = 8, 15
		mem.SetCapabilities(caps)
		h, err := matrixtest.NewWithOptions(app, 30, 8, matrix.WithTerminal(mem))
		if err != nil {
			t.Fatal(err)
		}
		return h, mem, setHover, p
	}

	h, mem, setHover, p := run(true)
	defer h.Close()
	if p.strips != 4 {
		t.Fatalf("expected 4 strips, got %d", p.strips)
	}
	rest := p.sig
	setHover(true)
	h.Flush()
	seen := map[uint64]bool{rest: true}
	if seen[p.sig] {
		t.Fatal("the first frame after the change must already show progress")
	}
	seen[p.sig] = true
	for i := 0; i < 5; i++ {
		h.AdvanceClock(surfaceTweenInterval)
		if seen[p.sig] {
			t.Fatalf("step %d repeated an earlier frame", i+2)
		}
		seen[p.sig] = true
	}
	hovered := p.sig
	// Settled: nothing more is drawn or emitted.
	mem.ResetOutput()
	h.AdvanceClock(2 * time.Second)
	if p.sig != hovered {
		t.Fatal("the surface kept changing after its transition")
	}
	if out := mem.Output(); out != "" {
		t.Fatalf("an idle screen must emit nothing, got %d bytes", len(out))
	}
	// Back to rest: it animates again and ends byte-identical to the start.
	setHover(false)
	h.Flush()
	if p.sig == hovered || p.sig == rest {
		t.Fatal("leaving hover must animate too")
	}
	h.AdvanceClock(6 * surfaceTweenInterval)
	if p.sig != rest {
		t.Fatal("the surface must return to its resting pixels exactly")
	}
	// The settled hover frame is reproducible and equals a surface that was never animated.
	setHover(true)
	h.Flush()
	h.AdvanceClock(6 * surfaceTweenInterval)
	if p.sig != hovered {
		t.Fatal("the hover frame must be reproducible")
	}
	static, _ := paintFidelity(14, 3, SurfaceVisual{Elevation: 2, Hovered: true}, DefaultLightPalette(), SourceTopLeft, fidelityKittyCaps(8, 15))
	if p.images != imageSig(static.Images) {
		t.Fatal("a settled transition must show exactly the pixels of the target state")
	}

	// Text fallback: one step.
	ht, _, setHoverT, pt := run(false)
	defer ht.Close()
	before := pt.sig
	setHoverT(true)
	ht.Flush()
	after := pt.sig
	ht.AdvanceClock(time.Second)
	if after == before || pt.sig != after || pt.strips != 0 {
		t.Fatal("text mode must switch at once")
	}
}

// ---------------------------------------------------------------------------------------
// outer shadows at the edge of the owned cells

// stripEdgeStats describes how a surface's outer shadow meets the edge of the cells it owns,
// as composited change (8-bit levels, largest channel) against the bare page canvas.
type stripEdgeStats struct {
	ring0 int // largest change on the outermost pixel row / column of the strips
	ring1 int // largest change one pixel further in
	// dip is the largest drop of the change, walking inward from the edge, before the
	// outermost band (highlight, shadow or wave ring) reaches its peak. 0 means the band
	// falls off monotonically toward the edge; a clipped shadow or a bump shows up here.
	dip int
	// step is the largest change between neighboring pixels within four pixels of the edge:
	// how abruptly the shadow ends there. Not bounded; painted and probed strips must agree on it.
	step int
}

func (a stripEdgeStats) String() string {
	return fmt.Sprintf("%d/%d/%d/%d", a.ring0, a.ring1, a.dip, a.step)
}

// edgeWalk describes a walk along the outer boundary of a pw x ph pixel surface: every pixel
// within corner pixels of a corner and every stride-th pixel of the straight runs between
// them (which are identical along their length). From each boundary pixel the walk steps
// inward along the edge normal, up to depth pixels and never into the box, reading the
// signed change against the canvas; the dip is judged over the first mono samples.
type edgeWalk struct {
	pw, ph                      int
	depth, mono, corner, stride int
	change                      func(x, y int) int
	outside                     func(x, y int) bool
}

func (e edgeWalk) run() stripEdgeStats {
	var st stripEdgeStats
	vals := make([]int, 0, e.depth+1)
	walk := func(x, y, dx, dy int) {
		vals = append(vals[:0], e.change(x, y))
		for k := 1; k <= e.depth; k++ {
			nx, ny := x+dx*k, y+dy*k
			if nx < 0 || ny < 0 || nx >= e.pw || ny >= e.ph || !e.outside(nx, ny) {
				break
			}
			vals = append(vals, e.change(nx, ny))
		}
		st.ring0 = max(st.ring0, absInt(vals[0]))
		if len(vals) > 1 {
			st.ring1 = max(st.ring1, absInt(vals[1]))
		}
		for k := 0; k+1 < len(vals) && k < 4; k++ {
			st.step = max(st.step, absInt(vals[k+1]-vals[k]))
		}
		// The outermost band: the first run of one sign. Up to its peak it may only grow.
		v := vals[:min(len(vals), e.mono)]
		first := 0
		for first < len(v) && v[first] == 0 {
			first++
		}
		if first == len(v) {
			return
		}
		end, peak := first, first
		for end < len(v) && v[end] != 0 && (v[end] > 0) == (v[first] > 0) {
			if absInt(v[end]) > absInt(v[peak]) {
				peak = end
			}
			end++
		}
		for k := first; k < peak; k++ {
			st.dip = max(st.dip, absInt(v[k])-absInt(v[k+1]))
		}
	}
	span := func(n int, f func(i int)) {
		for i := 0; i < n; i++ {
			if i < e.corner || i >= n-e.corner || (i-e.corner)%e.stride == 0 {
				f(i)
			}
		}
	}
	span(e.pw, func(x int) {
		walk(x, 0, 0, 1)
		walk(x, e.ph-1, 0, -1)
	})
	span(e.ph, func(y int) {
		walk(0, y, 1, 0)
		walk(e.pw-1, y, -1, 0)
	})
	return st
}

// signedChange is the largest channel difference between a pixel and the canvas, signed by
// whether the pixel is lighter or darker.
func signedChange(p, canvas [3]int) int {
	m, sum := 0, 0
	for k := range p {
		d := p[k] - canvas[k]
		sum += d
		m = max(m, absInt(d))
	}
	if sum < 0 {
		return -m
	}
	return m
}

func edgeBoxTest(g *morphPixelGeometry) func(x, y int) bool {
	return func(x, y int) bool {
		// Fully outside the anti-aliased box edge.
		return sdRoundedBox(float64(x)+0.5, float64(y)+0.5, g.cx, g.cy, g.hx, g.hy, g.radius) >= 0.5-1e-6
	}
}

const (
	edgeRing0Max = 2  // levels on the outermost pixel row / column
	edgeRing1Max = 6  // levels one pixel further in
	edgeDipMax   = 1  // 8-bit rounding only: the falloff toward the edge is monotone
	edgeDepth    = 24 // pixels walked inward from the edge (the box stops the walk earlier)
	edgeNear     = 5  // samples from the edge over which the composited falloff is judged
)

// paintedStripEdges measures the strips PaintSurface actually produces, composited over the
// page canvas, along their whole outer boundary.
func paintedStripEdges(w, h int, cfg SurfaceVisual, pal Palette, src LightSource, cw, ch int) stripEdgeStats {
	buf, rect := paintFidelity(w, h, cfg, pal, src, fidelityKittyCaps(cw, ch))
	r := flattenBuffer(buf)
	canvas := rgb8(pal.BG)
	x0, y0 := rect.X*cw, rect.Y*ch
	g := computeMorphPixelGeometry(term.Rect{W: w, H: h}, fidelityBody(term.Rect{W: w, H: h}, cfg), cfg, cw, ch, term.GraphicsKitty)
	return edgeWalk{
		pw: w * cw, ph: h * ch, depth: edgeDepth, mono: edgeNear, stride: 1,
		change:  func(x, y int) int { return signedChange(r.at(x0+x, y0+y), canvas) },
		outside: edgeBoxTest(&g),
	}.run()
}

// edgeProbe measures the same pixels by calling the shader directly at the pixel centers the
// strip builder rasterizes: cheap enough to sweep every wave phase.
type edgeProbe struct {
	g      morphPixelGeometry
	ct     morphColorTable
	canvas [3]int
	pw, ph int
	corner int // how far along an edge a corner reaches: box inset, radius and the widest shadow

	// Deep walks cross near the corners, where the walks in from two edges cover the same
	// pixels: each pixel is shaded once per walk (vals, valid where stamp == gen) and tested
	// against the box once per probe (inBox: 0 unknown, 1 outside, 2 inside).
	inBox []uint8
	vals  []int32
	stamp []uint32
	gen   uint32
}

func newEdgeProbe(w, h int, cfg SurfaceVisual, pal Palette, src LightSource, cw, ch int) *edgeProbe {
	rect := term.Rect{W: w, H: h}
	body := fidelityBody(rect, cfg)
	ml := resolveMorphLighting(cfg, surfaceBodyColor(cfg, body, &pal), &pal, src)
	p := &edgeProbe{canvas: rgb8(pal.BG), pw: w * cw, ph: h * ch}
	p.g = computeMorphPixelGeometry(rect, body, cfg, cw, ch, term.GraphicsKitty)
	p.ct = newMorphColorTable(cfg, ml, &pal, &p.g)
	p.corner = int(p.g.padX+p.g.padY+p.g.radius) + ch
	return p
}

func (p *edgeProbe) walk(ct *morphColorTable, depth, mono, stride int) stripEdgeStats {
	shade := func(x, y int) int {
		r, gr, b, a := evalMorphPixel(float64(x)+0.5, float64(y)+0.5, &p.g, ct, [3]float64{})
		al := float64(a) / 255
		var px [3]int
		for k, v := range [3]uint8{r, gr, b} {
			px[k] = int(math.Round(float64(v)*al + float64(p.canvas[k])*(1-al)))
		}
		return signedChange(px, p.canvas)
	}
	outside := edgeBoxTest(&p.g)
	if depth > 1 {
		if p.vals == nil {
			n := p.pw * p.ph
			p.inBox, p.vals, p.stamp = make([]uint8, n), make([]int32, n), make([]uint32, n)
		}
		p.gen++
		gen, direct, box := p.gen, shade, outside
		shade = func(x, y int) int {
			i := y*p.pw + x
			if p.stamp[i] != gen {
				p.vals[i], p.stamp[i] = int32(direct(x, y)), gen
			}
			return int(p.vals[i])
		}
		outside = func(x, y int) bool {
			i := y*p.pw + x
			if p.inBox[i] == 0 {
				p.inBox[i] = 2
				if box(x, y) {
					p.inBox[i] = 1
				}
			}
			return p.inBox[i] == 1
		}
	}
	return edgeWalk{
		pw: p.pw, ph: p.ph, depth: depth, mono: mono, corner: p.corner, stride: stride,
		change: shade, outside: outside,
	}.run()
}

// composite is the surface as drawn. stride thins out the straight runs between corners.
func (p *edgeProbe) composite(depth, stride int) stripEdgeStats {
	return p.walk(&p.ct, depth, edgeNear, stride)
}

// isolatedDipKey identifies the walk of one isolated layer: the shader inputs and the walk.
type isolatedDipKey struct {
	g      morphPixelGeometry
	ct     morphColorTable
	canvas [3]int
	stride int
}

// isolatedDips shares isolated-layer walks between probes: a surface's resting pair is the
// same at every wave phase and for its pressed collar, and the wave sweep revisits the
// surfaces the resting sweep walked.
var isolatedDips sync.Map // isolatedDipKey -> int

// layerDip draws every outer layer and wave copy alone and returns the worst dip between
// the edge and that layer's peak, judged over the whole walk: each one, by itself, falls
// off monotonically toward the edge. (Composited, a wave ring legitimately sits apart from
// the resting shadow, and the highlight and shadow bands cancel where they meet.)
func (p *edgeProbe) layerDip(stride int) int {
	// A walk only shades pixels outside the box (it stops at the box, and the box keeps clear
	// of the outermost pixel), where the box's own fill, inset shadows and lines have no
	// coverage: alone, a layer is drawn by the outer part of the table only.
	outerOnly := p.g.padX >= 1 && p.g.padY >= 1
	dip := 0
	for li := 0; li < 6; li++ {
		ct := p.ct
		if outerOnly {
			ct = morphColorTable{hasOuter: ct.hasOuter, outer: ct.outer, nWaves: ct.nWaves,
				waveHX: ct.waveHX, waveHY: ct.waveHY, waveR: ct.waveR, wave: ct.wave}
		}
		var present bool
		if li < 2 {
			// A resting layer alone does not depend on the waves either.
			present = ct.outer[li].a > 0
			ct.outer[1-li] = fittedShadow{}
			ct.nWaves = 0
			ct.waveHX, ct.waveHY, ct.waveR = [2]float64{}, [2]float64{}, [2]float64{}
			ct.wave = [2][2]fittedShadow{}
		} else {
			k, i := (li-2)/2, (li-2)%2
			present = ct.wave[k][i].a > 0
			keep := ct.wave[k][i]
			ct.outer = [2]fittedShadow{}
			ct.wave = [2][2]fittedShadow{}
			ct.wave[k][i] = keep
		}
		if !present {
			continue
		}
		key := isolatedDipKey{g: p.g, ct: ct, canvas: p.canvas, stride: stride}
		d, ok := isolatedDips.Load(key)
		if !ok {
			d = p.walk(&ct, edgeDepth, edgeDepth+1, stride).dip
			isolatedDips.Store(key, d)
		}
		dip = max(dip, d.(int))
	}
	return dip
}

type edgeGeom struct {
	name   string
	w, h   int
	shadow bool
}

// The shapes that own different amounts of room: a 3-row capsule (a quarter cell at the
// sides, half a cell above and below), cards without the halo cell (half a cell all round)
// and with it (a cell and a half).
var edgeGeoms = []edgeGeom{
	{"capsule 12x3", 12, 3, false},
	{"card 20x6", 20, 6, false},
	{"card 22x8 +halo", 22, 8, true},
	{"chip 14x5 +halo", 14, 5, true},
}

type edgeKind struct {
	name string
	cfg  func(n int) SurfaceVisual
}

// Every state that draws an outer layer.
var edgeKinds = []edgeKind{
	{"raised", func(n int) SurfaceVisual { return SurfaceVisual{Elevation: n} }},
	{"pressed collar", func(n int) SurfaceVisual { return SurfaceVisual{Elevation: -n, Pressed: true} }},
	{"glass", func(n int) SurfaceVisual { return SurfaceVisual{Elevation: n, Glass: true} }},
	{"glass pressed collar", func(n int) SurfaceVisual { return SurfaceVisual{Elevation: -n, Pressed: true, Glass: true} }},
}

// Wave carriers: convex and recessed surfaces have an outer layer only while a wave runs.
var edgeWaveKinds = []edgeKind{
	{"raised", func(n int) SurfaceVisual { return SurfaceVisual{Elevation: n} }},
	{"glass", func(n int) SurfaceVisual { return SurfaceVisual{Elevation: n, Glass: true} }},
	{"convex", func(n int) SurfaceVisual { return SurfaceVisual{Elevation: n, Convex: true} }},
	{"pressed, resting raised", func(n int) SurfaceVisual {
		return SurfaceVisual{Elevation: -2, Hovered: true, Active: true, waveElev: n}
	}},
}

var edgeSources = []LightSource{SourceTopLeft, SourceTopRight, SourceBottomRight, SourceBottomLeft}

func edgeWavePhases() []float64 {
	ph := make([]float64, 0, 240)
	for i := 1; i <= 240; i++ {
		ph = append(ph, float64(i)/240)
	}
	return ph
}

// An outer shadow whose reference extent does not fit the room a surface owns is compressed
// to fit, not clipped: along the entire outer boundary of the strips it has decayed to
// nothing, monotonically, before the edge.
func TestFidelityOuterShadowDecaysBeforeStripEdge(t *testing.T) {
	for _, cell := range [][2]int{{8, 15}, {10, 20}} {
		for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
			for si, src := range edgeSources {
				if cell[0] != 8 && si%2 == 1 {
					continue // the second cell size: two opposite light sources are enough
				}
				for _, geo := range edgeGeoms {
					for _, kind := range edgeKinds {
						for n := 1; n <= MaxElevation; n++ {
							cfg := kind.cfg(n)
							cfg.Shadow = geo.shadow
							st := paintedStripEdges(geo.w, geo.h, cfg, pal, src, cell[0], cell[1])
							probe := newEdgeProbe(geo.w, geo.h, cfg, pal, src, cell[0], cell[1])
							layerDip := probe.layerDip(8)
							if st.ring0 > edgeRing0Max || st.ring1 > edgeRing1Max || st.dip > edgeDipMax || layerDip > edgeDipMax {
								t.Errorf("%dx%d cells, %s, %s, %s, %s %d: edge %d (max %d), one pixel in %d (max %d), dip toward the edge %d, of a single layer %d (max %d)",
									cell[0], cell[1], pal.Mode, src, geo.name, kind.name, n, st.ring0, edgeRing0Max, st.ring1, edgeRing1Max, st.dip, layerDip, edgeDipMax)
							}
							// The direct probe used for the wave sweep below sees the same pixels.
							if src == SourceTopLeft && cell[0] == 8 {
								if direct := probe.composite(edgeDepth, 1); direct != st {
									t.Fatalf("%s %s %d: shader probe %v differs from painted strips %v", geo.name, kind.name, n, direct, st)
								}
							}
						}
					}
				}
			}
		}
	}
}

// The same bounds hold with a pulse or coalesce wave at every quantized phase.
func TestFidelityWaveDecaysBeforeStripEdge(t *testing.T) {
	phases := edgeWavePhases()
	// With a wave the composite is a ring set apart from the resting shadow, so the falloff
	// is judged per layer; layers selects the phases that get that (slower) check.
	check := func(pal Palette, src LightSource, geo edgeGeom, kind edgeKind, n int, coalesce bool, phase float64, layers bool) {
		cfg := kind.cfg(n)
		cfg.Shadow = geo.shadow
		cfg.Wave, cfg.WaveCoalesce = phase, coalesce
		probe := newEdgeProbe(geo.w, geo.h, cfg, pal, src, 8, 15)
		st := probe.composite(1, 8)
		layerDip := 0
		if layers {
			layerDip = probe.layerDip(8)
		}
		if st.ring0 > edgeRing0Max || st.ring1 > edgeRing1Max || layerDip > edgeDipMax {
			t.Errorf("%s, %s, %s, %s %d, coalesce %v, phase %.4f: edge %d (max %d), one pixel in %d (max %d), dip toward the edge of a single layer %d (max %d)",
				pal.Mode, src, geo.name, kind.name, n, coalesce, phase, st.ring0, edgeRing0Max, st.ring1, edgeRing1Max, layerDip, edgeDipMax)
		}
	}
	light, dark := DefaultLightPalette(), DefaultDarkPalette()
	// Every quantized phase, every level, every shape, both waves.
	for _, geo := range edgeGeoms {
		for n := 1; n <= MaxElevation; n++ {
			for _, coalesce := range []bool{false, true} {
				for i, phase := range phases {
					check(light, SourceTopLeft, geo, edgeWaveKinds[0], n, coalesce, phase, i%16 == 7 && n != 2 && n != 4)
				}
			}
		}
	}
	// The other carriers, the dark theme and the other light sources at the extreme levels,
	// on the shapes with the least and the most room.
	for _, pal := range []Palette{light, dark} {
		for _, src := range edgeSources {
			for _, geo := range []edgeGeom{edgeGeoms[0], edgeGeoms[2]} {
				for _, kind := range edgeWaveKinds {
					for _, n := range []int{1, 3, 5} {
						for _, coalesce := range []bool{false, true} {
							if pal.Mode == ModeLight && src == SourceTopLeft && kind.name == "raised" {
								continue // covered above
							}
							for i := 5; i < len(phases); i += 24 {
								check(pal, src, geo, kind, n, coalesce, phases[i], false)
							}
						}
					}
				}
			}
		}
	}
	// What the sweep probes is what gets painted.
	for _, phase := range []float64{0.1, 0.25, 0.5, 0.75, 0.95} {
		for _, geo := range edgeGeoms {
			cfg := SurfaceVisual{Elevation: 3, Shadow: geo.shadow, Wave: phase}
			a := paintedStripEdges(geo.w, geo.h, cfg, light, SourceTopLeft, 8, 15)
			if b := newEdgeProbe(geo.w, geo.h, cfg, light, SourceTopLeft, 8, 15).composite(edgeDepth, 1); a != b {
				t.Fatalf("%s phase %.2f: painted %v, probed %v", geo.name, phase, a, b)
			}
		}
	}
}

// Fitting only touches what does not fit: a layer whose reference extent fits the room is
// drawn exactly as specified, and one that does not is compressed per axis, offset and blur
// together, with the blur kept soft.
func TestFidelityShadowFitting(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

	// One axis at a time. z0 = 1.5 and z1 = 0.6 sigmas of clearance before the last two pixels.
	if o, s, in := fitShadowAxis(4.5, 2.25, 12, 1.5, 0.6, 1.5); o != 4.5 || s != 2.25 || in != 0 {
		t.Errorf("a layer that fits must be left alone, got %v %v %v", o, s, in)
	}
	// Does not fit: offset and blur shrink by the same factor, and the edge clearance holds.
	o, s, in := fitShadowAxis(10.5, 5.25, 12, 1.5, 0.6, 1.5)
	if !(o < 10.5 && near(o/s, 2) && in == 0 && near(o+1.5*s, 11.5) && o+0.6*s <= 10.5) {
		t.Errorf("compressed fit = %v %v %v", o, s, in)
	}
	// The blur stops shrinking at the soft floor; the offset gives way alone.
	o, s, in = fitShadowAxis(4.5, 2.25, 4, 1.5, 0.6, 1.5)
	if !(s == 1.5 && near(o, 4-0.5-1.5*1.5) && in == 0) {
		t.Errorf("fit at the soft floor = %v %v %v", o, s, in)
	}
	// No room at all: no offset, and the shape is inset so the layer fades out softly.
	o, s, in = fitShadowAxis(4.5, 2.25, 2, 1.5, 0.6, 1.5)
	if !(o == 0 && s == 1.5 && near(in, 1.5*1.5-1.5)) {
		t.Errorf("fit without room = %v %v %v", o, s, in)
	}
	// A blur finer than the floor is never widened.
	if _, s, _ := fitShadowAxis(1.2, 0.75, 2, 1.5, 0.6, 1.5); s != 0.75 {
		t.Errorf("a fine blur must stay as specified, got %v", s)
	}

	for _, c := range []struct{ frac, z float64 }{{0.5, 0}, {0.9, 0}, {0.1587, 1}, {0.0228, 2}} {
		if got := normalTail(c.frac); math.Abs(got-c.z) > 0.01 {
			t.Errorf("normalTail(%v) = %v, want %v", c.frac, got, c.z)
		}
	}
	if normalTail(1e-9) < 3.9 {
		t.Error("a vanishing fraction needs the full tail")
	}

	// Two layers pushing the canvas the same way share one budget.
	canvas := [3]float64{0.9, 0.9, 0.93}
	dark := shadowLayer{r: 0, g: 0, b: 0, a: 0.08}
	light := shadowLayer{r: 1, g: 1, b: 1, a: 1}
	if st := stackedShadowStrength(dark, dark, canvas); !near(st[0], 2*0.93*0.08*255) || st[0] != st[1] {
		t.Errorf("stacked strength = %v", st)
	}
	if st := stackedShadowStrength(light, dark, canvas); !near(st[0], 0.1*255) || !near(st[1], 0.93*0.08*255) {
		t.Errorf("opposite layers keep their own strength, got %v", st)
	}
	if st := stackedShadowStrength(shadowLayer{}, dark, canvas); st[0] != 0 || !near(st[1], 0.93*0.08*255) {
		t.Errorf("an absent layer has no strength, got %v", st)
	}

	// The weight of a fitted layer: with equal blurs it is the plain distance falloff.
	for _, p := range [][2]float64{{50, 3}, {97, 20}, {99, 44}, {30, 50}, {101, 47}} {
		want := gaussianShadowWeight(sdRoundedBox(p[0], p[1], 50, 25, 46, 14, 7), 2)
		if got := fittedShadowWeight(p[0], p[1], 50, 25, 46, 14, 7, 2, 2); got != want {
			t.Errorf("isotropic weight at %v = %v, want %v", p, got, want)
		}
	}
	// With unequal blurs it never exceeds the blurred bounding box on either axis, equals
	// it along a straight edge, and is continuous into the corner.
	for x := 80.0; x < 104; x += 0.5 {
		for y := 20.0; y < 48; y += 0.5 {
			w := fittedShadowWeight(x, y, 50, 25, 46, 14, 7, 0.8, 2.4)
			bx := gaussianShadowWeight(math.Abs(x-50)-46, 0.8)
			by := gaussianShadowWeight(math.Abs(y-25)-14, 2.4)
			if w > bx+1e-12 || w > by+1e-12 || w < 0 {
				t.Fatalf("weight %v at (%v,%v) exceeds the bounding box blur %v / %v", w, x, y, bx, by)
			}
			if d := math.Abs(w - fittedShadowWeight(x+0.01, y+0.01, 50, 25, 46, 14, 7, 0.8, 2.4)); d > 0.02 {
				t.Fatalf("weight jumps by %v at (%v,%v)", d, x, y)
			}
		}
	}
	if got, want := fittedShadowWeight(60, 41, 50, 25, 46, 14, 7, 0.8, 2.4), gaussianShadowWeight(2, 2.4); !near(got, want) {
		t.Errorf("below a straight edge the weight is the vertical falloff: %v, want %v", got, want)
	}

	pal := DefaultLightPalette()
	table := func(w, h int, cfg SurfaceVisual) (morphPixelGeometry, morphColorTable) {
		rect := term.Rect{W: w, H: h}
		g := computeMorphPixelGeometry(rect, fidelityBody(rect, cfg), cfg, 8, 15, term.GraphicsKitty)
		return g, newMorphColorTable(cfg, resolveMorphLighting(cfg, pal.BG, &pal, SourceTopLeft), &pal, &g)
	}
	// A card with the halo cell, levels 1-3: the reference pair, untouched.
	for n := 1; n <= 3; n++ {
		g, ct := table(22, 8, SurfaceVisual{Elevation: n, Shadow: true})
		for i := 0; i < 2; i++ {
			l, f := ct.layers[i], ct.outer[i]
			if f.sx != l.sigma || f.sy != l.sigma || !near(math.Abs(f.vx), l.off) || !near(math.Abs(f.vy), l.off) || f.hx != g.hx || f.hy != g.hy || f.rad != g.radius {
				t.Errorf("raised-%d with a halo, layer %d: fitted %+v from %+v", n, i, f, l)
			}
		}
		// The light goes toward the light source, the dark away from it.
		if !(ct.outer[0].vx < 0 && ct.outer[0].vy < 0 && ct.outer[1].vx > 0 && ct.outer[1].vy > 0) {
			t.Errorf("raised-%d: layer displacement signs %+v", n, ct.outer)
		}
	}
	// Level 5 does not fit the halo's width: squeezed on x only, offset and blur together.
	if g5, ct := table(22, 8, SurfaceVisual{Elevation: 5, Shadow: true}); true {
		l, f := ct.layers[1], ct.outer[1]
		if !(f.sy == l.sigma && near(f.vy, l.off) && f.sx < l.sigma && near(f.vx/f.sx, l.off/l.sigma) && f.hx == g5.hx) {
			t.Errorf("raised-5 with a halo: fitted %+v from %+v", f, l)
		}
	}
	// A 3-row capsule has a quarter cell at its sides: no horizontal cast, the shape inset,
	// the blur soft; above and below the pair is nearly the reference one.
	g, ct := table(12, 3, SurfaceVisual{Elevation: 3})
	for i := 0; i < 2; i++ {
		l, f := ct.layers[i], ct.outer[i]
		if !(f.vx == 0 && f.hx < g.hx && f.hy == g.hy && f.sx == min(l.sigma, shadowSoftSigma*g.scale) && f.sy > 0.9*l.sigma && math.Abs(f.vy) > 0.9*l.off) {
			t.Errorf("raised-3 capsule, layer %d: fitted %+v from %+v", i, f, l)
		}
	}
}

// ---------------------------------------------------------------------------------------
// benchmark

// BenchmarkNeoKittyDialogBackdropFrame measures one frame with a DialogConfirm held open
// over a showcase page whose content keeps changing (160x45, 8x15 cells).
func BenchmarkNeoKittyDialogBackdropFrame(b *testing.B) {
	var setTickFn func(int)
	app := func(c *matrix.Ctx) matrix.Node {
		tick, setTick := matrix.UseState(c, 0)
		setTickFn = setTick
		return ThemeProvider(
			ThemeProviderProps{InitialMode: ModeLight, InitialRenderMode: RenderPixels},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1}},
				Card(CardProps{Elevation: 3, Shadow: true, Horizontal: true},
					Text(TextProps{Content: "Header tick"}),
					ThemeSelectors(ThemeSelectorsProps{ShowRenderMode: true}),
				),
				ThemePicker(ThemePickerProps{}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
					Card(CardProps{Title: "Raised +3", Elevation: 3, Shadow: true, FlexGrow: 1}, Text(TextProps{Content: "A"})),
					Card(CardProps{Title: "Inset -3", Elevation: -3, FlexGrow: 1}, Text(TextProps{Content: "B"})),
					Card(CardProps{Title: "Convex +4", Elevation: 4, Convex: true, Shadow: true, FlexGrow: 1}, Text(TextProps{Content: "C"})),
					Card(CardProps{Title: "Glass +2", Elevation: 2, Glass: true, Shadow: true, FlexGrow: 1}, Text(TextProps{Content: "D"})),
				),
				Divider(DividerProps{Label: "Interactive Controls", Elevation: -2}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1}},
					Button(ButtonProps{Label: "Notify", Filled: true, Color: ColorPrimary}),
					Button(ButtonProps{Label: "Raised", Elevation: 3}),
					Button(ButtonProps{Label: "Dialog", Tinted: true, Color: ColorSecondary}),
					Button(ButtonProps{Label: "Glass", Glass: true, Elevation: 2}),
				),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
					LoadingMatrix(LoadingMatrixProps{Label: "Matrix"}),
					matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}},
						ProgressBar(ProgressBarProps{Value: float64(50 + tick%2), Buffer: 80, ShowPercent: true}),
					),
				),
				DialogConfirm(DialogConfirmProps{Open: true, Title: "Confirm Morphonic Action", Message: "Apply the active OKLCH theme configuration?"}),
			),
		)
	}

	mem := term.NewMemoryTerminal(160, 45)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 8
	caps.CellHeightPx = 15
	mem.SetCapabilities(caps)

	h, err := matrixtest.NewWithOptions(app, 160, 45, matrix.WithTerminal(mem))
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()

	setTickFn(1)
	h.Engine().FlushSync()
	setTickFn(0)
	h.Engine().FlushSync()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mem.ResetOutput()
		setTickFn(i)
		h.Engine().FlushSync()
	}
}

// BenchmarkNeoColdStripRaster paints a showcase-like set of surfaces with the strip cache
// emptied before every iteration: pure rasterization cost.
func BenchmarkNeoColdStripRaster(b *testing.B) {
	pal := DefaultLightPalette()
	type s struct {
		r   term.Rect
		cfg SurfaceVisual
	}
	set := []s{
		{term.Rect{X: 1, Y: 1, W: 190, H: 6}, SurfaceVisual{Elevation: 3, Shadow: true}},
		{term.Rect{X: 1, Y: 8, W: 60, H: 3}, SurfaceVisual{Elevation: -2}},
		{term.Rect{X: 1, Y: 12, W: 190, H: 26}, SurfaceVisual{Elevation: 2}},
		{term.Rect{X: 3, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 3, Shadow: true}},
		{term.Rect{X: 50, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: -3}},
		{term.Rect{X: 98, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 4, Convex: true, Shadow: true}},
		{term.Rect{X: 146, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 2, Glass: true, Shadow: true}},
	}
	for i := 0; i < 8; i++ {
		set = append(set, s{term.Rect{X: 3 + i*13, Y: 24, W: 12, H: 3}, SurfaceVisual{Elevation: 1 + i%5, Tinted: i%3 == 0, Color: ColorRole(i % 4), Pressed: i == 2}})
	}
	buf := term.NewBuffer(196, 59)
	buf.Caps = fidelityKittyCaps(8, 15)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resetStripCaches()
		buf.Clear(pal.BG.ToStyleColor())
		for _, x := range set {
			cfg := x.cfg
			cfg.RenderMode = RenderPixels
			PaintSurface(buf, x.r, cfg, pal, SourceTopLeft)
		}
	}
}

// BenchmarkNeoColdCapsuleRaster rasterizes the strips of raised 3-row buttons, the shape
// whose outer shadow is compressed the most, with the cache emptied every iteration.
func BenchmarkNeoColdCapsuleRaster(b *testing.B) {
	pal := DefaultLightPalette()
	buf := term.NewBuffer(196, 59)
	buf.Caps = fidelityKittyCaps(8, 15)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resetStripCaches()
		buf.Clear(pal.BG.ToStyleColor())
		for k := 0; k < 40; k++ {
			cfg := SurfaceVisual{Elevation: 1 + k%5, Glass: k%7 == 3, RenderMode: RenderPixels}
			if k%4 == 1 {
				cfg.Wave = 0.05 + float64(k)/45
			}
			PaintSurface(buf, term.Rect{X: 1 + (k%10)*14, Y: 1 + (k/10)*4, W: 8 + k%6, H: 3}, cfg, pal, SourceTopLeft)
		}
	}
}

package neo_test

import (
	"math"
	"testing"

	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
)

func TestOKLCHSeedConstants(t *testing.T) {
	if neo.White.L != 1.0 || neo.White.C != 0 {
		t.Fatalf("unexpected White: %+v", neo.White)
	}
	if math.Abs(neo.WhiteSoft.L-0.93) > 1e-9 || math.Abs(neo.WhiteSoft.C-0.009) > 1e-9 || math.Abs(neo.WhiteSoft.H-280) > 1e-9 {
		t.Fatalf("unexpected WhiteSoft: %+v", neo.WhiteSoft)
	}
	if math.Abs(neo.Grey.L-0.2768) > 1e-9 || math.Abs(neo.GreyDark.L-0.3768) > 1e-9 || math.Abs(neo.GreyLight.L-0.4768) > 1e-9 {
		t.Fatalf("unexpected Grey scale: %+v %+v %+v", neo.Grey, neo.GreyDark, neo.GreyLight)
	}
	if math.Abs(neo.BlueDark.L-0.85) > 1e-9 || math.Abs(neo.PurpleLight.L-0.85) > 1e-9 || math.Abs(neo.RedLight.L-0.85) > 1e-9 {
		t.Fatalf("unexpected dark semantic lightness: blue=%v purple=%v red=%v", neo.BlueDark.L, neo.PurpleLight.L, neo.RedLight.L)
	}
	if math.Abs(neo.OrangeLight.L-0.87) > 1e-9 || math.Abs(neo.GreenLight.L-0.77) > 1e-9 {
		t.Fatalf("unexpected orange/green light: %v %v", neo.OrangeLight.L, neo.GreenLight.L)
	}
}

func TestOKLCHRoundTripAndTransforms(t *testing.T) {
	samples := []neo.OKLCHColor{
		neo.WhiteSoft,
		neo.Grey,
		neo.GreyDark,
		neo.OKLCH(0.65, 0.12, 145),
		neo.OKLCH(0.45, 0.06, 220),
		neo.OKLCH(0.75, 0.11, 60),
	}
	for _, c := range samples {
		if !c.InGamut() {
			t.Fatalf("expected sample %v to be in sRGB gamut", c)
		}
		r, g, b, a := c.ToSRGB()
		rt := neo.FromSRGB(r, g, b, a)
		if math.Abs(rt.L-c.L) > 1e-4 || math.Abs(rt.C-c.C) > 1e-4 {
			t.Fatalf("roundtrip mismatch for %v: got %v (srgb %.4f %.4f %.4f)", c, rt, r, g, b)
		}
		if c.C > 0.005 {
			dh := math.Abs(rt.H - c.H)
			if dh > 180 {
				dh = 360 - dh
			}
			if dh > 0.25 {
				t.Fatalf("hue mismatch for %v: got %v", c, rt)
			}
		}
	}

	// Out-of-gamut color must clamp cleanly into valid RGB without panics or NaN.
	if neo.Blue.InGamut() {
		t.Fatalf("expected wide-gamut Blue %v to be outside sRGB", neo.Blue)
	}
	sc := neo.Blue.ToStyleColor()
	if sc.Kind != style.ColorRGB || sc.A != 255 {
		t.Fatalf("expected opaque RGB StyleColor, got %+v", sc)
	}
	// Out-of-gamut colors clip per sRGB channel, as browsers render them: #0134ff.
	if r, g, b := sc.ResolveRGB(); r != 1 || g != 52 || b != 255 {
		t.Fatalf("expected the reference blue to clip to #0134ff, got #%02x%02x%02x", r, g, b)
	}

	// Relative transforms and clamping.
	t1 := neo.OKLCH(0.5, 0.1, 350).DeltaL(0.8).WithChroma(-0.5).DeltaC(0.05).DeltaH(20).WithAlpha(0.5)
	if t1.L != 1.0 || math.Abs(t1.C-0.05) > 1e-9 || math.Abs(t1.H-10) > 1e-9 || t1.A != 0.5 {
		t.Fatalf("unexpected transform result: %+v", t1)
	}
	t2 := t1.WithLightness(-1).WithHue(-30).WithAlpha(2)
	if t2.L != 0 || math.Abs(t2.H-330) > 1e-9 || t2.A != 1.0 {
		t.Fatalf("unexpected clamp transform result: %+v", t2)
	}
	if t2.String() == "" {
		t.Fatal("expected non-empty String()")
	}
}

func TestMixSRGBAndBlendOver(t *testing.T) {
	// Premultiplied transparent mix should match CSS color-mix(in srgb, transparent, WhiteSoft 20%).
	m := neo.MixSRGB(neo.Transparent, neo.WhiteSoft, 0.20)
	if math.Abs(m.A-0.20) > 1e-4 {
		t.Fatalf("expected alpha 0.20, got %v", m.A)
	}
	if math.Abs(m.L-neo.WhiteSoft.L) > 0.01 {
		t.Fatalf("transparent mix should preserve WhiteSoft lightness %v, got %v", neo.WhiteSoft.L, m.L)
	}

	if neo.MixSRGB(neo.White, neo.Black, 0) != neo.White {
		t.Fatal("ratio 0 should return first color")
	}
	if neo.MixSRGB(neo.White, neo.Black, 1) != neo.Black {
		t.Fatal("ratio 1 should return second color")
	}
	mid := neo.MixSRGB(neo.Black, neo.White, 0.5)
	r, g, b, _ := mid.ToSRGB()
	if math.Abs(r-0.5) > 0.01 || math.Abs(g-0.5) > 0.01 || math.Abs(b-0.5) > 0.01 {
		t.Fatalf("expected sRGB midpoint ~0.5, got %.3f %.3f %.3f", r, g, b)
	}

	// BlendOver over opaque surface.
	over := neo.Black.WithAlpha(0.5).BlendOver(neo.White)
	if over.A < 0.99 || over.L <= 0.1 || over.L >= 0.95 {
		t.Fatalf("unexpected BlendOver result: %+v", over)
	}
	if neo.Transparent.BlendOver(neo.WhiteSoft) != neo.WhiteSoft {
		t.Fatal("transparent BlendOver should return dst")
	}
	if neo.FromStyleColor(style.NoColor) != neo.Transparent {
		t.Fatal("NoColor should convert to Transparent")
	}
	if neo.FromStyleColor(style.ANSI16(12)).L <= 0 {
		t.Fatal("expected non-zero luminance for ANSI16 bright blue")
	}
}

func TestPaletteAndMatrixThemeBridge(t *testing.T) {
	lp := neo.DefaultLightPalette()
	if lp.Mode != neo.ModeLight || math.Abs(lp.BG.L-0.93) > 1e-9 {
		t.Fatalf("unexpected light BG: %+v", lp.BG)
	}
	if math.Abs(lp.ShadowLight.L-(0.93+0.06)) > 1e-9 || math.Abs(lp.ShadowDark.L-(0.93-0.06-0.03)) > 1e-9 {
		t.Fatalf("unexpected light shadows: light=%v dark=%v", lp.ShadowLight, lp.ShadowDark)
	}

	dp := neo.DefaultDarkPalette()
	if dp.Mode != neo.ModeDark || math.Abs(dp.BG.L-0.2768) > 1e-9 {
		t.Fatalf("unexpected dark BG: %+v", dp.BG)
	}
	if math.Abs(dp.ShadowLight.L-(0.2768+0.06+0.03)) > 1e-9 || math.Abs(dp.ShadowDark.L-(0.2768-0.06-0.015)) > 1e-9 {
		t.Fatalf("unexpected dark shadows: light=%v dark=%v", dp.ShadowLight, dp.ShadowDark)
	}

	customBG := neo.OKLCH(0.88, 0.02, 200)
	customFG := neo.OKLCH(0.25, 0.01, 200)
	cp := neo.BuildPalette(neo.PaletteOptions{
		Mode:            neo.ModeLight,
		Background:      &customBG,
		Text:            &customFG,
		ShadowIntensity: 0.08,
	})
	if math.Abs(cp.ShadowLight.L-0.96) > 1e-9 || math.Abs(cp.ShadowDark.L-0.77) > 1e-9 {
		t.Fatalf("unexpected custom intensity shadows: %+v %+v", cp.ShadowLight, cp.ShadowDark)
	}

	for _, role := range []neo.ColorRole{neo.ColorDefault, neo.ColorPrimary, neo.ColorSecondary, neo.ColorSuccess, neo.ColorWarning, neo.ColorError} {
		if !cp.RoleColor(role).ToStyleColor().IsSet() {
			t.Fatalf("RoleColor(%v) returned unset color", role)
		}
	}

	lt := lp.ToMatrixTheme()
	dt := dp.ToMatrixTheme()
	if lt.IsDark || !dt.IsDark || !lt.Canvas.IsOpaque() || !dt.Canvas.IsOpaque() {
		t.Fatalf("unexpected MatrixTheme bridge: light=%+v dark=%+v", lt, dt)
	}
	if lt.Canvas.Luminance() <= dt.Canvas.Luminance() {
		t.Fatalf("light canvas luminance (%v) should exceed dark (%v)", lt.Canvas.Luminance(), dt.Canvas.Luminance())
	}
}

// An achromatic color has no hue: a NaN or infinite hue (CSS "none", or what a conversion
// leaves for a gray) must still give the gray its lightness names, not black.
func TestOKLCHUndefinedHueOnAchromaticColor(t *testing.T) {
	gray := neo.OKLCH(0.7, 0, 0).ToStyleColor()
	for _, h := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if got := neo.OKLCH(0.7, 0, h).ToStyleColor(); got != gray {
			t.Errorf("OKLCH(0.7, 0, %v) = %v, want %v", h, got, gray)
		}
		if got := (neo.OKLCHColor{L: 0.7, H: h, A: 1}).ToStyleColor(); got != gray {
			t.Errorf("OKLCHColor{L: 0.7, H: %v} = %v, want %v", h, got, gray)
		}
		if got := neo.MixSRGB(neo.OKLCHColor{L: 0.7, H: h, A: 1}, neo.White, 0.5); math.IsNaN(got.L) || got.L <= 0.7 {
			t.Errorf("mixing a gray with an undefined hue toward white = %v", got)
		}
		if c := neo.OKLCH(0.7, 0.1, h); math.IsNaN(c.H) || c.ToStyleColor() != neo.OKLCH(0.7, 0.1, 0).ToStyleColor() {
			t.Errorf("a chromatic color with hue %v must read as hue 0, got %v", h, c)
		}
	}
}

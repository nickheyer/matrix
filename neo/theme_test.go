package neo

import "testing"

// over8 is c composited over bg, as 8-bit sRGB.
func over8(c, bg OKLCHColor) [3]int { return rgb8(c.BlendOver(bg)) }

// ---------------------------------------------------------------------------------------
// color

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

// BenchmarkPaletteKeyOfRotating keys more distinct palettes in turn than are remembered,
// so that every lookup encodes and hashes its palette.
func BenchmarkPaletteKeyOfRotating(b *testing.B) {
	pals := make([]Palette, 9)
	for i := range pals {
		pals[i] = BuildPalette(PaletteOptions{Mode: Mode(i % 2), ShadowIntensity: 0.01 * float64(i+1)})
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		paletteKeySink = paletteKeyOf(&pals[i%len(pals)])
	}
}

var mixSink OKLCHColor

// BenchmarkMixSRGB measures one color-mix of two arbitrary colors.
func BenchmarkMixSRGB(b *testing.B) {
	p := DefaultLightPalette()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		mixSink = MixSRGB(p.Border, p.ShadowDark, 0.37)
	}
}

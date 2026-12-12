package matrix_test

import (
	"math"
	"slices"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestColorPredicatesIdentifyTheKindOfColor(t *testing.T) {
	cases := []struct {
		name                   string
		c                      ui.Color
		set, isDefault, opaque bool
	}{
		{"NoColor", ui.NoColor, false, false, false},
		{"DefaultColor", ui.DefaultColor, true, true, true},
		{"ANSI16", ui.ANSI16(9), true, false, true},
		{"ANSI256", ui.ANSI256(196), true, false, true},
		{"RGB", ui.RGB(10, 20, 30), true, false, true},
		{"opaque RGBA", ui.RGBA(10, 20, 30, 255), true, false, true},
		{"translucent RGBA", ui.RGBA(10, 20, 30, 128), true, false, false},
		{"transparent RGBA", ui.RGBA(10, 20, 30, 0), true, false, false},
	}
	for _, tc := range cases {
		if got := tc.c.IsSet(); got != tc.set {
			t.Errorf("%s.IsSet() = %v, want %v", tc.name, got, tc.set)
		}
		if got := tc.c.IsDefault(); got != tc.isDefault {
			t.Errorf("%s.IsDefault() = %v, want %v", tc.name, got, tc.isDefault)
		}
		if got := tc.c.IsOpaque(); got != tc.opaque {
			t.Errorf("%s.IsOpaque() = %v, want %v", tc.name, got, tc.opaque)
		}
	}
}

func TestColorStringNamesTheColor(t *testing.T) {
	cases := []struct {
		c    ui.Color
		want string
	}{
		{ui.NoColor, "none"},
		{ui.DefaultColor, "default"},
		{ui.RGB(10, 20, 255), "#0a14ff"},
		{ui.RGBA(10, 20, 255, 255), "#0a14ff"},
		{ui.RGBA(10, 20, 255, 128), "#0a14ff80"},
		{ui.ANSI256(196), "ansi256(196)"},
		{ui.ANSI16(9), "ansi16(9)"},
	}
	for _, tc := range cases {
		if got := tc.c.String(); got != tc.want {
			t.Errorf("String() = %q, want %q", got, tc.want)
		}
	}
}

func TestRGBAndRGBAKeepTheirChannels(t *testing.T) {
	if c := ui.RGB(10, 20, 30); c.R != 10 || c.G != 20 || c.B != 30 || c.A != 255 {
		t.Errorf("RGB(10, 20, 30) has channels %d,%d,%d alpha %d", c.R, c.G, c.B, c.A)
	}
	if c := ui.RGBA(10, 20, 30, 128); c.R != 10 || c.G != 20 || c.B != 30 || c.A != 128 {
		t.Errorf("RGBA(10, 20, 30, 128) has channels %d,%d,%d alpha %d", c.R, c.G, c.B, c.A)
	}
	if ui.RGBA(10, 20, 30, 255) != ui.RGB(10, 20, 30) {
		t.Error("an opaque RGBA color differs from the RGB color with the same channels")
	}
}

func TestANSI16KeepsOnlyTheLowFourBitsOfItsIndex(t *testing.T) {
	if got := ui.ANSI16(9).Index; got != 9 {
		t.Errorf("ANSI16(9).Index = %d", got)
	}
	if ui.ANSI16(25) != ui.ANSI16(9) {
		t.Errorf("ANSI16(25) = %v, want ANSI16(9)", ui.ANSI16(25))
	}
	if got := ui.ANSI256(196).Index; got != 196 {
		t.Errorf("ANSI256(196).Index = %d", got)
	}
}

func TestColorsOfDifferentKindsAreNotEqual(t *testing.T) {
	same := []ui.Color{ui.ANSI16(9), ui.ANSI256(9), ui.RGB(255, 85, 85)}
	for i, a := range same {
		for _, b := range same[i+1:] {
			if a == b {
				t.Errorf("%v == %v although they are different kinds of color", a, b)
			}
		}
	}
	if ui.NoColor == ui.DefaultColor {
		t.Error("NoColor == DefaultColor")
	}
}

func TestHexParsesShortLongAndAlphaForms(t *testing.T) {
	cases := []struct {
		in   string
		want ui.Color
	}{
		{"#fff", ui.RGB(255, 255, 255)},
		{"abc", ui.RGB(0xaa, 0xbb, 0xcc)},
		{"#1a2b3c", ui.RGB(0x1a, 0x2b, 0x3c)},
		{"#1A2B3C", ui.RGB(0x1a, 0x2b, 0x3c)},
		{"1a2b3c80", ui.RGBA(0x1a, 0x2b, 0x3c, 0x80)},
		{"#1a2b3cff", ui.RGB(0x1a, 0x2b, 0x3c)},
		{"  #0f0\n", ui.RGB(0, 255, 0)},
	}
	for _, tc := range cases {
		if got := ui.Hex(tc.in); got != tc.want {
			t.Errorf("Hex(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestHexRejectsMalformedInput(t *testing.T) {
	for _, in := range []string{"", "#", "#12", "#1234", "#12345", "#1234567", "#zzzzzz", "#abg", "1a2b3c8z", "##fff", "0x123456"} {
		if got := ui.Hex(in); got != ui.NoColor {
			t.Errorf("Hex(%q) = %v, want NoColor", in, got)
		}
	}
}

func TestResolveRGBMapsPaletteColorsToTheirXtermValues(t *testing.T) {
	ansi16 := [16][3]uint8{
		{0, 0, 0}, {170, 0, 0}, {0, 170, 0}, {170, 85, 0}, {0, 0, 170}, {170, 0, 170}, {0, 170, 170}, {170, 170, 170},
		{85, 85, 85}, {255, 85, 85}, {85, 255, 85}, {255, 255, 85}, {85, 85, 255}, {255, 85, 255}, {85, 255, 255}, {255, 255, 255},
	}
	for i, want := range ansi16 {
		for _, c := range []ui.Color{ui.ANSI16(uint8(i)), ui.ANSI256(uint8(i))} {
			if r, g, b := c.ResolveRGB(); [3]uint8{r, g, b} != want {
				t.Errorf("%v.ResolveRGB() = %d,%d,%d, want %v", c, r, g, b, want)
			}
		}
	}
	cases := []struct {
		c    ui.Color
		want [3]uint8
	}{
		{ui.ANSI256(16), [3]uint8{0, 0, 0}},
		{ui.ANSI256(67), [3]uint8{95, 135, 175}},
		{ui.ANSI256(196), [3]uint8{255, 0, 0}},
		{ui.ANSI256(231), [3]uint8{255, 255, 255}},
		{ui.ANSI256(232), [3]uint8{8, 8, 8}},
		{ui.ANSI256(244), [3]uint8{128, 128, 128}},
		{ui.ANSI256(255), [3]uint8{238, 238, 238}},
		{ui.RGB(1, 2, 3), [3]uint8{1, 2, 3}},
		{ui.RGBA(1, 2, 3, 0), [3]uint8{1, 2, 3}},
	}
	for _, tc := range cases {
		if r, g, b := tc.c.ResolveRGB(); [3]uint8{r, g, b} != tc.want {
			t.Errorf("%v.ResolveRGB() = %d,%d,%d, want %v", tc.c, r, g, b, tc.want)
		}
	}
}

func TestWithAlphaReturnsAnRGBACopy(t *testing.T) {
	cases := []struct {
		c    ui.Color
		a    uint8
		want ui.Color
	}{
		{ui.RGB(1, 2, 3), 9, ui.RGBA(1, 2, 3, 9)},
		{ui.RGBA(1, 2, 3, 9), 255, ui.RGB(1, 2, 3)},
		{ui.ANSI16(9), 128, ui.RGBA(255, 85, 85, 128)},
		{ui.ANSI256(67), 0, ui.RGBA(95, 135, 175, 0)},
		{ui.NoColor, 128, ui.NoColor},
	}
	for _, tc := range cases {
		if got := tc.c.WithAlpha(tc.a); got != tc.want {
			t.Errorf("%v.WithAlpha(%d) = %v, want %v", tc.c, tc.a, got, tc.want)
		}
	}
}

func TestBlendOverKeepsAnOpaqueSource(t *testing.T) {
	for _, src := range []ui.Color{ui.RGB(200, 100, 50), ui.ANSI16(3), ui.ANSI256(67), ui.DefaultColor} {
		if got := src.BlendOver(ui.RGB(10, 20, 30)); got != src {
			t.Errorf("%v.BlendOver(#0a141e) = %v, want the source", src, got)
		}
	}
}

func TestBlendOverOfAnInvisibleSourceKeepsTheDestination(t *testing.T) {
	for _, src := range []ui.Color{ui.NoColor, ui.RGBA(200, 100, 50, 0)} {
		for _, dst := range []ui.Color{ui.RGB(10, 20, 30), ui.ANSI16(3), ui.NoColor} {
			if got := src.BlendOver(dst); got != dst {
				t.Errorf("%v.BlendOver(%v) = %v, want the destination", src, dst, got)
			}
		}
	}
}

func TestBlendOverMixesATranslucentSourceIntoAnOpaqueDestination(t *testing.T) {
	cases := []struct {
		src, dst, want ui.Color
	}{
		{ui.RGBA(255, 0, 0, 128), ui.RGB(0, 0, 255), ui.RGB(128, 0, 127)},
		{ui.RGBA(0, 0, 0, 51), ui.RGB(255, 255, 255), ui.RGB(204, 204, 204)},
		{ui.RGBA(255, 255, 255, 128), ui.ANSI16(4), ui.RGB(128, 128, 213)},
	}
	for _, tc := range cases {
		if got := tc.src.BlendOver(tc.dst); got != tc.want {
			t.Errorf("%v.BlendOver(%v) = %v, want %v", tc.src, tc.dst, got, tc.want)
		}
	}
}

func TestBlendOverComposesATranslucentDestination(t *testing.T) {
	got := ui.RGBA(255, 0, 0, 128).BlendOver(ui.RGBA(0, 0, 255, 128))
	if want := ui.RGBA(170, 0, 85, 192); got != want {
		t.Fatalf("half-transparent red over half-transparent blue = %v, want %v", got, want)
	}
}

func TestBlendOverAssumesADarkBackdropBehindAnUnsetDestination(t *testing.T) {
	src := ui.RGBA(255, 255, 255, 128)
	want := ui.RGB(137, 138, 142)
	for _, dst := range []ui.Color{ui.NoColor, ui.DefaultColor} {
		if got := src.BlendOver(dst); got != want {
			t.Errorf("%v.BlendOver(%v) = %v, want %v (blended over the dark backdrop)", src, dst, got, want)
		}
	}
}

func TestBlendOverBackdropStandsInForAnUnsetDestination(t *testing.T) {
	src := ui.RGBA(255, 0, 0, 128)
	blue := ui.RGB(0, 0, 255)
	cases := []struct {
		name                string
		dst, backdrop, want ui.Color
	}{
		{"no destination", ui.NoColor, blue, ui.RGB(128, 0, 127)},
		{"default destination", ui.DefaultColor, blue, ui.RGB(128, 0, 127)},
		{"set destination", blue, ui.RGB(255, 255, 255), ui.RGB(128, 0, 127)},
		{"unset backdrop", ui.NoColor, ui.DefaultColor, src.BlendOver(ui.NoColor)},
	}
	for _, tc := range cases {
		if got := src.BlendOverBackdrop(tc.dst, tc.backdrop); got != tc.want {
			t.Errorf("%s: BlendOverBackdrop(%v, %v) = %v, want %v", tc.name, tc.dst, tc.backdrop, got, tc.want)
		}
	}
}

func TestLerpInterpolatesEveryChannelAndAlpha(t *testing.T) {
	cases := []struct {
		from, to ui.Color
		t        float64
		want     ui.Color
	}{
		{ui.RGB(0, 0, 0), ui.RGB(255, 255, 255), 0.5, ui.RGB(128, 128, 128)},
		{ui.RGBA(0, 0, 0, 0), ui.RGB(200, 100, 50), 0.25, ui.RGBA(50, 25, 13, 64)},
		{ui.ANSI256(196), ui.ANSI16(0), 0.5, ui.RGB(128, 0, 0)},
	}
	for _, tc := range cases {
		if got := tc.from.Lerp(tc.to, tc.t); got != tc.want {
			t.Errorf("%v.Lerp(%v, %v) = %v, want %v", tc.from, tc.to, tc.t, got, tc.want)
		}
	}
}

func TestLerpReturnsTheEndpointsOutsideTheOpenInterval(t *testing.T) {
	from, to := ui.ANSI16(3), ui.ANSI256(67)
	for _, tc := range []struct {
		t    float64
		want ui.Color
	}{{-1, from}, {0, from}, {1, to}, {2, to}} {
		if got := from.Lerp(to, tc.t); got != tc.want {
			t.Errorf("Lerp(t=%v) = %v, want %v", tc.t, got, tc.want)
		}
		if got := from.LerpOKLCH(to, tc.t); got != tc.want {
			t.Errorf("LerpOKLCH(t=%v) = %v, want %v", tc.t, got, tc.want)
		}
	}
}

func TestLightenBlendsTowardWhiteAndDarkenTowardBlack(t *testing.T) {
	cases := []struct {
		name      string
		got, want ui.Color
	}{
		{"Lighten(0.5)", ui.RGB(40, 40, 40).Lighten(0.5), ui.RGB(148, 148, 148)},
		{"Lighten(1)", ui.RGB(40, 40, 40).Lighten(1), ui.RGB(255, 255, 255)},
		{"Lighten(0)", ui.RGB(40, 40, 40).Lighten(0), ui.RGB(40, 40, 40)},
		{"Darken(0.5)", ui.RGB(200, 200, 200).Darken(0.5), ui.RGB(100, 100, 100)},
		{"Darken(1)", ui.RGB(200, 200, 200).Darken(1), ui.RGB(0, 0, 0)},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}

func TestColorRampSpreadsStepsEvenlyAcrossTheStops(t *testing.T) {
	red, green, blue := ui.RGB(255, 0, 0), ui.RGB(0, 255, 0), ui.RGB(0, 0, 255)
	got := ui.ColorRamp(5, red, green, blue)
	want := []ui.Color{red, ui.RGB(128, 128, 0), green, ui.RGB(0, 128, 128), blue}
	if !slices.Equal(got, want) {
		t.Fatalf("ColorRamp(5, red, green, blue) = %v, want %v", got, want)
	}
}

func TestColorRampRepeatsASingleStop(t *testing.T) {
	a, b := ui.RGB(1, 2, 3), ui.RGB(4, 5, 6)
	if got := ui.ColorRamp(3, a); !slices.Equal(got, []ui.Color{a, a, a}) {
		t.Errorf("ColorRamp(3, a) = %v", got)
	}
	if got := ui.ColorRamp(1, a, b); !slices.Equal(got, []ui.Color{a}) {
		t.Errorf("ColorRamp(1, a, b) = %v", got)
	}
}

func TestColorRampWithoutStepsOrStopsIsNil(t *testing.T) {
	a := ui.RGB(1, 2, 3)
	for name, got := range map[string][]ui.Color{
		"ColorRamp(0, a, a)": ui.ColorRamp(0, a, a),
		"ColorRamp(-1, a)":   ui.ColorRamp(-1, a),
		"ColorRamp(3)":       ui.ColorRamp(3),
	} {
		if got != nil {
			t.Errorf("%s = %v, want nil", name, got)
		}
	}
}

func TestLuminanceWeighsChannelsByPerceivedBrightness(t *testing.T) {
	cases := []struct {
		c    ui.Color
		want float64
	}{
		{ui.RGB(0, 0, 0), 0},
		{ui.RGB(255, 255, 255), 1},
		{ui.RGB(255, 0, 0), 0.2126},
		{ui.RGB(0, 255, 0), 0.7152},
		{ui.RGB(0, 0, 255), 0.0722},
		{ui.ANSI16(15), 1},
	}
	for _, tc := range cases {
		if got := tc.c.Luminance(); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("%v.Luminance() = %v, want %v", tc.c, got, tc.want)
		}
	}
}

func TestContrastRatioFollowsWCAG(t *testing.T) {
	black, white := ui.RGB(0, 0, 0), ui.RGB(255, 255, 255)
	cases := []struct {
		a, b ui.Color
		want float64
	}{
		{white, black, 21},
		{black, white, 21},
		{ui.ANSI16(15), ui.ANSI16(0), 21},
		{ui.Hex("#777777"), white, 4.48},
		{ui.RGB(10, 200, 30), ui.RGB(10, 200, 30), 1},
	}
	for _, tc := range cases {
		if got := tc.a.ContrastRatio(tc.b); math.Abs(got-tc.want) > 0.005 {
			t.Errorf("%v.ContrastRatio(%v) = %.4f, want %.2f", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestToOKLCHMatchesReferenceCoordinates(t *testing.T) {
	cases := []struct {
		c          ui.Color
		l, ch, hue float64
	}{
		{ui.RGB(255, 0, 0), 0.62796, 0.25768, 29.2339},
		{ui.RGB(0, 255, 0), 0.86644, 0.29483, 142.4953},
		{ui.RGB(0, 0, 255), 0.45201, 0.31321, 264.0520},
		{ui.ANSI16(15), 1, 0, 0},
		{ui.RGB(0, 0, 0), 0, 0, 0},
	}
	for _, tc := range cases {
		l, ch, h, a := tc.c.ToOKLCH()
		if math.Abs(l-tc.l) > 1e-4 || math.Abs(ch-tc.ch) > 1e-4 || (tc.ch > 0 && math.Abs(h-tc.hue) > 1e-3) || a != 1 {
			t.Errorf("%v.ToOKLCH() = (%.5f, %.5f, %.4f, %v), want (%v, %v, %v, 1)", tc.c, l, ch, h, a, tc.l, tc.ch, tc.hue)
		}
	}
}

func TestToOKLCHReportsAlpha(t *testing.T) {
	if _, _, _, a := ui.RGBA(10, 20, 30, 51).ToOKLCH(); math.Abs(a-0.2) > 1e-9 {
		t.Errorf("RGBA alpha 51 converts to OKLCH alpha %v, want 0.2", a)
	}
	if _, _, _, a := ui.ANSI16(3).ToOKLCH(); a != 1 {
		t.Errorf("a palette color converts to OKLCH alpha %v, want 1", a)
	}
}

func TestToOKLCHOfNoColorIsZero(t *testing.T) {
	if l, ch, h, a := ui.NoColor.ToOKLCH(); l != 0 || ch != 0 || h != 0 || a != 0 {
		t.Fatalf("NoColor.ToOKLCH() = (%v, %v, %v, %v), want zeros", l, ch, h, a)
	}
}

func TestOKLCHRoundTripsSRGBColorsExactly(t *testing.T) {
	for r := 0; r <= 255; r += 17 {
		for g := 0; g <= 255; g += 17 {
			for b := 0; b <= 255; b += 17 {
				c := ui.RGBA(uint8(r), uint8(g), uint8(b), uint8(255-r))
				l, ch, h, a := c.ToOKLCH()
				if back := ui.OKLCHA(l, ch, h, a); back != c {
					t.Fatalf("%v -> OKLCH(%v, %v, %v, %v) -> %v", c, l, ch, h, a, back)
				}
			}
		}
	}
	if c := ui.RGB(88, 166, 255); ui.OKLCHA(c.ToOKLCH()) != c {
		t.Fatalf("%v does not survive an OKLCH round trip", c)
	}
}

func TestOKLCHClampsOutOfGamutColors(t *testing.T) {
	if got := ui.OKLCH(0.5, 5, 0); got != ui.RGB(255, 0, 0) {
		t.Errorf("OKLCH(0.5, 5, 0) = %v, want every channel clamped to pure red", got)
	}
	c := ui.OKLCH(0.8, 0.45, 130)
	if _, ch, _, _ := c.ToOKLCH(); ch >= 0.45 {
		t.Errorf("OKLCH(0.8, 0.45, 130) = %v has chroma %v, want less than the out-of-gamut 0.45", c, ch)
	}
	if saturated := func(v uint8) bool { return v == 0 || v == 255 }; !saturated(c.R) && !saturated(c.G) && !saturated(c.B) {
		t.Errorf("OKLCH(0.8, 0.45, 130) = %v, want a channel clamped to 0 or 255", c)
	}
}

func TestOKLCHClampsLightnessChromaAndAlpha(t *testing.T) {
	cases := []struct {
		name      string
		got, want ui.Color
	}{
		{"lightness 0", ui.OKLCH(0, 0.2, 100), ui.RGB(0, 0, 0)},
		{"negative lightness", ui.OKLCH(-1, 0.2, 100), ui.RGB(0, 0, 0)},
		{"lightness 1", ui.OKLCH(1, 0.2, 100), ui.RGB(255, 255, 255)},
		{"lightness above 1", ui.OKLCH(1.5, 0.2, 100), ui.RGB(255, 255, 255)},
		{"negative chroma", ui.OKLCH(0.6, -1, 50), ui.OKLCH(0.6, 0, 0)},
		{"half alpha", ui.OKLCHA(0, 0, 0, 0.5), ui.RGBA(0, 0, 0, 128)},
		{"alpha above 1", ui.OKLCHA(0, 0, 0, 2), ui.RGB(0, 0, 0)},
		{"negative alpha", ui.OKLCHA(0, 0, 0, -1), ui.RGBA(0, 0, 0, 0)},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, tc.got, tc.want)
		}
	}
	if gray := ui.OKLCH(0.6, -1, 50); gray.R != gray.G || gray.G != gray.B {
		t.Errorf("OKLCH with no chroma = %v, want a gray", gray)
	}
}

func TestOKLCHNormalizesTheHue(t *testing.T) {
	want := ui.OKLCH(0.6, 0.1, 30)
	for _, h := range []float64{390, -330, 30 + 360*5} {
		if got := ui.OKLCH(0.6, 0.1, h); got != want {
			t.Errorf("OKLCH(0.6, 0.1, %v) = %v, want %v (hue 30)", h, got, want)
		}
	}
	zero := ui.OKLCH(0.6, 0.1, 0)
	for _, h := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if got := ui.OKLCH(0.6, 0.1, h); got != zero {
			t.Errorf("OKLCH(0.6, 0.1, %v) = %v, want %v (hue 0)", h, got, zero)
		}
	}
}

func TestLerpOKLCHTakesTheShorterHueArc(t *testing.T) {
	red, blue := ui.OKLCH(0.6, 0.2, 25), ui.OKLCH(0.5, 0.2, 260)
	for _, mid := range []ui.Color{red.LerpOKLCH(blue, 0.5), blue.LerpOKLCH(red, 0.5)} {
		l, _, h, _ := mid.ToOKLCH()
		if math.Abs(l-0.55) > 0.01 || math.Abs(h-322.5) > 3 {
			t.Errorf("midpoint of red (hue 25) and blue (hue 260) = %v with lightness %.3f hue %.1f, want lightness 0.55 hue 322.5 (through magenta)", mid, l, h)
		}
	}
}

func TestLerpOKLCHKeepsTheHueOfTheChromaticEndpoint(t *testing.T) {
	white, blue := ui.RGB(255, 255, 255), ui.RGB(0, 0, 255)
	_, _, blueHue, _ := blue.ToOKLCH()
	for _, mid := range []ui.Color{white.LerpOKLCH(blue, 0.5), blue.LerpOKLCH(white, 0.5)} {
		if _, _, h, _ := mid.ToOKLCH(); math.Abs(h-blueHue) > 3 {
			t.Errorf("midpoint of white and blue = %v with hue %.1f, want blue's hue %.1f", mid, h, blueHue)
		}
	}
	if gray := ui.RGB(0, 0, 0).LerpOKLCH(white, 0.5); gray.R != gray.G || gray.G != gray.B {
		t.Errorf("midpoint of black and white = %v, want a gray", gray)
	}
}

func TestLerpOKLCHInterpolatesAlpha(t *testing.T) {
	if got, want := ui.RGBA(255, 0, 0, 0).LerpOKLCH(ui.RGB(255, 0, 0), 0.5), ui.RGBA(255, 0, 0, 128); got != want {
		t.Fatalf("midpoint of transparent and opaque red = %v, want %v", got, want)
	}
}

func TestTrueColorTerminalShowsExactColors(t *testing.T) {
	cases := []struct {
		c    ui.Color
		want utils.VTColor
	}{
		{ui.RGB(200, 100, 50), utils.VTColor{Kind: 1, R: 200, G: 100, B: 50}},
		{ui.ANSI256(67), utils.VTColor{Kind: 2, Idx: 67}},
		{ui.ANSI16(9), utils.VTColor{Kind: 2, Idx: 9}},
		{ui.DefaultColor, utils.VTColor{}},
	}
	for _, tc := range cases {
		cell := colorShownOnTerminal(t, ui.ProfileTrueColor, tc.c)
		if cell.FG != tc.want || cell.BG != tc.want {
			t.Errorf("%v is shown as foreground %+v, background %+v; want %+v", tc.c, cell.FG, cell.BG, tc.want)
		}
	}
}

func TestANSI256TerminalShowsTheNearestPaletteColor(t *testing.T) {
	cases := []struct {
		c    ui.Color
		want uint8
	}{
		{ui.RGB(255, 0, 0), 196},
		{ui.RGB(0, 255, 0), 46},
		{ui.RGB(0, 0, 255), 21},
		{ui.RGB(255, 255, 0), 226},
		{ui.RGB(0, 255, 255), 51},
		{ui.RGB(255, 0, 255), 201},
		{ui.RGB(0, 0, 0), 16},
		{ui.RGB(255, 255, 255), 231},
		{ui.RGB(95, 135, 175), 67},
		{ui.RGB(200, 100, 50), 167},
		{ui.RGB(8, 8, 8), 232},
		{ui.RGB(100, 100, 100), 241},
		{ui.RGB(128, 128, 128), 244},
		{ui.RGB(238, 238, 238), 255},
		{ui.ANSI256(100), 100},
		{ui.ANSI16(9), 9},
	}
	for _, tc := range cases {
		cell := colorShownOnTerminal(t, ui.ProfileANSI256, tc.c)
		want := utils.VTColor{Kind: 2, Idx: tc.want}
		if cell.FG != want || cell.BG != want {
			t.Errorf("%v is shown as foreground %+v, background %+v; want palette color %d", tc.c, cell.FG, cell.BG, tc.want)
		}
	}
}

func TestANSI16TerminalShowsTheNearestOfSixteenColors(t *testing.T) {
	cases := []struct {
		c    ui.Color
		want uint8
	}{
		{ui.RGB(255, 0, 0), 1},
		{ui.RGB(0, 255, 0), 2},
		{ui.RGB(0, 0, 255), 4},
		{ui.RGB(0, 0, 0), 0},
		{ui.RGB(255, 255, 255), 15},
		{ui.RGB(170, 170, 170), 7},
		{ui.RGB(128, 128, 128), 7},
		{ui.RGB(127, 127, 127), 8},
		{ui.RGB(255, 255, 85), 11},
		{ui.ANSI16(9), 9},
		{ui.ANSI256(196), 1},
		{ui.ANSI256(232), 0},
	}
	for _, tc := range cases {
		cell := colorShownOnTerminal(t, ui.ProfileANSI16, tc.c)
		want := utils.VTColor{Kind: 2, Idx: tc.want}
		if cell.FG != want || cell.BG != want {
			t.Errorf("%v is shown as foreground %+v, background %+v; want palette color %d", tc.c, cell.FG, cell.BG, tc.want)
		}
	}
}

func TestColorlessTerminalIsSentAttributesButNoColors(t *testing.T) {
	h := utils.Render(t, ui.Text("x", ui.Style{FG: ui.RGB(255, 0, 0), BG: ui.ANSI16(4), Attrs: ui.AttrBold}),
		utils.WithSize(1, 1), utils.WithCapabilities(ui.Capabilities{ColorProfile: ui.ProfileNone}))
	vt := utils.NewVT(1, 1)
	vt.Feed(h.Terminal().TakeOutput())
	if cell := vt.At(0, 0); cell.Str != "x" || cell.FG != (utils.VTColor{}) || cell.BG != (utils.VTColor{}) || cell.Attrs != ui.AttrBold {
		t.Fatalf("a terminal without colors shows %+v, want a bold x in the default colors", cell)
	}
}

func FuzzColorParsingAndOps(f *testing.F) {
	f.Add("#ff00aa", uint8(10), uint8(20), uint8(30), uint8(128))
	f.Add("abc", uint8(255), uint8(255), uint8(255), uint8(255))
	f.Add("11223344", uint8(0), uint8(0), uint8(0), uint8(0))
	f.Add("invalid", uint8(50), uint8(100), uint8(150), uint8(64))

	f.Fuzz(func(t *testing.T, hex string, r, g, b, a uint8) {
		c := ui.Hex(hex)
		if c.IsSet() && ui.Hex(c.String()) != c {
			t.Fatalf("Hex(%q) = %v, which does not parse back from its String()", hex, c)
		}

		col := ui.RGBA(r, g, b, a)
		l, ch, h, al := col.ToOKLCH()
		if l < 0 || l > 1 || ch < 0 || h < 0 || h >= 360 || al < 0 || al > 1 {
			t.Fatalf("%v.ToOKLCH() = (%v, %v, %v, %v) is out of range", col, l, ch, h, al)
		}
		if back := ui.OKLCHA(l, ch, h, al); back != col {
			t.Fatalf("%v -> OKLCH(%v, %v, %v, %v) -> %v", col, l, ch, h, al, back)
		}

		dst := ui.RGB(r, g, b)
		blended := c.BlendOver(dst)
		mixed := c.Lerp(col, 0.5)
		if !blended.IsOpaque() {
			t.Fatalf("%v.BlendOver(%v) = %v is not opaque", c, dst, blended)
		}
		between := func(v, x, y uint8) bool { return min(x, y) <= v && v <= max(x, y) }
		for i, ch := range [][3]uint8{{c.R, r, blended.R}, {c.G, g, blended.G}, {c.B, b, blended.B}} {
			if !between(ch[2], ch[0], ch[1]) {
				t.Fatalf("%v.BlendOver(%v) = %v: channel %d is outside the source and destination", c, dst, blended, i)
			}
		}
		for i, ch := range [][3]uint8{{c.R, r, mixed.R}, {c.G, g, mixed.G}, {c.B, b, mixed.B}} {
			if !between(ch[2], ch[0], ch[1]) {
				t.Fatalf("%v.Lerp(%v, 0.5) = %v: channel %d is outside the endpoints", c, col, mixed, i)
			}
		}

		if cr := col.ContrastRatio(c); cr < 1 || cr > 21 || cr != c.ContrastRatio(col) {
			t.Fatalf("ContrastRatio(%v, %v) = %v, want a symmetric ratio in [1, 21]", col, c, cr)
		}

		if fg := colorShownOnTerminal(t, ui.ProfileANSI256, col).FG; fg.Kind != 2 {
			t.Fatalf("%v is shown as %+v on a 256-color terminal, want a palette color", col, fg)
		}
		if fg := colorShownOnTerminal(t, ui.ProfileANSI16, col).FG; fg.Kind != 2 || fg.Idx > 15 {
			t.Fatalf("%v is shown as %+v on a 16-color terminal, want one of the 16 colors", col, fg)
		}
	})
}

// colorShownOnTerminal renders an "x" in color c (foreground and background) on a terminal with
// the given color profile and returns the cell the terminal shows.
func colorShownOnTerminal(t *testing.T, profile ui.ColorProfile, c ui.Color) utils.VTCell {
	t.Helper()
	h := utils.Render(t, ui.Text("x", ui.Style{FG: c, BG: c}), utils.WithSize(1, 1),
		utils.WithCapabilities(ui.Capabilities{ColorProfile: profile}))
	vt := utils.NewVT(1, 1)
	vt.Feed(h.Terminal().TakeOutput())
	return vt.At(0, 0)
}

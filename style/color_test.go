package style

import (
	"math"
	"testing"
)

func TestColorConstructorsAndKinds(t *testing.T) {
	if c := NoColor; c.Kind != ColorNone || c.IsSet() {
		t.Fatalf("NoColor = %+v, want unset ColorNone", c)
	}
	if c := Default; c.Kind != ColorDefault || !c.IsSet() {
		t.Fatalf("Default = %+v, want set ColorDefault", c)
	}
	if c := ANSI16(9); c.Kind != ColorANSI16 || c.Index != 9 || !c.IsSet() {
		t.Fatalf("ANSI16(9) = %+v", c)
	}
	if c := ANSI256(196); c.Kind != ColorANSI256 || c.Index != 196 || !c.IsSet() {
		t.Fatalf("ANSI256(196) = %+v", c)
	}
	if c := RGB(10, 20, 30); c.Kind != ColorRGB || c.R != 10 || c.G != 20 || c.B != 30 || c.A != 255 || !c.IsOpaque() {
		t.Fatalf("RGB(10,20,30) = %+v", c)
	}
	if c := RGBA(10, 20, 30, 128); c.Kind != ColorRGB || c.A != 128 || c.IsOpaque() {
		t.Fatalf("RGBA(10,20,30,128) = %+v", c)
	}
}

func TestHexParsing(t *testing.T) {
	cases := []struct {
		in   string
		want Color
	}{
		{"#fff", RGB(255, 255, 255)},
		{"abc", RGB(0xaa, 0xbb, 0xcc)},
		{"#1234", NoColor},
		{"#1a2b3c", RGB(0x1a, 0x2b, 0x3c)},
		{"1a2b3c80", RGBA(0x1a, 0x2b, 0x3c, 0x80)},
		{"", NoColor},
		{"#zzzzzz", NoColor},
		{"#12345", NoColor},
	}
	for _, tc := range cases {
		if got := Hex(tc.in); got != tc.want {
			t.Errorf("Hex(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

func TestBlendOverAndBackdrop(t *testing.T) {
	fg := RGBA(200, 100, 50, 0)
	bg := RGB(10, 20, 30)
	if got := fg.BlendOver(bg); got != bg {
		t.Fatalf("zero alpha BlendOver = %+v, want %+v", got, bg)
	}

	opaqueFg := RGB(200, 100, 50)
	if got := opaqueFg.BlendOver(bg); got != opaqueFg {
		t.Fatalf("opaque BlendOver = %+v, want %+v", got, opaqueFg)
	}

	halfFg := RGBA(255, 0, 0, 128)
	halfBg := RGBA(0, 0, 255, 128)
	res := halfFg.BlendOverBackdrop(halfBg, RGB(0, 255, 0))
	if res.Kind != ColorRGB || res.A <= halfFg.A {
		t.Fatalf("BlendOverBackdrop unexpected result: %+v", res)
	}
	if res.R <= res.B {
		t.Fatalf("expected foreground red dominance over backdrop blue: %+v", res)
	}
}

func TestLerpColorRampLuminanceContrastAndQuantize(t *testing.T) {
	a := RGB(0, 0, 0)
	b := RGB(255, 255, 255)
	mid := a.Lerp(b, 0.5)
	if mid.R < 120 || mid.R > 135 {
		t.Fatalf("Lerp midpoint = %+v", mid)
	}

	if got := ColorRamp(0, a, b); got != nil {
		t.Fatalf("ColorRamp(0) = %v, want nil", got)
	}
	if got := ColorRamp(3); got != nil {
		t.Fatalf("ColorRamp(3) with 0 stops = %v, want nil", got)
	}
	single := ColorRamp(3, a)
	if len(single) != 3 || single[0] != a || single[2] != a {
		t.Fatalf("ColorRamp single stop = %v", single)
	}
	ramp := ColorRamp(5, RGB(255, 0, 0), RGB(0, 255, 0), RGB(0, 0, 255))
	if len(ramp) != 5 || ramp[0] != RGB(255, 0, 0) || ramp[2] != RGB(0, 255, 0) || ramp[4] != RGB(0, 0, 255) {
		t.Fatalf("ColorRamp(5) = %v", ramp)
	}

	if lum := a.Luminance(); lum != 0 {
		t.Fatalf("black luminance = %v, want 0", lum)
	}
	if lum := b.Luminance(); math.Abs(lum-1.0) > 1e-6 {
		t.Fatalf("white luminance = %v, want 1", lum)
	}
	if cr := b.ContrastRatio(a); math.Abs(cr-21.0) > 0.05 {
		t.Fatalf("black/white ContrastRatio = %v, want ~21", cr)
	}

	lighter := RGB(40, 40, 40).Lighten(0.5)
	if lighter.R <= 40 {
		t.Fatalf("Lighten did not brighten: %+v", lighter)
	}
	darker := RGB(200, 200, 200).Darken(0.5)
	if darker.R >= 200 {
		t.Fatalf("Darken did not darken: %+v", darker)
	}

	if idx := RGB(255, 0, 0).ToANSI256(); idx != 196 {
		t.Fatalf("red ToANSI256 = %d, want 196", idx)
	}
	if idx := RGB(255, 0, 0).ToANSI16(); idx != 1 && idx != 9 {
		t.Fatalf("red ToANSI16 = %d, want 1 or 9", idx)
	}
}

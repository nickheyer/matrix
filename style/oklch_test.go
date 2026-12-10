package style

import (
	"math"
	"testing"
)

func TestOKLCHConstructorsAndRoundTrip(t *testing.T) {
	if TransparentOKLCH.A != 0 {
		t.Fatalf("TransparentOKLCH alpha = %v, want 0", TransparentOKLCH.A)
	}
	c := OKLCH(0.65, 0.18, 145)
	if c.A != 1 {
		t.Fatalf("OKLCH alpha = %v, want 1", c.A)
	}
	ca := OKLCHA(0.65, 0.18, 145, 0.5)
	if ca.A != 0.5 {
		t.Fatalf("OKLCHA alpha = %v, want 0.5", ca.A)
	}

	sc := RGB(88, 166, 255)
	ok := FromColor(sc)
	back := ok.ToColor()
	if math.Abs(float64(int(back.R)-int(sc.R))) > 1 ||
		math.Abs(float64(int(back.G)-int(sc.G))) > 1 ||
		math.Abs(float64(int(back.B)-int(sc.B))) > 1 {
		t.Fatalf("OKLCH roundtrip %+v -> %+v -> %+v", sc, ok, back)
	}

	if got := FromColor(NoColor); got != TransparentOKLCH {
		t.Fatalf("FromColor(NoColor) = %+v, want TransparentOKLCH", got)
	}
}

func TestOKLCHGamutLabAndMix(t *testing.T) {
	in := FromSRGB(0.25, 0.6, 0.85, 1)
	if !in.InGamut() {
		t.Fatalf("valid sRGB %+v should be in gamut", in)
	}
	r, g, b, a := in.ToSRGB()
	if math.Abs(r-0.25) > 0.01 || math.Abs(g-0.6) > 0.01 || math.Abs(b-0.85) > 0.01 || a != 1 {
		t.Fatalf("ToSRGB mismatch: (%v,%v,%v,%v)", r, g, b, a)
	}

	out := OKLCH(0.8, 0.45, 130)
	if out.InGamut() {
		t.Fatalf("high-chroma OKLCH %+v should be out of sRGB gamut", out)
	}
	lr, lg, lb := out.ToLinearSRGBRaw()
	if lr <= 1 && lg <= 1 && lb <= 1 && lr >= 0 && lg >= 0 && lb >= 0 {
		t.Fatalf("expected raw linear sRGB out of [0,1]: (%v,%v,%v)", lr, lg, lb)
	}

	l, la, lb2 := in.ToOKLab()
	rebuilt := FromOKLab(l, la, lb2, 1)
	if math.Abs(rebuilt.L-in.L) > 1e-6 || math.Abs(rebuilt.C-in.C) > 1e-6 {
		t.Fatalf("FromOKLab roundtrip mismatch: %+v vs %+v", rebuilt, in)
	}

	red := OKLCH(0.6, 0.2, 25)
	blue := OKLCH(0.5, 0.2, 260)
	mixed := MixSRGB(red, blue, 0.5)
	mixObj := NewSRGBMix(red, blue)
	if mixObj.At(0.5) != mixed {
		t.Fatalf("SRGBMix.At(0.5) = %+v, want %+v", mixObj.At(0.5), mixed)
	}

	fg := OKLCHA(0.9, 0.05, 90, 0.5)
	bg := OKLCH(0.2, 0.05, 240)
	blended := fg.BlendOver(bg)
	if blended.A <= 0.5 || blended.L <= bg.L || blended.L >= fg.L {
		t.Fatalf("BlendOver unexpected result: %+v", blended)
	}
}

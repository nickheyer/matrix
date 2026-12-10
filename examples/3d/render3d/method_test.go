package render3d

import (
	"errors"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestMethodResolution(t *testing.T) {
	kitty := term.Capabilities{KittyGraphics: true, Sixel: true}
	sixel := term.Capabilities{Sixel: true}
	none := term.Capabilities{}
	cases := []struct {
		m                    Method
		onKitty, onSixel, on Method
	}{
		{MethodAuto, MethodKitty, MethodSixel, MethodHalfBlock},
		{MethodKitty, MethodKitty, MethodSixel, MethodHalfBlock},
		{MethodSixel, MethodSixel, MethodSixel, MethodHalfBlock},
		{MethodBraille, MethodBraille, MethodBraille, MethodBraille},
		{Method(99), MethodHalfBlock, MethodHalfBlock, MethodHalfBlock},
	}
	for _, c := range cases {
		if c.m.Resolve(kitty) != c.onKitty || c.m.Resolve(sixel) != c.onSixel || c.m.Resolve(none) != c.on {
			t.Errorf("%v resolves to %v / %v / %v", c.m, c.m.Resolve(kitty), c.m.Resolve(sixel), c.m.Resolve(none))
		}
	}
	names := map[string]bool{}
	for _, m := range append(Methods(), MethodAuto) {
		names[m.String()] = true
		if err := m.Available(kitty); err != nil {
			t.Errorf("%v unavailable on a full terminal: %v", m, err)
		}
	}
	if len(names) != 8 {
		t.Fatalf("method names %v", names)
	}
	for _, m := range []Method{MethodKitty, MethodSixel} {
		if err := m.Available(none); !errors.Is(err, ErrMethodUnavailable) {
			t.Errorf("%v on a plain terminal: %v", m, err)
		}
	}
	for m, want := range map[Method][2]int{MethodASCII: {1, 1}, MethodBraille: {2, 4}, MethodSextant: {2, 3}, MethodQuadrant: {2, 2}, MethodHalfBlock: {1, 2}, MethodKitty: {8, 16}, MethodSixel: {8, 16}} {
		if sx, sy := m.Subcells(kitty); sx != want[0] || sy != want[1] {
			t.Errorf("%v subcells %dx%d", m, sx, sy)
		}
	}
	for _, s := range Shadings() {
		if s.String() == "" {
			t.Fatal("unnamed shading")
		}
	}
	if UpZ.String() != "Z" || UpY.String() != "Y" {
		t.Fatal("up axis names")
	}
}

func TestInkAndTone(t *testing.T) {
	if c := ink(0, 0, 0, true); c != style.RGB(255, 255, 255) {
		t.Fatalf("black ink on dark %v", c)
	}
	if c := ink(100, 50, 0, false); c.R != 110 || c.G != 55 {
		t.Fatalf("ink on light %v", c)
	}
	if dark, light := tone(255, 255, 255, 255, 0, 1, true), tone(255, 255, 255, 255, 0, 1, false); dark <= light {
		t.Fatalf("white is %v ink on dark and %v on light", dark, light)
	}
	flat := term.NewPixelBuffer(4, 4)
	flat.Clear(style.RGB(90, 90, 90))
	if lo, hi := lumaRange(flat); hi-lo < 0.05 {
		t.Fatalf("flat image range %v..%v", lo, hi)
	}
	if lo, hi := lumaRange(term.NewPixelBuffer(4, 4)); lo != 0 || hi != 1 {
		t.Fatal("empty image range")
	}
	if toSRGB8(-1) != 0 || toSRGB8(2) != 255 || toSRGB8(float32(0.5)) != 188 {
		t.Fatal("sRGB encoding")
	}
}

func TestDitherKeepsSilhouetteAndClearsTheRest(t *testing.T) {
	pb, _ := render(Cube(), 64, 64, DefaultCamera(), Options{Samples: 2})
	mask := dither(pb, true, false, nil)
	lit, edge := 0, 0
	for y := range pb.Height {
		for x := range pb.Width {
			a := alphaAt(pb, x, y)
			if a != 0 && a != 255 {
				t.Fatalf("dithered pixel alpha %d", a)
			}
			if a == 255 {
				lit++
			}
			if mask[y*64+x] && outline(mask, x, y, 64, 64) && a == 255 {
				edge++
			}
		}
	}
	if lit == 0 || edge == 0 {
		t.Fatalf("%d lit dots, %d on the outline", lit, edge)
	}
}

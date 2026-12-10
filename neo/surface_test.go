package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestElevationAndEnumHelpers(t *testing.T) {
	if neo.ModeLight.String() != "light" || neo.ModeDark.String() != "dark" {
		t.Fatal("unexpected Mode strings")
	}
	s := neo.SourceTopLeft
	seen := map[neo.LightSource]bool{}
	for range 4 {
		seen[s] = true
		if s.String() == "" || s.Angle()%90 != 0 {
			t.Fatalf("bad source %v", s)
		}
		s = s.Next()
	}
	if len(seen) != 4 || s != neo.SourceTopLeft {
		t.Fatal("LightSource.Next did not cycle cleanly through all 4 corners")
	}

	tr := neo.TransitionNone
	for range 4 {
		if tr.String() == "" {
			t.Fatal("empty transition string")
		}
		tr = tr.Next()
	}
	if tr != neo.TransitionNone {
		t.Fatal("Transition.Next did not wrap")
	}

	for _, r := range []neo.Radius{neo.RadiusNM, neo.RadiusNone, neo.RadiusSM, neo.RadiusLG, neo.RadiusPill} {
		if r.String() == "" {
			t.Fatal("empty radius string")
		}
	}
	for _, c := range []neo.ColorRole{neo.ColorDefault, neo.ColorPrimary, neo.ColorSecondary, neo.ColorSuccess, neo.ColorWarning, neo.ColorError} {
		if c.String() == "" {
			t.Fatal("empty color role string")
		}
	}

	if neo.CoerceElevation(9, 0, 0) != 5 || neo.CoerceElevation(-9, 0, 0) != -5 || neo.CoerceElevation(2, 3, 1) != 2 {
		t.Fatal("CoerceElevation bounds failed")
	}
	if neo.ResolveElevation(3, -1, -2, true, false) != 2 {
		t.Fatal("ResolveElevation hover failed")
	}
	if neo.ResolveElevation(3, -1, -2, true, true) != -2 {
		t.Fatal("ResolveElevation active override failed")
	}
}

func TestPaintSurfaceAllModes(t *testing.T) {
	for _, pal := range []neo.Palette{neo.DefaultLightPalette(), neo.DefaultDarkPalette()} {
		rect := term.Rect{X: 1, Y: 1, W: 14, H: 6}

		// Sweep elevations -5..+5.
		for elev := -5; elev <= 5; elev++ {
			buf := term.NewBuffer(20, 10)
			buf.Clear(pal.BG.ToStyleColor())
			neo.PaintSurface(buf, rect, neo.SurfaceVisual{Elevation: elev, Rounded: neo.RadiusNone}, pal, neo.SourceTopLeft)
			if elev != 0 && buf.At(1, 1).Rune == ' ' {
				t.Fatalf("elev %d did not draw top-left border corner", elev)
			}
		}

		// Pressed mode: recessed directional rim in RenderText with zero corner BG smudge,
		// and 4 dual-shadow pixel strips in Kitty Pixel mode.
		bufPressed := term.NewBuffer(20, 10)
		bufPressed.Clear(pal.BG.ToStyleColor())
		neo.PaintSurface(bufPressed, rect, neo.SurfaceVisual{Elevation: -2, Pressed: true, RenderMode: neo.RenderText}, pal, neo.SourceTopLeft)
		if bufPressed.At(8, 1).FG.Luminance() >= bufPressed.At(8, 6).FG.Luminance() {
			t.Fatalf("pressed (%s): expected recessed top border lum < bottom border lum", pal.Mode)
		}
		if bufPressed.At(1, 1).BG != pal.BG.ToStyleColor() || bufPressed.At(14, 6).BG != pal.BG.ToStyleColor() {
			t.Fatalf("pressed (%s): expected zero corner BG smudge in RenderText, got TL=%v BR=%v", pal.Mode, bufPressed.At(1, 1).BG, bufPressed.At(14, 6).BG)
		}

		// Convex mode: luminance ramp brighter near light source than away from light source.
		bufConvex := term.NewBuffer(20, 10)
		bufConvex.Clear(pal.BG.ToStyleColor())
		neo.PaintSurface(bufConvex, rect, neo.SurfaceVisual{Elevation: 4, Convex: true}, pal, neo.SourceTopLeft)
		nearCenter := bufConvex.At(2, 2).BG.Luminance()
		farCenter := bufConvex.At(13, 5).BG.Luminance()
		if nearCenter <= farCenter {
			t.Fatalf("convex (%s): expected near-light interior BG (%.3f) > far interior (%.3f)", pal.Mode, nearCenter, farCenter)
		}

		// Glass mode: lit edges only! For TopLeft, top & left drawn, right & bottom open.
		for _, src := range []neo.LightSource{neo.SourceTopLeft, neo.SourceTopRight, neo.SourceBottomRight, neo.SourceBottomLeft} {
			bufGlass := term.NewBuffer(20, 10)
			bufGlass.Clear(pal.Primary.ToStyleColor())
			neo.PaintSurface(bufGlass, rect, neo.SurfaceVisual{Elevation: 2, Glass: true, Tinted: true, Color: neo.ColorSecondary}, pal, src)
			hasTop := bufGlass.At(7, 1).Rune != ' '
			hasBottom := bufGlass.At(7, 6).Rune != ' '
			hasLeft := bufGlass.At(1, 3).Rune != ' '
			hasRight := bufGlass.At(14, 3).Rune != ' '
			switch src {
			case neo.SourceTopLeft:
				if !hasTop || !hasLeft || hasRight || hasBottom {
					t.Fatalf("glass TopLeft edge mismatch: top=%v left=%v right=%v bottom=%v", hasTop, hasLeft, hasRight, hasBottom)
				}
			case neo.SourceTopRight:
				if !hasTop || !hasRight || hasLeft || hasBottom {
					t.Fatalf("glass TopRight edge mismatch: top=%v right=%v left=%v bottom=%v", hasTop, hasRight, hasLeft, hasBottom)
				}
			case neo.SourceBottomRight:
				if !hasBottom || !hasRight || hasTop || hasLeft {
					t.Fatalf("glass BottomRight edge mismatch: bottom=%v right=%v top=%v left=%v", hasBottom, hasRight, hasTop, hasLeft)
				}
			case neo.SourceBottomLeft:
				if !hasBottom || !hasLeft || hasTop || hasRight {
					t.Fatalf("glass BottomLeft edge mismatch: bottom=%v left=%v top=%v right=%v", hasBottom, hasLeft, hasTop, hasRight)
				}
			}
		}

		// Filled, Flat, Borderless, Skeleton, 1-row, 2-row, nil/empty.
		bufMisc := term.NewBuffer(20, 10)
		bufMisc.Clear(pal.BG.ToStyleColor())
		neo.PaintSurface(bufMisc, rect, neo.SurfaceVisual{Elevation: 2, Filled: true, Color: neo.ColorPrimary, Focused: true}, pal, neo.SourceTopLeft)
		neo.PaintSurface(bufMisc, term.Rect{X: 1, Y: 8, W: 10, H: 1}, neo.SurfaceVisual{Elevation: 1, Rounded: neo.RadiusPill}, pal, neo.SourceTopLeft)
		neo.PaintSurface(bufMisc, term.Rect{X: 1, Y: 8, W: 10, H: 2}, neo.SurfaceVisual{Elevation: 0, Hovered: true}, pal, neo.SourceTopLeft)
		neo.PaintSurface(bufMisc, rect, neo.SurfaceVisual{Skeleton: true, PulsePhase: 0.25}, pal, neo.SourceTopLeft)
		neo.PaintSurface(nil, rect, neo.SurfaceVisual{}, pal, neo.SourceTopLeft)
		neo.PaintSurface(bufMisc, term.Rect{}, neo.SurfaceVisual{}, pal, neo.SourceTopLeft)
	}
}

func TestPaintSurfaceSkipsUnneededRegionReads(t *testing.T) {
	pal := neo.DefaultLightPalette()
	rect := term.Rect{X: 1, Y: 1, W: 16, H: 8}
	interior := term.Rect{X: 5, Y: 3, W: 6, H: 2}
	kittyCaps := term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 10, CellHeightPx: 20}
	textCaps := term.Capabilities{ColorProfile: style.ProfileTrueColor}

	variants := []struct {
		name string
		cfg  neo.SurfaceVisual
	}{
		{"raised", neo.SurfaceVisual{Elevation: 3, Shadow: true}},
		{"flat", neo.SurfaceVisual{Elevation: 0}},
		{"filled", neo.SurfaceVisual{Elevation: 2, Filled: true}},
		{"glass-shadowed", neo.SurfaceVisual{Elevation: 2, Glass: true, Shadow: true}},
		{"glass-unshadowed", neo.SurfaceVisual{Elevation: 2, Glass: true, Shadow: false}},
	}

	for _, mode := range []struct {
		label string
		caps  term.Capabilities
	}{
		{"kitty", kittyCaps},
		{"text", textCaps},
	} {
		for _, v := range variants {
			buf := term.NewBuffer(20, 12)
			buf.Caps = mode.caps
			buf.Clear(pal.BG.ToStyleColor())

			buf.BeginRegion(interior, pal.BG.ToStyleColor())
			neo.PaintSurface(buf, rect, v.cfg, pal, neo.SourceTopLeft)
			expanded := buf.EndRegion()

			if !expanded.Empty() {
				t.Fatalf("%s/%s: PaintSurface inside interior clip read cells outside %+v (expanded=%+v)",
					mode.label, v.name, interior, expanded)
			}
		}
	}
}

func TestPaintSurfacePixelStripsZeroTextOcclusion(t *testing.T) {
	pal := neo.DefaultLightPalette()
	rect := term.Rect{X: 2, Y: 2, W: 18, H: 8}
	// With Shadow: true, perimeter is 2 cells thick on each side -> content rect is inset by 2.
	contentRect := term.Rect{X: rect.X + 2, Y: rect.Y + 2, W: rect.W - 4, H: rect.H - 4}

	for _, tc := range []struct {
		name string
		rm   neo.RenderMode
		caps term.Capabilities
		want term.GraphicsMode
	}{
		{
			name: "kitty",
			rm:   neo.RenderPixels,
			caps: term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 10, CellHeightPx: 20},
			want: term.GraphicsKitty,
		},
		{
			name: "sixel",
			rm:   neo.RenderPixels,
			caps: term.Capabilities{ColorProfile: style.ProfileTrueColor, Sixel: true, CellWidthPx: 8, CellHeightPx: 18},
			want: term.GraphicsSixel,
		},
		{
			name: "auto_kitty",
			rm:   neo.RenderAuto,
			caps: term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, Sixel: true, CellWidthPx: 8, CellHeightPx: 16},
			want: term.GraphicsKitty,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := term.NewBuffer(26, 14)
			buf.Caps = tc.caps
			buf.Clear(pal.BG.ToStyleColor())

			neo.PaintSurface(buf, rect, neo.SurfaceVisual{
				Elevation:  3,
				Shadow:     true,
				Convex:     true,
				RenderMode: tc.rm,
			}, pal, neo.SourceTopLeft)

			if len(buf.Images) != 4 {
				t.Fatalf("expected 4 perimeter strips (top/bottom/left/right), got %d", len(buf.Images))
			}
			for i, im := range buf.Images {
				if im.Protocol != tc.want {
					t.Fatalf("strip %d protocol = %v, want %v", i, im.Protocol, tc.want)
				}
				if !im.Rect.Intersect(contentRect).Empty() {
					t.Fatalf("strip %d rect %+v overlaps child content rect %+v", i, im.Rect, contentRect)
				}
			}

			// 1-row Pill surface must emit 2 semicircular pixel end-caps outside middle text.
			bufPill := term.NewBuffer(20, 4)
			bufPill.Caps = tc.caps
			bufPill.Clear(pal.BG.ToStyleColor())
			pillRect := term.Rect{X: 2, Y: 1, W: 10, H: 1}
			neo.PaintSurface(bufPill, pillRect, neo.SurfaceVisual{
				Elevation:  1,
				Rounded:    neo.RadiusPill,
				Filled:     true,
				Color:      neo.ColorPrimary,
				RenderMode: tc.rm,
			}, pal, neo.SourceTopLeft)
			if len(bufPill.Images) != 2 {
				t.Fatalf("expected 2 semicircular end-cap strips for 1-row pill, got %d", len(bufPill.Images))
			}
			pillInner := term.Rect{X: pillRect.X + 1, Y: pillRect.Y, W: pillRect.W - 2, H: 1}
			for _, im := range bufPill.Images {
				if !im.Rect.Intersect(pillInner).Empty() {
					t.Fatalf("pill cap %+v overlaps inner text %+v", im.Rect, pillInner)
				}
			}
		})
	}
}

package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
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

func TestPaintSurfaceAllLightSourcesAndElevations(t *testing.T) {
	pal := neo.DefaultLightPalette()
	rect := term.Rect{X: 2, Y: 2, W: 14, H: 6}

	type edgeExpect struct {
		src        neo.LightSource
		litX, litY int
		shdX, shdY int
	}
	cases := []edgeExpect{
		{neo.SourceTopLeft, 8, 2, 8, 7},
		{neo.SourceTopRight, 15, 4, 2, 4},
		{neo.SourceBottomRight, 8, 7, 8, 2},
		{neo.SourceBottomLeft, 2, 4, 15, 4},
	}

	// Raised +3: edge facing light source must be brighter than opposite edge.
	for _, tc := range cases {
		buf := term.NewBuffer(20, 12)
		buf.Clear(pal.BG.ToStyleColor())
		neo.PaintSurface(buf, rect, neo.SurfaceVisual{Elevation: 3}, pal, tc.src)
		litLum := buf.At(tc.litX, tc.litY).FG.Luminance()
		shdLum := buf.At(tc.shdX, tc.shdY).FG.Luminance()
		if litLum <= shdLum {
			t.Fatalf("raised %s: expected lit (%d,%d) lum %.3f > shaded (%d,%d) lum %.3f",
				tc.src, tc.litX, tc.litY, litLum, tc.shdX, tc.shdY, shdLum)
		}
	}

	// Inset -3: edge lighting inverts (edge facing light catches shadow!).
	for _, tc := range cases {
		buf := term.NewBuffer(20, 12)
		buf.Clear(pal.BG.ToStyleColor())
		neo.PaintSurface(buf, rect, neo.SurfaceVisual{Elevation: -3}, pal, tc.src)
		litSideLum := buf.At(tc.litX, tc.litY).FG.Luminance()
		farSideLum := buf.At(tc.shdX, tc.shdY).FG.Luminance()
		if litSideLum >= farSideLum {
			t.Fatalf("inset %s: expected near-light inner wall (%d,%d) lum %.3f < far wall (%d,%d) lum %.3f",
				tc.src, tc.litX, tc.litY, litSideLum, tc.shdX, tc.shdY, farSideLum)
		}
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

func TestSurfaceShadowHaloNotClippedByCanvas(t *testing.T) {
	pal := neo.DefaultLightPalette()
	baseR, baseG, baseB, _ := pal.BG.ToSRGB()
	baseLum := 0.2126*baseR + 0.7152*baseG + 0.0722*baseB

	for _, src := range []neo.LightSource{neo.SourceTopLeft, neo.SourceTopRight, neo.SourceBottomRight, neo.SourceBottomLeft} {
		// 1. RenderText: preserves 1-cell halo footprint parity with zero outer BG smudges.
		app := func(c *matrix.Ctx) matrix.Node {
			s := src
			return neo.ThemeProvider(
				neo.ThemeProviderProps{InitialMode: neo.ModeLight, InitialSource: s, InitialRenderMode: neo.RenderText},
				neo.Surface(
					neo.SurfaceProps{
						Elevation: 4,
						Shadow:    true,
						TestID:    "shadowed",
						Width:     style.Cells(16),
						Height:    style.Cells(7),
						Padding:   style.PadXY(1, 0),
					},
					matrix.Text("Hello"),
				),
			)
		}
		h, err := matrixtest.New(app, 24, 10)
		if err != nil {
			t.Fatal(err)
		}
		n := h.FindByTestID("shadowed")
		if n == nil {
			t.Fatal("missing shadowed surface")
		}
		var castCell term.Cell
		switch src {
		case neo.SourceTopLeft:
			castCell = h.CellAt(n.Rect.X+n.Rect.W-1, n.Rect.Y+n.Rect.H-1)
		case neo.SourceTopRight:
			castCell = h.CellAt(n.Rect.X, n.Rect.Y+n.Rect.H-1)
		case neo.SourceBottomRight:
			castCell = h.CellAt(n.Rect.X, n.Rect.Y)
		case neo.SourceBottomLeft:
			castCell = h.CellAt(n.Rect.X+n.Rect.W-1, n.Rect.Y)
		}
		if castCell.BG != pal.BG.ToStyleColor() {
			t.Fatalf("source %s: expected zero outer BG smudge in RenderText, got %+v", src, castCell.BG)
		}
		if !h.Contains("Hello") {
			t.Fatal("expected inner padded content to render cleanly")
		}
		h.Close()

		// 2. Kitty Pixel mode: Gaussian cast shadow darkens the outer away-from-light halo strip.
		bufPix := term.NewBuffer(24, 10)
		bufPix.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 10, CellHeightPx: 20}
		bufPix.Clear(pal.BG.ToStyleColor())
		rect := term.Rect{X: 2, Y: 1, W: 16, H: 7}
		neo.PaintSurface(bufPix, rect, neo.SurfaceVisual{Elevation: 4, Shadow: true, RenderMode: neo.RenderPixels}, pal, src)
		if len(bufPix.Images) != 4 {
			t.Fatalf("source %s: expected 4 Kitty strips, got %d", src, len(bufPix.Images))
		}
		// Sample the away-from-light strip (botStrip=1 for TopLeft/TopRight, topStrip=0 for BottomLeft/BottomRight).
		stripIdx := 1
		if src == neo.SourceBottomLeft || src == neo.SourceBottomRight {
			stripIdx = 0
		}
		// Kitty strips are straight-alpha: composite them over the canvas.
		pb := bufPix.Images[stripIdx].Pixels
		minLum := 1.0
		for i := 0; i < len(pb.Pix); i += 4 {
			a := float64(pb.Pix[i+3]) / 255.0
			lum := 0.2126*(float64(pb.Pix[i])/255.0) + 0.7152*(float64(pb.Pix[i+1])/255.0) + 0.0722*(float64(pb.Pix[i+2])/255.0)
			lum = lum*a + baseLum*(1-a)
			if lum < minLum {
				minLum = lum
			}
		}
		if minLum >= baseLum-0.02 {
			t.Fatalf("source %s: expected Kitty Gaussian cast shadow darker than canvas (minLum %.4f < base %.4f)", src, minLum, baseLum)
		}
	}
}

func TestSurfaceGlassShadowAlphaAndHaloSizeAgreement(t *testing.T) {
	// 1. Glass shadow halo in Kitty Pixel mode must incorporate pal.GlassShadowDark.A.
	rect := term.Rect{X: 1, Y: 1, W: 14, H: 6}
	basePal := neo.DefaultLightPalette()
	kittyCaps := term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 10, CellHeightPx: 20}

	palZero := basePal
	palZero.GlassShadowDark = neo.Black.WithAlpha(0.0)
	bufZero := term.NewBuffer(20, 10)
	bufZero.Caps = kittyCaps
	bufZero.Clear(basePal.BG.ToStyleColor())
	neo.PaintSurface(bufZero, rect, neo.SurfaceVisual{Elevation: 3, Glass: true, Shadow: true, RenderMode: neo.RenderPixels}, palZero, neo.SourceTopLeft)

	palStrong := basePal
	palStrong.GlassShadowDark = neo.Black.WithAlpha(0.90)
	bufStrong := term.NewBuffer(20, 10)
	bufStrong.Caps = kittyCaps
	bufStrong.Clear(basePal.BG.ToStyleColor())
	neo.PaintSurface(bufStrong, rect, neo.SurfaceVisual{Elevation: 3, Glass: true, Shadow: true, RenderMode: neo.RenderPixels}, palStrong, neo.SourceTopLeft)

	// Kitty strips are straight-alpha: composite them over the canvas.
	cr, cg, cb, _ := basePal.BG.ToSRGB()
	canvasLum := 0.2126*cr + 0.7152*cg + 0.0722*cb
	avgLum := func(pb *term.PixelBuffer) float64 {
		sum := 0.0
		for i := 0; i < len(pb.Pix); i += 4 {
			a := float64(pb.Pix[i+3]) / 255.0
			lum := 0.2126*(float64(pb.Pix[i])/255.0) + 0.7152*(float64(pb.Pix[i+1])/255.0) + 0.0722*(float64(pb.Pix[i+2])/255.0)
			sum += lum*a + canvasLum*(1-a)
		}
		return sum / float64(len(pb.Pix)/4)
	}
	lumZero := avgLum(bufZero.Images[1].Pixels)
	lumStrong := avgLum(bufStrong.Images[1].Pixels)
	if lumStrong >= lumZero {
		t.Fatalf("expected stronger GlassShadowDark.A to darken Kitty glass cast shadow (strong=%.4f < zero=%.4f)", lumStrong, lumZero)
	}

	// 2. computeSurfaceFramePadding and PaintSurface must agree on halo when parent constrains rect < 5.
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			matrix.Box(
				matrix.HostProps{Style: style.Style{Width: style.Cells(4), Height: style.Cells(4)}},
				neo.Surface(
					neo.SurfaceProps{
						Elevation: 3,
						Shadow:    true,
						Width:     style.Pct(100),
						Height:    style.Pct(100),
						TestID:    "tiny-shadow",
					},
					matrix.Text("OK"),
				),
			),
		)
	}
	h, err := matrixtest.New(app, 10, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Because rect is 4x4 (< minDim 5), halo must be 0 in both padding and PaintSurface,
	// leaving interior (1..2, 1..2) available for "OK"!
	if !h.Contains("OK") {
		t.Fatalf("expected 'OK' rendered cleanly when 4x4 container omits outer halo:\n%s", h.ScreenText())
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

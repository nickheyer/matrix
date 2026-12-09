package neo

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/nickheyer/matrix/term"
)

// stripSpanCase builds the strips of one surface the way paintNativePixelPerimeter does.
type stripSpanCase struct {
	name   string
	sb     stripBuilder
	strips [4]term.Rect
}

func newStripSpanCase(rect term.Rect, cfg SurfaceVisual, pal *Palette, src LightSource, proto term.GraphicsMode, caps term.Capabilities) (stripSpanCase, bool) {
	cfg.Elevation = CoerceElevation(cfg.Elevation, MinElevation, MaxElevation)
	body := surfaceBodyRect(rect, cfg)
	if body.H < 2 {
		return stripSpanCase{}, false
	}
	if _, ok := surfacePixelInterior(rect, body, cfg); !ok {
		return stripSpanCase{}, false
	}
	bufCW, bufCH := term.SubcellDimensions(proto, caps)
	physCW, physCH := physicalCellPixels(caps)
	uniform, uniformRGB := true, [3]float64{}
	if proto != term.GraphicsKitty {
		_, uniformRGB, uniform = isUniformPerimeterBG(rect, body, cfg, nil, pal.BG)
	}
	bgOK := surfaceBodyColor(cfg, body, pal)
	ml := resolveMorphLighting(cfg, bgOK, pal, src)
	geom := computeMorphPixelGeometry(rect, body, cfg, physCW, physCH, proto)
	ct := newMorphColorTable(cfg, ml, pal, &geom)
	rows := body.X - rect.X + 1
	midH := rect.H - 2*rows
	c := stripSpanCase{
		sb: stripBuilder{
			rect: rect, geom: &geom, ct: &ct, fallback: pal.BG, uniform: uniform, uniformRGB: uniformRGB,
			bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH, spanRows: rows,
		},
		strips: [4]term.Rect{
			{X: rect.X, Y: rect.Y, W: rect.W, H: rows},
			{X: rect.X, Y: rect.Y + rect.H - rows, W: rect.W, H: rows},
			{X: rect.X, Y: rect.Y + rows, W: rows, H: midH},
			{X: rect.X + rect.W - rows, Y: rect.Y + rows, W: rows, H: midH},
		},
	}
	return c, uniform
}

// perPixelStrip rasterizes strip one pixel at a time, with no span reuse.
func (c *stripSpanCase) perPixelStrip(strip term.Rect) *term.PixelBuffer {
	sb := &c.sb
	pb := term.NewPixelBuffer(strip.W*sb.bufCW, strip.H*sb.bufCH)
	relStartX := float64(strip.X-sb.rect.X) * float64(sb.physCW)
	relStartY := float64(strip.Y-sb.rect.Y) * float64(sb.physCH)
	stepX := float64(sb.physCW) / float64(sb.bufCW)
	stepY := float64(sb.physCH) / float64(sb.bufCH)
	for sy := 0; sy < pb.Height; sy++ {
		py := relStartY + (float64(sy)+0.5)*stepY
		for sx := 0; sx < pb.Width; sx++ {
			px := relStartX + (float64(sx)+0.5)*stepX
			r, g, b, a := evalMorphPixel(px, py, sb.geom, sb.ct, sb.uniformRGB)
			off := (sy*pb.Width + sx) * 4
			pb.Pix[off], pb.Pix[off+1], pb.Pix[off+2], pb.Pix[off+3] = r, g, b, a
		}
	}
	return pb
}

// Perimeter strips repeat one column along the top and bottom edges and one row down the
// sides instead of rasterizing every pixel; the result is the per-pixel raster, byte for
// byte, for every shape, state, light source, palette and cell size, Kitty and Sixel alike.
func TestPerimeterStripSpansMatchPerPixelRaster(t *testing.T) {
	from := func(v SurfaceVisual) *SurfaceVisual { return &v }
	visuals := []SurfaceVisual{
		{Elevation: 0},
		{Elevation: 1, Rounded: RadiusNone},
		{Elevation: 2, Shadow: true},
		{Elevation: 3, Shadow: true, Rounded: RadiusLG},
		{Elevation: 5, Shadow: true, Rounded: RadiusPill},
		{Elevation: 4, Rounded: RadiusSM, Color: ColorError},
		{Elevation: -1},
		{Elevation: -3, Shadow: true},
		{Elevation: -5, Rounded: RadiusLG},
		{Elevation: -2, Pressed: true, Focused: true},
		{Elevation: -4, Pressed: true, Shadow: true},
		{Elevation: 4, Convex: true, Shadow: true},
		{Elevation: 2, Convex: true, Tinted: true},
		{Elevation: 2, Glass: true, Shadow: true},
		{Elevation: 3, Glass: true, Hovered: true},
		{Elevation: 0, Glass: true, Focused: true},
		{Elevation: 2, Opaque: true, Shadow: true},
		{Elevation: 2, Borderless: true},
		{Elevation: 2, Wave: 0.2},
		{Elevation: 3, Wave: 0.65, Shadow: true},
		{Elevation: 2, Wave: 0.4, WaveCoalesce: true, Shadow: true},
		{Elevation: 4, Glass: true, Wave: 0.9},
		{Elevation: 2, tweenFrom: from(SurfaceVisual{Elevation: -2}), tweenT: 0.4},
		{Elevation: -3, Shadow: true, tweenFrom: from(SurfaceVisual{Elevation: 3, Shadow: true}), tweenT: 0.6},
	}
	targets := []struct {
		proto term.GraphicsMode
		caps  term.Capabilities
	}{
		{term.GraphicsKitty, fidelityKittyCaps(8, 15)},
		{term.GraphicsKitty, fidelityKittyCaps(11, 23)},
		{term.GraphicsSixel, fidelitySixelCaps(7, 18)},
	}
	sizes := [][2]int{{12, 5}, {16, 22}, {9, 40}}
	spans := 0
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		for ti, tg := range targets {
			for vi, vis := range visuals {
				for si, sz := range sizes {
					src := LightSource((ti + vi + si) % 4)
					c, ok := newStripSpanCase(term.Rect{X: 3, Y: 2, W: sz[0], H: sz[1]}, vis, &pal, src, tg.proto, tg.caps)
					if !ok {
						continue
					}
					name := fmt.Sprintf("%v palette, %v %dx%d cells, %+v, %dx%d, light %d", pal.Mode, tg.proto, tg.caps.CellWidthPx, tg.caps.CellHeightPx, vis, sz[0], sz[1], src)
					for i, strip := range c.strips {
						if strip.Empty() {
							continue
						}
						got, want := c.sb.build(strip, i < 2), c.perPixelStrip(strip)
						if !bytes.Equal(got.Pix, want.Pix) {
							t.Fatalf("%s: strip %d differs from the per-pixel raster", name, i)
						}
						if ref, end := c.sb.sideSpan(strip); i >= 2 && end > ref+4 {
							spans++
						}
					}
				}
			}
		}
	}
	if spans < 100 {
		t.Fatalf("only %d side strips repeated a row: the comparison barely covers the side span", spans)
	}
}

// BenchmarkNeoColdTallStripRaster rasterizes the strips of tall surfaces (side panels,
// dialogs, sidebars), whose left and right strips hold most of their pixels, with the strip
// cache emptied every iteration.
func BenchmarkNeoColdTallStripRaster(b *testing.B) {
	pal := DefaultLightPalette()
	type s struct {
		r   term.Rect
		cfg SurfaceVisual
	}
	set := []s{
		{term.Rect{X: 1, Y: 1, W: 40, H: 54}, SurfaceVisual{Elevation: 3, Shadow: true}},
		{term.Rect{X: 42, Y: 1, W: 40, H: 54}, SurfaceVisual{Elevation: -3}},
		{term.Rect{X: 83, Y: 1, W: 36, H: 40}, SurfaceVisual{Elevation: 4, Convex: true, Shadow: true}},
		{term.Rect{X: 120, Y: 1, W: 36, H: 40}, SurfaceVisual{Elevation: 2, Glass: true, Shadow: true}},
		{term.Rect{X: 157, Y: 1, W: 36, H: 30}, SurfaceVisual{Elevation: 0}},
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

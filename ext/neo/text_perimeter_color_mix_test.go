package neo

import (
	"math"
	"slices"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// mixTestColors returns palette tokens and edge cases: opaque, translucent, transparent,
// out-of-gamut, black and white.
func mixTestColors() []OKLCHColor {
	cols := []OKLCHColor{Transparent, White, Black, OKLCH(0.85, 0.302, 264.2), OKLCHA(0.5, 0.3, 30, 0.5), OKLCHA(0.7, 0.1, 140, 0.03)}
	for _, p := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		cols = append(cols, p.BG, p.FG, p.Border, p.Border.BlendOver(p.BG), p.ShadowLight, p.ShadowDark,
			p.GlassBG, p.GlassBorder, p.Backdrop, p.Primary, p.Error, p.Success)
	}
	return cols
}

func sameColorBits(a, b OKLCHColor) bool {
	for _, f := range [4][2]float64{{a.L, b.L}, {a.C, b.C}, {a.H, b.H}, {a.A, b.A}} {
		if math.Float64bits(f[0]) != math.Float64bits(f[1]) {
			return false
		}
	}
	return true
}

// A pair of colors converted to sRGB once mixes at any ratio, out-of-range and NaN ratios
// included, to exactly the color MixSRGB returns for it.
func TestSRGBMixMatchesMixSRGB(t *testing.T) {
	ratios := []float64{-0.5, 0, 1e-9, 0.001, 0.5, 0.999999, 1, 1.5, math.NaN()}
	for k := 0; k <= 16; k++ {
		w := float64(k) / 16
		ratios = append(ratios, 0.20+0.80*w, 0.25+0.75*(1.0-w), (0.5-w/2)*0.42*0.8)
	}
	cols := mixTestColors()
	for _, a := range cols {
		for _, b := range cols {
			m := newSRGBMix(a, b)
			for _, r := range ratios {
				if got, want := m.at(r), MixSRGB(a, b, r); !sameColorBits(got, want) {
					t.Fatalf("mix of %v and %v at %v: %v, MixSRGB gives %v", a, b, r, got, want)
				}
			}
		}
	}
}

// referenceShadedOutline paints the shaded outline the straightforward way: every cell of
// the body's ring blended on its own with MixSRGB.
func referenceShadedOutline(buf *term.Buffer, body term.Rect, mid, near, far OKLCHColor, lo, span float64, topLit, leftLit bool, bg style.Color) {
	x0, y0 := body.X, body.Y
	x1, y1 := body.X+body.W-1, body.Y+body.H-1
	spanX := float64(max(1, x1-x0))
	spanY := float64(max(1, y1-y0))
	put := func(x, y int, ch rune, fg OKLCHColor) {
		buf.SetCell(x, y, term.Cell{Rune: ch, Width: 1, FG: fg.ToStyleColor(), BG: bg})
	}
	for x := x0 + 1; x < x1; x++ {
		u := float64(x-x0) / spanX
		nearX := 1.0 - u
		if !leftLit {
			nearX = u
		}
		if topLit {
			put(x, y0, '─', MixSRGB(mid, near, lo+span*nearX))
			put(x, y1, '─', MixSRGB(mid, far, lo+span*(1.0-nearX)))
		} else {
			put(x, y0, '─', MixSRGB(mid, far, lo+span*(1.0-nearX)))
			put(x, y1, '─', MixSRGB(mid, near, lo+span*nearX))
		}
	}
	for y := y0 + 1; y < y1; y++ {
		v := float64(y-y0) / spanY
		nearY := 1.0 - v
		if !topLit {
			nearY = v
		}
		if leftLit {
			put(x0, y, '│', MixSRGB(mid, near, lo+span*nearY))
			put(x1, y, '│', MixSRGB(mid, far, lo+span*(1.0-nearY)))
		} else {
			put(x0, y, '│', MixSRGB(mid, far, lo+span*(1.0-nearY)))
			put(x1, y, '│', MixSRGB(mid, near, lo+span*nearY))
		}
	}
	for _, c := range []struct {
		x, y     int
		isT, isL bool
		ch       rune
	}{{x0, y0, true, true, '╭'}, {x1, y0, true, false, '╮'}, {x0, y1, false, true, '╰'}, {x1, y1, false, false, '╯'}} {
		fg := mid
		if c.isT == topLit && c.isL == leftLit {
			fg = near
		} else if c.isT != topLit && c.isL != leftLit {
			fg = far
		}
		put(c.x, c.y, c.ch, fg)
	}
}

// The shaded RenderText outline of raised, inset and shadowed glass surfaces converts its end
// colors once and shades only cells inside the clip, yet paints every cell exactly as
// blending each one with MixSRGB does, for any light source, size and clip.
func TestShadedOutlineMatchesPerCellMix(t *testing.T) {
	type triple struct{ mid, near, far OKLCHColor }
	var triples []triple
	for _, p := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		base := p.Border.BlendOver(p.BG)
		triples = append(triples,
			triple{MixSRGB(p.ShadowLight, p.ShadowDark, 0.5), p.ShadowLight, p.ShadowDark},
			triple{base, MixSRGB(base, p.BG, 0.22), MixSRGB(base, p.ShadowDark, 0.5)},
			triple{p.Primary, MixSRGB(p.Primary, White, 0.3), p.Error},
			triple{p.Border, p.GlassBorder, p.Backdrop},
		)
	}
	bodies := []term.Rect{{X: 2, Y: 1, W: 2, H: 2}, {X: 2, Y: 1, W: 12, H: 3}, {X: 1, Y: 2, W: 21, H: 7}, {X: 3, Y: 1, W: 5, H: 11}}
	for ti, tr := range triples {
		for _, ls := range [][2]float64{{0.25, 0.75}, {0.20, 0.80}} {
			for _, body := range bodies {
				for lit := 0; lit < 4; lit++ {
					topLit, leftLit := lit&1 == 0, lit&2 == 0
					for _, clip := range []term.Rect{
						{X: 0, Y: 0, W: 26, H: 14},
						{X: body.X + body.W/2, Y: 0, W: 26, H: 14},
						{X: 0, Y: body.Y + 1, W: body.X + 1, H: body.H},
						{X: body.X + 1, Y: body.Y, W: 1, H: 1},
					} {
						bg := style.RGB(9, 99, 199)
						want, got := term.NewBuffer(26, 14), term.NewBuffer(26, 14)
						want.PushClip(clip)
						referenceShadedOutline(want, body, tr.mid, tr.near, tr.far, ls[0], ls[1], topLit, leftLit, bg)
						got.PushClip(clip)
						paintShadedOutline(got, body, newSRGBMix(tr.mid, tr.near), newSRGBMix(tr.mid, tr.far), ls[0], ls[1], topLit, leftLit, nil, bg)
						if !slices.Equal(got.Cells, want.Cells) {
							t.Fatalf("colors %d, ratio %v, body %v, top lit %v, left lit %v, clip %v: cells differ from the per-cell mix", ti, ls, body, topLit, leftLit, clip)
						}
					}
				}
			}
		}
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

// textPerimeterBenchSet is a showcase-like set of surfaces whose RenderText perimeters are
// shaded per cell: raised, inset, pressed and convex outlines, shadowed glass, flat outlines
// and 3-row capsules, tinted, colored and focused.
func textPerimeterBenchSet() []struct {
	r   term.Rect
	cfg SurfaceVisual
} {
	type s = struct {
		r   term.Rect
		cfg SurfaceVisual
	}
	set := []s{
		{term.Rect{X: 1, Y: 1, W: 190, H: 6}, SurfaceVisual{Elevation: 3, Shadow: true}},
		{term.Rect{X: 1, Y: 8, W: 60, H: 3}, SurfaceVisual{Elevation: -2}},
		{term.Rect{X: 64, Y: 8, W: 60, H: 3}, SurfaceVisual{Elevation: 0}},
		{term.Rect{X: 1, Y: 12, W: 190, H: 26}, SurfaceVisual{Elevation: 2}},
		{term.Rect{X: 3, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 3, Shadow: true}},
		{term.Rect{X: 50, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: -3}},
		{term.Rect{X: 98, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 4, Convex: true, Shadow: true}},
		{term.Rect{X: 146, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 2, Glass: true, Shadow: true}},
		{term.Rect{X: 3, Y: 28, W: 44, H: 7}, SurfaceVisual{Elevation: 0, Glass: true}},
		{term.Rect{X: 50, Y: 28, W: 44, H: 7}, SurfaceVisual{Elevation: 2, Focused: true}},
	}
	for i := 0; i < 8; i++ {
		set = append(set, s{term.Rect{X: 3 + i*13, Y: 40, W: 12, H: 3}, SurfaceVisual{Elevation: 1 + i%5, Tinted: i%3 == 0, Color: ColorRole(i % 4), Pressed: i == 2, Glass: i == 5}})
	}
	return set
}

// BenchmarkNeoTextPerimeterPaint paints a showcase-like set of surfaces in RenderText, where
// every border cell of a raised, inset or glass outline carries its own blended color.
func BenchmarkNeoTextPerimeterPaint(b *testing.B) {
	set := textPerimeterBenchSet()
	for _, pal := range []struct {
		name string
		p    Palette
	}{{"light", DefaultLightPalette()}, {"dark", DefaultDarkPalette()}} {
		b.Run(pal.name, func(b *testing.B) {
			buf := term.NewBuffer(196, 59)
			bg := pal.p.BG.ToStyleColor()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				buf.Clear(bg)
				for _, x := range set {
					cfg := x.cfg
					cfg.RenderMode = RenderText
					PaintSurface(buf, x.r, cfg, pal.p, SourceTopLeft)
				}
			}
		})
	}
}

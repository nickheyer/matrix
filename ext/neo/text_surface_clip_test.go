package neo

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix/term"
)

// A RenderText surface painted through a clip (as an incremental frame repaints the few
// cells that changed) shades only the cells inside it, and those come out exactly as in an
// unclipped paint: convex pillow cells, shaded outline edges and corners alike.
func TestTextSurfacePaintThroughClipMatchesUnclippedPaint(t *testing.T) {
	visuals := []SurfaceVisual{
		{Elevation: 4, Convex: true, Shadow: true},
		{Elevation: 1, Convex: true, Color: ColorPrimary},
		{Elevation: 3, Convex: true, Focused: true},
		{Elevation: 2},
		{Elevation: 3, Shadow: true, Tinted: true},
		{Elevation: -2},
		{Elevation: -4, Pressed: true, Color: ColorError},
		{Elevation: 2, Glass: true, Shadow: true},
		{Elevation: 3, Glass: true, Focused: true},
		{Elevation: 0},
		{Elevation: 2, Filled: true},
	}
	sizes := [][2]int{{12, 3}, {23, 9}, {7, 14}}
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		for vi, vis := range visuals {
			for si, sz := range sizes {
				src := LightSource((vi + si) % 4)
				rect := term.Rect{X: 3, Y: 2, W: sz[0], H: sz[1]}
				full := term.Rect{X: 0, Y: 0, W: 32, H: 20}
				want := paintTextOverBackdrop(32, 20, rect, full, vis, pal, src)
				midX, midY := rect.X+rect.W/2, rect.Y+rect.H/2
				for _, clip := range []term.Rect{
					{X: midX, Y: 0, W: 32, H: 20},               // right half
					{X: 0, Y: 0, W: midX, H: 20},                // left half
					{X: 0, Y: midY, W: 32, H: 20},               // bottom half
					{X: 0, Y: 0, W: 32, H: midY},                // top half
					{X: midX, Y: midY, W: 1, H: 1},              // one cell inside
					{X: rect.X, Y: rect.Y, W: 1, H: 1},          // a corner
					{X: 0, Y: rect.Y + rect.H - 1, W: 32, H: 1}, // the bottom edge row
					{X: rect.X + rect.W - 1, Y: 0, W: 1, H: 20}, // the right edge column
					{X: rect.X + 1, Y: rect.Y + 1, W: 3, H: 2},  // a patch by the top-left corner
					{X: rect.X + rect.W, Y: 0, W: 5, H: 20},     // beside the surface
				} {
					got := paintTextOverBackdrop(32, 20, rect, clip, vis, pal, src)
					for y := 0; y < 20; y++ {
						for x := 0; x < 32; x++ {
							g, w := got.At(x, y), want.At(x, y)
							if !clip.Contains(x, y) {
								w = term.Cell{Rune: ' ', Width: 1, FG: g.FG, BG: textBackdrop(x, y)}
								if g.BG != w.BG || g.Rune != ' ' {
									t.Fatalf("%s: cell (%d,%d) outside the clip was painted: %+v", textClipName(pal, vis, sz, src, clip), x, y, g)
								}
								continue
							}
							if g != w {
								t.Fatalf("%s: cell (%d,%d) is %+v through the clip, %+v unclipped", textClipName(pal, vis, sz, src, clip), x, y, g, w)
							}
						}
					}
				}
			}
		}
	}
}

func textClipName(pal Palette, vis SurfaceVisual, sz [2]int, src LightSource, clip term.Rect) string {
	return fmt.Sprintf("%v palette, %+v, %dx%d, light %d, clip %v", pal.Mode, vis, sz[0], sz[1], src, clip)
}

// BenchmarkNeoConvexTextClippedRepaint repaints a large RenderText convex card through a
// small clip, as an incremental frame does when one cell inside the card changes.
func BenchmarkNeoConvexTextClippedRepaint(b *testing.B) {
	pal := DefaultLightPalette()
	buf := term.NewBuffer(196, 59)
	buf.Clear(pal.BG.ToStyleColor())
	rect := term.Rect{X: 2, Y: 2, W: 190, H: 54}
	cfg := SurfaceVisual{Elevation: 4, Convex: true, Shadow: true, RenderMode: RenderText}
	for _, c := range []struct {
		name string
		clip term.Rect
	}{
		{"cell", term.Rect{X: 90, Y: 30, W: 1, H: 1}},
		{"row", term.Rect{X: 0, Y: 30, W: 196, H: 1}},
		{"full", term.Rect{X: 0, Y: 0, W: 196, H: 59}},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				buf.PushClip(c.clip)
				PaintSurface(buf, rect, cfg, pal, SourceTopLeft)
				buf.PopClip()
			}
		})
	}
}

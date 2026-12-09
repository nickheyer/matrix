package neo

import (
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// textBackdrop gives every cell behind a surface its own color.
func textBackdrop(x, y int) style.Color {
	return style.RGB(uint8(30+x*7), uint8(140+y*11), uint8(200-(x+y)%5*9))
}

// paintTextOverBackdrop paints vis in RenderText into rect over textBackdrop, through clip.
func paintTextOverBackdrop(w, h int, rect, clip term.Rect, vis SurfaceVisual, pal Palette, src LightSource) *term.Buffer {
	buf := term.NewBuffer(w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			buf.SetCell(x, y, term.Cell{Rune: ' ', Width: 1, FG: style.Default, BG: textBackdrop(x, y)})
		}
	}
	vis.RenderMode = RenderText
	buf.PushClip(clip)
	PaintSurface(buf, rect, vis, pal, src)
	buf.PopClip()
	return buf
}

// In RenderText the cells of a curved outline (╭─╮│╰─╯) keep the background behind the
// surface, as filled outlines do; in the page color they would square off the rounded
// corners of any surface over another backdrop (a button on a filled or convex panel).
func TestCurvedTextOutlinesKeepTheBackdropBehindThem(t *testing.T) {
	visuals := []SurfaceVisual{
		{Elevation: 0},
		{Elevation: 0, Hovered: true, Color: ColorSuccess},
		{Elevation: 0, Tinted: true, Focused: true},
		{Elevation: 0, Glass: true},
		{Elevation: 2},
		{Elevation: 3, Shadow: true, Color: ColorError},
		{Elevation: 2, Opaque: true, Focused: true},
		{Elevation: -2},
		{Elevation: -3, Pressed: true},
		{Elevation: 4, Convex: true, Shadow: true},
		{Elevation: 2, Glass: true, Shadow: true},
		{Elevation: 1, Glass: true, Tinted: true, Focused: true},
		// Right before as well: filled half-blocks and the open rim of unshadowed glass.
		{Elevation: 2, Filled: true, Color: ColorPrimary},
		{Elevation: 3, Glass: true},
	}
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		for _, vis := range visuals {
			if x, y, got := firstOutlineCellOffBackdrop(t, vis, pal); got != nil {
				t.Errorf("%v palette, %+v: outline cell (%d,%d) %q has background %v, the backdrop behind it is %v",
					pal.Mode, vis, x, y, got.Rune, got.BG, textBackdrop(x, y))
			}
		}
	}
}

// firstOutlineCellOffBackdrop paints vis over a backdrop at several sizes, light sources and
// clips, and returns the first outline cell inside the clip whose background is not the
// backdrop behind it. A cell outside the clip that was painted at all fails the test.
func firstOutlineCellOffBackdrop(t *testing.T, vis SurfaceVisual, pal Palette) (int, int, *term.Cell) {
	t.Helper()
	for _, sz := range [][2]int{{12, 3}, {20, 7}, {9, 2}, {6, 5}} {
		rect := term.Rect{X: 2, Y: 1, W: sz[0], H: sz[1]}
		body := surfaceBodyRect(rect, vis)
		for src := SourceTopLeft; src <= SourceBottomLeft; src++ {
			for _, clip := range []term.Rect{
				{X: 0, Y: 0, W: 40, H: 20},
				{X: 2 + sz[0]/2, Y: 0, W: 40, H: 20},
				{X: 0, Y: 2, W: 4 + sz[0]/2, H: 20},
			} {
				buf := paintTextOverBackdrop(40, 20, rect, clip, vis, pal, src)
				for y := body.Y; y < body.Y+body.H; y++ {
					for x := body.X; x < body.X+body.W; x++ {
						if y != body.Y && y != body.Y+body.H-1 && x != body.X && x != body.X+body.W-1 {
							continue
						}
						c := buf.At(x, y)
						if !clip.Contains(x, y) {
							if c.BG != textBackdrop(x, y) || c.Rune != ' ' {
								t.Fatalf("%+v: cell (%d,%d) outside clip %v was painted: %+v", vis, x, y, clip, c)
							}
							continue
						}
						if c.BG != textBackdrop(x, y) {
							return x, y, &c
						}
					}
				}
			}
		}
	}
	return 0, 0, nil
}

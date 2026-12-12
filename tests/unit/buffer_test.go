package matrix_test

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestNewBufferIsBlankOnTheDefaultBackground(t *testing.T) {
	b := ui.NewBuffer(4, 3)
	if b.Width != 4 || b.Height != 3 || len(b.Cells) != 12 {
		t.Fatalf("NewBuffer(4, 3) is %dx%d with %d cells", b.Width, b.Height, len(b.Cells))
	}
	blank := ui.Cell{Rune: ' ', Width: 1, FG: ui.DefaultColor, BG: ui.DefaultColor}
	for i, c := range b.Cells {
		if !c.Equal(blank) {
			t.Fatalf("cell %d of a new buffer is %+v, want %+v", i, c, blank)
		}
	}
	if got := b.Clip(); got != (ui.Rect{W: 4, H: 3}) {
		t.Fatalf("a new buffer clips to %+v, want the whole buffer", got)
	}
}

func TestNewBufferClampsNegativeSizesToZero(t *testing.T) {
	b := ui.NewBuffer(-3, -1)
	if b.Width != 0 || b.Height != 0 || len(b.Cells) != 0 {
		t.Fatalf("NewBuffer(-3, -1) is %dx%d with %d cells", b.Width, b.Height, len(b.Cells))
	}
	b.SetCell(0, 0, ui.Cell{Rune: 'x', Width: 1})
	b.FillRect(ui.Rect{W: 2, H: 2}, ui.RGB(1, 2, 3), 'x')
	if got := b.PlainText(); got != "" {
		t.Fatalf("an empty buffer shows %q", got)
	}
}

func TestResizeChangesTheSizeClearsTheCellsAndResetsTheClip(t *testing.T) {
	b := ui.NewBuffer(3, 2)
	b.FillRect(ui.Rect{W: 3, H: 2}, ui.RGB(1, 2, 3), 'x')
	b.PushClip(ui.Rect{X: 1, W: 1, H: 1})

	b.Resize(5, 4)
	if b.Width != 5 || b.Height != 4 || len(b.Cells) != 20 {
		t.Fatalf("after Resize(5, 4) the buffer is %dx%d with %d cells", b.Width, b.Height, len(b.Cells))
	}
	blank := ui.Cell{Rune: ' ', Width: 1, FG: ui.DefaultColor, BG: ui.DefaultColor}
	for i, c := range b.Cells {
		if !c.Equal(blank) {
			t.Fatalf("cell %d after Resize is %+v, want %+v", i, c, blank)
		}
	}
	if got := b.Clip(); got != (ui.Rect{W: 5, H: 4}) {
		t.Fatalf("after Resize the clip is %+v, want the whole buffer", got)
	}

	b.Resize(2, 1)
	if got := b.PlainText(); got != "  " {
		t.Fatalf("after shrinking to 2x1 the buffer shows %q", got)
	}
	b.Resize(-1, 2)
	if b.Width != 0 || b.Height != 2 || len(b.Cells) != 0 {
		t.Fatalf("Resize(-1, 2) left a %dx%d buffer with %d cells", b.Width, b.Height, len(b.Cells))
	}
}

func TestClearFillsEveryCellWithTheBackgroundAndResetsTheClip(t *testing.T) {
	b := ui.NewBuffer(3, 2)
	b.DrawText(0, 0, 3, "abc", ui.RGB(9, 9, 9), ui.RGB(1, 1, 1), ui.NoColor, ui.AttrBold, "")
	b.PushClip(ui.Rect{X: 1, Y: 1, W: 1, H: 1})

	bg := ui.RGB(10, 20, 30)
	b.Clear(bg)
	want := ui.Cell{Rune: ' ', Width: 1, FG: ui.DefaultColor, BG: bg}
	for i, c := range b.Cells {
		if !c.Equal(want) {
			t.Fatalf("cell %d after Clear is %+v, want %+v", i, c, want)
		}
	}
	if got := b.Clip(); got != (ui.Rect{W: 3, H: 2}) {
		t.Fatalf("after Clear the clip is %+v, want the whole buffer", got)
	}
}

func TestClearTransparentLetsABlitShowTheDestinationThrough(t *testing.T) {
	dst := ui.NewBuffer(3, 1)
	dst.DrawText(0, 0, 3, "abc", ui.RGB(1, 1, 1), ui.RGB(2, 2, 2), ui.NoColor, 0, "")
	before := slices.Clone(dst.Cells)

	layer := ui.NewBuffer(3, 1)
	layer.ClearTransparent()
	ink := ui.Cell{Rune: 'X', Width: 1, FG: ui.RGB(200, 0, 0), BG: ui.RGB(0, 0, 200)}
	layer.SetCell(1, 0, ink)
	dst.Blit(layer, 0, 0)

	if got := dst.PlainText(); got != "aXc" {
		t.Fatalf("blitting a transparent layer with one glyph shows %q, want %q", got, "aXc")
	}
	for _, x := range []int{0, 2} {
		if got := dst.At(x, 0); !got.Equal(before[x]) {
			t.Fatalf("transparent cell %d replaced %+v with %+v", x, before[x], got)
		}
	}
	if got := dst.At(1, 0); !got.Equal(ink) {
		t.Fatalf("the layer's opaque cell arrived as %+v, want %+v", got, ink)
	}
}

func TestAtOutsideTheBufferReturnsTheZeroCell(t *testing.T) {
	b := ui.NewBuffer(2, 2)
	for _, p := range [][2]int{{-1, 0}, {0, -1}, {2, 0}, {0, 2}, {99, 99}} {
		if got := b.At(p[0], p[1]); got != (ui.Cell{}) {
			t.Fatalf("At(%d, %d) outside a 2x2 buffer = %+v, want the zero Cell", p[0], p[1], got)
		}
	}
}

func TestSetCellComposesColorsWithTheCellUnderneath(t *testing.T) {
	under := ui.Cell{Rune: 'u', Width: 1, FG: ui.RGB(10, 20, 30), BG: ui.RGB(100, 110, 120)}
	glass := ui.RGBA(200, 0, 0, 128)
	ink := ui.RGBA(0, 0, 250, 64)
	for _, tc := range []struct {
		name string
		set  ui.Cell
		want ui.Cell
	}{
		{
			name: "unset colors keep the colors underneath",
			set:  ui.Cell{Rune: 'n', Width: 1, FG: ui.NoColor, BG: ui.NoColor},
			want: ui.Cell{Rune: 'n', Width: 1, FG: under.FG, BG: under.BG},
		},
		{
			name: "a translucent background is blended over the background underneath",
			set:  ui.Cell{Rune: 't', Width: 1, FG: ui.RGB(1, 1, 1), BG: glass},
			want: ui.Cell{Rune: 't', Width: 1, FG: ui.RGB(1, 1, 1), BG: glass.BlendOver(under.BG)},
		},
		{
			name: "a translucent foreground is blended over the cell's own opaque background",
			set:  ui.Cell{Rune: 'f', Width: 1, FG: ink, BG: ui.RGB(50, 50, 50)},
			want: ui.Cell{Rune: 'f', Width: 1, FG: ink.BlendOver(ui.RGB(50, 50, 50)), BG: ui.RGB(50, 50, 50)},
		},
		{
			name: "attributes and underline color are written as given",
			set:  ui.Cell{Rune: 'a', Width: 1, FG: ui.RGB(1, 2, 3), BG: ui.RGB(4, 5, 6), UnderlineColor: ui.RGB(7, 8, 9), Attrs: ui.AttrItalic | ui.AttrCurlyUnderline},
			want: ui.Cell{Rune: 'a', Width: 1, FG: ui.RGB(1, 2, 3), BG: ui.RGB(4, 5, 6), UnderlineColor: ui.RGB(7, 8, 9), Attrs: ui.AttrItalic | ui.AttrCurlyUnderline},
		},
		{
			name: "a cell without a glyph or width erases to a one-column space",
			set:  ui.Cell{},
			want: ui.Cell{Rune: ' ', Width: 1, FG: under.FG, BG: under.BG},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ui.NewBuffer(3, 1)
			b.SetCell(1, 0, under)
			b.SetCell(1, 0, tc.set)
			if got := b.At(1, 0); !got.Equal(tc.want) {
				t.Fatalf("SetCell(%+v) over %+v left %+v, want %+v", tc.set, under, got, tc.want)
			}
		})
	}
}

func TestSetCellOutsideTheClipChangesNothing(t *testing.T) {
	b := ui.NewBuffer(4, 2)
	b.PushClip(ui.Rect{X: 1, Y: 0, W: 2, H: 1})
	for y := range 2 {
		for x := range 4 {
			b.SetCell(x, y, ui.Cell{Rune: 'x', Width: 1, FG: ui.DefaultColor, BG: ui.DefaultColor})
		}
	}
	b.SetCell(-1, 0, ui.Cell{Rune: 'x', Width: 1})
	b.SetCell(9, 9, ui.Cell{Rune: 'x', Width: 1})
	if got, want := b.PlainText(), " xx \n    "; got != want {
		t.Fatalf("writing every cell through a clip of (1,0)-(2,0) shows %q, want %q", got, want)
	}
}

func TestPushClipNarrowsToTheIntersectionAndPopClipRestores(t *testing.T) {
	b := ui.NewBuffer(10, 5)
	b.PushClip(ui.Rect{X: 2, Y: 1, W: 6, H: 3})
	b.PushClip(ui.Rect{X: 5, Y: 0, W: 10, H: 2})
	if got, want := b.Clip(), (ui.Rect{X: 5, Y: 1, W: 3, H: 1}); got != want {
		t.Fatalf("nested clip = %+v, want the intersection %+v", got, want)
	}
	b.PushClip(ui.Rect{X: 0, Y: 4, W: 1, H: 1})
	if got := b.Clip(); !got.Empty() {
		t.Fatalf("a disjoint clip = %+v, want an empty rect", got)
	}
	b.DrawText(0, 4, 10, "hidden", ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
	if strings.TrimSpace(b.PlainText()) != "" {
		t.Fatalf("drawing through an empty clip changed the buffer:\n%s", b.PlainText())
	}

	b.PopClip()
	if got, want := b.Clip(), (ui.Rect{X: 5, Y: 1, W: 3, H: 1}); got != want {
		t.Fatalf("after one PopClip the clip = %+v, want %+v", got, want)
	}
	b.PopClip()
	b.PopClip()
	b.PopClip()
	if got, want := b.Clip(), (ui.Rect{W: 10, H: 5}); got != want {
		t.Fatalf("popping more clips than were pushed left %+v, want the whole buffer", got)
	}
}

func TestPlainTextListsRowsAndShowsEachGlyphOnce(t *testing.T) {
	b := ui.NewBuffer(6, 2)
	b.DrawText(0, 0, 6, "a世e\u0301", ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
	b.DrawText(0, 1, 6, "👍x", ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
	if got, want := b.PlainText(), "a世e\u0301  \n👍x   "; got != want {
		t.Fatalf("PlainText = %q, want %q", got, want)
	}
}

func TestBlitCompositesALayerAtAnOffset(t *testing.T) {
	under := ui.RGB(40, 40, 40)
	dst := ui.NewBuffer(6, 3)
	dst.FillRect(ui.Rect{W: 6, H: 3}, under, '.')
	for y := range 3 {
		dst.DrawText(0, y, 6, "......", ui.RGB(90, 90, 90), ui.NoColor, ui.NoColor, 0, "")
	}

	layer := ui.NewBuffer(3, 2)
	layer.ClearTransparent()
	layer.SetCell(0, 0, ui.Cell{Rune: 'A', Width: 1, FG: ui.RGB(255, 0, 0), BG: ui.RGB(0, 0, 255)})
	layer.SetCell(1, 0, ui.Cell{Rune: 'B', Width: 1, FG: ui.NoColor, BG: ui.RGB(0, 255, 0)})
	layer.SetCell(2, 0, ui.Cell{Rune: 'C', Width: 1, FG: ui.RGB(1, 1, 1), BG: ui.RGBA(255, 255, 255, 100)})
	layer.FillRect(ui.Rect{X: 0, Y: 1, W: 2, H: 1}, ui.RGBA(255, 0, 0, 128), 0)

	dst.Blit(layer, 2, 1)

	if got, want := dst.PlainText(), "......\n..ABC.\n......"; got != want {
		t.Fatalf("after the blit the buffer shows %q, want %q", got, want)
	}
	for _, tc := range []struct {
		x, y   int
		fg, bg ui.Color
		what   string
	}{
		{2, 1, ui.RGB(255, 0, 0), ui.RGB(0, 0, 255), "an opaque cell replaces the cell underneath"},
		{3, 1, ui.RGB(90, 90, 90), ui.RGB(0, 255, 0), "a cell without a foreground keeps the foreground underneath"},
		{4, 1, ui.RGB(1, 1, 1), ui.RGBA(255, 255, 255, 100).BlendOver(under), "a translucent background is blended over the background underneath"},
		{2, 2, ui.RGBA(255, 0, 0, 128).BlendOver(ui.RGB(90, 90, 90)), ui.RGBA(255, 0, 0, 128).BlendOver(under), "a translucent tint keeps the glyph underneath and tints both its colors"},
		{4, 2, ui.RGB(90, 90, 90), under, "a transparent cell leaves the cell underneath alone"},
	} {
		c := dst.At(tc.x, tc.y)
		if c.FG != tc.fg || c.BG != tc.bg {
			t.Errorf("%s: cell (%d,%d) has fg %v bg %v, want fg %v bg %v", tc.what, tc.x, tc.y, c.FG, c.BG, tc.fg, tc.bg)
		}
	}
}

func TestBlitIsClippedToTheBufferAndTheClip(t *testing.T) {
	layer := ui.NewBuffer(3, 3)
	layer.Clear(ui.RGB(1, 2, 3))
	for y, row := range []string{"abc", "def", "ghi"} {
		layer.DrawText(0, y, 3, row, ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
	}

	off := ui.NewBuffer(4, 3)
	off.Blit(layer, -1, -2)
	off.Blit(layer, 3, 2)
	if got, want := off.PlainText(), "hi  \n    \n   a"; got != want {
		t.Fatalf("blitting past the top-left and bottom-right corners shows %q, want %q", got, want)
	}

	clipped := ui.NewBuffer(4, 3)
	clipped.PushClip(ui.Rect{X: 1, Y: 1, W: 1, H: 2})
	clipped.Blit(layer, 0, 0)
	if got, want := clipped.PlainText(), "    \n e  \n h  "; got != want {
		t.Fatalf("blitting through a clip shows %q, want %q", got, want)
	}

	empty := ui.NewBuffer(4, 3)
	empty.Blit(nil, 0, 0)
	empty.Blit(ui.NewBuffer(0, 0), 0, 0)
	if got, want := empty.PlainText(), "    \n    \n    "; got != want {
		t.Fatalf("blitting nothing changed the buffer to %q", got)
	}
}

func TestBlitOfAFullSizeOpaqueLayerReplacesEveryCell(t *testing.T) {
	dst := ui.NewBuffer(3, 2)
	dst.FillRect(ui.Rect{W: 3, H: 2}, ui.RGB(9, 9, 9), '#')
	layer := ui.NewBuffer(3, 2)
	layer.Clear(ui.RGB(1, 2, 3))
	layer.DrawText(0, 1, 3, "a世", ui.RGB(4, 5, 6), ui.NoColor, ui.NoColor, 0, "")

	dst.Blit(layer, 0, 0)
	for i := range layer.Cells {
		if !dst.Cells[i].Equal(layer.Cells[i]) {
			t.Fatalf("cell %d is %+v after the blit, want the layer's %+v", i, dst.Cells[i], layer.Cells[i])
		}
	}
}

func TestBlitAndBlitRectCarryHyperlinksIntoTheDestinationsLinks(t *testing.T) {
	ink := ui.RGB(200, 200, 200)
	link := func(b *ui.Buffer, x, y int, glyph, url string) {
		b.DrawText(x, y, 1, glyph, ink, ui.NoColor, ui.NoColor, 0, url)
	}
	frame := ui.Canvas(func(buf *ui.Buffer, _ ui.Rect) {
		link(buf, 5, 0, "z", "https://second.example")
		link(buf, 6, 0, "y", "https://other.example")

		region := ui.NewBuffer(buf.Width, buf.Height)
		region.Clear(ui.RGB(0, 0, 0))
		link(region, 1, 1, "a", "https://first.example")
		link(region, 2, 1, "b", "https://second.example")
		region.DrawText(4, 1, 1, "c", ink, ui.NoColor, ui.NoColor, 0, "")
		buf.BlitRect(region, ui.Rect{Y: 1, W: buf.Width, H: 1})

		layer := ui.NewBuffer(3, 1)
		layer.ClearTransparent()
		link(layer, 0, 0, "d", "https://third.example")
		link(layer, 1, 0, "e", "https://first.example")
		buf.Blit(layer, 1, 2)
	}, ui.Props{Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(3)}})
	h := utils.Render(t, frame, utils.WithSize(10, 3))
	vt := utils.NewVT(10, 3)
	vt.Feed(h.Terminal().TakeOutput())

	for _, want := range []struct {
		x, y  int
		glyph string
		url   string
	}{
		{1, 1, "a", "https://first.example"},
		{2, 1, "b", "https://second.example"},
		{4, 1, "c", ""},
		{5, 0, "z", "https://second.example"},
		{6, 0, "y", "https://other.example"},
		{1, 2, "d", "https://third.example"},
		{2, 2, "e", "https://first.example"},
	} {
		if c := vt.At(want.x, want.y); c.Str != want.glyph || c.Link != want.url {
			t.Errorf("cell (%d,%d) shows %q linking to %q, want %q linking to %q", want.x, want.y, c.Str, c.Link, want.glyph, want.url)
		}
	}
}

func TestBlitOfATintIntoAnEmptyLayerStillTintsWhatThatLayerCovers(t *testing.T) {
	tint := ui.RGBA(255, 0, 0, 128)
	glass := ui.NewBuffer(1, 1)
	glass.ClearTransparent()
	glass.FillRect(ui.Rect{W: 1, H: 1}, tint, 0)
	group := ui.NewBuffer(1, 1)
	group.ClearTransparent()
	group.Blit(glass, 0, 0)

	dst := ui.NewBuffer(1, 1)
	dst.DrawText(0, 0, 1, "x", ui.RGB(90, 90, 90), ui.RGB(40, 40, 40), ui.NoColor, 0, "")
	dst.Blit(group, 0, 0)
	want := ui.Cell{Rune: 'x', Width: 1, FG: tint.BlendOver(ui.RGB(90, 90, 90)), BG: tint.BlendOver(ui.RGB(40, 40, 40))}
	if got := dst.At(0, 0); !got.Equal(want) {
		t.Fatalf("a tint composed through an empty layer left %+v, want %+v", got, want)
	}
}

func TestBlitCarriesALayersNativeImageCroppedToTheClip(t *testing.T) {
	pls := bufferKittyPlacements(t, func(buf *ui.Buffer, img *ui.PixelBuffer) {
		layer := ui.NewBuffer(4, 2)
		layer.Caps = buf.Caps
		layer.ClearTransparent()
		layer.DrawImage(ui.Rect{W: 4, H: 2}, img, ui.GraphicsKitty)
		buf.PushClip(ui.Rect{W: 5, H: 3})
		buf.Blit(layer, 3, 1)
		buf.PopClip()
	})
	if len(pls) != 1 || pls[0].Rect != (ui.Rect{X: 3, Y: 1, W: 2, H: 2}) {
		t.Fatalf("placements %+v, want one covering the 2x2 cells at (3,1) left visible by the clip", pls)
	}
	if px := bufferNonRedPixel(pls[0]); px != nil {
		t.Fatalf("the placement shows pixel %v: the clipped-off right half of the image is visible", px)
	}
}

func TestBlitRectCarriesTheSourcesNativeImageCroppedToTheRegion(t *testing.T) {
	pls := bufferKittyPlacements(t, func(buf *ui.Buffer, img *ui.PixelBuffer) {
		src := ui.NewBuffer(buf.Width, buf.Height)
		src.Caps = buf.Caps
		src.Clear(ui.RGB(0, 0, 0))
		src.DrawImage(ui.Rect{X: 1, Y: 1, W: 4, H: 2}, img, ui.GraphicsKitty)
		buf.BlitRect(src, ui.Rect{X: 0, Y: 1, W: 3, H: 1})
	})
	if len(pls) != 1 || pls[0].Rect != (ui.Rect{X: 1, Y: 1, W: 2, H: 1}) {
		t.Fatalf("placements %+v, want one covering the 2x1 cells of the image inside the region", pls)
	}
	if px := bufferNonRedPixel(pls[0]); px != nil {
		t.Fatalf("the placement shows pixel %v: the part of the image right of the region is visible", px)
	}
}

func TestBlitRectCopiesTheRegionFromASameSizedOpaqueSource(t *testing.T) {
	src := ui.NewBuffer(8, 4)
	src.Clear(ui.RGB(1, 1, 1))
	for y := range 4 {
		src.DrawText(0, y, 8, "SSSSSSSS", ui.RGB(2, 2, 2), ui.NoColor, ui.NoColor, 0, "")
	}
	dst := ui.NewBuffer(8, 4)
	for y := range 4 {
		dst.DrawText(0, y, 8, "dddddddd", ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
	}

	dst.BlitRect(src, ui.Rect{X: 3, Y: 1, W: 2, H: 2})

	rows := strings.Split(dst.PlainText(), "\n")
	for y, row := range rows {
		for x, r := range row {
			inRegion := x >= 3 && x < 5 && y >= 1 && y < 3
			// The column on either side of the region may be copied too, so that a wide glyph
			// crossing the region's edge arrives whole.
			besideRegion := (x == 2 || x == 5) && y >= 1 && y < 3
			switch {
			case inRegion && r != 'S':
				t.Fatalf("cell (%d,%d) inside the region was not copied:\n%s", x, y, dst.PlainText())
			case !inRegion && !besideRegion && r != 'd':
				t.Fatalf("cell (%d,%d) outside the region was overwritten:\n%s", x, y, dst.PlainText())
			}
		}
	}
	if got := dst.At(3, 1); !got.Equal(src.At(3, 1)) {
		t.Fatalf("copied cell is %+v, want the source's %+v", got, src.At(3, 1))
	}
}

func TestBlitRectLeavesCellsOutsideTheClipAlone(t *testing.T) {
	src := ui.NewBuffer(8, 1)
	src.Clear(ui.RGB(1, 1, 1))
	src.DrawText(0, 0, 8, "SSSSSSSS", ui.RGB(2, 2, 2), ui.NoColor, ui.NoColor, 0, "")
	dst := ui.NewBuffer(8, 1)
	dst.DrawText(0, 0, 8, "dddddddd", ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")

	dst.PushClip(ui.Rect{X: 2, W: 4, H: 1})
	dst.BlitRect(src, ui.Rect{W: 8, H: 1})
	if got, want := dst.PlainText(), "ddSSSSdd"; got != want {
		t.Fatalf("BlitRect of the whole row through a clip of columns 2-5 shows %q, want %q", got, want)
	}
}

func TestWideGlyphsStayWholeAfterOverlappingDraws(t *testing.T) {
	wideLayer := func() *ui.Buffer {
		layer := ui.NewBuffer(4, 1)
		layer.ClearTransparent()
		layer.DrawText(0, 0, 4, "世界", ui.DefaultColor, ui.RGB(1, 1, 1), ui.NoColor, 0, "")
		return layer
	}
	shiftedSource := func() *ui.Buffer {
		src := ui.NewBuffer(10, 2)
		src.Clear(ui.RGB(1, 1, 1))
		src.DrawText(0, 0, 10, "世界世界ab", ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
		return src
	}
	draw := func(b *ui.Buffer, x int, s string) {
		b.DrawText(x, 0, 10, s, ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
	}
	for _, tc := range []struct {
		name  string
		start string
		op    func(b *ui.Buffer)
		want  string
	}{
		{"a narrow glyph over the left half", "世界世界ab", func(b *ui.Buffer) { draw(b, 2, "x") }, "世x 世界ab"},
		{"a narrow glyph over the right half", "世界世界ab", func(b *ui.Buffer) { draw(b, 3, "x") }, "世 x世界ab"},
		{"a wide glyph shifted by one column", "世界世界ab", func(b *ui.Buffer) { draw(b, 1, "日") }, " 日 世界ab"},
		{"an empty cell over the right half", "世界世界ab", func(b *ui.Buffer) { b.SetCell(1, 0, ui.Cell{}) }, "  界世界ab"},
		{"a wide glyph in the last column", "abcdefghij", func(b *ui.Buffer) { draw(b, 9, "世") }, "abcdefghi "},
		{"a wide glyph starting left of the buffer", "abcdefghij", func(b *ui.Buffer) { draw(b, -1, "世x") }, "axcdefghij"},
		{"a wide glyph in the last column of the clip", "abcdefghij", func(b *ui.Buffer) {
			b.PushClip(ui.Rect{X: 2, W: 4, H: 1})
			draw(b, 5, "世")
		}, "abcde ghij"},
		{"a wide glyph straddling the clip's left edge", "abcdefghij", func(b *ui.Buffer) {
			b.PushClip(ui.Rect{X: 2, W: 4, H: 1})
			draw(b, 1, "世")
		}, "abcdefghij"},
		{"an opaque fill over half of two wide glyphs", "世界世界ab", func(b *ui.Buffer) {
			b.FillRect(ui.Rect{X: 3, W: 2, H: 1}, ui.RGB(5, 5, 5), ' ')
		}, "世    界ab"},
		{"a fill through a clip that cuts a wide glyph", "世界世界ab", func(b *ui.Buffer) {
			b.PushClip(ui.Rect{X: 1, W: 1, H: 2})
			b.FillRect(ui.Rect{W: 10, H: 2}, ui.RGB(5, 5, 5), '#')
		}, " #界世界ab"},
		{"a translucent tint over a wide glyph", "世界世界ab", func(b *ui.Buffer) {
			b.FillRect(ui.Rect{X: 1, W: 2, H: 1}, ui.RGBA(255, 0, 0, 100), 0)
		}, "世界世界ab"},
		{"a layer blitted across the clip's left edge", "abcdefghij", func(b *ui.Buffer) {
			b.PushClip(ui.Rect{X: 2, W: 4, H: 1})
			b.Blit(wideLayer(), 1, 0)
		}, "abc界fghij"},
		{"a layer blitted onto the right half of a wide glyph", "世界世界ab", func(b *ui.Buffer) {
			b.Blit(wideLayer(), 1, 0)
		}, " 世界 界ab"},
		{"a layer blitted off the buffer's left edge", "世界世界ab", func(b *ui.Buffer) {
			b.Blit(wideLayer(), -1, 0)
		}, " 界 世界ab"},
		{"a region copied across misaligned wide glyphs", " 世界世界 ", func(b *ui.Buffer) {
			b.BlitRect(shiftedSource(), ui.Rect{X: 3, W: 2, H: 1})
		}, "  界世 界 "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ui.NewBuffer(10, 2)
			draw(b, 0, tc.start)
			tc.op(b)
			if bad := bufferHalfWideGlyph(b); bad != "" {
				t.Fatalf("%s:\n%s", bad, b.PlainText())
			}
			if got := strings.Split(b.PlainText(), "\n")[0]; got != tc.want {
				t.Fatalf("row shows %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRandomDrawingNeverLeavesHalfAWideGlyph(t *testing.T) {
	texts := []string{"世", "界a", "ab世", "x", "日本語", "a👍b", "｢ｱ｣", "abcdef"}
	colors := []ui.Color{ui.NoColor, ui.RGB(10, 20, 30), ui.RGBA(200, 0, 0, 90), ui.DefaultColor}
	for seed := int64(0); seed < 400; seed++ {
		r := rand.New(rand.NewSource(seed))
		w, h := 4+r.Intn(10), 1+r.Intn(3)
		b := ui.NewBuffer(w, h)
		var log []string
		rect := func() ui.Rect {
			return ui.Rect{X: r.Intn(w+2) - 1, Y: r.Intn(h+1) - 1, W: r.Intn(w + 1), H: 1 + r.Intn(h)}
		}
		for step := 0; step < 30; step++ {
			x, y := r.Intn(w+2)-1, r.Intn(h)
			s := texts[r.Intn(len(texts))]
			c := colors[r.Intn(len(colors))]
			switch op := r.Intn(8); op {
			case 0:
				log = append(log, fmt.Sprintf("DrawText(%d,%d,%q)", x, y, s))
				b.DrawText(x, y, w, s, ui.DefaultColor, c, ui.NoColor, 0, "")
			case 1:
				log = append(log, fmt.Sprintf("DrawGradientText(%d,%d,%q)", x, y, s))
				b.DrawGradientText(x, y, w, s, ui.RGB(1, 1, 1), ui.RGB(250, 250, 250), c, ui.NoColor, 0, "")
			case 2:
				fr, ch := rect(), []rune{0, ' ', '#'}[r.Intn(3)]
				log = append(log, fmt.Sprintf("FillRect(%+v,%v,%q)", fr, c, ch))
				b.FillRect(fr, c, ch)
			case 3:
				cr := rect()
				log = append(log, fmt.Sprintf("PushClip(%+v)", cr))
				b.PushClip(cr)
			case 4:
				log = append(log, "PopClip()")
				b.PopClip()
			case 5:
				layer := ui.NewBuffer(1+r.Intn(5), 1+r.Intn(2))
				if r.Intn(2) == 0 {
					layer.ClearTransparent()
				} else {
					layer.Clear(ui.RGB(3, 3, 3))
				}
				layer.DrawText(r.Intn(2), 0, layer.Width, s, ui.DefaultColor, c, ui.NoColor, 0, "")
				log = append(log, fmt.Sprintf("Blit(%dx%d layer %q,%d,%d)", layer.Width, layer.Height, s, x, y))
				b.Blit(layer, x, y)
			case 6:
				src := ui.NewBuffer(w, h)
				src.Clear(ui.RGB(4, 4, 4))
				src.DrawText(r.Intn(3), y, w, strings.Repeat(s, 3), ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
				region := rect()
				log = append(log, fmt.Sprintf("BlitRect(%q at row %d,%+v)", src.PlainText(), y, region))
				b.BlitRect(src, region)
			default:
				br := rect()
				log = append(log, fmt.Sprintf("DrawBorder(%+v)", br))
				b.DrawBorder(br, ui.BorderRounded, ui.BorderAll, ui.DefaultColor, c, s, ui.TextCenter, ui.NoColor)
			}
			if bad := bufferHalfWideGlyph(b); bad != "" {
				t.Fatalf("seed %d, %dx%d buffer: %s after\n%s\nbuffer:\n%s", seed, w, h, bad, strings.Join(log, "\n"), b.PlainText())
			}
		}
	}
}

// bufferHalfWideGlyph describes the first cell of b that holds only one half of a wide glyph,
// or returns "" when every wide glyph has both halves.
func bufferHalfWideGlyph(b *ui.Buffer) string {
	for y := 0; y < b.Height; y++ {
		for x := 0; x < b.Width; x++ {
			switch c := b.At(x, y); {
			case c.Width == 2 && (x+1 >= b.Width || b.At(x+1, y).Width != 0):
				return fmt.Sprintf("cell (%d,%d) %q is the left half of a wide glyph without its right half", x, y, utils.CellGlyph(c))
			case c.Width == 0 && (x == 0 || b.At(x-1, y).Width != 2):
				return fmt.Sprintf("cell (%d,%d) is the right half of a wide glyph without its left half", x, y)
			}
		}
	}
	return ""
}

// bufferKittyPlacements renders a full-screen canvas running draw on a 10x4 terminal with Kitty
// graphics and 2x2-pixel cells, and returns the image placements the terminal then shows. draw
// gets an 8x4-pixel (4x2-cell) image whose left half is red and right half blue.
func bufferKittyPlacements(t *testing.T, draw func(buf *ui.Buffer, img *ui.PixelBuffer)) []utils.KittySimPlacement {
	t.Helper()
	img := ui.NewPixelBuffer(8, 4)
	img.Clear(ui.RGB(0, 0, 255))
	img.FillRect(0, 0, 4, 4, ui.RGB(255, 0, 0))
	frame := ui.Canvas(func(buf *ui.Buffer, _ ui.Rect) { draw(buf, img) },
		ui.Props{Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(4)}})
	caps := ui.Capabilities{ColorProfile: ui.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 2, CellHeightPx: 2}
	h := utils.Render(t, frame, utils.WithSize(10, 4), utils.WithCapabilities(caps))
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	sim.CellWidthPx, sim.CellHeightPx = 2, 2
	sim.Consume(t, "first frame", h.Terminal().TakeOutput())
	return sim.Placements()
}

// bufferNonRedPixel returns the first pixel of p that is not the red half of the test image.
func bufferNonRedPixel(p utils.KittySimPlacement) []byte {
	pix := p.Pixels().Pix
	for i := 0; i < len(pix); i += 4 {
		if pix[i] != 255 || pix[i+1] != 0 || pix[i+2] != 0 {
			return pix[i : i+4]
		}
	}
	return nil
}

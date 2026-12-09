package term

import (
	"testing"

	"github.com/nickheyer/matrix/style"
)

// coverTestImage builds a 5-cell-wide, 1-cell-tall image at 4x4 px per cell whose cells are:
// 0,1 fully opaque; 2 half opaque / half transparent; 3 translucent; 4 fully transparent.
func coverTestImage() *PixelBuffer {
	const cw, ch = 4, 4
	pb := NewPixelBuffer(5*cw, ch)
	for y := 0; y < ch; y++ {
		for x := 0; x < 5*cw; x++ {
			var a uint8
			switch cell := x / cw; {
			case cell <= 1:
				a = 255
			case cell == 2:
				if x%cw < 2 {
					a = 255
				}
			case cell == 3:
				a = 96
			}
			off := (y*pb.Width + x) * 4
			pb.Pix[off+0], pb.Pix[off+1], pb.Pix[off+2], pb.Pix[off+3] = 10, 20, 30, a
		}
	}
	return pb
}

func rowText(b *Buffer, y, w int) string {
	out := make([]rune, 0, w)
	for x := 0; x < w; x++ {
		r := b.At(x, y).Rune
		if r == 0 {
			r = ' '
		}
		out = append(out, r)
	}
	return string(out)
}

func TestKittyImageKeepsGlyphsUnderNonOpaqueCells(t *testing.T) {
	b := NewBuffer(8, 2)
	b.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 4, CellHeightPx: 4}
	b.Clear(style.RGB(1, 2, 3))
	b.DrawText(0, 0, 8, "abcdefgh", style.RGB(255, 255, 255), style.NoColor, style.NoColor, style.AttrNone, "")

	b.DrawImageWithID(7, Rect{X: 0, Y: 0, W: 5, H: 1}, coverTestImage(), GraphicsKitty)

	if got, want := rowText(b, 0, 8), "  cdefgh"; got != want {
		t.Fatalf("glyphs after Kitty draw = %q, want %q (only fully covered cells are blanked)", got, want)
	}
	if bg := b.At(0, 0).BG; bg != style.RGB(1, 2, 3) {
		t.Fatalf("blanked cell lost its background: %+v", bg)
	}
	if len(b.Images) != 1 || b.Images[0].Rect != (Rect{X: 0, Y: 0, W: 5, H: 1}) {
		t.Fatalf("expected one placement over the full rect, got %+v", b.Images)
	}
}

func TestKittyImageCoverMaskFollowsClip(t *testing.T) {
	b := NewBuffer(8, 1)
	b.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 4, CellHeightPx: 4}
	b.Clear(style.RGB(1, 2, 3))
	b.DrawText(0, 0, 8, "abcdefgh", style.RGB(255, 255, 255), style.NoColor, style.NoColor, style.AttrNone, "")

	// The image starts one cell left of the clip: its opaque cells 0,1 land on columns 1,2 but
	// only column 2 is inside the clip, and the mask must stay aligned to the unclipped rect.
	b.PushClip(Rect{X: 2, Y: 0, W: 6, H: 1})
	b.DrawImageWithID(9, Rect{X: 1, Y: 0, W: 5, H: 1}, coverTestImage(), GraphicsKitty)
	b.PopClip()

	if got, want := rowText(b, 0, 8), "ab defgh"; got != want {
		t.Fatalf("glyphs after clipped Kitty draw = %q, want %q", got, want)
	}
}

func TestOpaqueAndSixelImagesBlankEveryCell(t *testing.T) {
	opaque := NewPixelBuffer(12, 4)
	opaque.Clear(style.RGB(9, 9, 9))

	b := NewBuffer(6, 1)
	b.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 4, CellHeightPx: 4}
	b.Clear(style.RGB(1, 2, 3))
	b.DrawText(0, 0, 6, "abcdef", style.RGB(255, 255, 255), style.NoColor, style.NoColor, style.AttrNone, "")
	b.DrawImageWithID(3, Rect{X: 0, Y: 0, W: 3, H: 1}, opaque, GraphicsKitty)
	if got, want := rowText(b, 0, 6), "   def"; got != want {
		t.Fatalf("opaque Kitty image: glyphs = %q, want %q", got, want)
	}
	if m := imageCoverFor(opaque, opaque.ContentHash(), 3, 1); m != opaqueImageCover {
		t.Fatalf("fully opaque image should share the opaque mask")
	}

	// Sixel replaces cells outright, so even a translucent source blanks everything it touches.
	s := NewBuffer(8, 1)
	s.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, Sixel: true, CellWidthPx: 4, CellHeightPx: 4}
	s.Clear(style.RGB(1, 2, 3))
	s.DrawText(0, 0, 8, "abcdefgh", style.RGB(255, 255, 255), style.NoColor, style.NoColor, style.AttrNone, "")
	s.DrawImageWithID(4, Rect{X: 0, Y: 0, W: 5, H: 1}, coverTestImage(), GraphicsSixel)
	if got, want := rowText(s, 0, 8), "     fgh"; got != want {
		t.Fatalf("Sixel image: glyphs = %q, want %q", got, want)
	}
}

func TestImageCoverDegenerateInputsAndCacheBound(t *testing.T) {
	if m := imageCoverFor(nil, 1, 2, 2); m != opaqueImageCover {
		t.Fatalf("nil image must report opaque cover")
	}
	if m := imageCoverFor(NewPixelBuffer(4, 4), 1, 0, 1); m != opaqueImageCover {
		t.Fatalf("zero cols must report opaque cover")
	}
	if (&imageCoverMask{cols: 2, cells: []bool{true, false}}).opaqueAt(5, 5) {
		t.Fatalf("out-of-range cell must not be reported opaque")
	}

	// More cells than pixels: every cell still samples at least one pixel.
	tiny := NewPixelBuffer(1, 1)
	if m := computeImageCover(tiny, 3, 2); m.all || m.opaqueAt(0, 0) {
		t.Fatalf("transparent 1x1 image stretched over 3x2 cells must be non-opaque everywhere")
	}

	// The memo table stays bounded when many distinct images pass through.
	img := coverTestImage()
	for i := 0; i < imageCoverCacheMaxEntries+64; i++ {
		imageCoverFor(img, uint64(i)+0x9000, 5, 1)
	}
	imageCoverCache.Lock()
	n := len(imageCoverCache.m)
	imageCoverCache.Unlock()
	if n > imageCoverCacheMaxEntries {
		t.Fatalf("cover cache grew to %d entries (max %d)", n, imageCoverCacheMaxEntries)
	}
}

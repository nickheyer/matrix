package term

import (
	"bytes"
	"image"
	"image/color"
	"strconv"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestPixelBufferPrimitivesAndImageInterop(t *testing.T) {
	pb := NewPixelBuffer(16, 16)
	pb.Clear(style.RGB(10, 20, 30))
	if c := pb.Pixel(0, 0); c != style.RGB(10, 20, 30) {
		t.Fatalf("expected cleared pixel (10,20,30), got %+v", c)
	}

	// Translucent Porter-Duff source-over compositing.
	pb.SetPixel(2, 2, style.RGBA(250, 20, 30, 128))
	blended := pb.Pixel(2, 2)
	if blended.R < 120 || blended.R > 140 || blended.A != 255 {
		t.Fatalf("unexpected alpha-blended pixel: %+v", blended)
	}

	// Rectangles, lines, circles, polygons.
	pb.FillRect(4, 4, 4, 4, style.RGB(0, 200, 100))
	if pb.Pixel(5, 5) != style.RGB(0, 200, 100) {
		t.Fatalf("FillRect failed at (5,5): %+v", pb.Pixel(5, 5))
	}
	pb.StrokeRect(0, 0, 16, 16, style.RGB(255, 255, 255))
	if pb.Pixel(15, 15) != style.RGB(255, 255, 255) {
		t.Fatalf("StrokeRect corner missing")
	}
	pb.DrawLine(0, 0, 15, 15, style.RGB(255, 0, 0))
	if pb.Pixel(8, 8) != style.RGB(255, 0, 0) {
		t.Fatalf("DrawLine diagonal missing midpoint")
	}
	pb.DrawLineAA(1, 14, 14, 1, style.RGB(0, 128, 255))
	pb.FillCircle(8, 8, 3, style.RGB(255, 255, 0))
	if pb.Pixel(8, 8) != style.RGB(255, 255, 0) {
		t.Fatalf("FillCircle center missing")
	}
	pb.DrawCircle(8, 8, 5, style.RGB(200, 0, 200))
	pb.FillTriangle(1, 1, 6, 1, 1, 6, style.RGB(12, 34, 56))
	if pb.Pixel(2, 2) != style.RGB(12, 34, 56) {
		t.Fatalf("FillTriangle interior missing")
	}

	// Verify stdlib image.Image round-trip (*PixelBuffer -> *image.RGBA -> *PixelBuffer).
	var img image.Image = pb
	if img.Bounds() != image.Rect(0, 0, 16, 16) {
		t.Fatalf("unexpected Bounds: %v", img.Bounds())
	}
	rgba := image.NewRGBA(image.Rect(0, 0, 4, 4))
	// Premultiplied 50% red (R=100, A=128) -> straight R≈199, A=128.
	rgba.SetRGBA(1, 1, color.RGBA{R: 100, G: 0, B: 0, A: 128})
	rgba.SetRGBA(2, 2, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	conv := PixelBufferFromImage(rgba)
	p1 := conv.Pixel(1, 1)
	if p1.A != 128 || p1.R < 195 || p1.R > 205 {
		t.Fatalf("expected un-premultiplied RGBA pixel, got %+v", p1)
	}
	if p2 := conv.Pixel(2, 2); p2 != style.RGB(10, 20, 30) {
		t.Fatalf("unexpected opaque RGBA pixel: %+v", p2)
	}
}

func TestSubcellBlitters(t *testing.T) {
	// 1. HalfBlock (1x2 RGBA per cell).
	buf := NewBuffer(4, 2)
	buf.Clear(style.RGB(10, 10, 10))
	pb := NewPixelBuffer(4, 4)
	pb.SetPixel(0, 0, style.RGB(255, 0, 0)) // cell (0,0) top=red
	pb.SetPixel(0, 1, style.RGB(0, 0, 255)) // cell (0,0) bot=blue
	pb.SetPixel(1, 0, style.RGB(0, 255, 0)) // cell (1,0) uniform green
	pb.SetPixel(1, 1, style.RGB(0, 255, 0))
	pb.SetPixel(2, 1, style.RGB(255, 255, 0)) // cell (2,0) top transparent, bot yellow -> '▄'
	buf.BlitHalfBlock(Rect{0, 0, 4, 2}, pb)

	c0 := buf.At(0, 0)
	if c0.Rune != '▀' || c0.FG != style.RGB(255, 0, 0) || c0.BG != style.RGB(0, 0, 255) {
		t.Fatalf("HalfBlock (0,0) = %+v, want '▀' red/blue", c0)
	}
	c1 := buf.At(1, 0)
	if c1.Rune != ' ' || c1.BG != style.RGB(0, 255, 0) {
		t.Fatalf("HalfBlock uniform cell (1,0) = %+v, want space green BG", c1)
	}
	c2 := buf.At(2, 0)
	if c2.Rune != '▄' || c2.FG != style.RGB(255, 255, 0) || c2.BG != style.RGB(10, 10, 10) {
		t.Fatalf("HalfBlock bottom-only cell (2,0) = %+v, want '▄' yellow on bg", c2)
	}

	// 2. Quadrant (2x2 per cell): TL white, others black -> '▘' or inverse '▟'.
	qBuf := NewBuffer(1, 1)
	qBuf.Clear(style.RGB(0, 0, 0))
	qPB := NewPixelBuffer(2, 2)
	qPB.Clear(style.RGB(0, 0, 0))
	qPB.SetPixel(0, 0, style.RGB(255, 255, 255))
	qBuf.BlitQuadrant(Rect{0, 0, 1, 1}, qPB)
	qc := qBuf.At(0, 0)
	if qc.Rune != '▘' && qc.Rune != '▟' {
		t.Fatalf("expected quadrant glyph '▘' or '▟', got %q (%+v)", qc.Rune, qc)
	}

	// 3. Sextant rune table completeness: all 64 masks map to 64 distinct valid runes.
	seenRunes := make(map[rune]uint8, 64)
	for m := uint8(0); m < 64; m++ {
		r := sextantRune(m)
		if prev, dup := seenRunes[r]; dup {
			t.Fatalf("duplicate sextant rune %U for masks %d and %d", r, prev, m)
		}
		seenRunes[r] = m
	}
	if sextantRune(0) != ' ' || sextantRune(0x15) != '▌' || sextantRune(0x2A) != '▐' || sextantRune(0x3F) != '█' {
		t.Fatalf("unexpected special sextant runes")
	}
	if sextantRune(1) != 0x1FB00 || sextantRune(62) != 0x1FB3B {
		t.Fatalf("unexpected sextant range endpoints: %U .. %U", sextantRune(1), sextantRune(62))
	}

	sBuf := NewBuffer(1, 1)
	sBuf.Clear(style.RGB(0, 0, 0))
	sPB := NewPixelBuffer(2, 3)
	sPB.Clear(style.RGB(0, 0, 0))
	sPB.SetPixel(0, 0, style.RGB(255, 255, 255))
	sPB.SetPixel(0, 1, style.RGB(255, 255, 255))
	sPB.SetPixel(0, 2, style.RGB(255, 255, 255))
	sBuf.BlitSextant(Rect{0, 0, 1, 1}, sPB)
	sc := sBuf.At(0, 0)
	if sc.Rune != '▌' && sc.Rune != '▐' {
		t.Fatalf("expected left/right half sextant '▌' or '▐', got %q", sc.Rune)
	}

	// 4. Braille (2x4 per cell): top-left + bottom-right dots -> 0x2800 + 0x01 + 0x80 = 0x2881.
	bBuf := NewBuffer(1, 1)
	bBuf.Clear(style.RGB(10, 10, 10))
	bPB := NewPixelBuffer(2, 4)
	bPB.SetPixel(0, 0, style.RGB(255, 255, 255))
	bPB.SetPixel(1, 3, style.RGB(255, 255, 255))
	bBuf.BlitBraille(Rect{0, 0, 1, 1}, bPB)
	bc := bBuf.At(0, 0)
	if bc.Rune != rune(0x2800|0x01|0x80) {
		t.Fatalf("expected Braille U+2881, got %U", bc.Rune)
	}
}

func TestResolveGraphicsModeFallbackChain(t *testing.T) {
	both := Capabilities{KittyGraphics: true, Sixel: true}
	sixelOnly := Capabilities{Sixel: true}
	none := Capabilities{}

	if got := ResolveGraphicsMode(GraphicsAuto, both); got != GraphicsKitty {
		t.Fatalf("Auto with Kitty+Sixel = %v, want Kitty", got)
	}
	if got := ResolveGraphicsMode(GraphicsAuto, sixelOnly); got != GraphicsSixel {
		t.Fatalf("Auto with Sixel only = %v, want Sixel", got)
	}
	if got := ResolveGraphicsMode(GraphicsAuto, none); got != GraphicsHalfBlock {
		t.Fatalf("Auto with none = %v, want HalfBlock", got)
	}
	if got := ResolveGraphicsMode(GraphicsKitty, sixelOnly); got != GraphicsSixel {
		t.Fatalf("Kitty on Sixel-only terminal = %v, want Sixel fallback", got)
	}
	if got := ResolveGraphicsMode(GraphicsSixel, none); got != GraphicsHalfBlock {
		t.Fatalf("Sixel on plain terminal = %v, want HalfBlock fallback", got)
	}
	if got := ResolveGraphicsMode(GraphicsBraille, both); got != GraphicsBraille {
		t.Fatalf("explicit Braille must stay Braille, got %v", got)
	}
}

func TestDiffRendererKittyAndSixelDiffLifecycle(t *testing.T) {
	// --- Kitty lifecycle ---
	dr := NewDiffRenderer(20, 10, style.ProfileTrueColor)
	dr.Back.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true}

	pb := NewPixelBuffer(8, 8)
	pb.Clear(style.RGB(100, 150, 200))

	var out bytes.Buffer
	imgID := strconv.FormatUint(uint64(kittyImageIDBase+1), 10)
	// Frame 1: initial draw -> uploads the pixels once (a=t, zlib) and places them (a=p).
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawImageWithID(42, Rect{2, 2, 6, 4}, pb, GraphicsAuto)
	_, _ = dr.DiffAndFlush(&out, false)
	if !strings.Contains(out.String(), "\x1b_Ga=t,f=32,s=8,v=8,i="+imgID+",o=z,q=1,m=0;") {
		t.Fatalf("frame 1 missing Kitty image upload: %q", out.String())
	}
	if !strings.Contains(out.String(), "\x1b[3;3H\x1b_Ga=p,i="+imgID+",p=42,c=6,r=4,C=1,q=1\x1b\\") {
		t.Fatalf("frame 1 missing Kitty image placement: %q", out.String())
	}
	if strings.Contains(out.String(), "a=d") {
		t.Fatalf("frame 1 must not delete anything on a fresh terminal: %q", out.String())
	}

	// Frame 2: same image unchanged, text outside image changes -> zero Kitty traffic!
	out.Reset()
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawText(0, 0, 10, "Tick 2", style.RGB(255, 255, 255), style.NoColor, style.NoColor, style.AttrNone, "")
	dr.Back.DrawImageWithID(42, Rect{2, 2, 6, 4}, pb, GraphicsAuto)
	_, _ = dr.DiffAndFlush(&out, false)
	if strings.Contains(out.String(), "\x1b_G") {
		t.Fatalf("frame 2 unexpectedly retransmitted unchanged Kitty image: %q", out.String())
	}

	// Frame 3: image moved to new rect -> the SAME (image, placement) is re-put at the new
	// position, which moves it atomically: no delete, no retransmit.
	out.Reset()
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawImageWithID(42, Rect{8, 2, 6, 4}, pb, GraphicsAuto)
	_, _ = dr.DiffAndFlush(&out, false)
	if !strings.Contains(out.String(), "\x1b[3;9H\x1b_Ga=p,i="+imgID+",p=42,c=6,r=4,C=1,q=1\x1b\\") {
		t.Fatalf("frame 3 move missing reposition: %q", out.String())
	}
	if strings.Contains(out.String(), "a=d") || strings.Contains(out.String(), "a=t") {
		t.Fatalf("frame 3 move must not delete or retransmit: %q", out.String())
	}

	// Frame 4: forced full cell redraw -> cells rewritten, placement re-put, pixels NOT re-uploaded.
	out.Reset()
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawImageWithID(42, Rect{8, 2, 6, 4}, pb, GraphicsAuto)
	_, _ = dr.DiffAndFlush(&out, true)
	if strings.Contains(out.String(), "a=d") || strings.Contains(out.String(), "a=t") || !strings.Contains(out.String(), "a=p,i="+imgID+",p=42") {
		t.Fatalf("frame 4 forced redraw must only re-put the placement: %q", out.String())
	}

	// Frame 5: image unmounted -> deletes exactly that placement, keeping the pixels cached.
	out.Reset()
	dr.Back.Clear(style.RGB(16, 16, 24))
	_, _ = dr.DiffAndFlush(&out, false)
	if !strings.Contains(out.String(), "\x1b_Ga=d,d=i,i="+imgID+",p=42,q=2\x1b\\") {
		t.Fatalf("frame 5 unmount missing Kitty placement delete: %q", out.String())
	}

	// Frame 6: image mounted again -> the cached upload is re-placed without retransmitting.
	out.Reset()
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawImageWithID(42, Rect{2, 2, 6, 4}, pb, GraphicsAuto)
	_, _ = dr.DiffAndFlush(&out, false)
	if strings.Contains(out.String(), "a=t") || !strings.Contains(out.String(), "a=p,i="+imgID+",p=42") {
		t.Fatalf("frame 6 remount must reuse the stored image: %q", out.String())
	}

	// Overlapping Kitty placements receive monotonic z-index & unique IDs;
	// TintImagesInRect dims pixels without demoting, and OccludeImagesInRect splits around opaque cards.
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawImageWithID(100, Rect{0, 0, 12, 4}, pb, GraphicsKitty)
	dr.Back.DrawImageWithID(100, Rect{2, 0, 4, 4}, pb, GraphicsKitty) // colliding ID + overlapping rect -> unique ID + z=1
	if len(dr.Back.Images) != 2 {
		t.Fatalf("expected 2 Kitty placements, got %d", len(dr.Back.Images))
	}
	if dr.Back.Images[0].ID == dr.Back.Images[1].ID {
		t.Fatalf("expected unique placement IDs, both got %d", dr.Back.Images[0].ID)
	}
	if dr.Back.Images[0].ZIndex != 0 || dr.Back.Images[1].ZIndex != 1 {
		t.Fatalf("expected overlapping placement ZIndex 0 then 1, got %d and %d", dr.Back.Images[0].ZIndex, dr.Back.Images[1].ZIndex)
	}
	origHash := dr.Back.Images[0].Hash
	// Translucent backdrop FillRect(ch=0) tints native placements in-place without demoting them!
	dr.Back.FillRect(Rect{0, 0, 20, 10}, style.RGBA(0, 0, 0, 80), 0)
	if len(dr.Back.Images) != 2 || dr.Back.Images[0].Hash == origHash {
		t.Fatalf("expected translucent backdrop to tint Kitty placements without demoting, count=%d", len(dr.Back.Images))
	}
	// Opaque card occlusion {4, 1, 4, 2} splits {0, 0, 12, 4} into 4 disjoint native sub-placements!
	occ := Rect{4, 1, 4, 2}
	dr.Back.OccludeImagesInRect(occ)
	if len(dr.Back.Images) < 4 {
		t.Fatalf("expected occluded Kitty strip to split into non-occluded native sub-placements, got %d", len(dr.Back.Images))
	}
	for _, im := range dr.Back.Images {
		if !im.Rect.Intersect(occ).Empty() {
			t.Fatalf("sub-placement %+v still overlaps occluded rect %+v", im.Rect, occ)
		}
	}
	out.Reset()
	_, _ = dr.DiffAndFlush(&out, false)
	if !strings.Contains(out.String(), ",z=1,") {
		t.Fatalf("expected z=1 in overlapping Kitty placement output: %q", out.String())
	}

	// --- Sixel lifecycle ---
	sDR := NewDiffRenderer(20, 10, style.ProfileTrueColor)
	sDR.Back.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, Sixel: true, CellWidthPx: 8, CellHeightPx: 16}

	out.Reset()
	sDR.Back.Clear(style.RGB(16, 16, 24))
	sDR.Back.DrawImageWithID(5, Rect{1, 1, 4, 2}, pb, GraphicsAuto)
	_, _ = sDR.DiffAndFlush(&out, false)
	// Must scale to 4*8 x 2*16 = 32x32 pixels so Sixel stays strictly inside rect!
	if !strings.Contains(out.String(), "\x1bP0;1;0q\"1;1;32;32") {
		t.Fatalf("frame 1 Sixel missing cell-fitted 32x32 raster: %q", out.String())
	}

	// Frame 2: unchanged Sixel + label change elsewhere -> zero Sixel re-emission!
	out.Reset()
	sDR.Back.Clear(style.RGB(16, 16, 24))
	sDR.Back.DrawText(0, 0, 10, "Tick 2", style.RGB(255, 255, 255), style.NoColor, style.NoColor, style.AttrNone, "")
	sDR.Back.DrawImageWithID(5, Rect{1, 1, 4, 2}, pb, GraphicsAuto)
	_, _ = sDR.DiffAndFlush(&out, false)
	if strings.Contains(out.String(), "\x1bP0;1;0q") {
		t.Fatalf("frame 2 unexpectedly re-emitted unchanged Sixel")
	}

	// Frame 3: Sixel unmounted -> vacated rect must be rewritten (cells changed >= 4*2 = 8)!
	out.Reset()
	sDR.Back.Clear(style.RGB(16, 16, 24))
	st, _ := sDR.DiffAndFlush(&out, false)
	if st.CellsChanged < 8 {
		t.Fatalf("expected vacated 4x2 Sixel rect to repaint >=8 cells, got %d", st.CellsChanged)
	}
}

func makeBench800x800() *PixelBuffer {
	pb := NewPixelBuffer(800, 800)
	for y := 0; y < 800; y++ {
		row := y * 800 * 4
		for x := 0; x < 800; x++ {
			i := row + x*4
			pb.Pix[i] = uint8(x)
			pb.Pix[i+1] = uint8(y)
			pb.Pix[i+2] = uint8((x + y) >> 1)
			pb.Pix[i+3] = 255
		}
	}
	return pb
}

func BenchmarkScaleAndBlitHalfBlock800x800Resize(b *testing.B) {
	src := makeBench800x800()
	scaled := NewPixelBuffer(100, 100)
	buf := NewBuffer(160, 60)
	dst := Rect{X: 10, Y: 2, W: 100, H: 50}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		src.ScaleInto(scaled, dst.W, dst.H*2)
		buf.BlitHalfBlock(dst, scaled)
	}
}

func BenchmarkScaleAndBlitHalfBlock800x800CachedSteady(b *testing.B) {
	src := makeBench800x800()
	scaled := NewPixelBuffer(100, 100)
	dst := Rect{X: 10, Y: 2, W: 100, H: 50}
	src.ScaleInto(scaled, dst.W, dst.H*2)
	buf := NewBuffer(160, 60)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.BlitHalfBlock(dst, scaled)
	}
}

func TestGraphicsModesBlockRunsSixelMedianCutAndDemote(t *testing.T) {
	// GraphicsMode.String and SubcellDimensions
	modes := []GraphicsMode{GraphicsAuto, GraphicsHalfBlock, GraphicsQuadrant, GraphicsSextant, GraphicsBraille, GraphicsSixel, GraphicsKitty, GraphicsMode(99)}
	for _, m := range modes {
		if m.String() == "" {
			t.Fatalf("empty String for GraphicsMode(%d)", m)
		}
		sx, sy := SubcellDimensions(m, Capabilities{CellWidthPx: 10, CellHeightPx: 20})
		if sx <= 0 || sy <= 0 {
			t.Fatalf("invalid SubcellDimensions for %v: %dx%d", m, sx, sy)
		}
	}
	if ResolveGraphicsMode(GraphicsKitty, Capabilities{Sixel: true}) != GraphicsSixel {
		t.Fatal("expected Kitty->Sixel fallback")
	}
	if ResolveGraphicsMode(GraphicsKitty, Capabilities{}) != GraphicsHalfBlock {
		t.Fatal("expected Kitty->HalfBlock fallback")
	}
	if ResolveGraphicsMode(GraphicsSixel, Capabilities{}) != GraphicsHalfBlock {
		t.Fatal("expected Sixel->HalfBlock fallback")
	}

	// PixelBufferFromImage variants & PixelBuffer image.Image interface
	if pb := PixelBufferFromImage(nil); pb.Width != 0 || pb.Height != 0 {
		t.Fatalf("nil image -> %dx%d", pb.Width, pb.Height)
	}
	pbSrc := NewPixelBuffer(4, 4)
	pbSrc.Clear(style.NoColor)
	pbSrc.SetPixel(1, 1, style.RGB(11, 22, 33))
	if pbSrc.ColorModel() != color.NRGBAModel {
		t.Fatal("unexpected ColorModel")
	}
	if pbSrc.At(-1, 0) != (color.NRGBA{}) {
		t.Fatal("expected zero color out of bounds")
	}
	if pbSrc.At(1, 1) != (color.NRGBA{11, 22, 33, 255}) {
		t.Fatalf("unexpected At(1,1): %+v", pbSrc.At(1, 1))
	}
	if cp := PixelBufferFromImage(pbSrc); cp.Pixel(1, 1) != style.RGB(11, 22, 33) {
		t.Fatalf("PixelBuffer copy failed: %+v", cp.Pixel(1, 1))
	}

	nrgba := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	nrgba.SetNRGBA(0, 0, color.NRGBA{40, 50, 60, 200})
	if conv := PixelBufferFromImage(nrgba); conv.Pixel(0, 0) != style.RGBA(40, 50, 60, 200) {
		t.Fatalf("NRGBA conversion failed: %+v", conv.Pixel(0, 0))
	}

	ycbcr := image.NewYCbCr(image.Rect(0, 0, 2, 2), image.YCbCrSubsampleRatio444)
	ycbcr.Y[0], ycbcr.Cb[0], ycbcr.Cr[0] = 128, 128, 128
	if conv := PixelBufferFromImage(ycbcr); conv.Pixel(0, 0).A != 255 {
		t.Fatalf("YCbCr conversion failed: %+v", conv.Pixel(0, 0))
	}

	gray := image.NewGray(image.Rect(0, 0, 2, 2))
	gray.SetGray(1, 1, color.Gray{Y: 180})
	if conv := PixelBufferFromImage(gray); conv.Pixel(1, 1).R != 180 {
		t.Fatalf("Gray conversion failed: %+v", conv.Pixel(1, 1))
	}

	if sub := pbSrc.SubImage(10, 10, 2, 2); sub.Width != 0 || sub.Height != 0 {
		t.Fatalf("out-of-bounds SubImage should be empty, got %dx%d", sub.Width, sub.Height)
	}
	pbSrc.ScaleInto(nil, 2, 2)
	same := NewPixelBuffer(4, 4)
	pbSrc.ScaleInto(same, 4, 4)
	pbSrc.ScaleInto(same, 0, 0)

	// BlitBlockRuns, DrawImage across all modes, partial clip cropping, DemoteImagesInRect
	buf := NewBuffer(12, 8)
	buf.Clear(style.RGB(10, 10, 10))
	img := NewPixelBuffer(8, 8)
	img.FillRect(0, 0, 8, 8, style.RGB(200, 100, 50))
	img.SetPixel(0, 0, style.RGBA(10, 20, 30, 128))
	img.SetPixel(1, 0, style.RGBA(0, 0, 0, 0))
	buf.BlitBlockRuns(Rect{0, 0, 6, 3}, img, 0)
	buf.BlitBlockRuns(Rect{0, 0, 6, 3}, nil, 2)

	buf.DrawImage(Rect{0, 0, 4, 2}, img, GraphicsQuadrant)
	buf.DrawImage(Rect{4, 0, 4, 2}, img, GraphicsSextant)
	buf.DrawImage(Rect{8, 0, 4, 2}, img, GraphicsBraille)
	buf.DrawImage(Rect{0, 2, 4, 2}, img, GraphicsHalfBlock)

	// Native Kitty + Sixel with partial clip + DemoteImagesInRect
	buf.Caps = Capabilities{KittyGraphics: true, Sixel: true, CellWidthPx: 4, CellHeightPx: 8}
	buf.PushClip(Rect{1, 1, 6, 6})
	buf.DrawImageWithID(0, Rect{0, 0, 4, 4}, img, GraphicsKitty)
	buf.DrawImageWithID(42, Rect{3, 3, 4, 4}, img, GraphicsSixel)
	buf.PopClip()
	if len(buf.Images) != 2 {
		t.Fatalf("expected 2 native placements, got %d", len(buf.Images))
	}
	buf.DemoteImagesInRect(Rect{1, 1, 2, 2}) // demotes Kitty placement, keeps Sixel placement
	if len(buf.Images) != 1 || buf.Images[0].ID != 42 {
		t.Fatalf("expected only Sixel placement ID=42 to remain after demote, got %+v", buf.Images)
	}

	// Sixel >256 unique colors triggers median-cut quantization + multiple 6px bands + transparency
	big := NewPixelBuffer(32, 16)
	for y := 0; y < 16; y++ {
		for x := 0; x < 32; x++ {
			if x == 0 && y == 0 {
				continue // transparent
			}
			big.SetPixel(x, y, style.RGB(uint8(x*8), uint8(y*16), uint8((x+y)*5)))
		}
	}
	sixel := EncodeSixelImage(big)
	if !bytes.HasPrefix(sixel, []byte("\x1bP0;1;0q")) || !bytes.HasSuffix(sixel, []byte("\x1b\\")) {
		t.Fatalf("unexpected Sixel framing")
	}

	// Kitty compression + >4096 byte chunking + Quiet=0
	large := NewPixelBuffer(64, 64)
	for i := 0; i < len(large.Pix); i += 4 {
		large.Pix[i] = uint8(i)
		large.Pix[i+1] = uint8(i >> 3)
		large.Pix[i+2] = uint8(i >> 5)
		large.Pix[i+3] = 255
	}
	kittyRaw := EncodeKittyImage(large, KittyEncodeOptions{ID: 5, Cols: 8, Rows: 4, Quiet: 0})
	if bytes.Count(kittyRaw, []byte("\x1b_G")) < 2 {
		t.Fatalf("expected multi-chunk Kitty transmission")
	}
	kittyZ := EncodeKittyImage(img, KittyEncodeOptions{ID: 6, Compress: true, Quiet: 2})
	if len(kittyZ) == 0 {
		t.Fatal("expected non-empty compressed Kitty output")
	}
	if len(AppendKittyDelete(nil, 0)) != 0 {
		t.Fatal("AppendKittyDelete id=0 should be a no-op")
	}
	if !bytes.Contains(AppendKittyDeleteAll(nil), []byte("d=A")) {
		t.Fatal("expected AppendKittyDeleteAll command")
	}
}

// ui.Image (and any DrawImage caller without a precomputed hash) hashes the full-resolution
// source on every paint of a native Kitty/Sixel image, i.e. on every frame in which its tree is
// repainted. The hash must cost a small fraction of the 16ms frame budget for a 1080p photo.
func BenchmarkContentHash1080p(b *testing.B) {
	pb := benchPhoto(1920, 1080)
	b.SetBytes(int64(len(pb.Pix)))
	b.ReportAllocs()
	for b.Loop() {
		_ = pb.ContentHash()
	}
}

// The content hash is an identity: equal pixels and dimensions give equal hashes, and any single
// changed byte or a different shape over the same bytes gives a different one.
func TestContentHashIdentity(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {3, 5}, {7, 9}, {64, 33}, {640, 480}} {
		a := benchPhoto(size[0], size[1])
		b := benchPhoto(size[0], size[1])
		if a.ContentHash() != b.ContentHash() {
			t.Fatalf("%v: equal pixels hash differently", size)
		}
		seen := map[uint64]int{a.ContentHash(): -1}
		tried := map[int]bool{}
		for _, off := range []int{0, 1, 3, len(b.Pix) / 2, len(b.Pix) - 5, len(b.Pix) - 1} {
			if off < 0 || tried[off] {
				continue
			}
			tried[off] = true
			c := benchPhoto(size[0], size[1])
			c.Pix[off] ^= 0x01
			h := c.ContentHash()
			if prev, dup := seen[h]; dup {
				t.Fatalf("%v: flipping byte %d collides with %d", size, off, prev)
			}
			seen[h] = off
		}
	}
	wide := &PixelBuffer{Width: 4, Height: 2, Pix: make([]byte, 32)}
	tall := &PixelBuffer{Width: 2, Height: 4, Pix: make([]byte, 32)}
	if wide.ContentHash() == tall.ContentHash() {
		t.Fatal("same bytes with a different shape hash equally")
	}
	var nilPB *PixelBuffer
	if nilPB.ContentHash() != 0 {
		t.Fatal("nil buffer must hash to 0")
	}

	// Reference XXH64 vectors (seed 0) pin the implementation to the published algorithm.
	for _, v := range []struct {
		in   string
		want uint64
	}{
		{"", 0xEF46DB3751D8E999},
		{"a", 0xD24EC4F1A98C6E5B},
		{"abc", 0x44BC2CF5AD770999},
		{"Nobody inspects the spammish repetition", 0xFBCEA83C8A378BF1},
	} {
		if got := xxh64([]byte(v.in), 0); got != v.want {
			t.Fatalf("xxh64(%q) = %#x, want %#x", v.in, got, v.want)
		}
	}
}

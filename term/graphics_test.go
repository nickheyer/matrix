package term

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"image"
	"image/color"
	"io"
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

func TestPixelBufferBoxDownscaleAndBilinearUpscale(t *testing.T) {
	// 40x40 4-quadrant image downscaled to 4x4 should preserve clean quadrant colors.
	src := NewPixelBuffer(40, 40)
	src.FillRect(0, 0, 20, 20, style.RGB(200, 0, 0))
	src.FillRect(20, 0, 20, 20, style.RGB(0, 200, 0))
	src.FillRect(0, 20, 20, 20, style.RGB(0, 0, 200))
	src.FillRect(20, 20, 20, 20, style.RGB(200, 200, 0))

	down := src.ScaleTo(4, 4)
	if down.Pixel(0, 0) != style.RGB(200, 0, 0) ||
		down.Pixel(3, 0) != style.RGB(0, 200, 0) ||
		down.Pixel(0, 3) != style.RGB(0, 0, 200) ||
		down.Pixel(3, 3) != style.RGB(200, 200, 0) {
		t.Fatalf("box downscale corrupted quadrants: TL=%+v TR=%+v BL=%+v BR=%+v",
			down.Pixel(0, 0), down.Pixel(3, 0), down.Pixel(0, 3), down.Pixel(3, 3))
	}

	// Bilinear upscale of 2x1 [black, white] -> 6x1 should smoothly interpolate middle pixels.
	small := NewPixelBuffer(2, 1)
	small.SetPixel(0, 0, style.RGB(0, 0, 0))
	small.SetPixel(1, 0, style.RGB(255, 255, 255))
	up := small.ScaleTo(6, 1)
	mid := up.Pixel(2, 0)
	if mid.R < 50 || mid.R > 160 {
		t.Fatalf("expected smooth bilinear midpoint in [50..160], got %+v", mid)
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

func TestKittyEncoderChunkingAndZlib(t *testing.T) {
	// Small image: single chunk, exact base64 payload round-trip.
	small := NewPixelBuffer(2, 2)
	small.SetPixel(0, 0, style.RGB(1, 2, 3))
	small.SetPixel(1, 1, style.RGB(250, 251, 252))

	enc := string(EncodeKittyImage(small, KittyEncodeOptions{ID: 7, Cols: 4, Rows: 2, Quiet: 2}))
	if !strings.HasPrefix(enc, "\x1b_Ga=T,f=32,s=2,v=2,c=4,r=2,i=7,C=1,q=2,m=0;") || !strings.HasSuffix(enc, "\x1b\\") {
		t.Fatalf("unexpected small Kitty encoding: %q", enc)
	}
	semi := strings.IndexByte(enc, ';')
	raw, err := base64.StdEncoding.DecodeString(enc[semi+1 : len(enc)-2])
	if err != nil || !bytes.Equal(raw, small.Pix) {
		t.Fatalf("small Kitty payload mismatch: err=%v len=%d", err, len(raw))
	}

	// Large 64x64 image -> multiple <=4096-byte chunks.
	big := NewPixelBuffer(64, 64)
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			big.SetPixel(x, y, style.RGB(uint8(x*4), uint8(y*4), uint8((x+y)*2)))
		}
	}
	chunked := string(EncodeKittyImage(big, KittyEncodeOptions{ID: 9, Cols: 8, Rows: 4, Quiet: 2}))
	parts := strings.Split(chunked, "\x1b\\")
	// Final split element after trailing ST is empty.
	parts = parts[:len(parts)-1]
	if len(parts) < 5 {
		t.Fatalf("expected >=5 chunks for 64x64 RGBA, got %d", len(parts))
	}
	var reassembled strings.Builder
	for i, part := range parts {
		if !strings.HasPrefix(part, "\x1b_G") {
			t.Fatalf("chunk %d missing APC prefix", i)
		}
		sep := strings.IndexByte(part, ';')
		header := part[3:sep]
		payload := part[sep+1:]
		if len(payload) > 4096 {
			t.Fatalf("chunk %d exceeded 4096 bytes: %d", i, len(payload))
		}
		if i < len(parts)-1 && !strings.Contains(header, "m=1") {
			t.Fatalf("intermediate chunk %d missing m=1: %q", i, header)
		}
		if i == len(parts)-1 && !strings.Contains(header, "m=0") {
			t.Fatalf("final chunk missing m=0: %q", header)
		}
		reassembled.WriteString(payload)
	}
	decoded, err := base64.StdEncoding.DecodeString(reassembled.String())
	if err != nil || !bytes.Equal(decoded, big.Pix) {
		t.Fatalf("chunked Kitty reassembly failed: err=%v len=%d/%d", err, len(decoded), len(big.Pix))
	}

	// Zlib compressed option (o=z) on a compressible UI graphic (solid bands + circle).
	chart := NewPixelBuffer(64, 64)
	chart.Clear(style.RGB(22, 22, 30))
	chart.FillCircle(32, 32, 20, style.RGB(122, 162, 247))
	zEnc := string(EncodeKittyImage(chart, KittyEncodeOptions{ID: 10, Compress: true, Quiet: 2}))
	if !strings.Contains(zEnc, ",o=z,") {
		t.Fatalf("expected o=z flag in compressed Kitty stream")
	}
	zParts := strings.Split(zEnc, "\x1b\\")
	zParts = zParts[:len(zParts)-1]
	var zb64 strings.Builder
	for _, p := range zParts {
		zb64.WriteString(p[strings.IndexByte(p, ';')+1:])
	}
	zRaw, err := base64.StdEncoding.DecodeString(zb64.String())
	if err != nil {
		t.Fatalf("base64 decode compressed Kitty failed: %v", err)
	}
	zr, err := zlib.NewReader(bytes.NewReader(zRaw))
	if err != nil {
		t.Fatalf("zlib reader failed: %v", err)
	}
	unzipped, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil || !bytes.Equal(unzipped, chart.Pix) {
		t.Fatalf("zlib Kitty round-trip mismatch: err=%v len=%d", err, len(unzipped))
	}
}

func TestSixelEncoderLosslessAndMedianCut(t *testing.T) {
	// 1. Exact <=256 color image with wide uniform bars (triggers RLE '!<count>') & transparency.
	pb := NewPixelBuffer(20, 12)
	pb.FillRect(0, 0, 20, 6, style.RGB(255, 0, 0))
	pb.FillRect(0, 6, 10, 6, style.RGB(0, 255, 0))
	// Right half of bottom band stays transparent!
	out := string(EncodeSixelImage(pb))
	if !strings.HasPrefix(out, "\x1bP0;1;0q\"1;1;20;12") || !strings.HasSuffix(out, "\x1b\\") {
		t.Fatalf("unexpected Sixel header/terminator: %q", out)
	}
	if !strings.Contains(out, "#0;2;100;0;0") || !strings.Contains(out, "#1;2;0;100;0") {
		t.Fatalf("expected exact red/green palette definitions in Sixel output: %q", out)
	}
	if !strings.Contains(out, "!20~") {
		t.Fatalf("expected RLE !20~ for solid 20-px 6-row band, got %q", out)
	}

	// 2. High-color gradient (>4000 unique colors) -> median-cut down to <=256 palette entries.
	grad := NewPixelBuffer(64, 64)
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			grad.SetPixel(x, y, style.RGB(uint8(x*4), uint8(y*4), uint8((x^y)*4)))
		}
	}
	sixel := string(EncodeSixelImage(grad))
	if !strings.HasPrefix(sixel, "\x1bP0;1;0q\"1;1;64;64") || !strings.HasSuffix(sixel, "\x1b\\") {
		t.Fatalf("unexpected median-cut Sixel framing")
	}
	if strings.Contains(sixel, "#256;") {
		t.Fatalf("Sixel palette exceeded 256 color registers")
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

func TestPixelBufferFromYCbCrAndScaleIntoReuse(t *testing.T) {
	ycc := image.NewYCbCr(image.Rect(0, 0, 16, 16), image.YCbCrSubsampleRatio420)
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			yi := ycc.YOffset(x, y)
			ci := ycc.COffset(x, y)
			ycc.Y[yi] = uint8(40 + x*10)
			ycc.Cb[ci] = uint8(96 + y*4)
			ycc.Cr[ci] = uint8(160 - x*3)
		}
	}
	pb := PixelBufferFromImage(ycc)
	if pb.Width != 16 || pb.Height != 16 {
		t.Fatalf("unexpected YCbCr dimensions: %dx%d", pb.Width, pb.Height)
	}
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			er, eg, eb, _ := ycc.At(x, y).RGBA()
			got := pb.Pixel(x, y)
			if got.R != uint8(er>>8) || got.G != uint8(eg>>8) || got.B != uint8(eb>>8) || got.A != 255 {
				t.Fatalf("YCbCr pixel (%d,%d) = %+v, want RGB(%d,%d,%d)", x, y, got, uint8(er>>8), uint8(eg>>8), uint8(eb>>8))
			}
		}
	}

	// Verify ScaleInto reuses backing Pix slice without reallocating when resizing smaller/equal.
	dst := NewPixelBuffer(80, 40)
	origPtr := &dst.Pix[0]
	pb.ScaleInto(dst, 60, 30)
	if dst.Width != 60 || dst.Height != 30 {
		t.Fatalf("unexpected scaled dimensions: %dx%d", dst.Width, dst.Height)
	}
	if &dst.Pix[0] != origPtr {
		t.Fatalf("expected ScaleInto to reuse dst.Pix backing slice")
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

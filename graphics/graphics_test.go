package graphics

import (
	"image"
	"image/color"
	"runtime"
	"testing"
	"weak"

	"github.com/nickheyer/matrix/style"
)

type testCell struct {
	ch     rune
	fg, bg style.Color
}

type testSink struct {
	w, h     int
	clip     style.Rect
	backdrop style.Color
	cells    []testCell
}

func newTestSink(w, h int, bg style.Color) *testSink {
	cells := make([]testCell, w*h)
	for i := range cells {
		cells[i] = testCell{ch: ' ', fg: style.Default, bg: bg}
	}
	return &testSink{w: w, h: h, clip: style.Rect{W: w, H: h}, backdrop: style.RGB(0, 0, 0), cells: cells}
}

func (s *testSink) ClipRect() style.Rect         { return s.clip }
func (s *testSink) DefaultBackdrop() style.Color { return s.backdrop }
func (s *testSink) CellBG(x, y int) style.Color  { return s.at(x, y).bg }
func (s *testSink) at(x, y int) testCell         { return s.cells[y*s.w+x] }
func (s *testSink) SetCell(x, y int, ch rune, fg, bg style.Color) {
	if !s.clip.Contains(x, y) {
		return
	}
	if !bg.IsSet() {
		bg = s.cells[y*s.w+x].bg
	}
	s.cells[y*s.w+x] = testCell{ch: ch, fg: fg, bg: bg}
}

func TestPixelBufferPrimitivesAndImageInterop(t *testing.T) {
	pb := NewPixelBuffer(16, 16)
	pb.Clear(style.RGB(10, 20, 30))
	if c := pb.Pixel(0, 0); c != style.RGB(10, 20, 30) {
		t.Fatalf("expected cleared pixel (10,20,30), got %+v", c)
	}

	pb.SetPixel(2, 2, style.RGBA(250, 20, 30, 128))
	blended := pb.Pixel(2, 2)
	if blended.R < 120 || blended.R > 140 || blended.A != 255 {
		t.Fatalf("unexpected alpha-blended pixel: %+v", blended)
	}

	pb.FillRect(4, 4, 4, 4, style.RGB(0, 200, 100))
	if pb.Pixel(5, 5) != style.RGB(0, 200, 100) {
		t.Fatalf("FillRect failed at (5,5): %+v", pb.Pixel(5, 5))
	}
	pb.StrokeRect(0, 0, 16, 16, style.RGB(255, 255, 255))
	if pb.Pixel(15, 15) != style.RGB(255, 255, 255) {
		t.Fatal("StrokeRect corner missing")
	}
	pb.DrawLine(0, 0, 15, 15, style.RGB(255, 0, 0))
	if pb.Pixel(8, 8) != style.RGB(255, 0, 0) {
		t.Fatal("DrawLine diagonal missing midpoint")
	}
	pb.DrawLineAA(1, 14, 14, 1, style.RGB(0, 128, 255))
	pb.FillCircle(8, 8, 3, style.RGB(255, 255, 0))
	if pb.Pixel(8, 8) != style.RGB(255, 255, 0) {
		t.Fatal("FillCircle center missing")
	}
	pb.DrawCircle(8, 8, 5, style.RGB(200, 0, 200))
	pb.FillTriangle(1, 1, 6, 1, 1, 6, style.RGB(12, 34, 56))
	if pb.Pixel(2, 2) != style.RGB(12, 34, 56) {
		t.Fatal("FillTriangle interior missing")
	}

	var img image.Image = pb
	if img.Bounds() != image.Rect(0, 0, 16, 16) {
		t.Fatalf("unexpected Bounds: %v", img.Bounds())
	}
	rgba := image.NewRGBA(image.Rect(0, 0, 4, 4))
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
	if empty := PixelBufferFromImage(nil); empty.Width != 0 || empty.Height != 0 {
		t.Fatal("nil image must return empty buffer")
	}
	if cp := PixelBufferFromImage(pb); cp.Pixel(8, 8) != pb.Pixel(8, 8) {
		t.Fatal("PixelBuffer self copy mismatch")
	}
	nrgba := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	nrgba.SetNRGBA(0, 0, color.NRGBA{40, 50, 60, 200})
	if PixelBufferFromImage(nrgba).Pixel(0, 0) != style.RGBA(40, 50, 60, 200) {
		t.Fatal("NRGBA conversion failed")
	}
	ycbcr := image.NewYCbCr(image.Rect(0, 0, 2, 2), image.YCbCrSubsampleRatio444)
	ycbcr.Y[0], ycbcr.Cb[0], ycbcr.Cr[0] = 128, 128, 128
	if PixelBufferFromImage(ycbcr).Pixel(0, 0).A != 255 {
		t.Fatal("YCbCr conversion failed")
	}
	gray := image.NewGray(image.Rect(0, 0, 2, 2))
	gray.SetGray(1, 1, color.Gray{Y: 180})
	if PixelBufferFromImage(gray).Pixel(1, 1).R != 180 {
		t.Fatal("Gray conversion failed")
	}
	if pb.ColorModel() != color.NRGBAModel || pb.At(-1, 0) != (color.NRGBA{}) {
		t.Fatal("ColorModel/At bounds failed")
	}
	if sub := pb.SubImage(99, 99, 2, 2); sub.Width != 0 || sub.Height != 0 {
		t.Fatal("out of bounds SubImage must be empty")
	}
	pb.ScaleInto(nil, 2, 2)
}

func TestSubcellBlitters(t *testing.T) {
	sink := newTestSink(4, 2, style.RGB(10, 10, 10))
	pb := NewPixelBuffer(4, 4)
	pb.SetPixel(0, 0, style.RGB(255, 0, 0))
	pb.SetPixel(0, 1, style.RGB(0, 0, 255))
	pb.SetPixel(1, 0, style.RGB(0, 255, 0))
	pb.SetPixel(1, 1, style.RGB(0, 255, 0))
	pb.SetPixel(2, 1, style.RGB(255, 255, 0))
	BlitHalfBlock(sink, style.Rect{W: 4, H: 2}, pb)

	if c := sink.at(0, 0); c.ch != '▀' || c.fg != style.RGB(255, 0, 0) || c.bg != style.RGB(0, 0, 255) {
		t.Fatalf("HalfBlock (0,0) = %+v", c)
	}
	if c := sink.at(1, 0); c.ch != ' ' || c.bg != style.RGB(0, 255, 0) {
		t.Fatalf("HalfBlock (1,0) = %+v", c)
	}
	if c := sink.at(2, 0); c.ch != '▄' || c.fg != style.RGB(255, 255, 0) || c.bg != style.RGB(10, 10, 10) {
		t.Fatalf("HalfBlock (2,0) = %+v", c)
	}

	qSink := newTestSink(1, 1, style.RGB(0, 0, 0))
	qPB := NewPixelBuffer(2, 2)
	qPB.Clear(style.RGB(0, 0, 0))
	qPB.SetPixel(0, 0, style.RGB(255, 255, 255))
	BlitQuadrant(qSink, style.Rect{W: 1, H: 1}, qPB)
	if qc := qSink.at(0, 0); qc.ch != '▘' && qc.ch != '▟' {
		t.Fatalf("expected quadrant glyph '▘' or '▟', got %q", qc.ch)
	}

	seen := make(map[rune]uint8, 64)
	for m := range uint8(64) {
		r := SextantRune(m)
		if prev, dup := seen[r]; dup {
			t.Fatalf("duplicate sextant rune %U for %d and %d", r, prev, m)
		}
		seen[r] = m
	}
	if SextantRune(0) != ' ' || SextantRune(0x15) != '▌' || SextantRune(0x2A) != '▐' || SextantRune(0x3F) != '█' {
		t.Fatal("unexpected special sextant runes")
	}
	if SextantRune(1) != 0x1FB00 || SextantRune(62) != 0x1FB3B {
		t.Fatal("unexpected sextant endpoints")
	}

	sSink := newTestSink(1, 1, style.RGB(0, 0, 0))
	sPB := NewPixelBuffer(2, 3)
	sPB.Clear(style.RGB(0, 0, 0))
	sPB.SetPixel(0, 0, style.RGB(255, 255, 255))
	sPB.SetPixel(0, 1, style.RGB(255, 255, 255))
	sPB.SetPixel(0, 2, style.RGB(255, 255, 255))
	BlitSextant(sSink, style.Rect{W: 1, H: 1}, sPB)
	if sc := sSink.at(0, 0); sc.ch != '▌' && sc.ch != '▐' {
		t.Fatalf("expected half sextant, got %q", sc.ch)
	}

	bSink := newTestSink(1, 1, style.RGB(10, 10, 10))
	bPB := NewPixelBuffer(2, 4)
	bPB.SetPixel(0, 0, style.RGB(255, 255, 255))
	bPB.SetPixel(1, 3, style.RGB(255, 255, 255))
	BlitBraille(bSink, style.Rect{W: 1, H: 1}, bPB)
	if bc := bSink.at(0, 0); bc.ch != rune(0x2800|0x01|0x80) {
		t.Fatalf("expected Braille U+2881, got %U", bc.ch)
	}

	aSink := newTestSink(2, 1, style.RGB(0, 0, 0))
	aPB := NewPixelBuffer(2, 1)
	aPB.SetPixel(0, 0, style.RGB(0, 0, 0))
	aPB.SetPixel(1, 0, style.RGB(255, 255, 255))
	BlitASCII(aSink, style.Rect{W: 2, H: 1}, aPB)
	if aSink.at(1, 0).ch != '@' {
		t.Fatalf("expected '@' for bright white ASCII pixel, got %q", aSink.at(1, 0).ch)
	}

	brSink := newTestSink(6, 2, style.RGB(0, 0, 0))
	BlitBlockRuns(brSink, style.Rect{W: 6, H: 2}, pb, 0)
	BlitBlockRuns(brSink, style.Rect{W: 6, H: 2}, nil, 2)
}

func TestResolveModeAndSubcellDimensions(t *testing.T) {
	both := Caps{Kitty: true, Sixel: true, Sextant: true, TrueColor: true}
	sixelOnly := Caps{Sixel: true}
	none := Caps{}

	if got := ResolveMode(ModeAuto, both); got != ModeKitty {
		t.Fatalf("Auto with Kitty+Sixel = %v, want Kitty", got)
	}
	if got := ResolveMode(ModeAuto, sixelOnly); got != ModeSixel {
		t.Fatalf("Auto with Sixel = %v, want Sixel", got)
	}
	if got := ResolveMode(ModeAuto, none); got != ModeHalfBlock {
		t.Fatalf("Auto with none = %v, want HalfBlock", got)
	}
	if got := ResolveMode(ModeKitty, sixelOnly); got != ModeSixel {
		t.Fatalf("Kitty -> Sixel = %v", got)
	}
	if got := ResolveMode(ModeSixel, none); got != ModeHalfBlock {
		t.Fatalf("Sixel -> HalfBlock = %v", got)
	}
	if got := ResolveMode(ModeSextant, none); got != ModeSextant {
		t.Fatalf("explicit Sextant must stay Sextant, got %v", got)
	}
	if got := ResolveMode(ModeBraille, both); got != ModeBraille {
		t.Fatalf("Braille = %v", got)
	}

	modes := []Mode{ModeAuto, ModeHalfBlock, ModeQuadrant, ModeSextant, ModeBraille, ModeASCII, ModeSixel, ModeKitty, Mode(99)}
	for _, m := range modes {
		if m.String() == "" {
			t.Fatalf("empty String for Mode(%d)", m)
		}
		sx, sy := SubcellDimensions(m, Caps{CellWidthPx: 10, CellHeightPx: 20})
		if sx <= 0 || sy <= 0 {
			t.Fatalf("invalid SubcellDimensions for %v: %dx%d", m, sx, sy)
		}
	}
}

func TestPlacementSourceRectHelpers(t *testing.T) {
	pb := NewPixelBuffer(40, 20)
	for i := range pb.Pix {
		pb.Pix[i] = uint8(i)
	}

	if got := (Placement{}).SourceRect(); got != (PixelRect{}) || !got.Empty() {
		t.Fatalf("nil-pixel placement source rect = %+v", got)
	}
	if (Placement{}).ResolvePixels(4, 4) != nil {
		t.Fatal("nil-pixel placement must resolve to nil")
	}
	full := Placement{Pixels: pb}
	if got := full.SourceRect(); got != (PixelRect{W: 40, H: 20}) {
		t.Fatalf("full source rect = %+v", got)
	}
	if full.ResolvePixels(0, 0) != pb || full.ResolvePixels(40, 20) != pb {
		t.Fatal("uncropped, unscaled placement must resolve to the shared buffer itself")
	}
	crop := Placement{Pixels: pb, Src: PixelRect{X: 10, Y: 5, W: 20, H: 10}}
	if got := crop.ResolvePixels(0, 0); got.Width != 20 || got.Height != 10 || got.Pix[0] != pb.Pix[(5*40+10)*4] {
		t.Fatalf("cropped resolve mismatch: %dx%d", got.Width, got.Height)
	}
	if got := crop.ResolvePixels(40, 30); got.Width != 40 || got.Height != 30 {
		t.Fatalf("scaled resolve = %dx%d, want 40x30", got.Width, got.Height)
	}

	src := PixelRect{W: 40, H: 20}
	cells := style.Rect{X: 2, Y: 3, W: 4, H: 2}
	left := SubSourceRect(src, cells, style.Rect{X: 2, Y: 3, W: 1, H: 2})
	rest := SubSourceRect(src, cells, style.Rect{X: 3, Y: 3, W: 3, H: 2})
	if left != (PixelRect{X: 0, Y: 0, W: 10, H: 20}) || rest != (PixelRect{X: 10, Y: 0, W: 30, H: 20}) {
		t.Fatalf("sub crops = %+v / %+v", left, rest)
	}
	tiny := PixelRect{W: 2, H: 1}
	wide := style.Rect{X: 0, Y: 0, W: 8, H: 4}
	for x := range 8 {
		for y := range 4 {
			got := SubSourceRect(tiny, wide, style.Rect{X: x, Y: y, W: 1, H: 1})
			if got.W < 1 || got.H < 1 || got.X < 0 || got.Y < 0 || got.X+got.W > 2 || got.Y+got.H > 1 {
				t.Fatalf("cell (%d,%d) mapped to invalid crop %+v", x, y, got)
			}
		}
	}
}

type poolHolder struct {
	held *PixelBuffer
}

func TestPixelPoolWeakCollectionAndBounds(t *testing.T) {
	var pool PixelPool[poolHolder]
	holds := func(h *poolHolder, pb *PixelBuffer) bool { return h.held == pb }

	a := pool.Acquire(64, 64, holds)
	pool.Release(a)
	func() {
		gone := &poolHolder{held: a}
		NoteHolder(a, weak.Make(gone))
	}()
	for range 10 {
		runtime.GC()
	}
	if got := pool.Acquire(64, 64, holds); got != a {
		t.Fatal("pixels last shown by a collected holder were not reused")
	}
	pool.Release(gotOrA(a))

	live := &poolHolder{}
	for range 100 {
		pb := pool.Acquire(16, 16, func(h *poolHolder, p *PixelBuffer) bool { return h.held != nil })
		live.held = pb
		NoteHolder(pb, weak.Make(live))
		pool.Release(pb)
	}
	if n := pool.LeaseCount(); n > MaxPoolLeases {
		t.Fatalf("pool tracks %d buffers, limit %d", n, MaxPoolLeases)
	}
	live.held = nil
	for range IdlePoolAcquires + MaxPoolLeases + 8 {
		pb := pool.Acquire(8, 8, holds)
		pool.Release(pb)
	}
	if pool.HasWidth(16) {
		t.Fatal("idle buffer of abandoned size still pooled")
	}
}

func gotOrA(a *PixelBuffer) *PixelBuffer { return a }

func makePhoto(w, h int) *PixelBuffer {
	pb := NewPixelBuffer(w, h)
	for i := range len(pb.Pix) / 4 {
		pb.Pix[i*4+0] = uint8(i * 31)
		pb.Pix[i*4+1] = uint8(i * 67)
		pb.Pix[i*4+2] = uint8(i * 113)
		pb.Pix[i*4+3] = 255
	}
	return pb
}

func TestContentHashIdentityAndXXH64Vectors(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {3, 5}, {7, 9}, {64, 33}, {640, 480}} {
		a := makePhoto(size[0], size[1])
		b := makePhoto(size[0], size[1])
		if a.ContentHash() != b.ContentHash() {
			t.Fatalf("%v: equal pixels hash differently", size)
		}
		seen := map[uint64]int{a.ContentHash(): -1}
		for _, off := range []int{0, 1, 3, len(b.Pix) / 2, len(b.Pix) - 1} {
			if off < 0 || off >= len(b.Pix) {
				continue
			}
			c := makePhoto(size[0], size[1])
			c.Pix[off] ^= 0x01
			h := c.ContentHash()
			if prev, dup := seen[h]; dup && prev != off {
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

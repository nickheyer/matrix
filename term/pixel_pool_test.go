package term

import (
	"runtime"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func kittyBuffer(w, h int) *Buffer {
	b := NewBuffer(w, h)
	b.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 8, CellHeightPx: 16}
	return b
}

func fill(pb *PixelBuffer, v byte) {
	for i := range pb.Pix {
		pb.Pix[i] = v
	}
}

func isTransparent(pb *PixelBuffer) bool {
	for _, v := range pb.Pix {
		if v != 0 {
			return false
		}
	}
	return true
}

// Pixels consumed on the spot (the cell-glyph fallbacks, a canvas clipped away entirely) are
// reused by the very next paint.
func TestPixelPoolReusesBuffersNothingShows(t *testing.T) {
	b := NewBuffer(20, 6)
	rect := Rect{X: 1, Y: 1, W: 8, H: 4}

	first := b.AcquirePixels(8, 8)
	fill(first, 200)
	b.DrawImage(rect, first, GraphicsHalfBlock)
	b.ReleasePixels(first)
	if len(b.Images) != 0 {
		t.Fatalf("half-block blit left %d native placements", len(b.Images))
	}

	second := b.AcquirePixels(8, 8)
	if second != first {
		t.Fatalf("a buffer nothing shows was not reused")
	}
	if !isTransparent(second) {
		t.Fatalf("a recycled buffer was handed out with the previous paint's pixels in it")
	}
	// Still in use: a second request must not get the same buffer.
	if third := b.AcquirePixels(8, 8); third == second {
		t.Fatalf("a buffer that was not released was handed out twice")
	}
	b.ReleasePixels(second)

	if other := b.AcquirePixels(4, 4); other == first || other.Width != 4 || other.Height != 4 {
		t.Fatalf("a request for another size got %dx%d (same buffer: %v)", other.Width, other.Height, other == first)
	}
	if n := testing.AllocsPerRun(50, func() {
		pb := b.AcquirePixels(8, 8)
		b.DrawImage(rect, pb, GraphicsHalfBlock)
		b.ReleasePixels(pb)
	}); n != 0 {
		t.Fatalf("a steady repaint allocates %.0f times per paint", n)
	}
}

// Pixels a native placement shows stay untouched for as long as any Buffer holds a placement
// of them - the Buffer they were drawn into, one they were blitted to, the renderer's front
// buffer - and come back once none does.
func TestPixelPoolNeverReusesPixelsAPlacementShows(t *testing.T) {
	surface := kittyBuffer(20, 6)
	rect := Rect{X: 1, Y: 1, W: 8, H: 4}
	paint := func(v byte) *PixelBuffer {
		pb := surface.AcquirePixels(64, 64)
		fill(pb, v)
		surface.DrawImageWithID(7, rect, pb, GraphicsKitty)
		surface.ReleasePixels(pb)
		return pb
	}

	a := paint(10)
	if len(surface.Images) != 1 || surface.Images[0].Pixels != a {
		t.Fatalf("expected one native placement of the acquired pixels, got %+v", surface.Images)
	}
	hashA := surface.Images[0].Hash

	// Copied to a screen buffer (layer compositing), then the surface is repainted.
	screen := kittyBuffer(40, 12)
	screen.Blit(surface, 5, 2)
	surface.Clear(style.NoColor)
	bpix := paint(20)
	if bpix == a {
		t.Fatalf("pixels still shown by the screen buffer were reused")
	}
	if a.Pix[0] != 10 || a.ContentHash() != hashA {
		t.Fatalf("pixels still shown by the screen buffer were overwritten")
	}

	// A damage-clipped repaint keeps the old generation for the cells outside the clip: both
	// stay alive.
	surface.PushClip(Rect{X: 1, Y: 1, W: 4, H: 4})
	c := paint(30)
	surface.PopClip()
	if c == a || c == bpix {
		t.Fatalf("a clipped repaint reused pixels that are still placed")
	}

	// The screen is repainted from the surface: nothing shows a any more.
	screen.Clear(style.NoColor)
	screen.Blit(surface, 5, 2)
	surface.Clear(style.NoColor)
	d := paint(40)
	if d != a {
		t.Fatalf("pixels no placement shows any more were not reused")
	}
	if !isTransparentExceptFill(d, 40) {
		t.Fatalf("recycled pixels were not cleared before the next paint drew into them")
	}

	// Tinting replaces a placement's pixels with a derived copy; splitting shares them.
	surface.OccludeImagesInRect(Rect{X: 3, Y: 2, W: 2, H: 1})
	if len(surface.Images) < 2 {
		t.Fatalf("occlusion did not split the placement (%d placements)", len(surface.Images))
	}
	if e := paint(50); e == d {
		t.Fatalf("pixels shown by split placements were reused")
	}
}

func isTransparentExceptFill(pb *PixelBuffer, v byte) bool {
	for _, got := range pb.Pix {
		if got != v {
			return false
		}
	}
	return true
}

// The renderer's front buffer mirrors the placements of the last frame written: their pixels
// are not reused while it does, even after the back buffer has moved on.
func TestPixelPoolSeesTheRenderersFrontBuffer(t *testing.T) {
	d := NewDiffRenderer(20, 6, style.ProfileTrueColor)
	caps := Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 8, CellHeightPx: 16}
	d.Back.Caps = caps
	rect := Rect{X: 1, Y: 1, W: 8, H: 4}
	frame := func(v byte) *PixelBuffer {
		d.Back.Clear(style.NoColor)
		pb := d.Back.AcquirePixels(64, 64)
		fill(pb, v)
		d.Back.DrawImageWithID(7, rect, pb, GraphicsKitty)
		d.Back.ReleasePixels(pb)
		return pb
	}
	flush := func() {
		if _, err := d.DiffAndFlush(discard{}, false); err != nil {
			t.Fatal(err)
		}
	}

	a := frame(1)
	flush()
	if len(d.Front.Images) != 1 || d.Front.Images[0].Pixels != a {
		t.Fatalf("front buffer does not mirror the frame's placement")
	}
	b := frame(2) // back repainted; front still shows a
	if b == a {
		t.Fatalf("pixels the front buffer shows were reused by the next frame")
	}
	flush()
	c := frame(3) // front shows b now: a is free again
	if c != a {
		t.Fatalf("a steady animation should alternate between two buffers")
	}
	flush()

	seen := map[*PixelBuffer]bool{a: true, b: true}
	for i := 0; i < 50; i++ {
		pb := frame(byte(4 + i))
		seen[pb] = true
		flush()
		if got := d.Front.Images[0]; got.Pixels != pb || got.Hash != pb.ContentHash() || pb.Pix[0] != byte(4+i) {
			t.Fatalf("frame %d: the front buffer's placement does not hold the frame's pixels", i)
		}
	}
	if len(seen) > 2 {
		t.Fatalf("a steady animation cycled through %d pixel buffers, want 2", len(seen))
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// A Buffer that was thrown away (a layer surface that is gone) no longer holds anything.
func TestPixelPoolForgetsCollectedBuffers(t *testing.T) {
	surface := kittyBuffer(20, 6)
	rect := Rect{X: 1, Y: 1, W: 8, H: 4}
	a := surface.AcquirePixels(64, 64)
	surface.DrawImageWithID(7, rect, a, GraphicsKitty)
	surface.ReleasePixels(a)
	func() {
		gone := kittyBuffer(40, 12)
		gone.Blit(surface, 0, 0)
	}()
	surface.Clear(style.NoColor)
	for i := 0; i < 10; i++ {
		runtime.GC()
	}
	if got := surface.AcquirePixels(64, 64); got != a {
		t.Fatalf("pixels last shown by a collected Buffer were not reused")
	}
}

// A pool keeps track of a bounded number of buffers and lets go of sizes nobody asks for.
func TestPixelPoolIsBounded(t *testing.T) {
	b := kittyBuffer(60, 20)
	for i := 0; i < 200; i++ {
		// Every paint stays placed (never cleared): none of these can be reused.
		pb := b.AcquirePixels(16, 16)
		b.DrawImageWithID(uint32(i+1), Rect{X: i % 50, Y: i % 10, W: 2, H: 1}, pb, GraphicsKitty)
		b.ReleasePixels(pb)
	}
	if n := len(b.pixels.leases); n > pixelPoolMaxLeases {
		t.Fatalf("pool tracks %d buffers, limit %d", n, pixelPoolMaxLeases)
	}
	b.Clear(style.NoColor)
	// Sizes left behind by a resize are dropped after enough acquisitions of other sizes.
	for i := 0; i < pixelPoolIdleAcquires+pixelPoolMaxLeases+8; i++ {
		pb := b.AcquirePixels(8, 8)
		b.ReleasePixels(pb)
	}
	for _, l := range b.pixels.leases {
		if l.pb.Width == 16 {
			t.Fatalf("an idle buffer of an abandoned size is still pooled")
		}
	}
}

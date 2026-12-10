package term

import (
	"runtime"
	"testing"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
)

func kittyBufferForPool(w, h int) *Buffer {
	b := NewBuffer(w, h)
	b.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 4, CellHeightPx: 8}
	return b
}

func TestPixelPoolForgetsCollectedBuffers(t *testing.T) {
	surface := kittyBufferForPool(20, 6)
	rect := Rect{X: 1, Y: 1, W: 8, H: 4}
	a := surface.AcquirePixels(64, 64)
	surface.DrawImageWithID(7, rect, a, graphics.ModeKitty)
	surface.ReleasePixels(a)
	func() {
		gone := kittyBufferForPool(40, 12)
		gone.Blit(surface, 0, 0)
	}()
	surface.Clear(style.NoColor)
	for range 10 {
		runtime.GC()
	}
	if got := surface.AcquirePixels(64, 64); got != a {
		t.Fatal("pixels last shown by a collected Buffer were not reused")
	}
}

func TestPixelPoolIsBounded(t *testing.T) {
	b := kittyBufferForPool(60, 20)
	for i := range 200 {
		pb := b.AcquirePixels(16, 16)
		b.DrawImageWithID(uint32(i+1), Rect{X: i % 50, Y: i % 10, W: 2, H: 1}, pb, graphics.ModeKitty)
		b.ReleasePixels(pb)
	}
	if n := b.pixels.LeaseCount(); n > graphics.MaxPoolLeases {
		t.Fatalf("pool tracks %d buffers, limit %d", n, graphics.MaxPoolLeases)
	}
	b.Clear(style.NoColor)
	for range graphics.IdlePoolAcquires + graphics.MaxPoolLeases + 8 {
		pb := b.AcquirePixels(8, 8)
		b.ReleasePixels(pb)
	}
	if b.pixels.HasWidth(16) {
		t.Fatal("an idle buffer of an abandoned size is still pooled")
	}
}

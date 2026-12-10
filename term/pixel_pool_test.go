package term

import (
	"runtime"
	"testing"

	"github.com/nickheyer/matrix/style"
)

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

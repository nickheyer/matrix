package term

import (
	"slices"

	"github.com/nickheyer/matrix/graphics"
)

func bufferHoldsPixels(b *Buffer, pb *graphics.PixelBuffer) bool {
	return slices.ContainsFunc(b.Images, func(p graphics.Placement) bool { return p.Pixels == pb })
}

func notePixelHolder(pb *graphics.PixelBuffer, b *Buffer) {
	if pb == nil || b == nil {
		return
	}
	graphics.NoteHolder(pb, b.weakSelf())
}

// AcquirePixels returns a transparent w x h PixelBuffer for one paint, recycled once no
// placement in b (or any Buffer it was copied to) references its pixels.
func (b *Buffer) AcquirePixels(w, h int) *graphics.PixelBuffer {
	return b.pixels.Acquire(w, h, bufferHoldsPixels)
}

// ReleasePixels ends the paint a PixelBuffer was acquired for with AcquirePixels.
func (b *Buffer) ReleasePixels(pb *graphics.PixelBuffer) {
	b.pixels.Release(pb)
}

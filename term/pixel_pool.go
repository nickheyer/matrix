package term

import (
	"slices"
	"weak"
)

// Pooled pixel buffers.
//
// A canvas that draws into a fresh PixelBuffer on every paint allocates Width*Height*4 bytes
// per frame. The obvious cure - hand the buffer back to a pool as soon as it has been drawn -
// is only correct for the cell-glyph fallbacks, which read the pixels and are done with them.
// A native placement (Kitty, Sixel) keeps pointing at the pixels: the Buffer it was drawn into
// holds it until the canvas is painted again, the layer surface or front buffer it was copied
// to holds it longer, and a canvas repainted under a damage clip leaves the previous
// generation in place for the cells outside the clip. The renderer reads those pixels when it
// uploads them, and again when the terminal has lost them. Reusing such a buffer early
// would put one frame's pixels under another frame's hash.
//
// So a buffer comes back when - and only when - nothing references it any more, and that is
// looked up rather than counted: a lease remembers every Buffer a placement of its pixels was
// ever added to (weakly: a discarded surface is simply gone), and before the pixels are handed
// out again those Buffers' placement lists are searched for them. Whatever happens to a
// placement inside a Buffer - cleared, clipped, split, tinted, demoted - needs no bookkeeping.
// Only the three places where a placement enters a Buffer record it: Buffer.DrawImage*,
// Buffer.Blit/BlitRect, and the renderer mirroring Back into Front.

// pixelLease is one pooled PixelBuffer.
type pixelLease struct {
	pb *PixelBuffer
	// inUse is set between AcquirePixels and ReleasePixels.
	inUse bool
	// holders are the Buffers a placement showing pb was added to.
	holders []weak.Pointer[Buffer]
	// stamp is the pool's acquire counter when the lease was last handed out.
	stamp uint64
}

// referenced reports whether a placement in any holder still shows the lease's pixels, and
// forgets the holders that no longer do.
func (l *pixelLease) referenced() bool {
	kept := l.holders[:0]
	for _, wp := range l.holders {
		b := wp.Value()
		if b == nil {
			continue
		}
		if slices.ContainsFunc(b.Images, func(p ImagePlacement) bool { return p.Pixels == l.pb }) {
			kept = append(kept, wp)
		}
	}
	clear(l.holders[len(kept):])
	l.holders = kept
	return len(kept) > 0
}

// notePixelHolder records that a placement showing pb now lives in b. A no-op for pixels that
// do not come from a pool.
func notePixelHolder(pb *PixelBuffer, b *Buffer) {
	if pb == nil || pb.lease == nil || b == nil {
		return
	}
	l := pb.lease
	wp := b.weakSelf()
	if !slices.Contains(l.holders, wp) {
		l.holders = append(l.holders, wp)
	}
}

func (b *Buffer) weakSelf() weak.Pointer[Buffer] {
	if !b.selfSet {
		b.self = weak.Make(b)
		b.selfSet = true
	}
	return b.self
}

const (
	// pixelPoolMaxLeases bounds the buffers one pool keeps track of. Beyond it the lease that
	// has gone unused the longest is forgotten (its pixels are then ordinary garbage).
	pixelPoolMaxLeases = 16
	// pixelPoolIdleAcquires is how many acquisitions a free buffer of a size nobody asks for
	// any more survives (a canvas that was resized leaves such buffers behind).
	pixelPoolIdleAcquires = 64
)

// pixelPool is the per-Buffer pool behind AcquirePixels.
type pixelPool struct {
	leases []*pixelLease
	clock  uint64
}

// AcquirePixels returns a transparent w x h PixelBuffer for one paint: draw into it, show it
// with DrawImage (or a Blit*), then hand it back with ReleasePixels. Buffers are recycled
// between paints once no image placement - in b or in any Buffer b's placements were copied
// to - shows their pixels any more, so a canvas that repaints every frame stops allocating
// pixel memory after its first few frames, in every GraphicsMode.
//
// The buffer belongs to the pool: do not use it after ReleasePixels, and do not add a placement
// of it to Buffer.Images by hand (the pool would not know about it).
func (b *Buffer) AcquirePixels(w, h int) *PixelBuffer {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	p := &b.pixels
	p.clock++

	var found *pixelLease
	kept := p.leases[:0]
	for _, l := range p.leases {
		if found == nil && !l.inUse && l.pb.Width == w && l.pb.Height == h && !l.referenced() {
			found = l
			kept = append(kept, l)
			continue
		}
		// A free buffer of a size that has not been asked for in a long time is let go.
		if !l.inUse && p.clock-l.stamp > pixelPoolIdleAcquires && !l.referenced() {
			l.pb.lease = nil
			continue
		}
		kept = append(kept, l)
	}
	clear(p.leases[len(kept):])
	p.leases = kept

	if found != nil {
		clear(found.pb.Pix)
		found.inUse = true
		found.stamp = p.clock
		return found.pb
	}

	pb := NewPixelBuffer(w, h)
	if len(p.leases) >= pixelPoolMaxLeases {
		// Forget the lease that was handed out longest ago; whoever still shows its pixels
		// keeps them, they just never come back here.
		oldest := 0
		for i, l := range p.leases {
			if l.stamp < p.leases[oldest].stamp {
				oldest = i
			}
		}
		p.leases[oldest].pb.lease = nil
		p.leases = slices.Delete(p.leases, oldest, oldest+1)
	}
	l := &pixelLease{pb: pb, inUse: true, stamp: p.clock}
	pb.lease = l
	p.leases = append(p.leases, l)
	return pb
}

// ReleasePixels ends the paint a buffer was acquired for with AcquirePixels. The buffer is
// reused by a later AcquirePixels of the same size once nothing shows its pixels any more.
// It is a no-op for any other PixelBuffer.
func (b *Buffer) ReleasePixels(pb *PixelBuffer) {
	if pb != nil && pb.lease != nil {
		pb.lease.inUse = false
	}
}

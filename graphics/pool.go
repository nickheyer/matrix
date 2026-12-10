package graphics

import (
	"slices"
	"weak"
)

const (
	// MaxPoolLeases bounds how many PixelBuffers a PixelPool tracks at once.
	MaxPoolLeases = 16
	// IdlePoolAcquires is how many acquisitions an unused buffer of another size survives.
	IdlePoolAcquires = 64
)

type pixelLease[T any] struct {
	pb      *PixelBuffer
	inUse   bool
	holders []weak.Pointer[T]
	stamp   uint64
}

func (l *pixelLease[T]) referenced(holds func(*T, *PixelBuffer) bool) bool {
	kept := l.holders[:0]
	for _, wp := range l.holders {
		h := wp.Value()
		if h == nil {
			continue
		}
		if holds(h, l.pb) {
			kept = append(kept, wp)
		}
	}
	clear(l.holders[len(kept):])
	l.holders = kept
	return len(kept) > 0
}

// NoteHolder records that holder currently retains a placement pointing to pb.
// It is a no-op for PixelBuffers that were not acquired from a matching PixelPool[T].
func NoteHolder[T any](pb *PixelBuffer, wp weak.Pointer[T]) {
	if pb == nil || pb.lease == nil {
		return
	}
	l, ok := pb.lease.(*pixelLease[T])
	if !ok {
		return
	}
	if !slices.Contains(l.holders, wp) {
		l.holders = append(l.holders, wp)
	}
}

// PixelPool recycles PixelBuffers safely once no weak holder still displays their pixels.
type PixelPool[T any] struct {
	leases []*pixelLease[T]
	clock  uint64
}

// Acquire returns a transparent w x h PixelBuffer, reusing a released lease when holds reports
// no surviving references.
func (p *PixelPool[T]) Acquire(w, h int, holds func(*T, *PixelBuffer) bool) *PixelBuffer {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	p.clock++

	var found *pixelLease[T]
	kept := p.leases[:0]
	for _, l := range p.leases {
		if found == nil && !l.inUse && l.pb.Width == w && l.pb.Height == h && !l.referenced(holds) {
			found = l
			kept = append(kept, l)
			continue
		}
		if !l.inUse && p.clock-l.stamp > IdlePoolAcquires && !l.referenced(holds) {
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
	if len(p.leases) >= MaxPoolLeases {
		oldest := 0
		for i, l := range p.leases {
			if l.stamp < p.leases[oldest].stamp {
				oldest = i
			}
		}
		p.leases[oldest].pb.lease = nil
		p.leases = slices.Delete(p.leases, oldest, oldest+1)
	}
	l := &pixelLease[T]{pb: pb, inUse: true, stamp: p.clock}
	pb.lease = l
	p.leases = append(p.leases, l)
	return pb
}

// Release marks a pooled PixelBuffer as no longer actively being drawn into.
func (p *PixelPool[T]) Release(pb *PixelBuffer) {
	if pb == nil || pb.lease == nil {
		return
	}
	if l, ok := pb.lease.(*pixelLease[T]); ok {
		l.inUse = false
	}
}

// LeaseCount returns the number of leases currently tracked by the pool.
func (p *PixelPool[T]) LeaseCount() int {
	return len(p.leases)
}

// HasWidth reports whether the pool currently retains any lease of width w.
func (p *PixelPool[T]) HasWidth(w int) bool {
	for _, l := range p.leases {
		if l.pb.Width == w {
			return true
		}
	}
	return false
}

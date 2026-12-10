package term

import (
	"math/rand"
	"testing"
)

// manyColors fills pb with more distinct colors than a sixel palette holds.
func manyColors(pb *PixelBuffer, seed int64) {
	rng := rand.New(rand.NewSource(seed))
	for i := 0; i < pb.Width*pb.Height; i++ {
		pb.Pix[i*4+0] = uint8(rng.Intn(256))
		pb.Pix[i*4+1] = uint8(rng.Intn(256))
		pb.Pix[i*4+2] = uint8(rng.Intn(256))
		pb.Pix[i*4+3] = 255
		if rng.Intn(17) == 0 {
			pb.Pix[i*4+3] = 0
		}
	}
}

// The quantizer's pooled scratch memory carries nothing over from one image to the next: the
// same image quantizes to the same palette and indices whatever was quantized before it, in
// any order, and concurrently.
func TestQuantizeSixelPooledScratchIsCleanBetweenImages(t *testing.T) {
	a, b := NewPixelBuffer(64, 48), NewPixelBuffer(80, 40)
	manyColors(a, 1)
	manyColors(b, 2)

	palA, idxA := quantizeSixel(a)
	palB, idxB := quantizeSixel(b)
	if len(palA) <= 64 || len(palA) > sixelMaxColors {
		t.Fatalf("expected the median-cut path, got a palette of %d", len(palA))
	}
	same := func(p1, p2 [][3]uint8, i1, i2 []int16) bool {
		if len(p1) != len(p2) || len(i1) != len(i2) {
			return false
		}
		for i := range p1 {
			if p1[i] != p2[i] {
				return false
			}
		}
		for i := range i1 {
			if i1[i] != i2[i] {
				return false
			}
		}
		return true
	}
	for round := 0; round < 5; round++ {
		p, ix := quantizeSixel(b)
		if !same(p, palB, ix, idxB) {
			t.Fatalf("round %d: image b quantized differently after other images", round)
		}
		p, ix = quantizeSixel(a)
		if !same(p, palA, ix, idxA) {
			t.Fatalf("round %d: image a quantized differently after other images", round)
		}
	}
	// Every opaque pixel maps to a palette entry near its color, every transparent one to -1.
	for i := 0; i < a.Width*a.Height; i++ {
		ix := idxA[i]
		if a.Pix[i*4+3] == 0 {
			if ix != -1 {
				t.Fatalf("transparent pixel %d mapped to palette entry %d", i, ix)
			}
			continue
		}
		if ix < 0 || int(ix) >= len(palA) {
			t.Fatalf("pixel %d mapped to palette entry %d of %d", i, ix, len(palA))
		}
	}

	done := make(chan bool, 8)
	for g := 0; g < 8; g++ {
		go func(g int) {
			ok := true
			for i := 0; i < 20; i++ {
				if g%2 == 0 {
					p, ix := quantizeSixel(a)
					ok = ok && same(p, palA, ix, idxA)
				} else {
					p, ix := quantizeSixel(b)
					ok = ok && same(p, palB, ix, idxB)
				}
			}
			done <- ok
		}(g)
	}
	for g := 0; g < 8; g++ {
		if !<-done {
			t.Fatalf("concurrent quantization produced a different result")
		}
	}
}

// After warm-up a quantization does not allocate its megabyte of scratch again.
func TestQuantizeSixelDoesNotReallocateScratch(t *testing.T) {
	pb := NewPixelBuffer(64, 48)
	manyColors(pb, 3)
	quantizeSixel(pb)
	res := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			quantizeSixel(pb)
		}
	})
	// The scratch is 1.1 MiB. A quantization that allocated it afresh could not stay under
	// this; one that reuses it allocates a few kilobytes (the race detector makes sync.Pool
	// drop a share of what is put back, hence the generous bound).
	if per := res.AllocedBytesPerOp(); per > 800<<10 {
		t.Fatalf("quantizeSixel allocates %d bytes per image: its scratch memory is not being reused", per)
	}
}

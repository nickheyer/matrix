package sixel

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
)

func manyColors(pb *graphics.PixelBuffer, seed int64) {
	rng := rand.New(rand.NewSource(seed))
	for i := range pb.Width * pb.Height {
		pb.Pix[i*4+0] = uint8(rng.Intn(256))
		pb.Pix[i*4+1] = uint8(rng.Intn(256))
		pb.Pix[i*4+2] = uint8(rng.Intn(256))
		pb.Pix[i*4+3] = 255
		if rng.Intn(17) == 0 {
			pb.Pix[i*4+3] = 0
		}
	}
}

func TestEncodeMedianCutAndFraming(t *testing.T) {
	big := graphics.NewPixelBuffer(32, 16)
	for y := range 16 {
		for x := range 32 {
			if x == 0 && y == 0 {
				continue
			}
			big.SetPixel(x, y, style.RGB(uint8(x*8), uint8(y*16), uint8((x+y)*5)))
		}
	}
	out := EncodeImage(big)
	if !bytes.HasPrefix(out, []byte("\x1bP0;1;0q")) || !bytes.HasSuffix(out, []byte("\x1b\\")) {
		t.Fatal("unexpected Sixel DCS framing")
	}
	if len(EncodeImage(nil)) != 0 {
		t.Fatal("nil pixel buffer must encode to empty")
	}
}

func TestQuantizePooledScratchIsCleanBetweenImages(t *testing.T) {
	a, b := graphics.NewPixelBuffer(64, 48), graphics.NewPixelBuffer(80, 40)
	manyColors(a, 1)
	manyColors(b, 2)

	palA, idxA := quantize(a)
	palB, idxB := quantize(b)
	if len(palA) <= 64 || len(palA) > maxColors {
		t.Fatalf("expected median-cut path, got palette of %d", len(palA))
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
	for round := range 5 {
		p, ix := quantize(b)
		if !same(p, palB, ix, idxB) {
			t.Fatalf("round %d: b quantized inconsistently", round)
		}
		p, ix = quantize(a)
		if !same(p, palA, ix, idxA) {
			t.Fatalf("round %d: a quantized inconsistently", round)
		}
	}
	for i := range a.Width * a.Height {
		ix := idxA[i]
		if a.Pix[i*4+3] == 0 {
			if ix != -1 {
				t.Fatalf("transparent pixel %d mapped to %d", i, ix)
			}
			continue
		}
		if ix < 0 || int(ix) >= len(palA) {
			t.Fatalf("pixel %d mapped out of palette range: %d", i, ix)
		}
	}

	done := make(chan bool, 8)
	for g := range 8 {
		go func(g int) {
			ok := true
			for range 20 {
				if g%2 == 0 {
					p, ix := quantize(a)
					ok = ok && same(p, palA, ix, idxA)
				} else {
					p, ix := quantize(b)
					ok = ok && same(p, palB, ix, idxB)
				}
			}
			done <- ok
		}(g)
	}
	for range 8 {
		if !<-done {
			t.Fatal("concurrent quantization differed")
		}
	}
}

func TestQuantizeDoesNotReallocateScratch(t *testing.T) {
	pb := graphics.NewPixelBuffer(64, 48)
	manyColors(pb, 3)
	quantize(pb)
	res := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			quantize(pb)
		}
	})
	if per := res.AllocedBytesPerOp(); per > 800<<10 {
		t.Fatalf("quantize allocates %d bytes per image: scratch not reused", per)
	}
}

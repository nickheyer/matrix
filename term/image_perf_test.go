package term

import (
	"testing"

	"github.com/nickheyer/matrix/style"
)

func benchPhoto(w, h int) *PixelBuffer {
	pb := NewPixelBuffer(w, h)
	for i := 0; i < len(pb.Pix); i += 4 {
		v := uint32(i) * 2654435761
		pb.Pix[i], pb.Pix[i+1], pb.Pix[i+2], pb.Pix[i+3] = byte(v), byte(v>>8), byte(v>>16), 255
	}
	return pb
}

// ui.Image (and any DrawImage caller without a precomputed hash) hashes the full-resolution
// source on every paint of a native Kitty/Sixel image, i.e. on every frame in which its tree is
// repainted. The hash must cost a small fraction of the 16ms frame budget for a 1080p photo.
func BenchmarkContentHash1080p(b *testing.B) {
	pb := benchPhoto(1920, 1080)
	b.SetBytes(int64(len(pb.Pix)))
	b.ReportAllocs()
	for b.Loop() {
		_ = pb.ContentHash()
	}
}

func BenchmarkDrawKittyImage1080p(b *testing.B) {
	pb := benchPhoto(1920, 1080)
	buf := NewBuffer(160, 48)
	buf.Caps = Capabilities{KittyGraphics: true}
	b.ReportAllocs()
	for b.Loop() {
		buf.Clear(style.Default)
		buf.DrawImageWithID(7, Rect{X: 10, Y: 2, W: 120, H: 34}, pb, GraphicsKitty)
	}
}

// The content hash is an identity: equal pixels and dimensions give equal hashes, and any single
// changed byte or a different shape over the same bytes gives a different one.
func TestContentHashIdentity(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {3, 5}, {7, 9}, {64, 33}, {640, 480}} {
		a := benchPhoto(size[0], size[1])
		b := benchPhoto(size[0], size[1])
		if a.ContentHash() != b.ContentHash() {
			t.Fatalf("%v: equal pixels hash differently", size)
		}
		seen := map[uint64]int{a.ContentHash(): -1}
		tried := map[int]bool{}
		for _, off := range []int{0, 1, 3, len(b.Pix) / 2, len(b.Pix) - 5, len(b.Pix) - 1} {
			if off < 0 || tried[off] {
				continue
			}
			tried[off] = true
			c := benchPhoto(size[0], size[1])
			c.Pix[off] ^= 0x01
			h := c.ContentHash()
			if prev, dup := seen[h]; dup {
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

	// Reference XXH64 vectors (seed 0) pin the implementation to the published algorithm.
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

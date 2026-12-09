package term

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// Every placement gets an id no other placement of the frame has and a z-index above everything
// it overlaps. The index that answers both must agree with a scan of all placements, also after
// Images was edited behind its back (truncated, replaced, cut up by an overlay).
func TestImagePlacementIDsAndZIndicesMatchAFullScan(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 9))
	pb := NewPixelBuffer(8, 8)
	for i := range pb.Pix {
		pb.Pix[i] = 255
	}
	for round := 0; round < 200; round++ {
		buf := NewBuffer(40, 20)
		buf.Caps.KittyGraphics = true
		for step := 0; step < 60; step++ {
			switch rng.IntN(11) {
			case 0:
				buf.Images = buf.Images[:rng.IntN(len(buf.Images)+1)]
			case 1:
				buf.OccludeImagesInRect(Rect{X: rng.IntN(40), Y: rng.IntN(20), W: 1 + rng.IntN(6), H: 1 + rng.IntN(4)})
			case 2:
				buf.DemoteImagesInRect(Rect{X: rng.IntN(40), Y: rng.IntN(20), W: 1 + rng.IntN(6), H: 1 + rng.IntN(4)})
			default:
				rect := Rect{X: rng.IntN(36), Y: rng.IntN(18), W: 1 + rng.IntN(8), H: 1 + rng.IntN(4)}
				vis := rect.Intersect(Rect{W: 40, H: 20})
				id := uint32(rng.IntN(6)) // few ids, many collisions; 0 derives one from the rect
				var wantZ int32
				for _, p := range buf.Images {
					if !p.Rect.Intersect(vis).Empty() && p.ZIndex >= wantZ {
						wantZ = p.ZIndex + 1
					}
				}
				before := len(buf.Images)
				buf.DrawImagePrehashed(id, rect, pb, 42, GraphicsKitty)
				if len(buf.Images) != before+1 {
					t.Fatalf("round %d step %d: the placement was not added", round, step)
				}
				got := buf.Images[before]
				if got.ZIndex != wantZ {
					t.Fatalf("round %d step %d: z-index %d, a scan of the %d placements says %d", round, step, got.ZIndex, before, wantZ)
				}
				for _, p := range buf.Images[:before] {
					if p.ID == got.ID {
						t.Fatalf("round %d step %d: placement id %d is used twice", round, step, got.ID)
					}
				}
			}
		}
	}
}

// Adding placements must cost the same per placement however many there are already.
func BenchmarkDrawImagePlacements(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			buf := NewBuffer(240, 80)
			buf.Caps.KittyGraphics = true
			pb := NewPixelBuffer(16, 16)
			for i := range pb.Pix {
				pb.Pix[i] = 255
			}
			b.ReportAllocs()
			for b.Loop() {
				clear(buf.Images)
				buf.Images = buf.Images[:0]
				for i := 0; i < n; i++ {
					buf.DrawImagePrehashed(uint32(i+1), Rect{X: (i * 7) % 230, Y: (i * 3) % 78, W: 4, H: 1}, pb, 42, GraphicsKitty)
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(n), "ns/placement")
		})
	}
}

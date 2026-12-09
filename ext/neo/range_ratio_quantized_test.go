package neo

import (
	"testing"

	"github.com/nickheyer/matrix/term"
)

// A Range slider's knob position is snapped to quarter pixels of the strip before it keys the
// pixel cache: positions closer than that look the same, so a slider dragged through them
// reuses one raster instead of minting one per float value.
func TestRangeKnobPositionKeysCacheByQuarterPixel(t *testing.T) {
	pal := DefaultLightPalette()
	caps := fidelityKittyCaps(8, 15)
	rect := term.Rect{X: 1, Y: 0, W: 10, H: 1}
	q := float64(rect.W * caps.CellWidthPx * 4) // quarter pixels along the strip
	resetWidgetPixelCache()
	defer resetWidgetPixelCache()

	paint := func(ratio float64) term.ImagePlacement {
		buf := term.NewBuffer(12, 1)
		buf.Caps = caps
		paintMorphRange(buf, rect, ratio, false, pal.Primary, rangeDefaultDepth, 0, &pal, SourceTopLeft, RenderPixels)
		if len(buf.Images) != 1 {
			t.Fatalf("ratio %v: %d image placements, want 1", ratio, len(buf.Images))
		}
		return buf.Images[0]
	}

	const bins = 10
	for k := range bins {
		base := float64(40+k) / q
		first := paint(base)
		for j := 1; j < 8; j++ {
			// Within a quarter pixel of base: the same raster.
			if got := paint(base + float64(j)*0.04/q); got.Hash != first.Hash {
				t.Fatalf("ratio %v and %v (less than a quarter pixel apart) drew different rasters", base, base+float64(j)*0.04/q)
			}
		}
	}
	if n, _ := widgetPixelCacheSize(); n != bins {
		t.Fatalf("%d knob positions in %d quarter-pixel bins made %d cache entries, want %d", bins*8, bins, n, bins)
	}
	// A whole pixel apart is a different picture.
	if paint(100/q).Hash == paint(104/q).Hash {
		t.Fatal("knob positions a pixel apart drew the same raster")
	}
}

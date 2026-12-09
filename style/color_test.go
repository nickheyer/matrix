package style

import "testing"

// testNearest256 is the exhaustive reference: the xterm-256 entry (16..255; 0..15 are
// terminal-themed) nearest to c under the package's own colorDistSq metric.
func testNearest256(r, g, b uint8) (uint8, uint32) {
	best := ^uint32(0)
	var bi uint8
	for i := 16; i < 256; i++ {
		pr, pg, pb := ansi256ToRGB(uint8(i))
		if d := colorDistSq(r, g, b, pr, pg, pb); d < best {
			best, bi = d, uint8(i)
		}
	}
	return bi, best
}

// ToANSI256 picked its grayscale candidate from a luminance estimate (77/150/29 weights) instead of
// the gray nearest under its own distance metric (2/4/3), so ~3% of colors, including most
// built-in theme surfaces, downsampled to a gray one step too dark on 256-color terminals
// (Tokyo Night's canvas #16161e became 233 (18,18,18) instead of 234 (28,28,28)).
func TestToANSI256PicksNearestEntry(t *testing.T) {
	if got := TokyoNight.Canvas.ToANSI256(); got != 234 {
		t.Fatalf("Tokyo Night canvas %s -> %d, want 234", TokyoNight.Canvas, got)
	}
	const step = 5
	for r := 0; r < 256; r += step {
		for g := 0; g < 256; g += step {
			for b := 0; b < 256; b += step {
				c := RGB(uint8(r), uint8(g), uint8(b))
				got := c.ToANSI256()
				gr, gg, gb := ansi256ToRGB(got)
				gd := colorDistSq(uint8(r), uint8(g), uint8(b), gr, gg, gb)
				if bi, bd := testNearest256(uint8(r), uint8(g), uint8(b)); gd > bd {
					t.Fatalf("%s -> %d (distance %d), but %d is nearer (distance %d)", c, got, gd, bi, bd)
				}
			}
		}
	}
}

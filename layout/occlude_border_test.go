package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// The cells cut out of native images for a border are exactly the cells DrawBorder draws
// glyphs into - for every combination of sides and for boxes one or two rows high, where the
// vertical edges reach the first or last row because no corner is there.
func TestOccludeBorderEdgesMatchesDrawBorder(t *testing.T) {
	const W, H = 16, 10
	caps := term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 8, CellHeightPx: 16}
	pixels := term.NewPixelBuffer(W*8, H*16)
	for i := range pixels.Pix {
		pixels.Pix[i] = 255
	}
	allSides := []style.BorderSides{style.BorderAll}
	for mask := style.BorderSides(1); mask < 16; mask++ {
		allSides = append(allSides, mask)
	}
	for _, sides := range allSides {
		for h := 1; h <= 5; h++ {
			for w := 1; w <= 5; w++ {
				box := term.Rect{X: 4, Y: 3, W: w, H: h}

				// Which cells does the border occupy?
				ref := term.NewBuffer(W, H)
				ref.Clear(style.Default)
				ref.DrawBorder(box, style.BorderSingle, sides, style.Default, style.NoColor, "", style.TextLeft, style.NoColor)

				buf := term.NewBuffer(W, H)
				buf.Caps = caps
				buf.Clear(style.Default)
				buf.DrawImageWithID(1, term.Rect{W: W, H: H}, pixels, term.GraphicsKitty)
				if len(buf.Images) != 1 {
					t.Fatalf("expected one native placement, got %d", len(buf.Images))
				}
				occludeBorderEdges(buf, box, sides, term.Rect{W: W, H: H})

				for y := 0; y < H; y++ {
					for x := 0; x < W; x++ {
						border := ref.At(x, y).Rune != ' '
						covered := false
						for _, img := range buf.Images {
							if img.Rect.Contains(x, y) {
								covered = true
							}
						}
						if border && covered {
							t.Fatalf("sides=%04b box=%dx%d: border cell (%d,%d) is still under an image", sides, w, h, x, y)
						}
						if !border && !covered {
							t.Fatalf("sides=%04b box=%dx%d: cell (%d,%d) holds no border glyph but lost its image", sides, w, h, x, y)
						}
					}
				}
			}
		}
	}
}

// The edges are those of the box, not of what is visible of it: a box cut by a clip has no
// border along the cut.
func TestOccludeBorderEdgesOfAClippedBox(t *testing.T) {
	const W, H = 16, 10
	caps := term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 8, CellHeightPx: 16}
	pixels := term.NewPixelBuffer(W*8, H*16)
	for i := range pixels.Pix {
		pixels.Pix[i] = 255
	}
	buf := term.NewBuffer(W, H)
	buf.Caps = caps
	buf.Clear(style.Default)
	buf.DrawImageWithID(1, term.Rect{W: W, H: H}, pixels, term.GraphicsKitty)

	box := term.Rect{X: 2, Y: 2, W: 10, H: 6} // rows 2..7
	clip := term.Rect{X: 0, Y: 0, W: W, H: 5} // only rows 0..4 are visible
	occludeBorderEdges(buf, box, style.BorderAll, clip)

	covered := func(x, y int) bool {
		for _, img := range buf.Images {
			if img.Rect.Contains(x, y) {
				return true
			}
		}
		return false
	}
	if covered(5, 2) || covered(2, 3) || covered(11, 4) {
		t.Fatalf("visible border cells are still under the image")
	}
	// Row 4 is the last visible row, not the box's bottom edge: its inside keeps the image.
	if !covered(5, 4) {
		t.Fatalf("the image was cut along the clip boundary as if the border ran there")
	}
	// The real bottom edge (row 7) is outside the clip and is left alone.
	if !covered(5, 7) {
		t.Fatalf("the image was cut under a border row that is clipped away")
	}
}

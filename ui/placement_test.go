package ui

import (
	"image"
	"image/color"
	"testing"

	"github.com/nickheyer/matrix/term"
)

func TestUnexportedUIHelpersCoverage(t *testing.T) {
	// All 8 Placement modes + edge clamping + flips + default winW/winH.
	placements := []Placement{
		PlacementBottomStart, PlacementBottomCenter, PlacementBottomEnd,
		PlacementTopStart, PlacementTopCenter, PlacementTopEnd,
		PlacementRight, PlacementLeft,
	}
	for _, pl := range placements {
		x, y := computeAnchoredPosition(term.Rect{X: 35, Y: 10, W: 10, H: 1}, 12, 4, 80, 24, pl, 1)
		if x < 0 || y < 0 || x+12 > 80 || y+4 > 24 {
			t.Fatalf("placement %d out of bounds: (%d,%d)", pl, x, y)
		}
		// Near the bottom-right and top-left corners the popup flips or clamps to stay on screen.
		for _, anchor := range []term.Rect{{X: 75, Y: 22, W: 5, H: 1}, {X: 0, Y: 0, W: 5, H: 1}} {
			if x, y := computeAnchoredPosition(anchor, 12, 4, 80, 24, pl, 1); x < 0 || y < 0 || x+12 > 80 || y+4 > 24 {
				t.Fatalf("placement %d at anchor %+v out of bounds: (%d,%d)", pl, anchor, x, y)
			}
		}
	}
	x0, y0 := computeAnchoredPosition(term.Rect{X: 1, Y: 1, W: 2, H: 1}, 0, 0, 0, 0, PlacementBottomStart, 0)
	if x0 < 0 || y0 < 0 {
		t.Fatalf("default clamp failed: %d, %d", x0, y0)
	}

	// heightTree edge cases.
	var nilHT *heightTree
	if nilHT.totalHeight() != 0 || nilHT.rowHeight(0) != 1 || nilHT.setHeight(0, 3) || nilHT.offsetOf(1) != 0 {
		t.Fatal("nil heightTree invariants failed")
	}
	if idx, off := nilHT.indexAtOffset(10); idx != 0 || off != 0 {
		t.Fatalf("nil heightTree indexAtOffset = (%d,%d)", idx, off)
	}
	ht := newHeightTree(4, 0, nil)
	if ht.setHeight(-1, 2) || !ht.setHeight(1, 3) || ht.setHeight(1, 3) || !ht.setHeight(1, 0) {
		t.Fatal("heightTree.setHeight edge cases failed")
	}
	if ht.offsetOf(0) != 0 || ht.offsetOf(99) != ht.totalHeight() {
		t.Fatal("heightTree.offsetOf bounds failed")
	}
	if idx, _ := ht.indexAtOffset(0); idx != 0 {
		t.Fatalf("indexAtOffset(0) = %d", idx)
	}
	if idx, _ := ht.indexAtOffset(999); idx != 3 {
		t.Fatalf("indexAtOffset(999) = %d", idx)
	}

	// Graphics cropForCover & fitContainCellRect edge cases.
	img := image.NewRGBA(image.Rect(0, 0, 40, 10))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	widePB := term.PixelBufferFromImage(img)
	tallPB := term.NewPixelBuffer(10, 40)
	if croppedW := cropForCover(widePB, 10, 10, 2.0); croppedW.Width >= widePB.Width {
		t.Fatalf("expected widePB cropped horizontally, got width %d", croppedW.Width)
	}
	if croppedH := cropForCover(tallPB, 20, 5, 2.0); croppedH.Height >= tallPB.Height {
		t.Fatalf("expected tallPB cropped vertically, got height %d", croppedH.Height)
	}
	if cropForCover(nil, 10, 10, 2.0) != nil {
		t.Fatal("cropForCover(nil) should return nil")
	}
	// A tall image in a wide box is pillarboxed: full height, centred, narrower than the box.
	if r := fitContainCellRect(term.Rect{X: 0, Y: 0, W: 20, H: 10}, 10, 40, 2.0); r.H != 10 || r.W >= 20 || r.X <= 0 || r.X+r.W > 20 {
		t.Fatalf("fitContainCellRect(tall image) = %+v", r)
	}
	if r := fitContainCellRect(term.Rect{}, 10, 10, 2.0); r != (term.Rect{}) {
		t.Fatalf("fitContainCellRect(empty box) = %+v", r)
	}
}

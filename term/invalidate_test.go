package term

import (
	"slices"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestInvalidateRecordsRectanglesUntilTheFrameIsRetainedAgain(t *testing.T) {
	b := NewBuffer(20, 6)
	b.Clear(style.Default)
	b.Retain()
	if got := b.Invalidated(); len(got) != 0 {
		t.Fatalf("a freshly retained frame lists %v as invalid", got)
	}

	// Rectangles are recorded clipped to the buffer; empty ones are not recorded.
	b.Invalidate(Rect{X: 5, Y: 2, W: 4, H: 2})
	b.Invalidate(Rect{X: 0, Y: 0, W: 3, H: 1})
	b.Invalidate(Rect{X: 18, Y: 5, W: 5, H: 5})
	b.Invalidate(Rect{X: 30, Y: 1, W: 2, H: 2}) // outside
	b.Invalidate(Rect{X: 3, Y: 3})              // empty
	want := []Rect{{X: 5, Y: 2, W: 4, H: 2}, {X: 0, Y: 0, W: 3, H: 1}, {X: 18, Y: 5, W: 2, H: 1}}
	if got := b.Invalidated(); !slices.Equal(got, want) {
		t.Fatalf("invalid rectangles %v, want %v", got, want)
	}

	// The list is bounded: beyond the bound, what it holds is merged into one bounding box.
	for i := 0; i < 3*maxInvalidRects; i++ {
		b.Invalidate(Rect{X: 8, Y: i % 6, W: 1, H: 1})
		if n := len(b.Invalidated()); n > maxInvalidRects {
			t.Fatalf("%d rectangles are kept, the bound is %d", n, maxInvalidRects)
		}
	}
	covered := func(x, y int) bool {
		for _, r := range b.Invalidated() {
			if r.Contains(x, y) {
				return true
			}
		}
		return false
	}
	for _, p := range [][2]int{{5, 2}, {8, 3}, {0, 0}, {19, 5}, {8, 4}} {
		if !covered(p[0], p[1]) {
			t.Fatalf("cell %v is no longer covered after merging: %v", p, b.Invalidated())
		}
	}

	if b.Retain(); len(b.Invalidated()) != 0 {
		t.Fatalf("retaining the frame again kept %v", b.Invalidated())
	}
	b.Invalidate(Rect{X: 1, Y: 1, W: 1, H: 1})
	if b.Clear(style.Default); len(b.Invalidated()) != 0 {
		t.Fatalf("clearing the buffer kept %v", b.Invalidated())
	}
}

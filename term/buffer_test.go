package term

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func lineText(b *Buffer, y int) string {
	return strings.TrimRight(strings.Split(b.PlainText(), "\n")[y], " ")
}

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

// A retained frame never resets its hyperlink table, so a frame that keeps interning new link
// targets is refused once the table is large: the next paint starts from Clear, which empties it.
func TestRetainRefusesAFrameWithAnOvergrownLinkTable(t *testing.T) {
	b := NewBuffer(10, 1)
	for i := 0; i <= maxRetainedLinks; i++ {
		b.InternLink(fmt.Sprintf("https://example.com/%d", i))
	}
	if tok := b.Retain(); tok != 0 || b.Retained(tok) {
		t.Fatalf("Retain returned %d for a frame with %d link targets", tok, maxRetainedLinks+1)
	}
	b.Clear(style.Default)
	if tok := b.Retain(); tok == 0 {
		t.Fatal("after Clear the frame can be retained again")
	}
}

// The region grows sideways until neither edge splits a wide glyph of the frame it repaints;
// the half left outside would otherwise stay on screen without its partner.
func TestBeginRegionWidensAroundWideGlyphsOfTheRetainedFrame(t *testing.T) {
	b := NewBuffer(12, 2)
	b.DrawText(0, 0, 12, "世界世界ab", style.Default, style.NoColor, style.NoColor, 0, "") // cells 0-7 wide, 8-9 narrow
	b.DrawText(0, 1, 12, "abcdefghij", style.Default, style.NoColor, style.NoColor, 0, "")

	// Columns 3..4 of row 0 are the right half of the second glyph and the left half of the third.
	got := b.BeginRegion(Rect{X: 3, Y: 0, W: 2, H: 1}, style.Default)
	if want := (Rect{X: 2, Y: 0, W: 4, H: 1}); got != want {
		t.Fatalf("region %+v, want %+v (both cut glyphs taken in whole)", got, want)
	}
	b.EndRegion()
	if lineText(b, 0) != "世    界ab" {
		t.Fatalf("row after blanking the widened region: %q", lineText(b, 0))
	}

	// A region spanning rows widens for the row that needs it and blanks the same columns in all.
	b.Clear(style.Default)
	b.DrawText(0, 0, 12, "世界世界ab", style.Default, style.NoColor, style.NoColor, 0, "")
	b.DrawText(0, 1, 12, "abcdefghij", style.Default, style.NoColor, style.NoColor, 0, "")
	got = b.BeginRegion(Rect{X: 1, Y: 0, W: 1, H: 2}, style.Default)
	if want := (Rect{X: 0, Y: 0, W: 2, H: 2}); got != want {
		t.Fatalf("region %+v, want %+v", got, want)
	}
	b.EndRegion()
	if lineText(b, 0) != "  界世界ab" || lineText(b, 1) != "  cdefghij" {
		t.Fatalf("rows after blanking:\n%s", b.PlainText())
	}
}

// A wide glyph drawn across the region's left or right edge cannot be drawn whole; EndRegion
// asks for a region one column wider on both sides instead.
func TestEndRegionReportsWideGlyphsDrawnAcrossAnEdge(t *testing.T) {
	draw := func(b *Buffer, x int) {
		b.DrawText(x, 0, 2, "世", style.Default, style.NoColor, style.NoColor, 0, "")
	}
	cases := []struct {
		name   string
		region Rect
		paint  func(b *Buffer)
		cut    bool
	}{
		{"inside", Rect{X: 2, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, 3) }, false},
		{"flush with both edges", Rect{X: 2, Y: 0, W: 2, H: 1}, func(b *Buffer) { draw(b, 2) }, false},
		{"across the left edge", Rect{X: 2, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, 1) }, true},
		{"across the right edge", Rect{X: 2, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, 5) }, true},
		{"left of the region entirely", Rect{X: 4, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, 1) }, false},
		{"on another row", Rect{X: 2, Y: 1, W: 4, H: 1}, func(b *Buffer) { draw(b, 1) }, false},
		{"off the buffer's left edge", Rect{X: 0, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, -1) }, false},
		{"at the buffer's right edge", Rect{X: 6, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, 9) }, false},
		{"a layer blitted across the left edge", Rect{X: 2, Y: 0, W: 4, H: 1}, func(b *Buffer) {
			layer := NewBuffer(4, 1)
			layer.ClearTransparent()
			layer.DrawText(0, 0, 4, "世界", style.Default, style.RGB(1, 1, 1), style.NoColor, 0, "")
			b.Blit(layer, 1, 0)
		}, true},
		{"a layer blitted from the region's edge", Rect{X: 2, Y: 0, W: 4, H: 1}, func(b *Buffer) {
			layer := NewBuffer(4, 1)
			layer.ClearTransparent()
			layer.DrawText(0, 0, 4, "世界", style.Default, style.RGB(1, 1, 1), style.NoColor, 0, "")
			b.Blit(layer, 2, 0)
		}, false},
	}
	for _, tc := range cases {
		b := NewBuffer(10, 2)
		b.BeginRegion(tc.region, style.Default)
		tc.paint(b)
		want := Rect{}
		if tc.cut {
			want = Rect{X: tc.region.X - 1, Y: tc.region.Y, W: tc.region.W + 2, H: tc.region.H}
		}
		if grow := b.EndRegion(); grow != want {
			t.Errorf("%s: EndRegion returned %+v, want %+v", tc.name, grow, want)
		}
		// Whatever was reported, the grid must stay well formed.
		for x := 0; x < b.Width; x++ {
			c := b.Cells[x]
			if c.Width == 2 && (x+1 >= b.Width || b.Cells[x+1].Width != 0) || c.Width == 0 && (x == 0 || b.Cells[x-1].Width != 2) {
				t.Errorf("%s: cell %d is half a wide glyph: %q", tc.name, x, lineText(b, 0))
			}
		}
	}
}

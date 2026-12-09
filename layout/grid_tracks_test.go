package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
)

// An explicit grid line or span is a plain int in Style, and placement sized its occupancy rows and
// track arrays from it: GridColumn: 1<<40 died with "fatal error: runtime: out of memory" (not even
// a recoverable panic). CSS Grid §9.3 lets UAs clamp the implicit grid (lines within ±10000) and
// clamp areas into it; placement now does exactly that.
func TestGridHugeLineAndSpanAreClamped(t *testing.T) {
	g := testBox(style.Style{Display: style.DisplayGrid, Width: style.Cells(20), Height: style.Cells(5)})
	far := testBox(style.Style{GridColumn: 1 << 40, GridRow: 1})
	wide := testBox(style.Style{GridRow: 2, ColSpan: 1 << 40})
	tall := testBox(style.Style{GridColumn: 1, GridRow: 3, RowSpan: 1 << 40})
	g.AppendChild(far)
	g.AppendChild(wide)
	g.AppendChild(tall)

	placements, cols, rows := placeGridItems(g, g.Children)
	if cols > maxGridTracks || rows > maxGridTracks {
		t.Fatalf("implicit grid is %dx%d tracks, want at most %d per axis", cols, rows, maxGridTracks)
	}
	if p := placements[0]; p.col != maxGridTracks-1 || p.colSpan != 1 {
		t.Fatalf("item past the limit placed at col %d span %d, want the last track (%d) with span 1", p.col, p.colSpan, maxGridTracks-1)
	}
	if p := placements[1]; p.col+p.colSpan > maxGridTracks {
		t.Fatalf("huge ColSpan ends at track %d, past the %d-track limit", p.col+p.colSpan, maxGridTracks)
	}
	if p := placements[2]; p.row+p.rowSpan > maxGridTracks {
		t.Fatalf("huge RowSpan ends at track %d, past the %d-track limit", p.row+p.rowSpan, maxGridTracks)
	}
	ComputeLayout(g, 20, 5)
}

// CSS Grid §12.8: with the default (normal) content distribution, auto-max tracks share the
// remaining free space, so `auto auto` columns fill the container instead of hugging content.
func TestGridAutoTracksStretchToFill(t *testing.T) {
	g := testBox(style.Style{
		Display: style.DisplayGrid, Width: style.Cells(40), Height: style.Cells(3),
		GridTemplateColumns: style.Tracks(style.TrackAuto(), style.TrackAuto()),
	})
	a := testText("ab", style.Style{})
	b := testText("cd", style.Style{})
	g.AppendChild(a)
	g.AppendChild(b)
	ComputeLayout(g, 40, 3)
	if a.Rect.W != 20 || b.Rect.X != 20 || b.Rect.W != 20 {
		t.Fatalf("auto columns: a=%+v b=%+v; want two 20-cell columns filling 40", a.Rect, b.Rect)
	}
}

// CSS Grid §12.6: free space grows tracks up to their growth limit before fr tracks take the rest,
// so minmax(5, 10) next to 1fr in 30 cells is 10 + 20 (it stayed at its 5-cell minimum).
func TestGridMinMaxGrowsToItsMax(t *testing.T) {
	g := testBox(style.Style{
		Display: style.DisplayGrid, Width: style.Cells(30), Height: style.Cells(3),
		GridTemplateColumns: style.Tracks(style.MinMax(style.TrackCells(5), style.TrackCells(10)), style.Fr(1)),
	})
	a := testBox(style.Style{})
	b := testBox(style.Style{})
	g.AppendChild(a)
	g.AppendChild(b)
	ComputeLayout(g, 30, 3)
	if a.Rect.W != 10 || b.Rect.W != 20 {
		t.Fatalf("minmax(5,10) + 1fr in 30: widths %d + %d, want 10 + 20", a.Rect.W, b.Rect.W)
	}
}

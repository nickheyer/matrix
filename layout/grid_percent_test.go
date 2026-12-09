package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
)

func autoTracks(n int) []style.GridTrack {
	out := make([]style.GridTrack, n)
	for i := range out {
		out[i] = style.GridTrack{Kind: style.TrackKindAuto}
	}
	return out
}

// A percentage width on a grid item is a percentage of its grid area. While the area's auto
// tracks are still being sized there is nothing to take a percentage of, so the item
// contributes its content size (CSS: a percentage against an indefinite size behaves as auto)
// - not that percentage of the whole grid.
func TestGridAutoColumnIsSizedByContentOfPercentWidthItem(t *testing.T) {
	a := testBox(style.Style{Width: style.Pct(50)})
	a.AppendChild(testText("hi", style.Style{}))
	b := testText("world", style.Style{})
	grid := testBox(style.Style{
		Display: style.DisplayGrid, Width: style.Cells(40), Height: style.Cells(4),
		GridTemplateColumns: autoTracks(2),
		JustifyItems:        style.AlignStart,
	})
	grid.AppendChild(a)
	grid.AppendChild(b)
	ComputeLayout(grid, 40, 4)

	col0 := b.Rect.X - grid.ContentRect.X // where the second column starts
	col1 := 40 - col0
	// Content is "hi" (2) and "world" (5); the free space is shared equally, so the first
	// column is the narrower one by those three cells. Sized by 50% of the grid it would be
	// 20 cells before the free space is even shared.
	if col0 > col1 {
		t.Fatalf("the column of the percent-width item is %d wide, the other %d: it was sized by a percentage of the whole grid", col0, col1)
	}
	if d := col1 - col0; d < 2 || d > 4 {
		t.Fatalf("columns are %d and %d wide; expected them to differ by the content difference (3)", col0, col1)
	}
	if want := col0 / 2; a.Rect.W != want {
		t.Fatalf("the item is %d wide, want 50%% of its %d-cell area (%d)", a.Rect.W, col0, want)
	}

	// Measuring the grid's content size agrees with laying it out.
	natural := testBox(style.Style{Display: style.DisplayGrid, GridTemplateColumns: autoTracks(2), JustifyItems: style.AlignStart})
	a2 := testBox(style.Style{Width: style.Pct(50)})
	a2.AppendChild(testText("hi", style.Style{}))
	natural.AppendChild(a2)
	natural.AppendChild(testText("world", style.Style{}))
	if w, _, _ := measureGridIntrinsic(natural, 40, 4); w != 7 {
		t.Fatalf("content width of the grid measured as %d, want 7 (\"hi\" + \"world\")", w)
	}
}

// The same for rows: a percentage height contributes the item's content height to an auto row.
func TestGridAutoRowIsSizedByContentOfPercentHeightItem(t *testing.T) {
	a := testBox(style.Style{Height: style.Pct(50)})
	a.AppendChild(testText("one line", style.Style{}))
	b := testText("l1\nl2\nl3", style.Style{})
	grid := testBox(style.Style{
		Display: style.DisplayGrid, Width: style.Cells(20), Height: style.Cells(20),
		GridTemplateColumns: autoTracks(1), GridTemplateRows: autoTracks(2),
		AlignItems: style.AlignStart,
	})
	grid.AppendChild(a)
	grid.AppendChild(b)
	ComputeLayout(grid, 20, 20)

	row0 := b.Rect.Y - grid.ContentRect.Y
	row1 := 20 - row0
	if row0 > row1 {
		t.Fatalf("the row of the percent-height item is %d high, the other %d: it was sized by a percentage of the whole grid", row0, row1)
	}
	if d := row1 - row0; d < 1 || d > 3 {
		t.Fatalf("rows are %d and %d high; expected them to differ by the content difference (2)", row0, row1)
	}
	if want := row0 / 2; a.Rect.H != want {
		t.Fatalf("the item is %d high, want 50%% of its %d-row area (%d)", a.Rect.H, row0, want)
	}
}

// Measuring a percent-sized item as if it were auto must not leave anything behind in its
// measurement cache: the item itself still measures with its percentage afterwards.
func TestPercentAsAutoMeasurementLeavesNoTrace(t *testing.T) {
	a := testBox(style.Style{Width: style.Pct(50), Height: style.Pct(50)})
	a.AppendChild(testText("hi", style.Style{}))
	w0, h0 := measureIntrinsic(a, 40, 20)
	var w1, h1 int
	measureWithAuto(a, true, true, func() { w1, h1 = measureIntrinsic(a, 40, 20) })
	w2, h2 := measureIntrinsic(a, 40, 20)
	if w0 != 20 || h0 != 10 {
		t.Fatalf("with its percentages the item measures %dx%d, want 20x10", w0, h0)
	}
	if w1 != 2 || h1 != 1 {
		t.Fatalf("as auto the item measures %dx%d, want its content 2x1", w1, h1)
	}
	if w2 != w0 || h2 != h0 {
		t.Fatalf("after the auto measurement the item measures %dx%d, want %dx%d again", w2, h2, w0, h0)
	}
	if a.Style.Width != style.Pct(50) || a.Style.Height != style.Pct(50) {
		t.Fatalf("the item's style was not restored: %+v x %+v", a.Style.Width, a.Style.Height)
	}
}

// A grid measured without a width to fill (maxW <= 0) sizes its fr columns to their content,
// like it does its fr rows; they used to collapse to nothing.
func TestGridContentWidthIncludesFrColumnsWhenWidthIsIndefinite(t *testing.T) {
	grid := testBox(style.Style{
		Display:             style.DisplayGrid,
		GridTemplateColumns: []style.GridTrack{{Kind: style.TrackKindFr, Value: 1}, {Kind: style.TrackKindFr, Value: 2}},
		JustifyItems:        style.AlignStart,
	})
	grid.AppendChild(testText("aaaa", style.Style{TextWrap: style.WrapNone}))
	grid.AppendChild(testText("bb", style.Style{TextWrap: style.WrapNone}))
	w, h, _ := measureGridIntrinsic(grid, 0, 0)
	// The fr unit is the largest content per unit of flex: 4 (from "aaaa" in the 1fr column),
	// so the columns are 4 and 8 cells.
	if w != 12 {
		t.Fatalf("content width of a 1fr 2fr grid measured as %d, want 12", w)
	}
	if h != 1 {
		t.Fatalf("content height measured as %d, want 1", h)
	}
}

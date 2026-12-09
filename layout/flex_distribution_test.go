package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
)

func testBox(s style.Style) *Node {
	n := NewNode(KindBox, "box")
	n.Style = s
	return n
}

func testText(text string, s style.Style) *Node {
	n := NewNode(KindText, "text")
	n.Text = text
	n.Style = s
	return n
}

func testRow(w int, kids ...*Node) *Node {
	r := testBox(style.Style{FlexDirection: style.Row, Width: style.Cells(w), Height: style.Cells(3)})
	for _, k := range kids {
		r.AppendChild(k)
	}
	return r
}

func testWidths(ns ...*Node) []int {
	out := make([]int, len(ns))
	for i, n := range ns {
		out[i] = n.Rect.W
	}
	return out
}

func testEqualInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Growing items that hit MaxWidth must hand their unused share to the other growable items
// (CSS Flexbox §9.7 freeze loop); previously 22 of 100 cells were simply lost.
func TestFlexGrowRedistributesPastMaxClamp(t *testing.T) {
	a := testBox(style.Style{FlexGrow: 1, MaxWidth: 10})
	b := testBox(style.Style{FlexGrow: 1})
	c := testBox(style.Style{FlexGrow: 1})
	ComputeLayout(testRow(100, a, b, c), 100, 3)
	if got, want := testWidths(a, b, c), []int{10, 45, 45}; !testEqualInts(got, want) {
		t.Fatalf("widths = %v, want %v (container is 100 wide)", got, want)
	}
}

// A MinWidth-violating grower is frozen at its minimum and the rest of the free space goes to the
// others (CSS and Yoga give 20/5/5; the old code gave 24/3/3).
func TestFlexGrowFreezesMinViolators(t *testing.T) {
	a := testBox(style.Style{FlexGrow: 1, MinWidth: 20})
	b := testBox(style.Style{FlexGrow: 1})
	c := testBox(style.Style{FlexGrow: 1})
	ComputeLayout(testRow(30, a, b, c), 30, 3)
	if got, want := testWidths(a, b, c), []int{20, 5, 5}; !testEqualInts(got, want) {
		t.Fatalf("widths = %v, want %v", got, want)
	}
}

// When the flex-grow factors on a line sum to less than 1, items take only that fraction of the
// free space (CSS §9.7.4c, Yoga): FlexGrow 0.5 alone fills half the container, not all of it.
func TestFlexGrowFactorSumBelowOne(t *testing.T) {
	half := testBox(style.Style{FlexGrow: 0.5})
	ComputeLayout(testRow(100, half), 100, 3)
	if half.Rect.W != 50 {
		t.Fatalf("FlexGrow 0.5 width = %d, want 50", half.Rect.W)
	}
	q1 := testBox(style.Style{FlexGrow: 0.25})
	q2 := testBox(style.Style{FlexGrow: 0.25})
	ComputeLayout(testRow(100, q1, q2), 100, 3)
	if got, want := testWidths(q1, q2), []int{25, 25}; !testEqualInts(got, want) {
		t.Fatalf("two FlexGrow 0.25 widths = %v, want %v", got, want)
	}
}

// Shrinking rounded every cut independently: an overflow of 1 cell across 3 items cut nothing
// (the row spilled past its container) and 20->15 across 2 items lost a cell.
func TestFlexShrinkConservesCells(t *testing.T) {
	a := testBox(style.Style{Width: style.Cells(10)})
	b := testBox(style.Style{Width: style.Cells(10)})
	c := testBox(style.Style{Width: style.Cells(10)})
	ComputeLayout(testRow(29, a, b, c), 29, 3)
	if sum := a.Rect.W + b.Rect.W + c.Rect.W; sum != 29 || c.Rect.X+c.Rect.W != 29 {
		t.Fatalf("widths %v sum to %d and end at %d; want exactly 29", testWidths(a, b, c), sum, c.Rect.X+c.Rect.W)
	}

	d := testBox(style.Style{Width: style.Cells(10)})
	e := testBox(style.Style{Width: style.Cells(10)})
	ComputeLayout(testRow(15, d, e), 15, 3)
	if got, want := testWidths(d, e), []int{8, 7}; !testEqualInts(got, want) {
		t.Fatalf("widths = %v, want %v", got, want)
	}
}

// A shrinker clamped at its MinWidth must leave the remaining overflow to the other items;
// previously the row ended 4 cells past its 20-cell container.
func TestFlexShrinkRedistributesPastMinClamp(t *testing.T) {
	a := testBox(style.Style{Width: style.Cells(10), MinWidth: 10})
	b := testBox(style.Style{Width: style.Cells(10)})
	c := testBox(style.Style{Width: style.Cells(10)})
	ComputeLayout(testRow(20, a, b, c), 20, 3)
	if got, want := testWidths(a, b, c), []int{10, 5, 5}; !testEqualInts(got, want) {
		t.Fatalf("widths = %v, want %v", got, want)
	}
	if end := c.Rect.X + c.Rect.W; end != 20 {
		t.Fatalf("last item ends at %d, want 20", end)
	}
}

// CSS: when min > max, min wins. clampSize applied max last, so MaxWidth won.
func TestMinSizeWinsOverMaxSize(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(40), Height: style.Cells(10)})
	child := testBox(style.Style{MinWidth: 10, MaxWidth: 5, MinHeight: 4, MaxHeight: 2})
	root.AppendChild(child)
	ComputeLayout(root, 40, 10)
	if child.Rect.W != 10 || child.Rect.H != 4 {
		t.Fatalf("child = %+v, want W=10 (MinWidth) and H=4 (MinHeight)", child.Rect)
	}
}

// Integer leftovers of justify-content were dumped after the last item: with space-between the last
// item was not flush with the end edge, and space-around/evenly were visibly lopsided.
func TestJustifyContentDistributesRemainder(t *testing.T) {
	mk := func(j style.JustifyContent) []*Node {
		a := testBox(style.Style{Width: style.Cells(1)})
		b := testBox(style.Style{Width: style.Cells(1)})
		c := testBox(style.Style{Width: style.Cells(1)})
		r := testRow(10, a, b, c)
		r.Style.JustifyContent = j
		ComputeLayout(r, 10, 3)
		return []*Node{a, b, c}
	}
	between := mk(style.JustifySpaceBetween)
	if between[0].Rect.X != 0 || between[2].Rect.X+between[2].Rect.W != 10 {
		t.Fatalf("space-between: first at %d, last ends at %d; want 0 and 10", between[0].Rect.X, between[2].Rect.X+between[2].Rect.W)
	}
	for _, j := range []style.JustifyContent{style.JustifySpaceAround, style.JustifySpaceEvenly} {
		items := mk(j)
		lead := items[0].Rect.X
		trail := 10 - (items[2].Rect.X + items[2].Rect.W)
		if d := lead - trail; d > 1 || d < -1 {
			t.Fatalf("justify %d: leading space %d vs trailing space %d (positions %d,%d,%d)", j, lead, trail,
				items[0].Rect.X, items[1].Rect.X, items[2].Rect.X)
		}
	}
}

// align-items/justify-items center must center the item's margin box, not its border box.
func TestAlignCenterIncludesMargins(t *testing.T) {
	col := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(4), AlignItems: style.AlignCenter})
	item := testBox(style.Style{Width: style.Cells(4), Height: style.Cells(1), Margin: style.Edges{Left: 4}})
	col.AppendChild(item)
	ComputeLayout(col, 20, 4)
	// Margin box is 8 wide, centered at 6..14, so the border box starts at 10.
	if item.Rect.X != 10 {
		t.Fatalf("flex center with margin-left 4: x = %d, want 10", item.Rect.X)
	}

	grid := testBox(style.Style{
		Display: style.DisplayGrid, Width: style.Cells(20), Height: style.Cells(4),
		GridTemplateColumns: style.Tracks(style.Fr(1)), JustifyItems: style.AlignCenter, AlignItems: style.AlignCenter,
	})
	gi := testBox(style.Style{Width: style.Cells(4), Height: style.Cells(1), Margin: style.Edges{Left: 4, Top: 2}})
	grid.AppendChild(gi)
	ComputeLayout(grid, 20, 4)
	// Area 20x4: margin box 8x3 centered -> border box at x = 6+4 = 10, y = 0+2 = 2.
	if gi.Rect.X != 10 || gi.Rect.Y != 2 {
		t.Fatalf("grid center with margins: (%d,%d), want (10,2)", gi.Rect.X, gi.Rect.Y)
	}
}

// row-reverse / column-reverse put main-start at the right / bottom edge (CSS, Yoga/Ink):
// items were reversed but still packed against the left / top edge.
func TestReverseDirectionsPackFromMainStart(t *testing.T) {
	a := testBox(style.Style{Width: style.Cells(2)})
	b := testBox(style.Style{Width: style.Cells(2)})
	r := testRow(10, a, b)
	r.Style.FlexDirection = style.RowReverse
	ComputeLayout(r, 10, 3)
	if a.Rect.X != 8 || b.Rect.X != 6 {
		t.Fatalf("row-reverse: A at %d, B at %d; want 8 and 6", a.Rect.X, b.Rect.X)
	}

	c := testBox(style.Style{Height: style.Cells(2)})
	d := testBox(style.Style{Height: style.Cells(2)})
	col := testBox(style.Style{FlexDirection: style.ColumnReverse, Width: style.Cells(5), Height: style.Cells(10)})
	col.AppendChild(c)
	col.AppendChild(d)
	ComputeLayout(col, 5, 10)
	if c.Rect.Y != 8 || d.Rect.Y != 6 {
		t.Fatalf("column-reverse: first at y=%d, second at y=%d; want 8 and 6", c.Rect.Y, d.Rect.Y)
	}

	// justify-content: flex-end in a reversed row packs against the left (main-end) edge.
	e := testBox(style.Style{Width: style.Cells(2)})
	f := testBox(style.Style{Width: style.Cells(2)})
	r2 := testRow(10, e, f)
	r2.Style.FlexDirection = style.RowReverse
	r2.Style.JustifyContent = style.JustifyEnd
	ComputeLayout(r2, 10, 3)
	if e.Rect.X != 2 || f.Rect.X != 0 {
		t.Fatalf("row-reverse + flex-end: first at %d, second at %d; want 2 and 0", e.Rect.X, f.Rect.X)
	}
}

// With wrapping, lines are filled in document order and only the placement within each line is
// reversed; the old code reversed the whole list first, so the first line held the LAST items.
func TestWrapReverseFillsLinesInDocumentOrder(t *testing.T) {
	r := testBox(style.Style{FlexDirection: style.RowReverse, FlexWrap: style.Wrap, Width: style.Cells(10), Height: style.Cells(4)})
	var items []*Node
	for range 4 {
		it := testBox(style.Style{Width: style.Cells(4), Height: style.Cells(1)})
		items = append(items, it)
		r.AppendChild(it)
	}
	ComputeLayout(r, 10, 4)
	type pos struct{ x, y int }
	want := []pos{{6, 0}, {2, 0}, {6, 1}, {2, 1}}
	for i, it := range items {
		if (pos{it.Rect.X, it.Rect.Y}) != want[i] {
			t.Fatalf("item %d at (%d,%d), want (%d,%d)", i, it.Rect.X, it.Rect.Y, want[i].x, want[i].y)
		}
	}
}

// The intrinsic height of a wrapping row ignored line breaks, so an auto-height wrap container was
// one line tall and its second line overlapped the next sibling.
func TestWrapContainerIntrinsicHeightCountsLines(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(12)})
	wrap := testBox(style.Style{FlexDirection: style.Row, FlexWrap: style.Wrap, RowGap: 1})
	for range 4 {
		wrap.AppendChild(testBox(style.Style{Width: style.Cells(7), Height: style.Cells(2)}))
	}
	next := testText("NEXT", style.Style{})
	root.AppendChild(wrap)
	root.AppendChild(next)
	ComputeLayout(root, 20, 12)
	last := wrap.Children[3]
	if wrap.Rect.H != 5 || last.Rect.Y+last.Rect.H > wrap.Rect.Y+wrap.Rect.H || next.Rect.Y != 5 {
		t.Fatalf("wrap box %+v, last item %+v, next sibling %+v; want box H=5 containing both lines and next at y=5",
			wrap.Rect, last.Rect, next.Rect)
	}
}

// A row whose wrapped text must shrink to fit (avatar + message) was measured with the text at its
// unshrunk width, so the auto-height row was too short and the message lost its last line.
func TestRowMeasuresShrunkTextHeight(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(10)})
	row := testBox(style.Style{FlexDirection: style.Row})
	avatar := testText("AB:", style.Style{})
	msg := testText("aaaaaaaaa bbbbbbbbb ccccccccc", style.Style{})
	row.AppendChild(avatar)
	row.AppendChild(msg)
	next := testText("NEXT", style.Style{})
	root.AppendChild(row)
	root.AppendChild(next)
	ComputeLayout(root, 20, 10)
	// msg is shrunk to 17 cells and wraps into 3 lines.
	if msg.Rect.W != 17 || msg.Rect.H != 3 || row.Rect.H != 3 || next.Rect.Y != 3 {
		t.Fatalf("row %+v msg %+v next %+v; want msg 17x3 inside a 3-tall row", row.Rect, msg.Rect, next.Rect)
	}
}

// Children were measured at their parent's full inner width, ignoring their own horizontal margins,
// so text that wraps at its laid-out width was given too few lines by an auto-height parent.
func TestMeasureSubtractsChildMargins(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(10)})
	wrapper := testBox(style.Style{})
	body := testText("aaaaaaaaa bbbbbbbbb", style.Style{Margin: style.Edges{Left: 2, Right: 2}})
	wrapper.AppendChild(body)
	root.AppendChild(wrapper)
	ComputeLayout(root, 20, 10)
	if body.Rect.W != 16 || body.Rect.H != 2 || wrapper.Rect.H != 2 {
		t.Fatalf("wrapper %+v body %+v; want body 16x2 (two wrapped lines) and wrapper H=2", wrapper.Rect, body.Rect)
	}
}

// MaxWidth narrows the width text wraps at, but measurement wrapped at the unclamped width and only
// clamped the result, so the parent reserved too few lines.
func TestMeasureWrapsTextAtMaxWidth(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(40), Height: style.Cells(10)})
	wrapper := testBox(style.Style{})
	body := testText("aaaaaaaaa bbbbbbbbb ccccccccc", style.Style{MaxWidth: 10})
	wrapper.AppendChild(body)
	root.AppendChild(wrapper)
	ComputeLayout(root, 40, 10)
	if body.Rect.W != 10 || body.Rect.H != 3 || wrapper.Rect.H != 3 {
		t.Fatalf("wrapper %+v body %+v; want body 10x3 and wrapper H=3", wrapper.Rect, body.Rect)
	}
}

// A non-stretched flex item's cross size must be measured at the main size it was flexed to; an
// item with an explicit Width that was shrunk was measured at its unshrunk Width (too few lines).
func TestCrossSizeMeasuredAtFlexedMainSize(t *testing.T) {
	r := testBox(style.Style{FlexDirection: style.Row, Width: style.Cells(20), Height: style.Cells(6), AlignItems: style.AlignStart})
	body := testText("aaaaaaaaa bbbbbbbbb ccccccccc", style.Style{Width: style.Cells(30)})
	r.AppendChild(body)
	ComputeLayout(r, 20, 6)
	if body.Rect.W != 20 || body.Rect.H != 2 {
		t.Fatalf("body %+v; want 20x2 (shrunk to the row and wrapped at 20)", body.Rect)
	}
}

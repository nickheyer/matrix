package layout

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestGridTracksFrMinMaxAndRounding(t *testing.T) {
	// Case 1: Tight container where minmax(20, 1fr) freezes at min=20 and 1fr gets remaining 10.
	root := NewNode(KindBox, "grid")
	root.Style = style.Style{
		Display: style.DisplayGrid,
		GridTemplateColumns: style.Tracks(
			style.TrackCells(10),
			style.MinMax(style.TrackCells(20), style.Fr(1)),
			style.Fr(1),
		),
		GridTemplateRows: style.Tracks(style.TrackCells(5)),
	}
	a := NewNode(KindBox, "a")
	b := NewNode(KindBox, "b")
	c := NewNode(KindBox, "c")
	root.AppendChild(a)
	root.AppendChild(b)
	root.AppendChild(c)

	ComputeLayout(root, 40, 10)
	if a.Rect != (term.Rect{X: 0, Y: 0, W: 10, H: 5}) ||
		b.Rect != (term.Rect{X: 10, Y: 0, W: 20, H: 5}) ||
		c.Rect != (term.Rect{X: 30, Y: 0, W: 10, H: 5}) {
		t.Fatalf("tight minmax grid rects wrong: a=%+v b=%+v c=%+v", a.Rect, b.Rect, c.Rect)
	}

	// Case 2: Spacious container (70 cols): 10 + 30 + 30.
	ComputeLayout(root, 70, 10)
	if a.Rect.W != 10 || b.Rect.W != 30 || c.Rect.W != 30 {
		t.Fatalf("spacious minmax grid widths wrong: %d, %d, %d", a.Rect.W, b.Rect.W, c.Rect.W)
	}

	// Case 3: 3 equal 1fr columns in 10 cells distribute remainder cleanly (4 + 3 + 3 = 10).
	eq := NewNode(KindBox, "eq")
	eq.Style = style.Style{
		Display:             style.DisplayGrid,
		GridTemplateColumns: style.Repeat(3, style.Fr(1)),
		GridTemplateRows:    style.Tracks(style.TrackCells(2)),
	}
	c1, c2, c3 := NewNode(KindBox, "1"), NewNode(KindBox, "2"), NewNode(KindBox, "3")
	eq.AppendChild(c1)
	eq.AppendChild(c2)
	eq.AppendChild(c3)
	ComputeLayout(eq, 10, 4)
	if c1.Rect.W+c2.Rect.W+c3.Rect.W != 10 || c1.Rect.W != 4 || c2.Rect.W != 3 || c3.Rect.W != 3 {
		t.Fatalf("expected 4+3+3=10 rounding, got %d+%d+%d", c1.Rect.W, c2.Rect.W, c3.Rect.W)
	}
}

func TestGridSpansIDELayoutAndWrappedRowHeights(t *testing.T) {
	// Classic IDE Grid: header spans 3 cols, sidebar spans 2 rows, main + inspector + footer.
	grid := NewNode(KindBox, "ide")
	grid.Style = style.Style{
		Display: style.DisplayGrid,
		GridTemplateColumns: style.Tracks(
			style.TrackCells(16),
			style.Fr(2),
			style.Fr(1),
		),
		GridTemplateRows: style.Tracks(
			style.TrackCells(2),
			style.Fr(1),
			style.TrackCells(3),
		),
		ColGap: 1,
		RowGap: 1,
	}

	header := NewNode(KindBox, "header")
	header.Style.ColSpan = 3
	sidebar := NewNode(KindBox, "sidebar")
	sidebar.Style.RowSpan = 2
	mainPane := NewNode(KindBox, "main")
	inspector := NewNode(KindBox, "inspector")
	terminal := NewNode(KindBox, "terminal")
	terminal.Style.ColSpan = 2

	grid.AppendChild(header)
	grid.AppendChild(sidebar)
	grid.AppendChild(mainPane)
	grid.AppendChild(inspector)
	grid.AppendChild(terminal)

	// Inner width = 80; gaps = 2; fixed = 16 -> 62 split 2:1 -> 42 + 20 (Wait: floor(62*2/3)=41, floor(62/3)=20, rem 1 -> 42, 20).
	// Inner height = 24; gaps = 2; fixed = 2+3=5 -> 1fr = 17.
	ComputeLayout(grid, 80, 24)

	if header.Rect != (term.Rect{X: 0, Y: 0, W: 80, H: 2}) {
		t.Fatalf("header rect = %+v, want {0 0 80 2}", header.Rect)
	}
	if sidebar.Rect != (term.Rect{X: 0, Y: 3, W: 16, H: 21}) {
		t.Fatalf("sidebar rect = %+v, want {0 3 16 21}", sidebar.Rect)
	}
	if mainPane.Rect != (term.Rect{X: 17, Y: 3, W: 42, H: 17}) {
		t.Fatalf("main rect = %+v, want {17 3 42 17}", mainPane.Rect)
	}
	if inspector.Rect != (term.Rect{X: 60, Y: 3, W: 20, H: 17}) {
		t.Fatalf("inspector rect = %+v, want {60 3 20 17}", inspector.Rect)
	}
	if terminal.Rect != (term.Rect{X: 17, Y: 21, W: 63, H: 3}) {
		t.Fatalf("terminal rect = %+v, want {17 21 63 3}", terminal.Rect)
	}

	// Auto row height must wrap text against the resolved column width.
	wrapGrid := NewNode(KindBox, "wrap")
	wrapGrid.Style = style.Style{
		Display:             style.DisplayGrid,
		GridTemplateColumns: style.Tracks(style.TrackCells(10), style.TrackCells(10)),
		GridAutoRows:        style.TrackAuto(),
	}
	t1 := NewNode(KindText, "t1")
	t1.Text = "one two three four five"
	t2 := NewNode(KindText, "t2")
	t2.Text = "short"
	wrapGrid.AppendChild(t1)
	wrapGrid.AppendChild(t2)
	ComputeLayout(wrapGrid, 20, 20)
	if t1.Rect.H < 3 || t2.Rect.H != t1.Rect.H {
		t.Fatalf("expected auto row height to grow to wrapped text height (>=3) and stretch sibling, got t1=%d t2=%d", t1.Rect.H, t2.Rect.H)
	}
}

func TestGridAutoFlowDenseAndColumnFlow(t *testing.T) {
	makeGrid := func(flow style.GridAutoFlow) (*Node, *Node, *Node, *Node) {
		g := NewNode(KindBox, "g")
		g.Style = style.Style{
			Display:             style.DisplayGrid,
			GridTemplateColumns: style.Repeat(3, style.TrackCells(10)),
			GridAutoRows:        style.TrackCells(2),
			GridAutoFlow:        flow,
		}
		i0 := NewNode(KindBox, "0")
		i0.Style.ColSpan = 2 // (0,0)..(1,0)
		i1 := NewNode(KindBox, "1")
		i1.Style.ColSpan = 2 // wraps to row 1: (0,1)..(1,1), leaving (2,0) empty
		i2 := NewNode(KindBox, "2")
		g.AppendChild(i0)
		g.AppendChild(i1)
		g.AppendChild(i2)
		ComputeLayout(g, 30, 10)
		return g, i0, i1, i2
	}

	// Sparse row flow: item 2 follows cursor to (col=2, row=1).
	_, _, _, sparse2 := makeGrid(style.GridFlowRow)
	if sparse2.Rect.X != 20 || sparse2.Rect.Y != 2 {
		t.Fatalf("sparse GridFlowRow placed item 2 at %+v, want (20,2)", sparse2.Rect)
	}

	// Dense row flow: item 2 backfills hole at (col=2, row=0).
	_, _, _, dense2 := makeGrid(style.GridFlowRowDense)
	if dense2.Rect.X != 20 || dense2.Rect.Y != 0 {
		t.Fatalf("dense GridFlowRowDense placed item 2 at %+v, want (20,0)", dense2.Rect)
	}

	// Column flow: fills rows 0..1 of col 0 before moving to col 1.
	colG := NewNode(KindBox, "colG")
	colG.Style = style.Style{
		Display:          style.DisplayGrid,
		GridTemplateRows: style.Repeat(2, style.TrackCells(3)),
		GridAutoColumns:  style.TrackCells(10),
		GridAutoFlow:     style.GridFlowColumn,
	}
	a, b, c := NewNode(KindBox, "a"), NewNode(KindBox, "b"), NewNode(KindBox, "c")
	colG.AppendChild(a)
	colG.AppendChild(b)
	colG.AppendChild(c)
	ComputeLayout(colG, 30, 6)
	if a.Rect != (term.Rect{X: 0, Y: 0, W: 10, H: 3}) || b.Rect != (term.Rect{X: 0, Y: 3, W: 10, H: 3}) || c.Rect != (term.Rect{X: 10, Y: 0, W: 10, H: 3}) {
		t.Fatalf("GridFlowColumn rects wrong: a=%+v b=%+v c=%+v", a.Rect, b.Rect, c.Rect)
	}
}

func TestPositionStickyDirectHeaderPaintAndHitTest(t *testing.T) {
	scroll := NewNode(KindBox, "scroll")
	scroll.Style = style.Style{
		FlexDirection: style.Column,
		Overflow:      style.OverflowScroll,
		Width:         style.Cells(20),
		Height:        style.Cells(5),
	}

	header := NewNode(KindText, "header")
	header.Text = "STICKY HEADER"
	header.Style = style.Style{
		Position: style.PositionSticky,
		Top:      style.IntPtr(0),
		Height:   style.Cells(1),
		BG:       style.RGB(30, 40, 80),
		FG:       style.RGB(255, 255, 255),
	}
	scroll.AppendChild(header)

	rows := make([]*Node, 10)
	for i := range rows {
		r := NewNode(KindText, "row")
		r.Text = "row-" + string(rune('0'+i))
		r.Style = style.Style{Height: style.Cells(1), BG: style.RGB(15, 15, 20)}
		scroll.AppendChild(r)
		rows[i] = r
	}

	// Scroll down 4 rows: header must stay pinned at Y=0, paint ABOVE scrolled row-3, and win HitTest!
	scroll.ScrollY = 4
	ComputeLayout(scroll, 20, 5)

	if header.Rect.Y != 0 {
		t.Fatalf("expected sticky header pinned at Y=0, got Y=%d", header.Rect.Y)
	}
	if rows[3].Rect.Y != 0 {
		t.Fatalf("expected row 3 scrolled under Y=0, got Y=%d", rows[3].Rect.Y)
	}

	buf := term.NewBuffer(20, 5)
	Paint(scroll, nil, buf, style.RGB(10, 10, 10), nil)
	lines := strings.Split(buf.PlainText(), "\n")
	if !strings.HasPrefix(lines[0], "STICKY HEADER") {
		t.Fatalf("expected sticky header painted on top of row 0, got %q", lines[0])
	}
	if hit := HitTest(scroll, nil, 2, 0); hit != header {
		t.Fatalf("expected HitTest(2,0) to hit sticky header, got %v", hit)
	}

	// Mutating a sibling row (marking scroll dirty while header itself hits dirty-cache!)
	// must preserve the exact pinned Y=0 position.
	rows[5].Text = "updated-5"
	rows[5].MarkDirty()
	ComputeLayout(scroll, 20, 5)
	if header.Rect.Y != 0 {
		t.Fatalf("expected sticky header still pinned at Y=0 after sibling dirty relayout, got Y=%d", header.Rect.Y)
	}
}

func TestPositionStickySectionPushOutAndHorizontalPin(t *testing.T) {
	// Two sections inside a height-5 ScrollView: Section 1's sticky header must smoothly
	// get pushed up when Section 2 arrives at the top of the scrollport!
	scroll := NewNode(KindBox, "scroll")
	scroll.Style = style.Style{
		FlexDirection: style.Column,
		Overflow:      style.OverflowScroll,
		Width:         style.Cells(20),
		Height:        style.Cells(5),
	}

	makeSection := func(name string) (*Node, *Node) {
		sec := NewNode(KindBox, name)
		sec.Style = style.Style{FlexDirection: style.Column}
		hdr := NewNode(KindText, name+"-hdr")
		hdr.Text = name
		hdr.Style = style.Style{Position: style.PositionSticky, Top: style.IntPtr(0), Height: style.Cells(1)}
		sec.AppendChild(hdr)
		for i := 0; i < 3; i++ {
			row := NewNode(KindText, name+"-row")
			row.Text = "item"
			row.Style = style.Style{Height: style.Cells(1)}
			sec.AppendChild(row)
		}
		return sec, hdr
	}

	sec1, hdr1 := makeSection("SEC1") // height 4 (y=0..3)
	sec2, hdr2 := makeSection("SEC2") // height 4 (y=4..7)
	scroll.AppendChild(sec1)
	scroll.AppendChild(sec2)

	// ScrollY=2: hdr1 pinned at Y=0, hdr2 at Y=2.
	scroll.ScrollY = 2
	ComputeLayout(scroll, 20, 5)
	if hdr1.Rect.Y != 0 || hdr2.Rect.Y != 2 {
		t.Fatalf("at ScrollY=2: expected hdr1.Y=0 hdr2.Y=2, got %d, %d", hdr1.Rect.Y, hdr2.Rect.Y)
	}

	// ScrollY=4: sec1 bottom is at Y=0 -> hdr1 pushed out to Y=-1 (clipped out), hdr2 pinned at Y=0!
	scroll.ScrollY = 4
	ComputeLayout(scroll, 20, 5)
	if hdr1.Rect.Y != -1 || !hdr1.ClipRect.Empty() {
		t.Fatalf("at ScrollY=4: expected hdr1 pushed out (Y=-1, empty ClipRect), got Y=%d clip=%+v", hdr1.Rect.Y, hdr1.ClipRect)
	}
	if hdr2.Rect.Y != 0 {
		t.Fatalf("at ScrollY=4: expected hdr2 pinned at Y=0, got Y=%d", hdr2.Rect.Y)
	}

	// Horizontal sticky column (Left: 0).
	hScroll := NewNode(KindBox, "hscroll")
	hScroll.Style = style.Style{
		FlexDirection: style.Row,
		Overflow:      style.OverflowScroll,
		Width:         style.Cells(20),
		Height:        style.Cells(3),
	}
	pinCol := NewNode(KindBox, "pinCol")
	pinCol.Style = style.Style{Position: style.PositionSticky, Left: style.IntPtr(0), Width: style.Cells(6), Height: style.Cells(3), NoShrink: true}
	wideCol := NewNode(KindBox, "wideCol")
	wideCol.Style = style.Style{Width: style.Cells(40), Height: style.Cells(3), NoShrink: true}
	hScroll.AppendChild(pinCol)
	hScroll.AppendChild(wideCol)

	hScroll.ScrollX = 12
	ComputeLayout(hScroll, 20, 3)
	if pinCol.Rect.X != 0 {
		t.Fatalf("expected horizontal sticky column pinned at X=0 at ScrollX=12, got X=%d", pinCol.Rect.X)
	}
}

// Fr rows of a grid whose height is its content height (an auto-height grid in a column) are
// sized from the items in them, as CSS does for an indefinite free space: every row gets the fr
// unit that fits the tallest item per unit of flex factor. They used to collapse to zero, hiding
// every item placed in them.
func TestGridFrRowsSizeToContentInAutoHeightGrid(t *testing.T) {
	root := testBox(style.Style{})
	grid := testBox(style.Style{
		Display:          style.DisplayGrid,
		GridTemplateRows: style.Tracks(style.TrackCells(1), style.Fr(1), style.Fr(2)),
	})
	header := testText("header", style.Style{})
	one := testText("one", style.Style{})
	three := testText("a\nb\nc", style.Style{})
	grid.AppendChild(header)
	grid.AppendChild(one)
	grid.AppendChild(three)
	root.AppendChild(grid)
	after := testText("after", style.Style{})
	root.AppendChild(after)
	ComputeLayout(root, 20, 20)

	// The 3-line item in the 2fr row needs an fr of 1.5 cells: rows 1, 2 (1.5 rounded up), 3.
	if header.Rect.H != 1 || one.Rect != (term.Rect{X: 0, Y: 1, W: 20, H: 2}) || three.Rect != (term.Rect{X: 0, Y: 3, W: 20, H: 3}) {
		t.Fatalf("rows: header %+v, 1fr %+v, 2fr %+v; want heights 1, 2, 3", header.Rect, one.Rect, three.Rect)
	}
	if grid.Rect.H != 6 || after.Rect.Y != 6 {
		t.Fatalf("grid %+v, next sibling %+v; want the grid 6 tall and the sibling below it", grid.Rect, after.Rect)
	}
}

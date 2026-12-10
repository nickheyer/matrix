package layout

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestNodeTreeOpsAndSyntheticEvents(t *testing.T) {
	me := &SyntheticMouseEvent{}
	if me.PropagationStopped() {
		t.Fatal("new SyntheticMouseEvent should not be stopped")
	}
	me.StopPropagation()
	if !me.PropagationStopped() {
		t.Fatal("expected SyntheticMouseEvent.PropagationStopped = true")
	}

	ke := &SyntheticKeyEvent{}
	if ke.PropagationStopped() {
		t.Fatal("new SyntheticKeyEvent should not be stopped")
	}
	ke.StopPropagation()
	if !ke.PropagationStopped() {
		t.Fatal("expected SyntheticKeyEvent.PropagationStopped = true")
	}

	root := NewNode(KindBox, "root")
	a := NewNode(KindBox, "a")
	b := NewNode(KindBox, "b")
	c := NewNode(KindBox, "c")
	otherParent := NewNode(KindBox, "other")

	root.AppendChild(nil)
	root.AppendChild(a)
	root.AppendChild(c)
	root.InsertBefore(nil, a)
	root.InsertBefore(b, c) // [a, b, c]
	if len(root.Children) != 3 || root.Children[0] != a || root.Children[1] != b || root.Children[2] != c {
		t.Fatalf("unexpected children after InsertBefore: %v", root.Children)
	}

	// Reparent from root into otherParent via InsertBefore(nil/missing anchor)
	otherParent.InsertBefore(b, a) // a is not in otherParent -> appends b
	if len(root.Children) != 2 || len(otherParent.Children) != 1 || b.Parent != otherParent {
		t.Fatalf("reparent InsertBefore failed: root=%d other=%d parent=%v", len(root.Children), len(otherParent.Children), b.Parent)
	}
	// Reparent back via AppendChild
	root.AppendChild(b) // [a, c, b]
	if len(otherParent.Children) != 0 || b.Parent != root || len(root.Children) != 3 {
		t.Fatalf("reparent AppendChild failed")
	}

	// MarkLayoutOnlyDirty preserves child's PaintDirty=false while dirtying ancestors
	root.PaintDirty = false
	a.PaintDirty = false
	a.MarkLayoutOnlyDirty()
	if a.PaintDirty || !a.Dirty || !root.PaintDirty || !root.Dirty {
		t.Fatalf("MarkLayoutOnlyDirty state mismatch: a=(%v,%v) root=(%v,%v)", a.Dirty, a.PaintDirty, root.Dirty, root.PaintDirty)
	}

	root.RemoveChild(c)
	if len(root.Children) != 2 || c.Parent != nil {
		t.Fatalf("RemoveChild failed")
	}
	root.ClearChildren()
	if len(root.Children) != 0 || a.Parent != nil || b.Parent != nil {
		t.Fatalf("ClearChildren failed")
	}
}

func TestFlexWrapReverseJustifyShrinkAbsoluteAndIntrinsic(t *testing.T) {
	// Invalid root inputs
	if st := ComputeLayout(nil, 80, 24); st.NodesVisited != 0 {
		t.Fatal("expected 0 nodes visited for nil root")
	}
	if st := ComputeLayout(NewNode(KindBox, "x"), 0, 10); st.NodesVisited != 0 {
		t.Fatal("expected 0 nodes visited for zero width")
	}

	// Wrap + RowReverse + Justify modes + AlignSelf + Shrink + Absolute
	for _, just := range []style.JustifyContent{
		style.JustifyStart, style.JustifyCenter, style.JustifyEnd,
		style.JustifySpaceBetween, style.JustifySpaceAround, style.JustifySpaceEvenly,
	} {
		row := NewNode(KindBox, "row")
		row.Style = style.Style{
			FlexDirection:  style.RowReverse,
			FlexWrap:       style.Wrap,
			JustifyContent: just,
			AlignItems:     style.AlignCenter,
			Gap:            1,
			Width:          style.Cells(20),
			Height:         style.Cells(10),
		}
		for i := 0; i < 4; i++ {
			ch := NewNode(KindBox, "item")
			ch.Style = style.Style{
				Width:        style.Cells(7),
				Height:       style.Cells(2),
				HasAlignSelf: i == 0,
				AlignSelf:    style.AlignEnd,
			}
			row.AppendChild(ch)
		}
		ComputeLayout(row, 20, 10)
		if row.Children[0].Rect.W != 7 {
			t.Fatalf("unexpected wrapped child rect: %+v", row.Children[0].Rect)
		}
	}

	// ColumnReverse + FlexShrink + OverflowScroll disable shrink + Absolute Left+Right / Top+Bottom / Right / Bottom
	col := NewNode(KindBox, "col")
	col.Style = style.Style{
		FlexDirection: style.ColumnReverse,
		AlignItems:    style.AlignEnd,
		Width:         style.Cells(30),
		Height:        style.Cells(10),
	}
	c1 := NewNode(KindBox, "c1")
	c1.Style = style.Style{Height: style.Cells(8), FlexShrink: 2, Width: style.Cells(10)}
	c2 := NewNode(KindBox, "c2")
	c2.Style = style.Style{Height: style.Cells(8), NoShrink: true, Width: style.Cells(10)}
	c3 := NewNode(KindText, "c3")
	c3.Text = "hello\nworld"
	c3.Style = style.Style{TextWrap: style.WrapTruncate, Width: style.Cells(4)}
	abs1 := NewNode(KindBox, "abs1")
	abs1.Style = style.Style{
		Position: style.PositionAbsolute,
		Left:     style.IntPtr(2),
		Right:    style.IntPtr(3),
		Top:      style.IntPtr(1),
		Bottom:   style.IntPtr(2),
	}
	abs2 := NewNode(KindCanvas, "abs2")
	abs2.Style = style.Style{
		Position: style.PositionAbsolute,
		Right:    style.IntPtr(1),
		Bottom:   style.IntPtr(1),
		MinWidth: 4, MinHeight: 2,
		ZIndex: 10,
	}
	col.AppendChild(c1)
	col.AppendChild(c2)
	col.AppendChild(c3)
	col.AppendChild(abs1)
	col.AppendChild(abs2)

	ComputeLayout(col, 30, 10)
	if c1.Rect.H >= 8 || c2.Rect.H != 8 {
		t.Fatalf("expected c1 to shrink (<8) and NoShrink c2 to stay 8, got %d, %d", c1.Rect.H, c2.Rect.H)
	}
	if abs1.Rect != (term.Rect{X: 2, Y: 1, W: 25, H: 7}) {
		t.Fatalf("abs1 Left+Right/Top+Bottom rect = %+v", abs1.Rect)
	}
	if abs2.Rect.W != 4 || abs2.Rect.H != 2 || abs2.Rect.X != 25 || abs2.Rect.Y != 7 {
		t.Fatalf("abs2 Right+Bottom intrinsic rect = %+v", abs2.Rect)
	}

	// Measure intrinsic Flex Row + Col + WrapNone + clampSize max
	autoRoot := NewNode(KindBox, "autoRoot")
	autoRoot.Style = style.Style{FlexDirection: style.Column, AlignItems: style.AlignStart}
	rowAuto := NewNode(KindBox, "rowAuto")
	rowAuto.Style = style.Style{FlexDirection: style.Row, Gap: 2, MaxWidth: 20}
	tLong := NewNode(KindText, "tLong")
	tLong.Text = "1234567890"
	tLong.Style = style.Style{TextWrap: style.WrapNone}
	tTrunc := NewNode(KindText, "tTrunc")
	tTrunc.Text = "abcdefghij"
	tTrunc.Style = style.Style{TextWrap: style.WrapTruncate, Width: style.Cells(4)}
	rowAuto.AppendChild(tLong)
	rowAuto.AppendChild(tTrunc)
	autoRoot.AppendChild(rowAuto)
	ComputeLayout(autoRoot, 40, 20)
	if rowAuto.Rect.W != 16 { // 10 + gap(2) + 4 = 16
		t.Fatalf("expected intrinsic rowAuto width=16, got %d", rowAuto.Rect.W)
	}
}

func TestGridIntrinsicTracksPercentMinMaxAndAlignments(t *testing.T) {
	// Auto-sized Grid inside Flex column exercises measureGridIntrinsic + Pct + MinMax(Pct,Pct) + MinMax(Auto,Auto)
	outer := NewNode(KindBox, "outer")
	outer.Style = style.Style{FlexDirection: style.Column, AlignItems: style.AlignStart, Width: style.Cells(50), Height: style.Cells(30)}

	grid := NewNode(KindBox, "grid")
	grid.Style = style.Style{
		Display: style.DisplayGrid,
		GridTemplateColumns: style.Tracks(
			style.TrackPct(20),
			style.MinMax(style.TrackPct(10), style.TrackPct(30)),
			style.MinMax(style.TrackAuto(), style.TrackAuto()),
		),
		GridTemplateRows: style.Tracks(
			style.MinMax(style.TrackCells(2), style.TrackCells(4)),
			style.TrackAuto(),
		),
		JustifyItems: style.AlignCenter,
		AlignItems:   style.AlignEnd,
		ColGap:       1,
		RowGap:       1,
	}

	// Explicit placement (Pass 1), single-axis row lock (Pass 2), single-axis col lock in row-flow (Pass 3), spanning item
	p1 := NewNode(KindText, "p1")
	p1.Text = "explicit"
	p1.Style = style.Style{GridColumn: 3, GridRow: 1, HasJustifySelf: true, JustifySelf: style.AlignEnd, HasAlignSelf: true, AlignSelf: style.AlignCenter}

	p2 := NewNode(KindText, "p2")
	p2.Text = "rowlock"
	p2.Style = style.Style{GridRow: 2, Width: style.Cells(4), Height: style.Cells(1)}

	p3 := NewNode(KindText, "p3")
	p3.Text = "collock"
	p3.Style = style.Style{GridColumn: 1, Width: style.Cells(4), Height: style.Cells(1)}

	pSpan := NewNode(KindText, "pspan")
	pSpan.Text = "wide spanning content across columns"
	pSpan.Style = style.Style{ColSpan: 2, GridColumn: 1, GridRow: 3}

	absInGrid := NewNode(KindBox, "abs")
	absInGrid.Style = style.Style{Position: style.PositionAbsolute, Left: style.IntPtr(1), Top: style.IntPtr(1), Width: style.Cells(5), Height: style.Cells(2)}

	grid.AppendChild(p1)
	grid.AppendChild(p2)
	grid.AppendChild(p3)
	grid.AppendChild(pSpan)
	grid.AppendChild(absInGrid)
	outer.AppendChild(grid)

	// Also add an empty auto-sized grid to cover len(flow)==0 in measureGridIntrinsic and placeGridItems
	emptyGrid := NewNode(KindBox, "empty")
	emptyGrid.Style = style.Style{Display: style.DisplayGrid, GridTemplateColumns: style.Tracks(style.TrackCells(5))}
	outer.AppendChild(emptyGrid)

	ComputeLayout(outer, 50, 30)
	if grid.Rect.W <= 0 || grid.Rect.H <= 0 {
		t.Fatalf("expected positive intrinsic grid dimensions, got %+v", grid.Rect)
	}
	if absInGrid.Rect.W != 5 || absInGrid.Rect.H != 2 {
		t.Fatalf("expected absolute child in grid laid out, got %+v", absInGrid.Rect)
	}

	// Column-major dense auto-flow + GridRow lock in Pass 3 + fractional totalFr < 1.0
	colGrid := NewNode(KindBox, "colGrid")
	colGrid.Style = style.Style{
		Display:          style.DisplayGrid,
		GridTemplateRows: style.Repeat(3, style.TrackCells(2)),
		GridAutoColumns:  style.Fr(0.25),
		GridAutoFlow:     style.GridFlowColumnDense,
		Width:            style.Cells(30),
		Height:           style.Cells(6),
	}
	cA := NewNode(KindBox, "cA")
	cA.Style = style.Style{GridColumn: 1, RowSpan: 2}
	cB := NewNode(KindBox, "cB")
	cB.Style = style.Style{GridRow: 2}
	cC := NewNode(KindBox, "cC")
	colGrid.AppendChild(cA)
	colGrid.AppendChild(cB)
	colGrid.AppendChild(cC)
	ComputeLayout(colGrid, 30, 6)
	if cC.Rect.Y != 4 || cC.Rect.X != 0 {
		t.Fatalf("expected dense column flow to backfill (0,4), got %+v", cC.Rect)
	}
}

func TestPaintTextAlignGradientTooltipLayerAndStickyBottomRight(t *testing.T) {
	// Sticky Bottom + Right clamping + nested OverflowHidden + nil child + OnLayout
	scroll := NewNode(KindBox, "scroll")
	scroll.Style = style.Style{
		FlexDirection: style.Column,
		Overflow:      style.OverflowScroll,
		Width:         style.Cells(20),
		Height:        style.Cells(6),
	}
	layoutFired := 0
	stickyBR := NewNode(KindText, "stickyBR")
	stickyBR.Text = "BR"
	stickyBR.Style = style.Style{
		Position: style.PositionSticky,
		Bottom:   style.IntPtr(0),
		Right:    style.IntPtr(0),
		Width:    style.Cells(6),
		Height:   style.Cells(1),
		ZIndex:   2,
	}
	stickyBR.OnLayout = func(r term.Rect) { layoutFired++ }
	nested := NewNode(KindBox, "nested")
	nested.Style = style.Style{Overflow: style.OverflowHidden, Height: style.Cells(12), Width: style.Cells(30)}
	nestedChild := NewNode(KindBox, "nc")
	nestedChild.Style = style.Style{Height: style.Cells(2)}
	nested.AppendChild(nestedChild)
	scroll.AppendChild(nested)
	scroll.AppendChild(stickyBR)

	ComputeLayout(scroll, 20, 6)
	if stickyBR.Rect.Y != 5 || layoutFired == 0 {
		t.Fatalf("expected sticky Bottom=0 pinned at Y=5 (scroll bottom), got Y=%d layoutFired=%d", stickyBR.Rect.Y, layoutFired)
	}

	// Paint: TextCenter, TextRight, Gradient, WrapTruncate, vertical overflow ellipsis, Shadow, Layer resize, ExternalDirty, Highlight, Native Image demotion
	root := NewNode(KindBox, "root")
	root.Style = style.Style{
		Width:  style.Cells(30),
		Height: style.Cells(12),
		Layer:  true,
		Border: style.BorderRounded,
	}
	tCenter := NewNode(KindText, "tc")
	tCenter.Text = "hi"
	tCenter.Style = style.Style{TextAlign: style.TextCenter, Height: style.Cells(1), Width: style.Cells(10)}
	tRight := NewNode(KindText, "tr")
	tRight.Text = "end"
	tRight.Style = style.Style{
		TextAlign:    style.TextRight,
		GradientFrom: style.RGB(255, 0, 0),
		GradientTo:   style.RGB(0, 0, 255),
		Height:       style.Cells(1),
		Width:        style.Cells(10),
	}
	tVert := NewNode(KindText, "tv")
	tVert.Text = "line1\nline2\nline3"
	tVert.Style = style.Style{Height: style.Cells(2), Width: style.Cells(8), TextWrap: style.WrapWord}
	tTrunc := NewNode(KindText, "tt")
	tTrunc.Text = "abcdefghij"
	tTrunc.Style = style.Style{Height: style.Cells(1), Width: style.Cells(5), TextWrap: style.WrapTruncate}
	tTrunc.Cursor = CursorRequest{Active: true, X: 1, Y: 0, Shape: term.CursorBar}

	canvas := NewNode(KindCanvas, "img")
	canvas.Style = style.Style{Height: style.Cells(4), Width: style.Cells(8)}
	canvas.CanvasDraw = func(buf *term.Buffer, r term.Rect) {
		pb := term.NewPixelBuffer(8, 8)
		pb.FillRect(0, 0, 8, 8, style.RGB(0, 200, 100))
		buf.DrawImageWithID(11, r, pb, term.GraphicsKitty)
	}

	root.AppendChild(tCenter)
	root.AppendChild(tRight)
	root.AppendChild(tVert)
	root.AppendChild(tTrunc)
	root.AppendChild(canvas)

	// Ensure Portal overlapping native image + highlight + root nil
	portal := NewNode(KindBox, "portal")
	portal.Style = style.Style{
		Position: style.PositionAbsolute,
		Left:     style.IntPtr(1),
		Top:      style.IntPtr(4),
		Width:    style.Cells(10),
		Height:   style.Cells(4),
		BG:       style.RGBA(20, 30, 60, 180),
		Border:   style.BorderSingle,
		Shadow:   true,
		ZIndex:   100,
	}

	buf := term.NewBuffer(30, 12)
	buf.Caps = term.Capabilities{KittyGraphics: true}
	ComputeLayout(root, 30, 12)
	ComputePortalLayout(portal, 30, 12)

	hl := term.Rect{X: 2, Y: 1, W: 6, H: 2}
	res1 := Paint(root, []*Node{portal}, buf, style.RGB(10, 10, 15), &hl)
	if !res1.Cursor.Visible || res1.Cursor.Shape != term.CursorBar {
		t.Fatalf("expected active cursor from tTrunc, got %+v", res1.Cursor)
	}
	if !tTrunc.Truncated || !tVert.Truncated {
		t.Fatalf("expected tTrunc and tVert Truncated=true, got %v %v", tTrunc.Truncated, tVert.Truncated)
	}

	// Second paint hits root layer cache (if no images) or tests ExternalDirty & resize
	canvas.CanvasDraw = nil
	root.MarkDirty()
	ComputeLayout(root, 30, 12)
	Paint(root, []*Node{portal}, buf, style.RGB(10, 10, 15), nil)
	resHit := Paint(root, []*Node{portal}, buf, style.RGB(10, 10, 15), nil)
	if resHit.LayerHits != 1 {
		t.Fatalf("expected root LayerHits=1 on clean frame, got %d", resHit.LayerHits)
	}

	// ExternalDirty forces root recomposite; resize forces layerBuf.Resize
	buf.ExternalDirty = true
	Paint(root, []*Node{portal}, buf, style.RGB(10, 10, 15), nil)
	buf.Resize(34, 14)
	ComputeLayout(root, 34, 14)
	Paint(root, []*Node{portal}, buf, style.RGB(10, 10, 15), nil)
	Paint(nil, nil, buf, style.RGB(0, 0, 0), nil)

	// Overflow tooltip & appendEllipsis edge cases
	if appendEllipsis("abc", 0) != "" || appendEllipsis("abc", 1) != "…" || appendEllipsis("ab", 4) != "ab…" {
		t.Fatal("appendEllipsis edge cases failed")
	}
	PaintOverflowTooltip(nil, term.Rect{}, "hi", nil)
	PaintOverflowTooltip(buf, term.Rect{X: 2, Y: 1, W: 8, H: 1}, "   ", nil)
	// Near bottom-right edge with multi-line text -> flips above anchor & clamps X
	PaintOverflowTooltip(buf, term.Rect{X: 30, Y: 12, W: 6, H: 1}, strings.Repeat("word ", 40), nil)
	// Tiny buffer clips height -> exercises len(lines) > maxInnerH truncation
	tiny := term.NewBuffer(14, 5)
	PaintOverflowTooltip(tiny, term.Rect{X: 0, Y: 0, W: 4, H: 1}, "line1\nline2\nline3\nline4\nline5", nil)
	if !strings.Contains(tiny.PlainText(), "Full Tex") || !strings.Contains(tiny.PlainText(), "line1…") {
		t.Fatalf("expected OverflowTooltip title/ellipsis in buffer:\n%s", tiny.PlainText())
	}
}

func TestHitTestPointerNoneAndDispatchMouseEvent(t *testing.T) {
	root := NewNode(KindBox, "root")
	root.Style = style.Style{Width: style.Cells(40), Height: style.Cells(20), Overflow: style.OverflowHidden}

	ghost := NewNode(KindBox, "ghost")
	ghost.Style = style.Style{Width: style.Cells(20), Height: style.Cells(10), PointerEvents: style.PointerNone}
	child := NewNode(KindBox, "child")
	child.Style = style.Style{Width: style.Cells(5), Height: style.Cells(3), ZIndex: 2}
	ghost.AppendChild(child)
	root.AppendChild(ghost)

	var trace []string
	child.Handlers.OnClick = func(ev *SyntheticMouseEvent) {
		trace = append(trace, "child")
		if ev.LocalX != 2 || ev.LocalY != 1 || ev.Target != child || ev.CurrentTarget != child {
			t.Fatalf("unexpected SyntheticMouseEvent on child: %+v", ev)
		}
	}
	ghost.Handlers.OnClick = func(ev *SyntheticMouseEvent) {
		trace = append(trace, "ghost")
		ev.StopPropagation()
	}
	root.Handlers.OnClick = func(ev *SyntheticMouseEvent) {
		trace = append(trace, "root")
	}

	ComputeLayout(root, 40, 20)
	if hit := HitTest(root, nil, 10, 5); hit != root {
		t.Fatalf("PointerNone ghost should pass through to root, got %v", hit)
	}
	target := HitTest(root, nil, 2, 1)
	if target != child {
		t.Fatalf("expected child hit inside PointerNone ghost, got %v", target)
	}

	ev := &SyntheticMouseEvent{
		MouseEvent: term.MouseEvent{X: 2, Y: 1, Button: term.MouseLeft, Action: term.MousePress},
		Target:     target,
	}
	DispatchMouseEvent(target, ev, func(h EventHandlers) func(*SyntheticMouseEvent) { return h.OnClick })
	if strings.Join(trace, ",") != "child,ghost" {
		t.Fatalf("unexpected bubble trace (StopPropagation should halt before root): %v", trace)
	}
}

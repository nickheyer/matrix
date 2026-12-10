package layout

import (
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// testWalk visits n and its descendants.
func testWalk(n *Node, fn func(*Node)) {
	fn(n)
	for _, c := range n.Children {
		testWalk(c, fn)
	}
}

// Incremental layout must match a from-scratch layout after every pass (a transient staleness can
// be masked by a later mutation), under the mutations the reconciler and engine make: sticky
// offsets changing with scroll, position/sticky toggles, viewport changes without touching the
// root, scroll changes on sticky scrollports, layout-only invalidation, insert-before reorders and
// moves into other scroll containers. It also checks the OnLayout contract: after each pass every
// attached callback's last report equals its node's current Rect.
func TestIncrementalLayoutMatchesFromScratchSteps(t *testing.T) {
	t.Parallel() // randomized oracle over its own trees: runs alongside the others
	for seed := int64(0); seed < 3000; seed++ {
		r := rand.New(rand.NewSource(seed))
		var all []*Node
		W, H := 10+r.Intn(60), 5+r.Intn(30)
		root := testBox(testRandStyle(r))
		root.Style.Position = style.PositionRelative
		autoRoot := r.Intn(2) == 0
		if autoRoot {
			root.Style.Width, root.Style.Height = style.Auto(), style.Auto()
		} else {
			root.Style.Width, root.Style.Height = style.Cells(W), style.Cells(H)
		}
		for range 1 + r.Intn(4) {
			root.AppendChild(testRandTree(r, 3, &all))
		}
		reported := map[*Node]term.Rect{}
		attach := func(n *Node) {
			n.OnLayout = func(rc term.Rect) { reported[n] = rc }
			n.MarkDirty() // the reconciler re-commits a node whose OnLayout is newly attached
		}
		testWalk(root, attach)
		ComputeLayout(root, W, H)
		for step := range 1 + r.Intn(6) {
			n := all[r.Intn(len(all))]
			what := r.Intn(13)
			switch what {
			case 0: // terminal resize the way runtime/engine.go does it
				W, H = 10+r.Intn(60), 5+r.Intn(30)
				if !autoRoot {
					root.Style.Width, root.Style.Height = style.Cells(W), style.Cells(H)
				}
				root.MarkDirty()
			case 1: // viewport change with nothing marked dirty
				if r.Intn(2) == 0 {
					H = 5 + r.Intn(30)
				} else {
					W = 10 + r.Intn(60)
				}
				if !autoRoot {
					root.Style.Width, root.Style.Height = style.Cells(W), style.Cells(H)
				}
			case 2:
				n.Style = testRandStyle(r)
				n.MarkDirty()
			case 3:
				if n.Kind == KindText {
					n.Text = testWords[r.Intn(len(testWords))]
				}
				n.MarkDirty()
			case 4: // scroll a scroll container (sticky descendants re-clamp)
				for p := n; p != nil; p = p.Parent {
					if p.Style.Overflow == style.OverflowScroll {
						p.ScrollY, p.ScrollX = r.Intn(10), r.Intn(3)
						p.MarkDirty()
						break
					}
				}
			case 5:
				n.ScrollY = r.Intn(8)
				n.MarkDirty()
			case 6: // toggle sticky
				if n.Style.Position == style.PositionSticky {
					n.Style.Position = style.PositionRelative
				} else {
					n.Style.Position = style.PositionSticky
					n.Style.Top = style.IntPtr(r.Intn(2))
					if r.Intn(2) == 0 {
						n.Style.Bottom = style.IntPtr(0)
					}
				}
				n.MarkDirty()
			case 7: // layout-only invalidation (a Layer that only moved)
				n.Style.Margin.Left = r.Intn(3)
				n.MarkLayoutOnlyDirty()
			case 8:
				if n.Kind == KindBox {
					c := testText("new text here", testRandStyle(r))
					c.Style.Position = style.PositionRelative
					if len(n.Children) > 0 && r.Intn(2) == 0 {
						n.InsertBefore(c, n.Children[r.Intn(len(n.Children))])
					} else {
						n.AppendChild(c)
					}
					attach(c)
					all = append(all, c)
				}
			case 9:
				if n.Parent != nil && n.Parent != root {
					n.Parent.RemoveChild(n)
				}
			case 10: // move (possibly into another scroll container / reorder within its parent)
				dst := all[r.Intn(len(all))]
				ok := dst.Kind == KindBox && n.Parent != nil
				for p := dst; p != nil && ok; p = p.Parent {
					ok = p != n
				}
				if ok {
					if len(dst.Children) > 0 && r.Intn(2) == 0 {
						anchor := dst.Children[r.Intn(len(dst.Children))]
						if anchor != n {
							dst.InsertBefore(n, anchor)
						}
					} else {
						dst.AppendChild(n)
					}
				}
			case 11:
				n.Style.Overflow = style.Overflow(r.Intn(3))
				n.MarkDirty()
			case 12: // a child's intrinsic size changes, its parent's constraints do not
				if n.Kind == KindText {
					n.Text += " more words appended"
					n.MarkDirty()
				}
			}
			ComputeLayout(root, W, H)

			fresh := testClone(root)
			ComputeLayout(fresh, W, H)
			if d := testGeomDiff(root, fresh, "root"); d != "" {
				t.Fatalf("seed %d step %d (mutation %d): stale incremental layout: %s", seed, step, what, d)
			}
			var bad string
			testWalk(root, func(m *Node) {
				if got, ok := reported[m]; bad == "" && (!ok || got != m.Rect) {
					bad = fmt.Sprintf("%s: OnLayout last reported %+v (reported=%v), node is at %+v", m.Tag, got, ok, m.Rect)
				}
			})
			if bad != "" {
				t.Fatalf("seed %d step %d (mutation %d): %s", seed, step, what, bad)
			}
		}
	}
}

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

var testWords = []string{"hello", "world wide web", "a b c d e f g", "longwordwithoutspaces", "x", "line1\nline2", ""}

func testRandTree(r *rand.Rand, depth int, all *[]*Node) *Node {
	if depth == 0 || r.Intn(4) == 0 {
		n := testText(testWords[r.Intn(len(testWords))], testRandStyle(r))
		*all = append(*all, n)
		return n
	}
	n := testBox(testRandStyle(r))
	if n.Style.Overflow == style.OverflowScroll {
		n.ScrollY = r.Intn(4)
	}
	*all = append(*all, n)
	for range r.Intn(4) {
		n.AppendChild(testRandTree(r, depth-1, all))
	}
	return n
}

func BenchmarkCompositedFloatingWindowDrag(b *testing.B) {
	root := NewNode(KindBox, "Root")
	root.Style = style.Style{Width: style.Cells(160), Height: style.Cells(48), BG: style.RGB(16, 18, 26)}
	for i := 0; i < 40; i++ {
		row := NewNode(KindText, "Row")
		row.Text = strings.Repeat("telemetry-cell-data ", 6)
		row.Style = style.Style{Height: style.Cells(1), FG: style.RGB(180, 190, 210)}
		root.AppendChild(row)
	}

	portal := NewNode(KindBox, "Portal")
	portal.Style = style.Style{ZIndex: 500, PointerEvents: style.PointerNone}
	win := NewNode(KindBox, "Win")
	win.Style = style.Style{
		Position: style.PositionAbsolute,
		Left:     style.IntPtr(10),
		Top:      style.IntPtr(5),
		Width:    style.Cells(50),
		Height:   style.Cells(16),
		BG:       style.RGB(28, 32, 46),
		Border:   style.BorderRounded,
		Shadow:   true,
		Layer:    true,
	}
	for i := 0; i < 12; i++ {
		t := NewNode(KindText, "Line")
		t.Text = "Floating window row content"
		t.Style = style.Style{Height: style.Cells(1)}
		win.AppendChild(t)
	}
	portal.AppendChild(win)

	buf := term.NewBuffer(160, 48)
	ComputeLayout(root, 160, 48)
	ComputePortalLayout(portal, 160, 48)
	Paint(root, []*Node{portal}, buf, style.RGB(16, 18, 26), nil)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x := 10 + (i % 80)
		win.Style.Left = style.IntPtr(x)
		win.MarkLayoutOnlyDirty()
		ComputePortalLayout(portal, 160, 48)
		Paint(root, []*Node{portal}, buf, style.RGB(16, 18, 26), nil)
	}
}

func buildDeepLayoutTree(depth, breadth int) *Node {
	n := NewNode(KindBox, "box")
	if depth%2 == 0 {
		n.Style = style.Style{FlexDirection: style.Row, FlexGrow: 1}
	} else {
		n.Style = style.Style{FlexDirection: style.Column, FlexGrow: 1}
	}
	if depth == 0 {
		t := NewNode(KindText, "text")
		t.Text = "leaf node"
		n.AppendChild(t)
		return n
	}
	for i := 0; i < breadth; i++ {
		n.AppendChild(buildDeepLayoutTree(depth-1, breadth))
	}
	return n
}

func BenchmarkLayoutDeepTreeFull(b *testing.B) {
	root := buildDeepLayoutTree(4, 3) // ~121 containers + 81 leaves
	b.ReportAllocs()

	for i := 0; b.Loop(); i++ {
		root.MarkDirty()
		// Force full recompute by alternating width slightly
		ComputeLayout(root, 160+(i%2), 60)
	}
}

func BenchmarkLayoutDeepTreeCached(b *testing.B) {
	root := buildDeepLayoutTree(4, 3)
	ComputeLayout(root, 160, 60)
	leaf := root.Children[0].Children[0].Children[0].Children[0]
	b.ReportAllocs()

	for b.Loop() {
		leaf.MarkDirty()
		ComputeLayout(root, 160, 60)
	}
}

func testPerfSubtree(depth int) *Node {
	if depth == 0 {
		return testText("leaf text that is long enough to wrap", style.Style{})
	}
	n := testBox(style.Style{})
	for range 3 {
		n.AppendChild(testPerfSubtree(depth - 1))
	}
	return n
}

// testPerfTree is a toolbar-style row of four 121-node column panels (486 nodes in total).
func testPerfTree(align style.AlignItems) (*Node, *Node) {
	root := testBox(style.Style{Width: style.Cells(160), Height: style.Cells(50)})
	row := testBox(style.Style{FlexDirection: style.Row, AlignItems: align})
	root.AppendChild(row)
	for range 4 {
		row.AppendChild(testPerfSubtree(4))
	}
	leaf := row.Children[0]
	for len(leaf.Children) > 0 {
		leaf = leaf.Children[0]
	}
	return root, leaf
}

// Editing one leaf (same width, so no geometry changes) must cost work proportional to the dirty
// path, not to the size of the panels: with a single-entry intrinsic cache, the keys used by a
// parent's measurement and by its layout evicted each other every frame, so every clean node under
// the edited panel was re-measured on every frame.
func benchmarkLeafEdit(b *testing.B, align style.AlignItems) {
	root, leaf := testPerfTree(align)
	texts := [2]string{"leaf text that is long enough to wrap", "LEAF TEXT THAT IS LONG ENOUGH TO WRAP"}
	ComputeLayout(root, 160, 50)
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		i++
		leaf.Text = texts[i&1]
		leaf.MarkDirty()
		ComputeLayout(root, 160, 50)
	}
}

func BenchmarkLeafEditStretchRow(b *testing.B) { benchmarkLeafEdit(b, style.AlignStretch) }

func BenchmarkLeafEditStartRow(b *testing.B) { benchmarkLeafEdit(b, style.AlignStart) }

func tags(nodes []*Node) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.Tag
	}
	return out
}

// SetChildren skips nil entries instead of dereferencing them, and a list that differs from
// the current one only by holes is no change.
func TestSetChildrenSkipsNilEntries(t *testing.T) {
	parent := NewNode(KindBox, "parent")
	parent.Style = style.Style{Width: style.Cells(10), Height: style.Cells(4)}
	a, b := NewNode(KindText, "a"), NewNode(KindText, "b")
	a.Text, b.Text = "a", "b"

	if !parent.SetChildren([]*Node{nil, a, nil, b, nil}) {
		t.Fatalf("SetChildren reported no change for a new list")
	}
	if got := tags(parent.Children); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("children: %v, want [a b]", got)
	}
	if a.Parent != parent || b.Parent != parent {
		t.Fatalf("children were not adopted")
	}
	if parent.SetChildren([]*Node{a, nil, b}) {
		t.Fatalf("the same children with a hole between them counted as a change")
	}
	if !parent.SetChildren([]*Node{nil}) || len(parent.Children) != 0 || a.Parent != nil {
		t.Fatalf("a list of nothing but holes did not empty the node")
	}

	// The tree lays out and paints.
	parent.SetChildren([]*Node{nil, b, a})
	ComputeLayout(parent, 10, 4)
	buf := term.NewBuffer(10, 4)
	Paint(parent, nil, buf, style.Default, nil)
	if buf.At(0, 0).Rune != 'b' || buf.At(0, 1).Rune != 'a' {
		t.Fatalf("painted:\n%s", buf.PlainText())
	}
}

// A floating overlay canvas normally cuts every native image beneath its whole rect. With a
// CanvasOcclude callback only the cells it reports are cut, so a translucent shadow margin can
// blend over the image underneath.
func TestOverlayCanvasOcclusionCallback(t *testing.T) {
	const (
		whole = iota
		interior
		nothing
	)
	build := func(mode int) (*term.Buffer, int) {
		root := NewNode(KindBox, "root")
		root.Style = style.Style{Width: style.Cells(20), Height: style.Cells(8)}
		under := NewNode(KindCanvas, "under")
		under.Style = style.Style{Width: style.Cells(20), Height: style.Cells(8)}
		under.CanvasDraw = func(buf *term.Buffer, r term.Rect) {
			pb := term.NewPixelBuffer(r.W*2, r.H*2)
			pb.Clear(style.RGB(0, 200, 100))
			buf.DrawImageWithID(11, r, pb, term.GraphicsKitty)
		}
		root.AppendChild(under)

		// The portal root spans the viewport; the floating canvas is its absolute child.
		portal := NewNode(KindBox, "portal")
		overlay := NewNode(KindCanvas, "overlay")
		portal.AppendChild(overlay)
		overlay.Style = style.Style{
			Position: style.PositionAbsolute,
			Left:     style.IntPtr(4),
			Top:      style.IntPtr(2),
			Width:    style.Cells(10),
			Height:   style.Cells(4),
		}
		overlay.CanvasDraw = func(buf *term.Buffer, r term.Rect) {}
		asked := 0
		switch mode {
		case interior:
			// Only the interior is opaque; the 1-cell margin is translucent.
			overlay.CanvasOcclude = func(_ *term.Buffer, r term.Rect) term.Rect {
				asked++
				return term.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}
			}
		case nothing:
			overlay.CanvasOcclude = func(_ *term.Buffer, r term.Rect) term.Rect {
				asked++
				return term.Rect{}
			}
		}

		buf := term.NewBuffer(20, 8)
		buf.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 2, CellHeightPx: 2}
		ComputeLayout(root, 20, 8)
		ComputePortalLayout(portal, 20, 8)
		Paint(root, []*Node{portal}, buf, style.RGB(10, 10, 15), nil)
		return buf, asked
	}

	covered := func(buf *term.Buffer, x, y int) bool {
		for _, img := range buf.Images {
			if img.Rect.Contains(x, y) {
				return true
			}
		}
		return false
	}

	auto, _ := build(whole)
	// Default: the image is cut away under the whole overlay rect, margin included.
	if covered(auto, 4, 2) || covered(auto, 8, 3) {
		t.Fatalf("a plain canvas must cut the underlying image under its whole rect: %+v", auto.Images)
	}
	if !covered(auto, 0, 0) || !covered(auto, 19, 7) {
		t.Fatalf("the image must survive outside the overlay: %+v", auto.Images)
	}

	inner, calls := build(interior)
	if calls != 1 {
		t.Fatalf("CanvasOcclude ran %d times, want 1", calls)
	}
	// The 1-cell margin keeps the live image, only the reported interior is cut.
	if !covered(inner, 4, 2) || !covered(inner, 13, 5) {
		t.Fatalf("the image must stay live under the overlay margin: %+v", inner.Images)
	}
	if covered(inner, 8, 3) {
		t.Fatalf("the reported interior must be cut: %+v", inner.Images)
	}

	none, _ := build(nothing)
	if len(none.Images) != 1 || none.Images[0].Rect != (term.Rect{X: 0, Y: 0, W: 20, H: 8}) {
		t.Fatalf("an empty occlusion rect must leave the underlying image whole: %+v", none.Images)
	}
}

// Gradient text is text like any other: it keeps its hyperlink and its underline color.
func TestGradientTextKeepsLinkAndUnderlineColor(t *testing.T) {
	ul := style.RGB(9, 8, 7)
	n := testText("link", style.Style{
		GradientFrom: style.RGB(255, 0, 0), GradientTo: style.RGB(0, 0, 255),
		Attrs: style.AttrUnderline, UnderlineColor: ul, LinkURL: "https://example.com",
	})
	root := testBox(style.Style{Width: style.Cells(10), Height: style.Cells(2)})
	root.AppendChild(n)
	ComputeLayout(root, 10, 2)
	buf := term.NewBuffer(10, 2)
	Paint(root, nil, buf, style.Default, nil)

	for x, want := range "link" {
		c := buf.At(x, 0)
		if c.Rune != want {
			t.Fatalf("cell %d: %q, want %q", x, c.Rune, want)
		}
		if got := buf.LinkURL(c.LinkID); got != "https://example.com" {
			t.Fatalf("cell %d of gradient text links to %q", x, got)
		}
		if c.UnderlineColor != ul {
			t.Fatalf("cell %d of gradient text has underline color %v, want %v", x, c.UnderlineColor, ul)
		}
	}
	if first, last := buf.At(0, 0).FG, buf.At(3, 0).FG; first == last {
		t.Fatalf("the text is not painted as a gradient (%v .. %v)", first, last)
	}
}

// Nested overflowing rows ask each node for a number of distinct widths that doubles with every
// row above it. Measurements evicted from a node's fixed-size cache within one pass must not be
// recomputed (recursively), or a single layout is exponential in nesting depth (here, a 100-level
// row/column tree takes about 2ms; exponential, depth 52 alone took 2.5s and x5 per 8 levels).
func TestPerfNestedRowColumnLayoutNotExponential(t *testing.T) {
	root, _ := testPerfNested(100, 120, false, style.AlignStretch)
	perfWithin(t, 5*time.Second, "depth-100 nested row/column layout", func() {
		ComputeLayout(root, 120, 60)
	})
}

// The same tree in a narrow viewport, where every row is wider than the space it is given
// (a few milliseconds).
func TestPerfNestedRowColumnNarrowViewport(t *testing.T) {
	root, _ := testPerfNested(200, 40, false, style.AlignStretch)
	perfWithin(t, 2*time.Second, "depth-200 nested row/column layout 40 cells wide", func() {
		ComputeLayout(root, 40, 60)
	})
}

// A flex container takes its item list from a pool sized to its children instead of growing it
// by append from a small stack buffer, which reallocated it a dozen times per pass in a list of
// thousands of rows (1.64 MB per scroll step of a 3000-row list instead of 0.39 MB).
func TestPerfLargeFlexContainerBytesPerFrame(t *testing.T) {
	const rows = 3000
	root := NewNode(KindBox, "root")
	root.Style = style.Style{Width: style.Cells(100), Height: style.Cells(40)}
	list := NewNode(KindBox, "list")
	list.Style = style.Style{FlexGrow: 1, Overflow: style.OverflowScroll}
	root.AppendChild(list)
	for range rows {
		row := NewNode(KindText, "row")
		row.Text = "row"
		list.AppendChild(row)
	}
	ComputeLayout(root, 100, 40)

	best := uint64(1 << 62)
	var ms runtime.MemStats
	for i := range 5 {
		list.ScrollY = i + 1
		list.MarkDirty()
		runtime.ReadMemStats(&ms)
		before := ms.TotalAlloc
		ComputeLayout(root, 100, 40)
		runtime.ReadMemStats(&ms)
		best = min(best, ms.TotalAlloc-before)
	}
	limit := uint64(3 * rows * unsafe.Sizeof(flexItem{}) / 2)
	if best > limit {
		t.Fatalf("scrolling a %d-row list allocated %d bytes per pass; want <= %d (one flex item array)", rows, best, limit)
	}
}

const testPerfLeafA = "leaf text that is long enough to wrap"

const testPerfLeafB = "LEAF TEXT THAT IS LONG ENOUGH TO WRAP"

// testPerfEdit alternates the leaf's text and invalidates it, as a re-render does.
func testPerfEdit(leaf *Node, i int) {
	if i&1 == 0 {
		leaf.Text = testPerfLeafA
	} else {
		leaf.Text = testPerfLeafB
	}
	leaf.MarkDirty()
}

// testPerfNested nests depth auto-sized boxes, each holding a label next to the next level:
// alternating row/column (a property inspector) or rows only (every row overflows its parent).
func testPerfNested(depth, w int, rowsOnly bool, align style.AlignItems) (*Node, *Node) {
	root := testBox(style.Style{Width: style.Cells(w), Height: style.Cells(60)})
	cur := root
	for d := range depth {
		b := testBox(style.Style{AlignItems: align})
		if rowsOnly || d%2 == 0 {
			b.Style.FlexDirection = style.Row
		}
		b.AppendChild(testText(testPerfLeafA, style.Style{}))
		cur.AppendChild(b)
		cur = b
	}
	leaf := testText(testPerfLeafA, style.Style{})
	cur.AppendChild(leaf)
	return root, leaf
}

// testPerfWrap is a wrapping row of n short tags.
func testPerfWrap(n int) (*Node, *Node) {
	root := testBox(style.Style{Width: style.Cells(120), Height: style.Cells(60)})
	w := testBox(style.Style{FlexDirection: style.Row, FlexWrap: style.Wrap, Gap: 1})
	root.AppendChild(w)
	var leaf *Node
	for i := range n {
		t := testText(fmt.Sprintf("item-%d", i), style.Style{})
		w.AppendChild(t)
		if i == n/2 {
			leaf = t
		}
	}
	return root, leaf
}

type testPerfScenario struct {
	name  string
	w, h  int
	build func() (*Node, *Node)
}

func testPerfScenarios() []testPerfScenario {
	return []testPerfScenario{
		{"alternating-20-stretch", 120, 60, func() (*Node, *Node) { return testPerfNested(20, 120, false, style.AlignStretch) }},
		{"alternating-20-start", 120, 60, func() (*Node, *Node) { return testPerfNested(20, 120, false, style.AlignStart) }},
		{"wrap-300", 120, 60, func() (*Node, *Node) { return testPerfWrap(300) }},
		{"rows-400", 120, 60, func() (*Node, *Node) { return testPerfNested(400, 120, true, style.AlignStretch) }},
	}
}

// testPerfChainMeasurements returns how many intrinsic measurements the nodes on the path from
// root to leaf (the ones a leaf edit invalidates) hold, i.e. computed in the last pass, and the
// measurements held by all other nodes.
func testPerfChainMeasurements(root, leaf *Node) (chain, others int) {
	onChain := map[*Node]bool{}
	for n := leaf; n != nil; n = n.Parent {
		onChain[n] = true
	}
	testWalk(root, func(n *Node) {
		k := 0
		if n.intrinsicValid {
			k = int(n.measureN) + len(n.measureSpill)
		}
		if onChain[n] {
			chain += k
		} else {
			others += k
		}
	})
	return chain, others
}

// After a leaf edit only the edited leaf's ancestors are invalid; each must be measured under a
// handful of constraints, not under every width some chain of ancestors offers it (which asked
// the nodes of a 20-level row/column inspector for up to 108 widths each, re-ran the flex
// algorithm for every item of a 300-tag wrapping row on each pass, and cascaded through 400
// nested rows: 11.8k measurements, 24 ms per edit). Deterministic bounds: measurements computed
// in the edit pass, cached measurements of untouched nodes (unchanged by the pass), nodes visited
// and allocations per edit.
func TestPerfLeafEditMeasuresEachAncestorAFewTimes(t *testing.T) {
	limits := map[string]struct {
		visited      int // the edited leaf's path, plus the siblings its new width reflows
		perChainNode float64
		allocs       float64
	}{
		"alternating-20-stretch": {22, 3, 40},
		"alternating-20-start":   {22, 2, 0},
		"wrap-300":               {152, 1, 4},
		"rows-400":               {402, 6, 600},
	}
	for _, sc := range testPerfScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			lim := limits[sc.name]
			root, leaf := sc.build()
			ComputeLayout(root, sc.w, sc.h)
			_, othersBefore := testPerfChainMeasurements(root, leaf)
			testPerfEdit(leaf, 1)
			st := ComputeLayout(root, sc.w, sc.h)
			chain, others := testPerfChainMeasurements(root, leaf)
			depth := 0
			for n := leaf; n != nil; n = n.Parent {
				depth++
			}
			if st.NodesVisited != lim.visited {
				t.Errorf("visited %d nodes for one leaf edit, want %d", st.NodesVisited, lim.visited)
			}
			if limit := int(lim.perChainNode * float64(depth)); chain > limit {
				t.Errorf("one leaf edit computed %d measurements on its %d-node path; want <= %d", chain, depth, limit)
			}
			if others != othersBefore {
				t.Errorf("untouched nodes went from %d to %d cached measurements in a leaf-edit pass", othersBefore, others)
			}
			i := 0
			if allocs := testing.AllocsPerRun(10, func() {
				i++
				testPerfEdit(leaf, i)
				ComputeLayout(root, sc.w, sc.h)
			}); allocs > lim.allocs {
				t.Errorf("%.0f allocations per leaf edit; want <= %.0f", allocs, lim.allocs)
			}
		})
	}
}

func benchmarkPerfLeafEdit(b *testing.B, sc testPerfScenario) {
	root, leaf := sc.build()
	ComputeLayout(root, sc.w, sc.h)
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		i++
		testPerfEdit(leaf, i)
		ComputeLayout(root, sc.w, sc.h)
	}
}

func BenchmarkPerfLeafEdit(b *testing.B) {
	for _, sc := range testPerfScenarios() {
		b.Run(sc.name, func(b *testing.B) { benchmarkPerfLeafEdit(b, sc) })
	}
}

// A first layout of 400 nested rows lays every label out at its own share of the shrunk rows.
func BenchmarkPerfNestedRows400Fresh(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		root, _ := testPerfNested(400, 120, true, style.AlignStretch)
		b.StartTimer()
		ComputeLayout(root, 120, 60)
	}
}

// A tab in a Text node advances to the next tab stop. It must not silently vanish, which glues
// the columns of anything tab-separated together ("name:\tvalue" shown as "name:value"), and
// the box has to be measured as wide as the expanded text is drawn.
func TestTextTabsExpandToTabStops(t *testing.T) {
	root := NewNode(KindBox, "root")
	root.Style.FlexDirection = style.Column
	root.Style.AlignItems = style.AlignStart
	a := NewNode(KindText, "a")
	a.Text = "a\tb|"
	b := NewNode(KindText, "b")
	b.Text = "name:\tvalue|"
	c := NewNode(KindText, "c")
	c.Text = "x\ty\nlonger\tz|"
	root.AppendChild(a)
	root.AppendChild(b)
	root.AppendChild(c)

	ComputeLayout(root, 30, 6)
	buf := term.NewBuffer(30, 6)
	Paint(root, nil, buf, style.Default, nil)
	lines := strings.Split(buf.PlainText(), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	want := []string{"a   b|", "name:   value|", "x   y", "longer  z|"}
	for i, w := range want {
		if lines[i] != w {
			t.Fatalf("line %d = %q, want %q (all: %q)", i, lines[i], w, lines[:4])
		}
	}
	if a.Rect.W != len("a   b|") || b.Rect.W != len("name:   value|") || c.Rect.W != len("longer  z|") {
		t.Fatalf("measured widths %d/%d/%d do not match the expanded text", a.Rect.W, b.Rect.W, c.Rect.W)
	}
	if a.DisplayText() != "a   b|" || a.Text != "a\tb|" {
		t.Fatalf("DisplayText = %q, Text = %q", a.DisplayText(), a.Text)
	}
}

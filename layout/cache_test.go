package layout

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// testClone deep-copies the layout and paint inputs of a tree into brand-new (dirty, uncached)
// nodes.
func testClone(n *Node) *Node {
	c := NewNode(n.Kind, n.Tag)
	c.Style = n.Style
	c.Text = n.Text
	c.ScrollX = n.ScrollX
	c.ScrollY = n.ScrollY
	c.CanvasDraw = n.CanvasDraw
	c.Cursor = n.Cursor
	for _, ch := range n.Children {
		c.AppendChild(testClone(ch))
	}
	return c
}

// testGeomDiff reports the first node whose computed geometry differs between two trees of
// identical shape, or "" when every node matches.
func testGeomDiff(a, b *Node, path string) string {
	if a.Rect != b.Rect || a.ContentRect != b.ContentRect || a.ClipRect != b.ClipRect ||
		a.ContentW != b.ContentW || a.ContentH != b.ContentH {
		return fmt.Sprintf("%s(%s): incremental Rect=%+v Content=%+v Clip=%+v CW=%d CH=%d; from scratch Rect=%+v Content=%+v Clip=%+v CW=%d CH=%d",
			path, a.Tag, a.Rect, a.ContentRect, a.ClipRect, a.ContentW, a.ContentH,
			b.Rect, b.ContentRect, b.ClipRect, b.ContentW, b.ContentH)
	}
	if len(a.Children) != len(b.Children) {
		return fmt.Sprintf("%s: child count differs", path)
	}
	for i := range a.Children {
		if d := testGeomDiff(a.Children[i], b.Children[i], fmt.Sprintf("%s/%d", path, i)); d != "" {
			return d
		}
	}
	return ""
}

// testRequireFresh lays out a from-scratch copy of root at (w, h) and fails if the cached tree differs.
func testRequireFresh(t *testing.T, root *Node, w, h int) {
	t.Helper()
	fresh := testClone(root)
	ComputeLayout(fresh, w, h)
	if d := testGeomDiff(root, fresh, "root"); d != "" {
		t.Fatalf("stale incremental layout: %s", d)
	}
}

// A vertical-only terminal resize re-lays out the root (the engine marks only the container dirty),
// but descendants kept intrinsic measurements cached under the old available height: an auto-height
// box whose child is Height: Pct(50) stayed at its old height forever.
func TestIntrinsicCacheKeyedOnAvailableHeight(t *testing.T) {
	root := NewNode(KindBox, "root")
	root.Style = style.Style{Width: style.Cells(40), Height: style.Cells(20)}
	auto := NewNode(KindBox, "auto")
	pct := NewNode(KindBox, "pct")
	pct.Style = style.Style{Height: style.Pct(50)}
	auto.AppendChild(pct)
	root.AppendChild(auto)
	ComputeLayout(root, 40, 20)

	// Exactly what runtime/engine.go does on a resize event.
	root.Style.Height = style.Cells(40)
	root.MarkDirty()
	ComputeLayout(root, 40, 40)
	testRequireFresh(t, root, 40, 40)
}

// Same staleness through a text node whose height is a percentage.
func TestIntrinsicCacheTextPercentHeight(t *testing.T) {
	root := NewNode(KindBox, "root")
	root.Style = style.Style{Width: style.Cells(30), Height: style.Cells(10)}
	wrap := NewNode(KindBox, "wrap")
	txt := NewNode(KindText, "txt")
	txt.Text = "hello"
	txt.Style = style.Style{Height: style.Pct(50)}
	wrap.AppendChild(txt)
	root.AppendChild(wrap)
	ComputeLayout(root, 30, 10)

	root.Style.Height = style.Cells(30)
	root.MarkDirty()
	ComputeLayout(root, 30, 30)
	testRequireFresh(t, root, 30, 30)
}

// When a scrolled-to-stick header is re-laid out (any prop change on it or on one of its children),
// children served from the layout cache kept their already-shifted Rects and were shifted again.
func TestStickyRelayoutDoesNotDoubleShiftCachedChildren(t *testing.T) {
	sc := NewNode(KindBox, "scroll")
	sc.Style = style.Style{Width: style.Cells(20), Height: style.Cells(5), Overflow: style.OverflowScroll}
	sc.ScrollY = 3
	for range 2 {
		row := NewNode(KindText, "row")
		row.Text = "row"
		sc.AppendChild(row)
	}
	hdr := NewNode(KindBox, "hdr")
	hdr.Style = style.Style{Position: style.PositionSticky, Top: style.IntPtr(0), FlexDirection: style.Row, Height: style.Cells(1)}
	sortCol := NewNode(KindText, "sortCol")
	sortCol.Text = "Name ▲"
	otherCol := NewNode(KindText, "otherCol")
	otherCol.Text = " Size"
	hdr.AppendChild(sortCol)
	hdr.AppendChild(otherCol)
	sc.AppendChild(hdr)
	for range 10 {
		row := NewNode(KindText, "row")
		row.Text = "row"
		sc.AppendChild(row)
	}
	ComputeLayout(sc, 20, 5)
	if hdr.Rect.Y != 0 || otherCol.Rect.Y != 0 {
		t.Fatalf("precondition: header must stick to y=0, got hdr=%+v other=%+v", hdr.Rect, otherCol.Rect)
	}

	// Toggle the sort indicator: only sortCol (and its ancestors) are dirty.
	sortCol.Text = "Name ▼"
	sortCol.MarkDirty()
	ComputeLayout(sc, 20, 5)
	if otherCol.Rect.Y != hdr.Rect.Y {
		t.Fatalf("cached sibling cell drifted out of its sticky header: hdr=%+v other=%+v", hdr.Rect, otherCol.Rect)
	}
	testRequireFresh(t, sc, 20, 5)

	// A style-only change on the header itself (e.g. hover background) must not move anything either.
	hdr.Style.BG = style.RGB(1, 2, 3)
	hdr.MarkDirty()
	ComputeLayout(sc, 20, 5)
	testRequireFresh(t, sc, 20, 5)
}

// A container that stops being a scroll container (Overflow Scroll -> Visible) no longer clamps its
// sticky descendants, but a sticky child served from the layout cache kept the offset it last got.
func TestStickyReleasedWhenScrollportBecomesVisible(t *testing.T) {
	port := NewNode(KindBox, "port")
	port.Style = style.Style{Width: style.Cells(20), Height: style.Cells(6), Overflow: style.OverflowScroll}
	sticky := NewNode(KindText, "sticky")
	sticky.Text = "pinned"
	sticky.Style = style.Style{Position: style.PositionSticky, Top: style.IntPtr(2)}
	port.AppendChild(sticky)
	for range 8 {
		row := NewNode(KindText, "row")
		row.Text = "row"
		port.AppendChild(row)
	}
	ComputeLayout(port, 20, 6)
	if sticky.Rect.Y != 2 {
		t.Fatalf("precondition: sticky Top:2 must be pushed to y=2 inside the scrollport, got %+v", sticky.Rect)
	}

	port.Style.Overflow = style.OverflowVisible
	port.MarkDirty()
	ComputeLayout(port, 20, 6)
	testRequireFresh(t, port, 20, 6)
}

// OnLayout of a sticky header's descendants reported the unshifted flow rect: anything anchored
// to it through UseMeasure (a dropdown under a sticky toolbar button) was misplaced.
func TestStickyDescendantOnLayoutReportsFinalRect(t *testing.T) {
	port := NewNode(KindBox, "port")
	port.Style = style.Style{Width: style.Cells(20), Height: style.Cells(5), Overflow: style.OverflowScroll}
	port.ScrollY = 4
	for range 3 {
		row := NewNode(KindText, "row")
		row.Text = "row"
		port.AppendChild(row)
	}
	bar := NewNode(KindBox, "bar")
	bar.Style = style.Style{Position: style.PositionSticky, Top: style.IntPtr(0), FlexDirection: style.Row}
	btn := NewNode(KindText, "btn")
	btn.Text = "[menu]"
	var reported term.Rect
	btn.OnLayout = func(r term.Rect) { reported = r }
	bar.AppendChild(btn)
	port.AppendChild(bar)
	for range 10 {
		row := NewNode(KindText, "row")
		row.Text = "row"
		port.AppendChild(row)
	}
	ComputeLayout(port, 20, 5)
	if btn.Rect.Y != 0 {
		t.Fatalf("precondition: sticky bar must pin its button to y=0, got %+v", btn.Rect)
	}
	if reported != btn.Rect {
		t.Fatalf("OnLayout reported %+v but the button is laid out at %+v", reported, btn.Rect)
	}
}

// OnLayout must report a node's final geometry once per pass. A sticky node was reported twice
// per pass, first at its unshifted flow position and then at its stuck position; UseMeasure turns
// that A->B flip into two state updates every pass, and since host props carrying OnLayout always
// re-commit, the measured component kept re-rendering and re-laying out.
func TestOnLayoutReportsFinalRectOncePerPass(t *testing.T) {
	port := NewNode(KindBox, "port")
	port.Style = style.Style{Width: style.Cells(20), Height: style.Cells(5), Overflow: style.OverflowScroll}
	port.ScrollY = 4
	for range 3 {
		row := NewNode(KindText, "row")
		row.Text = "row"
		port.AppendChild(row)
	}
	bar := NewNode(KindText, "bar")
	bar.Text = "sticky"
	bar.Style = style.Style{Position: style.PositionSticky, Top: style.IntPtr(0)}
	var reports []term.Rect
	bar.OnLayout = func(r term.Rect) { reports = append(reports, r) }
	port.AppendChild(bar)
	for range 10 {
		row := NewNode(KindText, "row")
		row.Text = "row"
		port.AppendChild(row)
	}
	for pass := range 3 {
		reports = reports[:0]
		bar.MarkDirty() // e.g. a re-render that re-committed its props
		ComputeLayout(port, 20, 5)
		if len(reports) != 1 || reports[0] != bar.Rect {
			t.Fatalf("pass %d: OnLayout reported %v, want exactly [%+v]", pass, reports, bar.Rect)
		}
	}
}

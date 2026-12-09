package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Paint clips a ZIndex > 0 absolute overlay to its ancestors' overflow content area like any other
// node, but layout gave it an unbounded ClipRect. Hit-testing, focus visibility (runtime/focus.go
// skips nodes with an empty ClipRect) and overlay image occlusion therefore treated cells where
// the overlay is not painted as belonging to it.
func TestElevatedOverlayClipMatchesPaint(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(10)})
	card := testBox(style.Style{
		Width: style.Cells(10), Height: style.Cells(5),
		Border: style.BorderSingle, Overflow: style.OverflowHidden, BG: style.RGB(0, 0, 200),
	})
	menu := testBox(style.Style{
		Position: style.PositionAbsolute, Left: style.IntPtr(0), Top: style.IntPtr(3),
		Width: style.Cells(10), Height: style.Cells(4), ZIndex: 1, BG: style.RGB(0, 200, 0),
	})
	card.AppendChild(menu)
	root.AppendChild(card)
	ComputeLayout(root, 20, 10)

	buf := term.NewBuffer(20, 10)
	Paint(root, nil, buf, style.Default, nil)
	// (5,4) is the card's bottom border: the menu is clipped there.
	if got := buf.At(5, 4).Rune; got != '─' {
		t.Fatalf("precondition: expected the card border at (5,4), got %q", got)
	}
	if hit := HitTest(root, nil, 5, 4); hit != card {
		t.Fatalf("click on the visible card border hit %q (the clipped-away menu), want the card", hit.Tag)
	}

	// Scrolled entirely out of its scroll container, an elevated node paints nothing and must
	// not count as visible.
	port := testBox(style.Style{Width: style.Cells(10), Height: style.Cells(3), Overflow: style.OverflowScroll})
	pop := testBox(style.Style{
		Position: style.PositionAbsolute, Left: style.IntPtr(0), Top: style.IntPtr(6),
		Width: style.Cells(5), Height: style.Cells(1), ZIndex: 1,
	})
	port.AppendChild(pop)
	ComputeLayout(port, 10, 3)
	if !pop.ClipRect.Empty() {
		t.Fatalf("elevated node outside its scroll container has ClipRect %+v, want empty", pop.ClipRect)
	}
}

// A child painted outside its overflow-visible parent (an absolutely positioned menu hanging below
// a one-row trigger, a badge offset past its card) must receive clicks where it is painted.
// Hit-testing pruned on the parent's own rect, so such clicks fell through to whatever was
// underneath the visible menu.
func TestHitTestReachesChildrenOverflowingTheirParent(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(10), BG: style.RGB(0, 0, 50)})
	trigger := testBox(style.Style{Width: style.Cells(8), Height: style.Cells(1), BG: style.RGB(50, 50, 50)})
	menu := testBox(style.Style{
		Position: style.PositionAbsolute, Left: style.IntPtr(0), Top: style.IntPtr(1),
		Width: style.Cells(8), Height: style.Cells(3), BG: style.RGB(0, 200, 0),
	})
	trigger.AppendChild(menu)
	root.AppendChild(trigger)
	ComputeLayout(root, 20, 10)

	buf := term.NewBuffer(20, 10)
	Paint(root, nil, buf, style.Default, nil)
	if bg := buf.At(3, 2).BG; bg != style.RGB(0, 200, 0) {
		t.Fatalf("precondition: menu should be painted at (3,2), got bg %v", bg)
	}
	if hit := HitTest(root, nil, 3, 2); hit != menu {
		t.Fatalf("click on the visible menu hit %v, want the menu", hit.Tag)
	}
	if hit := HitTest(root, nil, 15, 2); hit != root {
		t.Fatalf("click beside the menu hit %v, want root", hit.Tag)
	}
}

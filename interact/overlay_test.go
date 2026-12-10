package interact_test

import (
	"testing"

	"github.com/nickheyer/matrix/interact"
	"github.com/nickheyer/matrix/term"
)

func TestAnchorPositionAndOverlayStack(t *testing.T) {
	placements := []interact.Placement{
		interact.PlacementAuto,
		interact.PlacementBottomStart, interact.PlacementBottomCenter, interact.PlacementBottomEnd,
		interact.PlacementTopStart, interact.PlacementTopCenter, interact.PlacementTopEnd,
		interact.PlacementRight, interact.PlacementLeft,
	}
	for _, pl := range placements {
		x, y := interact.AnchorPosition(term.Rect{X: 35, Y: 10, W: 10, H: 1}, 12, 4, 80, 24, pl, 1)
		if x < 0 || y < 0 || x+12 > 80 || y+4 > 24 {
			t.Fatalf("placement %d out of bounds: (%d,%d)", pl, x, y)
		}
		for _, anchor := range []term.Rect{{X: 75, Y: 22, W: 5, H: 1}, {X: 0, Y: 0, W: 5, H: 1}} {
			if x, y := interact.AnchorPosition(anchor, 12, 4, 80, 24, pl, 1); x < 0 || y < 0 || x+12 > 80 || y+4 > 24 {
				t.Fatalf("placement %d at anchor %+v out of bounds: (%d,%d)", pl, anchor, x, y)
			}
		}
	}

	var stack interact.OverlayStack
	var closed []string
	stack.Push(interact.OverlayEntry{ID: "modal", ZIndex: 500, CloseOnEsc: true, OnClose: func() { closed = append(closed, "modal") }})
	stack.Push(interact.OverlayEntry{ID: "tooltip", ZIndex: 900, CloseOnEsc: false})
	if top, ok := stack.Top(); !ok || top.ID != "tooltip" {
		t.Fatalf("Top = %+v ok=%v", top, ok)
	}
	if stack.HandleEsc() {
		t.Fatal("tooltip has CloseOnEsc=false and should not consume Esc")
	}
	stack.Remove("tooltip")
	if !stack.HandleEsc() || len(closed) != 1 || closed[0] != "modal" {
		t.Fatalf("expected modal Esc dismissal, closed=%v", closed)
	}
}

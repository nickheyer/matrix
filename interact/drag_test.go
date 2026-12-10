package interact_test

import (
	"testing"

	"github.com/nickheyer/matrix/interact"
)

func TestDragAndSplitState(t *testing.T) {
	var d interact.DragState
	d = d.Begin(10, 5, 2, 1).Move(20, 9)
	if !d.Active {
		t.Fatal("expected active DragState")
	}
	dx, dy := d.Delta()
	if dx != 10 || dy != 4 {
		t.Fatalf("Delta = (%d,%d), want (10,4)", dx, dy)
	}
	ox, oy := d.Origin(10, 4, 80, 24)
	if ox != 18 || oy != 8 {
		t.Fatalf("Origin = (%d,%d), want (18,8)", ox, oy)
	}
	cleared, fx, fy := d.End()
	if cleared.Active || fx != 10 || fy != 4 {
		t.Fatalf("End = %+v (%d,%d)", cleared, fx, fy)
	}

	sp := interact.SplitState{Ratio: 0.1, MinA: 15, MinB: 10}
	a, b := sp.Sizes(81, 1)
	if a != 15 || b != 65 {
		t.Fatalf("Sizes(81, 1) = (%d, %d), want (15, 65)", a, b)
	}
	ratio := sp.RatioAt(5, 81, 1)
	if ratio < 0.18 || ratio > 0.20 {
		t.Fatalf("RatioAt(5) respecting MinA=15 got %v", ratio)
	}
}

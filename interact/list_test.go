package interact_test

import (
	"slices"
	"testing"

	"github.com/nickheyer/matrix/interact"
)

func TestListWindowMovementAndClamping(t *testing.T) {
	var w interact.ListWindow
	w = w.MoveTo(7, 10, 4)
	if w.Sel != 7 || w.Top != 4 {
		t.Fatalf("MoveTo(7) = %+v, want {Sel:7 Top:4}", w)
	}
	w = w.MoveBy(-5, 10, 4)
	if w.Sel != 2 || w.Top != 2 {
		t.Fatalf("MoveBy(-5) = %+v, want {Sel:2 Top:2}", w)
	}
	w = w.ScrollTo(5, 10, 4)
	if w.Top != 5 || w.Sel != 5 {
		t.Fatalf("ScrollTo(5) = %+v, want {Sel:5 Top:5}", w)
	}
	s, e := w.VisibleRange(10, 4)
	if s != 5 || e != 9 {
		t.Fatalf("VisibleRange = (%d, %d), want (5, 9)", s, e)
	}
	empty := w.Clamp(0, 4)
	if empty.Sel != 0 || empty.Top != 0 {
		t.Fatalf("expected zero ListWindow for empty list, got %+v", empty)
	}
}

func TestSelectionSingleAndMulti(t *testing.T) {
	single := interact.NewSelection(false).Move(3, 10, true)
	if single.Cursor != 3 || !single.IsSelected(3) || single.IsSelected(2) {
		t.Fatalf("unexpected single selection state: %+v", single)
	}

	multi := interact.NewSelection(true).Select(2, 10)
	multi = multi.Toggle(5, 10)
	if got := multi.Indices(10); !slices.Equal(got, []int{2, 5}) {
		t.Fatalf("Indices after Toggle = %v, want [2 5]", got)
	}
	multi = multi.SelectRange(7, 10)
	if got := multi.Indices(10); !slices.Equal(got, []int{5, 6, 7}) {
		t.Fatalf("Indices after SelectRange = %v, want [5 6 7]", got)
	}
	multi = multi.Move(-1, 10, true)
	if got := multi.Indices(10); !slices.Equal(got, []int{5, 6}) {
		t.Fatalf("Indices after extend Move(-1) = %v, want [5 6]", got)
	}
	multi = multi.Clamp(6)
	if got := multi.Indices(6); !slices.Equal(got, []int{5}) {
		t.Fatalf("Indices after Clamp(6) = %v, want [5]", got)
	}
}

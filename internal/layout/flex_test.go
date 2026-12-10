package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
)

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

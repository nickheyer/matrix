package matrix_test

import (
	"testing"

	ui "github.com/nickheyer/matrix"
)

func TestRectEdgesAreExclusive(t *testing.T) {
	r := ui.Rect{X: 10, Y: 5, W: 20, H: 10}
	if r.Right() != 30 || r.Bottom() != 15 {
		t.Fatalf("%+v: Right()=%d Bottom()=%d, want 30 and 15", r, r.Right(), r.Bottom())
	}
	cases := []struct {
		x, y int
		want bool
	}{
		{10, 5, true},
		{29, 14, true},
		{30, 14, false},
		{29, 15, false},
		{9, 5, false},
		{10, 4, false},
	}
	for _, tc := range cases {
		if got := r.Contains(tc.x, tc.y); got != tc.want {
			t.Errorf("%+v.Contains(%d, %d) = %v, want %v", r, tc.x, tc.y, got, tc.want)
		}
	}
}

func TestRectIsEmptyWithoutPositiveArea(t *testing.T) {
	cases := []struct {
		r    ui.Rect
		want bool
	}{
		{ui.Rect{W: 1, H: 1}, false},
		{ui.Rect{X: -5, Y: -5, W: 2, H: 3}, false},
		{ui.Rect{}, true},
		{ui.Rect{W: 0, H: 5}, true},
		{ui.Rect{W: 5, H: 0}, true},
		{ui.Rect{W: 5, H: -1}, true},
		{ui.Rect{W: -1, H: 5}, true},
	}
	for _, tc := range cases {
		if got := tc.r.Empty(); got != tc.want {
			t.Errorf("%+v.Empty() = %v, want %v", tc.r, got, tc.want)
		}
		if !tc.want && !tc.r.Contains(tc.r.X, tc.r.Y) {
			t.Errorf("%+v does not contain its own top-left cell", tc.r)
		}
		if tc.want && tc.r.Contains(tc.r.X, tc.r.Y) {
			t.Errorf("the empty %+v contains a cell", tc.r)
		}
	}
}

func TestRectIntersectIsTheSharedArea(t *testing.T) {
	r := ui.Rect{X: 10, Y: 5, W: 20, H: 10}
	cases := []struct {
		name  string
		other ui.Rect
		want  ui.Rect
	}{
		{"overlapping a corner", ui.Rect{X: 25, Y: 10, W: 10, H: 10}, ui.Rect{X: 25, Y: 10, W: 5, H: 5}},
		{"contained", ui.Rect{X: 12, Y: 6, W: 3, H: 2}, ui.Rect{X: 12, Y: 6, W: 3, H: 2}},
		{"containing", ui.Rect{X: 0, Y: 0, W: 100, H: 100}, r},
		{"itself", r, r},
		{"disjoint", ui.Rect{X: 100, Y: 100, W: 5, H: 5}, ui.Rect{}},
		{"touching the right edge", ui.Rect{X: 30, Y: 5, W: 5, H: 10}, ui.Rect{}},
		{"touching the bottom edge", ui.Rect{X: 10, Y: 15, W: 20, H: 5}, ui.Rect{}},
		{"empty", ui.Rect{X: 12, Y: 6}, ui.Rect{}},
	}
	for _, tc := range cases {
		if got := r.Intersect(tc.other); got != tc.want {
			t.Errorf("%s: Intersect = %+v, want %+v", tc.name, got, tc.want)
		}
		if got := tc.other.Intersect(r); got != tc.want {
			t.Errorf("%s: Intersect with the operands swapped = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestRectUnionIsTheBoundingBox(t *testing.T) {
	r := ui.Rect{X: 10, Y: 5, W: 20, H: 10}
	cases := []struct {
		name  string
		other ui.Rect
		want  ui.Rect
	}{
		{"disjoint", ui.Rect{X: 0, Y: 0, W: 5, H: 5}, ui.Rect{X: 0, Y: 0, W: 30, H: 15}},
		{"overlapping", ui.Rect{X: 25, Y: 10, W: 10, H: 10}, ui.Rect{X: 10, Y: 5, W: 25, H: 15}},
		{"contained", ui.Rect{X: 12, Y: 6, W: 3, H: 2}, r},
		{"an empty rectangle far away is ignored", ui.Rect{X: 500, Y: 500, W: 0, H: 9}, r},
	}
	for _, tc := range cases {
		if got := r.Union(tc.other); got != tc.want {
			t.Errorf("%s: Union = %+v, want %+v", tc.name, got, tc.want)
		}
		if got := tc.other.Union(r); got != tc.want {
			t.Errorf("%s: Union with the operands swapped = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestRectInsetShrinksEachSideAndStopsAtZero(t *testing.T) {
	r := ui.Rect{X: 10, Y: 5, W: 20, H: 10}
	cases := []struct {
		name  string
		edges ui.Edges
		want  ui.Rect
	}{
		{"no insets", ui.Edges{}, r},
		{"a different inset per side", ui.Edges{Top: 1, Right: 2, Bottom: 3, Left: 4}, ui.Rect{X: 14, Y: 6, W: 14, H: 6}},
		{"insets as large as the rectangle", ui.Edges{Top: 5, Right: 10, Bottom: 5, Left: 10}, ui.Rect{X: 20, Y: 10}},
		{"insets larger than the rectangle", ui.Edges{Top: 9, Right: 30, Bottom: 9, Left: 30}, ui.Rect{X: 40, Y: 14}},
	}
	for _, tc := range cases {
		if got := r.Inset(tc.edges); got != tc.want {
			t.Errorf("%s: Inset(%+v) = %+v, want %+v", tc.name, tc.edges, got, tc.want)
		}
	}
	if got, want := r.InsetAll(2), (ui.Rect{X: 12, Y: 7, W: 16, H: 6}); got != want {
		t.Errorf("InsetAll(2) = %+v, want %+v", got, want)
	}
}

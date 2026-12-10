package neo

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

func TestFidelityCardDefaultsAndDivider(t *testing.T) {
	h := newFidelityHarness(t, 80, 20, func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
			matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
				Card(CardProps{Title: "R", Elevation: 3, Shadow: true, FlexGrow: 1, TestID: "r"}, matrix.Text("x")),
				Card(CardProps{Title: "I", Elevation: -3, Shadow: true, FlexGrow: 1, TestID: "i"}, matrix.Text("y")),
				Card(CardProps{Title: "D", Disabled: true, Pressed: true, TestID: "d"}, matrix.Text("z")),
			),
			Card(CardProps{Title: "H", Horizontal: true, Segmented: true, Footer: matrix.Text("f"), TestID: "h"}, matrix.Text("a"), matrix.Text("b")),
			Divider(DividerProps{TestID: "div"}),
		)
	})
	r, i := h.FindByTestID("r"), h.FindByTestID("i")
	if r.Rect.Y != i.Rect.Y || r.Rect.H != i.Rect.H || h.FindByText("R").Rect.Y != h.FindByText("I").Rect.Y {
		t.Fatalf("cards sharing the shadow margin must align: %v vs %v", r.Rect, i.Rect)
	}
	hc := h.FindByTestID("h")
	if a, f := h.FindByText("a"), h.FindByText("f"); a.Rect.Y != f.Rect.Y || hc.Rect.H != 5 {
		t.Fatalf("horizontal card segments flow in one row: card=%v", hc.Rect)
	}
}

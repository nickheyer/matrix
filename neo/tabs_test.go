package neo

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestFidelityTabsReferenceDefaults(t *testing.T) {
	h := newFidelityHarness(t, 80, 12, func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{Style: style.Style{Gap: 1}},
			Tabs(TabsProps{TestID: "tabs", Items: []TabItem{{ID: "a", Label: "Alpha", Closable: true}, {ID: "b", Label: "Beta", Closable: true}}}),
			Tabs(TabsProps{TestID: "line", Line: true, Items: []TabItem{{ID: "a", Label: "LineA"}, {ID: "b", Label: "LineB"}}}),
		)
	})
	pal := DefaultLightPalette()
	alpha, beta := h.FindByText("Alpha"), h.FindByText("Beta")
	tabs := h.FindByTestID("tabs")
	if alpha.Rect.Y != tabs.Rect.Y+1 || beta.Rect.Y != alpha.Rect.Y {
		t.Fatalf("tab labels sit on the bar's middle row: bar=%v alpha=%v", tabs.Rect, alpha.Rect)
	}
	if got := h.CellAt(alpha.Rect.X, alpha.Rect.Y); got.FG != pal.FGHighlight.ToStyleColor() || got.Attrs.Has(style.AttrBold) {
		t.Fatalf("active label uses the highlight colour without bold, got %+v", got)
	}
	if got := h.CellAt(beta.Rect.X, beta.Rect.Y).FG; got != pal.FG.ToStyleColor() {
		t.Fatalf("inactive labels keep the text colour, got %+v", got)
	}
	if strings.Count(h.ScreenText(), IconGlyph(IconClose)) != 1 {
		t.Fatalf("close icons show on the active (or hovered) tab only:\n%s", h.ScreenText())
	}
	// Hovering the bar dims the inactive, un-hovered tab (reference `dim`).
	h.Hover(alpha.Rect.X, alpha.Rect.Y)
	if got := h.CellAt(beta.Rect.X, beta.Rect.Y).FG; got == pal.FG.ToStyleColor() {
		t.Fatal("inactive tab must dim while the bar is hovered")
	}
	lineA := h.FindByText("LineA")
	cell := h.CellAt(lineA.Rect.X, lineA.Rect.Y)
	if !cell.Attrs.Has(style.AttrUnderline) || cell.UnderlineColor != pal.Primary.ToStyleColor() {
		t.Fatalf("line tabs underline the active label in the primary colour, got %+v", cell)
	}
	h.Press(term.KeyTab)
}

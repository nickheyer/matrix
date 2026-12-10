package neo

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

func TestFidelityCoalesceButtonHasNoGlyphAndSettles(t *testing.T) {
	h := newFidelityHarness(t, 60, 6, func(c *matrix.Ctx) matrix.Node {
		return Button(ButtonProps{Label: "Coalesce", Coalesce: true, Color: ColorSuccess, TestID: "co"})
	})
	h.AdvanceClock(2 * time.Second)
	if strings.ContainsAny(h.ScreenText(), "◈◇◎◉") {
		t.Fatalf("coalesce must not inject a glyph:\n%s", h.ScreenText())
	}
	// Past the bounded run the button stops ticking; advancing far must stay cheap and stable.
	h.AdvanceClock(20 * time.Second)
	if !h.Contains("Coalesce") {
		t.Fatalf("label missing:\n%s", h.ScreenText())
	}
}

func TestFidelityButtonFilledSolidArrowAndClose(t *testing.T) {
	h := newFidelityHarness(t, 100, 6, func(c *matrix.Ctx) matrix.Node {
		return matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1}},
			Button(ButtonProps{Label: "Decoy"}), // takes the initial focus
			Button(ButtonProps{Label: "Filled", Filled: true, Color: ColorPrimary}),
			Button(ButtonProps{Label: "Solid", Solid: true, Color: ColorPrimary}),
			ArrowButton(ArrowButtonProps{Label: "Next", Direction: DirectionRight}),
			CloseButton(CloseButtonProps{TestID: "close"}),
		)
	})
	pal := DefaultLightPalette()
	filled := h.FindByText("Filled")
	if got := h.CellAt(filled.Rect.X, filled.Rect.Y).FG; got != pal.Primary.ToStyleColor() {
		t.Fatalf("Filled keeps the role-coloured label (reference opaque fill), got %+v", got)
	}
	solid := h.FindByText("Solid")
	if got := h.CellAt(solid.Rect.X, solid.Rect.Y).FG; got == pal.Primary.ToStyleColor() {
		t.Fatal("Solid must invert the label against its role-colour fill")
	}
	if !h.Contains("Next →") {
		t.Fatalf("right arrow follows its label:\n%s", h.ScreenText())
	}
	cl := h.FindByTestID("close")
	glyph := h.CellAt(cl.Rect.X+cl.Rect.W/2, cl.Rect.Y)
	if glyph.FG == pal.Error.ToStyleColor() {
		t.Fatal("close icon is text-coloured at rest, error-coloured only on hover")
	}
	h.Hover(cl.Rect.X+cl.Rect.W/2, cl.Rect.Y)
	if got := h.CellAt(cl.Rect.X+cl.Rect.W/2, cl.Rect.Y).FG; got == glyph.FG {
		t.Fatal("close icon must recolour on hover")
	}
}

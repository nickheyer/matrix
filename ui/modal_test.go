package ui_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

// Overlays that open in the same commit (a dialog shown with a nested dialog and a popover
// already open) still close innermost-first on Escape.
func TestEscapeClosesInnermostOfOverlaysOpenedTogether(t *testing.T) {
	var outerClosed, innerClosed int
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		outer, so := matrix.UseState(c, true)
		inner, si := matrix.UseState(c, true)
		pop, sp := matrix.UseState(c, true)
		return ui.Modal(ui.ModalProps{Open: outer, Title: "Outer", OnClose: func() { outerClosed++; so(false) }},
			ui.Modal(ui.ModalProps{Open: inner, Title: "Inner", OnClose: func() { innerClosed++; si(false) }},
				ui.Popover(ui.PopoverProps{Open: pop, Anchor: term.Rect{X: 2, Y: 2, W: 2, H: 1}, OnClose: func() { sp(false) }},
					matrix.Text("Popover body")),
			),
		)
	}, 80, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Press(term.KeyEscape)
	if h.Contains("Popover body") || innerClosed != 0 || outerClosed != 0 {
		t.Fatalf("first Escape: popover shown=%v, inner closed %d, outer closed %d; want only the popover closed",
			h.Contains("Popover body"), innerClosed, outerClosed)
	}
	h.Press(term.KeyEscape)
	if innerClosed != 1 || outerClosed != 0 {
		t.Fatalf("second Escape: inner closed %d, outer closed %d; want only the inner dialog closed", innerClosed, outerClosed)
	}
	h.Press(term.KeyEscape)
	if outerClosed != 1 {
		t.Fatalf("third Escape: outer closed %d", outerClosed)
	}
}

func lines(n int, prefix string) []matrix.Node {
	out := make([]matrix.Node, n)
	for i := range out {
		out[i] = matrix.Text(fmt.Sprintf("%s-%02d", prefix, i)).WithKey(fmt.Sprint(i))
	}
	return out
}

func TestWheelBurstModalBody(t *testing.T) {
	assertWheelBurstEquivalent(t, 60, 20, func(c *matrix.Ctx) matrix.Node {
		return ui.Modal(ui.ModalProps{Open: true, Title: "Long", Height: style.Cells(12)}, lines(40, "M")...)
	}, nil, 30, 10, term.MouseWheelDown, 2)
}

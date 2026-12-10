package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// A Modal with a Height of its own lets a growing child fill its body (a file list, an
// editor), instead of leaving it at its natural height above an empty rest. A Modal sized by
// its content is as before: it still shrinks when its content does.
func TestModalWithHeightLetsAChildFillItsBody(t *testing.T) {
	rows := 1
	var setRows func(int)
	app := func(fixed bool) func(c *matrix.Ctx) matrix.Node {
		return func(c *matrix.Ctx) matrix.Node {
			n, set := matrix.UseState(c, rows)
			setRows = set
			p := ui.ModalProps{Open: true, Title: "Open", Width: style.Cells(40), TestID: "card"}
			if fixed {
				p.Height = style.Cells(16)
			}
			return ui.Modal(p,
				matrix.Box(matrix.HostProps{TestID: "fill", Style: style.Style{FlexGrow: 1, MinHeight: n}}, matrix.Text("list")),
				matrix.Text("path", style.Style{Height: style.Cells(1), NoShrink: true}),
			)
		}
	}

	h, err := matrixtest.New(app(true), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	card, fill := h.FindByTestID("card"), h.FindByTestID("fill")
	if card == nil || fill == nil {
		t.Fatalf("modal not found:\n%s", h.ScreenText())
	}
	// card: border 2 + padding 2 + title 1 + divider 1 + gaps 2 + body padding 2 = 10 rows of
	// chrome, and the one-row path line under the list
	if want := card.Rect.H - 10 - 1; card.Rect.H != 16 || fill.Rect.H != want {
		t.Fatalf("card is %d rows and the growing child %d; want 16 and %d:\n%s", card.Rect.H, fill.Rect.H, want, h.ScreenText())
	}

	// content taller than the body still scrolls: it is not squeezed into the card
	setRows(30)
	h.Flush()
	if fill = h.FindByTestID("fill"); fill.Rect.H != 30 {
		t.Fatalf("a 30-row child in a 16-row modal is %d rows, want it whole (scrolled)", fill.Rect.H)
	}

	// sized by its content: grows and shrinks with it
	rows = 6
	a, err := matrixtest.New(app(false), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	tall := a.FindByTestID("card").Rect.H
	setRows(2)
	a.Flush()
	a.Flush()
	if short := a.FindByTestID("card").Rect.H; short != tall-4 {
		t.Fatalf("an auto-height modal went from %d to %d rows when its content lost 4", tall, short)
	}
}

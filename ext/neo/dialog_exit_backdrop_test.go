package neo_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
)

// mountClosableOverlay mounts kind ("dialog", "dialog-no-backdrop" or "confirm") closed in a
// light ThemeProvider and returns the harness with the overlay's open setter.
func mountClosableOverlay(t *testing.T, kind string) (*matrixtest.Harness, func(bool)) {
	t.Helper()
	var setOpen func(bool)
	no := false
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		open, set := matrix.UseState(c, false)
		setOpen = set
		var overlay matrix.Node
		switch kind {
		case "dialog":
			overlay = neo.Dialog(neo.DialogProps{Open: open, Title: "DlgTitle"}, matrix.Text("DlgBody"))
		case "dialog-no-backdrop":
			overlay = neo.Dialog(neo.DialogProps{Open: open, Title: "DlgTitle", Backdrop: &no}, matrix.Text("DlgBody"))
		case "confirm":
			overlay = neo.DialogConfirm(neo.DialogConfirmProps{Open: open, Title: "DlgTitle", Message: "DlgBody",
				OnCancel: func() { set(false) }})
		}
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight, InitialRenderMode: neo.RenderText},
			matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
				// Coloured page content: the backdrop is a veil of the page colour, which shows
				// only over something of another colour.
				matrix.Text("Page", style.Style{FG: style.RGB(200, 0, 0), BG: style.RGB(0, 0, 200)}),
				overlay,
			))
	}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	return h, setOpen
}

// A Dialog shown without a backdrop leaves none behind while it closes: the page around
// the card keeps its colour through the exit.
func TestDialogWithoutBackdropClosesWithoutOne(t *testing.T) {
	h, setOpen := mountClosableOverlay(t, "dialog-no-backdrop")
	defer h.Close()
	page := h.CellAt(0, 0).BG

	setOpen(true)
	h.Flush()
	h.AdvanceClock(time.Second)
	if !h.Contains("DlgBody") {
		t.Fatalf("dialog did not open:\n%s", h.ScreenText())
	}
	if got := h.CellAt(0, 0).BG; got != page {
		t.Fatalf("open dialog without backdrop tints the page: %v, want %v", got, page)
	}
	setOpen(false)
	h.Flush()
	for step := 0; step < 8; step++ {
		if got := h.CellAt(0, 0).BG; got != page {
			t.Fatalf("exit frame %d of a dialog without backdrop tints the page: %v, want %v", step, got, page)
		}
		h.AdvanceClock(33 * time.Millisecond)
	}
	if h.Contains("DlgBody") {
		t.Fatalf("dialog still shown after closing:\n%s", h.ScreenText())
	}
}

// DialogConfirm closes the way Dialog does: the card goes at once and the backdrop fades
// out over the exit instead of vanishing with it.
func TestDialogConfirmFadesOutLikeDialog(t *testing.T) {
	for _, kind := range []string{"dialog", "confirm"} {
		h, setOpen := mountClosableOverlay(t, kind)
		page := h.CellAt(0, 0).BG

		setOpen(true)
		h.Flush()
		h.AdvanceClock(time.Second)
		if !h.Contains("DlgBody") {
			t.Fatalf("%s did not open:\n%s", kind, h.ScreenText())
		}
		openBG := h.CellAt(0, 0).BG
		if openBG == page {
			t.Fatalf("test setup: %s backdrop does not tint the page", kind)
		}
		setOpen(false)
		h.Flush()
		if h.Contains("DlgBody") {
			t.Fatalf("%s card still shown after closing:\n%s", kind, h.ScreenText())
		}
		if got := h.CellAt(0, 0).BG; got == page {
			t.Fatalf("%s: the backdrop vanished at once instead of fading out", kind)
		}
		h.AdvanceClock(time.Second)
		if got := h.CellAt(0, 0).BG; got != page {
			t.Fatalf("%s: backdrop left behind after the exit: %v, want %v", kind, got, page)
		}
		h.Close()
	}
}

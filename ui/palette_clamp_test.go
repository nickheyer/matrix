package ui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

func mountPalette(t *testing.T, w, hgt, n int, ran *string) *matrixtest.Harness {
	t.Helper()
	cmds := make([]ui.Command, n)
	for i := range cmds {
		id := fmt.Sprintf("c%02d", i)
		cmds[i] = ui.Command{ID: id, Title: fmt.Sprintf("Command %02d", i), Run: func() { *ran = id }}
	}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.CommandPalette(ui.CommandPaletteProps{Open: true, Commands: cmds, TestID: "pal"})
	}, w, hgt)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// The palette fits the terminal it is in: its card inside the window in both directions, no
// more rows laid out than can be seen, and the highlighted command always among them.
func TestCommandPaletteFitsSmallTerminals(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {40, 14}, {30, 11}, {24, 9}, {16, 7}} {
		w, hgt := size[0], size[1]
		var ran string
		h := mountPalette(t, w, hgt, 30, &ran)
		pal := h.FindByTestID("pal")
		if pal == nil {
			t.Fatalf("%dx%d: palette not found", w, hgt)
		}
		r := pal.Rect
		if r.X < 0 || r.Y < 0 || r.X+r.W > w || r.Y+r.H > hgt {
			t.Errorf("%dx%d: palette card %+v does not fit the terminal:\n%s", w, hgt, r, h.ScreenText())
		}
		if w == 80 && hgt == 24 && (r.W != 66 || strings.Count(h.ScreenText(), "Command ") != 11) { // 10 rows + the title
			t.Errorf("80x24: palette is %d wide with %d rows, want the full 66 and 10:\n%s", r.W, strings.Count(h.ScreenText(), "Command ")-1, h.ScreenText())
		}
		for i := 0; i < 23; i++ {
			h.Press(term.KeyDown)
		}
		if w >= 24 && !h.Contains("Command 23") {
			t.Errorf("%dx%d: the highlighted command (23) is not visible:\n%s", w, hgt, h.ScreenText())
		}
		h.Press(term.KeyEnter)
		if ran != "c23" {
			t.Errorf("%dx%d: Enter ran %q, want c23", w, hgt, ran)
		}
		h.Close()
	}
}

// Shrinking the terminal while the palette is open keeps it inside.
func TestCommandPaletteFollowsResize(t *testing.T) {
	var ran string
	h := mountPalette(t, 100, 30, 30, &ran)
	defer h.Close()
	if r := h.FindByTestID("pal").Rect; r.W != 66 {
		t.Fatalf("palette is %d wide in a 100-column terminal, want 66", r.W)
	}
	h.Resize(34, 12)
	r := h.FindByTestID("pal").Rect
	if r.X < 0 || r.X+r.W > 34 || r.Y+r.H > 12 {
		t.Fatalf("after shrinking to 34x12 the palette card is at %+v:\n%s", r, h.ScreenText())
	}
}

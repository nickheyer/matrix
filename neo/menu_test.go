package neo_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// openMenuHarness mounts an open Menu (TestID "m") of items and records the item Enter or a
// click picks into *picked.
func openMenuHarness(t *testing.T, items []neo.MenuItem, picked *string) *harness.Harness {
	t.Helper()
	open := true
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight, InitialRenderMode: neo.RenderText},
			neo.Menu(neo.MenuProps{Open: &open, TestID: "m", Trigger: matrix.Text("Menu"), Items: items,
				OnSelect: func(it neo.MenuItem) { *picked = it.ID }}))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	h.Flush()
	return h
}

func menuRow(t *testing.T, h *harness.Harness, id string) *harness.Node {
	t.Helper()
	n := h.FindByTestID("m-item-" + id)
	if n == nil {
		t.Fatalf("missing menu item %s:\n%s", id, h.ScreenText())
	}
	return n
}

func menuRowBG(t *testing.T, h *harness.Harness, id string) style.Color {
	t.Helper()
	n := menuRow(t, h, id)
	return h.CellAt(n.Rect.X, n.Rect.Y).BG
}

// Hovering a disabled Menu item does not move the highlight onto it, as the arrow keys skip
// it: the item is not drawn highlighted and Enter still picks the last enabled one.
func TestMenuHoverSkipsDisabledItems(t *testing.T) {
	var got string
	h := openMenuHarness(t, []neo.MenuItem{
		{ID: "a", Label: "Alpha"},
		{ID: "b", Label: "Bravo", Disabled: true},
		{ID: "c", Label: "Charlie"},
	}, &got)
	defer h.Close()
	hover := func(id string) {
		n := menuRow(t, h, id)
		h.Hover(n.Rect.X+1, n.Rect.Y)
	}

	hover("c")
	hiBG := menuRowBG(t, h, "c")
	if menuRowBG(t, h, "a") == hiBG {
		t.Fatalf("test setup: the highlighted row looks like a plain one")
	}
	hover("b")
	if menuRowBG(t, h, "b") == hiBG {
		t.Fatalf("hovering the disabled item drew it highlighted")
	}
	if menuRowBG(t, h, "c") != hiBG {
		t.Fatalf("hovering the disabled item took the highlight off the last enabled one")
	}
	h.Press(term.KeyEnter)
	if got != "c" {
		t.Fatalf("Enter after hovering the disabled item picked %q, want c", got)
	}
}

// An open Menu longer than the window shows a slice of its items that follows the highlight,
// so the item Enter picks is the one on screen.
func TestMenuLongListScrollsToHighlight(t *testing.T) {
	var items []neo.MenuItem
	for i := range 30 {
		items = append(items, neo.MenuItem{ID: fmt.Sprintf("i%02d", i), Label: fmt.Sprintf("Item %02d", i)})
	}
	var got string
	open := true
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.Menu(neo.MenuProps{Items: items, Open: &open, TestID: "m", Trigger: matrix.Text("Menu"),
				OnSelect: func(it neo.MenuItem) { got = it.ID }}))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()
	for range 25 {
		h.Press(term.KeyDown)
	}
	if !h.Contains("Item 25") || h.Contains("Item 00") {
		t.Fatalf("the menu did not scroll to the highlighted item:\n%s", h.ScreenText())
	}
	if list := h.FindByTestID("m-list"); list == nil || list.Rect.Y+list.Rect.H > 20 {
		t.Fatalf("the open menu must fit the window, got %+v", list)
	}
	h.Press(term.KeyEnter)
	if got != "i25" {
		t.Fatalf("Enter picked %q, want i25", got)
	}
}

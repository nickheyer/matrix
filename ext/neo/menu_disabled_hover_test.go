package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
)

// openMenuHarness mounts an open Menu (TestID "m") of items and records the item Enter or a
// click picks into *picked.
func openMenuHarness(t *testing.T, items []neo.MenuItem, picked *string) *testutil.Harness {
	t.Helper()
	open := true
	h, err := testutil.New(func(c *matrix.Ctx) matrix.Node {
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

func menuRow(t *testing.T, h *testutil.Harness, id string) *layout.Node {
	t.Helper()
	n := h.FindByTestID("m-item-" + id)
	if n == nil {
		t.Fatalf("missing menu item %s:\n%s", id, h.ScreenText())
	}
	return n
}

func menuRowBG(t *testing.T, h *testutil.Harness, id string) style.Color {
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

// A Menu opening on a disabled first item does not draw it highlighted; Down moves the
// highlight to the first enabled item.
func TestMenuOpensWithoutHighlightingDisabledFirstItem(t *testing.T) {
	var got string
	h := openMenuHarness(t, []neo.MenuItem{
		{ID: "a", Label: "Alpha", Disabled: true},
		{ID: "b", Label: "Bravo"},
		{ID: "c", Label: "Charlie"},
	}, &got)
	defer h.Close()

	plain := menuRowBG(t, h, "c")
	if menuRowBG(t, h, "a") != plain {
		t.Fatalf("the menu opened with its disabled first item drawn highlighted")
	}
	h.Press(term.KeyDown)
	if menuRowBG(t, h, "b") == plain {
		t.Fatalf("Down did not highlight the first enabled item")
	}
	h.Press(term.KeyEnter)
	if got != "b" {
		t.Fatalf("Enter picked %q, want b", got)
	}
}

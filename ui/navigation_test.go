package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

var testTree = []ui.TreeItem{
	{ID: "a", Label: "Alpha", Children: []ui.TreeItem{
		{ID: "a1", Label: "Alpha-1"},
		{ID: "a2", Label: "Alpha-2", Children: []ui.TreeItem{{ID: "a2x", Label: "Deep-X"}}},
	}},
	{ID: "b", Label: "Bravo"},
}

func mountTree(t *testing.T, selected string, got *[]string) *matrixtest.Harness {
	t.Helper()
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		sel, setSel := matrix.UseState(c, selected)
		return ui.TreeView(ui.TreeViewProps{
			Items:      testTree,
			SelectedID: sel,
			FocusID:    "tree",
			Style:      style.Style{Height: style.Cells(8)},
			OnSelect: func(it ui.TreeItem) {
				*got = append(*got, it.ID)
				setSel(it.ID)
			},
		})
	}, 40, 10)
	if err != nil {
		t.Fatal(err)
	}
	h.Engine().SetFocus("tree")
	h.Flush()
	return h
}

// A controlled SelectedID inside a collapsed subtree is revealed (ancestors expanded) and is the
// row Enter acts on, not row 0.
func TestTreeViewRevealsSelectedNodeInCollapsedSubtree(t *testing.T) {
	var got []string
	h := mountTree(t, "a2x", &got)
	defer h.Close()
	if !h.Contains("Deep-X") {
		t.Fatalf("selected node inside collapsed Alpha-2 not revealed:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter)
	if len(got) == 0 || got[len(got)-1] != "a2x" {
		t.Fatalf("Enter activated %v, want the selected node a2x\n%s", got, h.ScreenText())
	}
}

// A SelectedID that is not in the tree selects nothing: Enter must not activate row 0.
func TestTreeViewUnknownSelectionActivatesNothing(t *testing.T) {
	var got []string
	h := mountTree(t, "does-not-exist", &got)
	defer h.Close()
	h.Press(term.KeyEnter)
	if len(got) != 0 {
		t.Fatalf("Enter with an unknown SelectedID activated %v", got)
	}
	h.Press(term.KeyDown)
	if len(got) != 1 || got[0] != "a" {
		t.Fatalf("Down from no selection selected %v, want [a]", got)
	}
}

// Enter on a list whose controlled Selected is past the end (rows removed) must not report the
// activation of a row that does not exist (the callback typically indexes a slice with it).
func TestVirtualListEnterWithStaleSelectionActivatesNothing(t *testing.T) {
	var setCount func(int)
	activated := -1
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		n, sc := matrix.UseState(c, 10)
		setCount = sc
		return ui.VirtualList(ui.VirtualListProps{
			ItemCount:  n,
			Selected:   7,
			AutoFocus:  true,
			Style:      style.Style{Height: style.Cells(5)},
			OnActivate: func(i int) { activated = i },
			RenderRow:  func(i int, _ bool) matrix.Node { return matrix.Text("row") },
		})
	}, 30, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	setCount(3)
	h.Flush()
	h.Press(term.KeyEnter)
	if activated != -1 {
		t.Fatalf("Enter activated row %d of a 3-row list", activated)
	}
}

func TestVirtualTableEnterWithStaleSelectionActivatesNothing(t *testing.T) {
	activated := -1
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:    []ui.Column{{Key: "a", Title: "A"}},
			RowCount:   3,
			Selected:   7,
			AutoFocus:  true,
			Style:      style.Style{Width: style.Cells(20), Height: style.Cells(6)},
			OnActivate: func(i int) { activated = i },
		})
	}, 30, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Press(term.KeyEnter)
	if activated != -1 {
		t.Fatalf("Enter activated row %d of a 3-row table", activated)
	}
}

// Tab while a Select popup is open must not leave the popup (and its backdrop) open over a UI
// whose focus has moved elsewhere.
func TestSelectPopupClosesWhenFocusLeaves(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			ui.Select(ui.SelectProps{
				Options: []ui.SelectOption{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Bravo"}},
				Value:   "a", FocusID: "sel", TestID: "sel",
			}),
			ui.TextInput(ui.TextInputProps{FocusID: "next"}),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.ClickTestID("sel")
	if h.FindByTestID("sel-select-popup") == nil {
		t.Fatal("popup did not open")
	}
	h.Press(term.KeyTab)
	if focus := h.Engine().ActiveFocusID(); focus != "next" {
		t.Fatalf("Tab moved focus to %q, want %q", focus, "next")
	}
	if h.FindByTestID("sel-select-popup") != nil {
		t.Fatalf("focus moved to the next field but the Select popup is still open:\n%s", h.ScreenText())
	}
}

// A Select inside a Modal opens its option list on top of the dialog, where it can be seen and
// clicked without the click landing on the dialog.
func TestSelectInsideModalOpensOnTopAndIsClickable(t *testing.T) {
	closed := 0
	value := ""
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, true)
		val, setVal := matrix.UseState(c, "a")
		value = val
		return ui.Modal(ui.ModalProps{Open: open, Title: "Settings", OnClose: func() { closed++; so(false) }},
			ui.Select(ui.SelectProps{
				Options:  []ui.SelectOption{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Bravo"}},
				Value:    val,
				FocusID:  "sel",
				TestID:   "sel",
				OnChange: setVal,
			}),
		)
	}, 80, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !h.ClickTestID("sel") {
		t.Fatal("select not found")
	}
	if !h.Contains("Select Option") || !h.Contains("Bravo") {
		t.Fatalf("the option list is not visible over the modal:\n%s", h.ScreenText())
	}
	if !h.ClickText("Bravo") {
		t.Fatal("option not found")
	}
	if value != "b" || closed != 0 {
		t.Fatalf("clicking an option: value=%q closed=%d, want value %q and the modal still open\n%s", value, closed, "b", h.ScreenText())
	}
}

package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

var testTree = []ui.TreeItem{
	{ID: "a", Label: "Alpha", Children: []ui.TreeItem{
		{ID: "a1", Label: "Alpha-1"},
		{ID: "a2", Label: "Alpha-2", Children: []ui.TreeItem{{ID: "a2x", Label: "Deep-X"}}},
	}},
	{ID: "b", Label: "Bravo"},
}

func mountTree(t *testing.T, selected string, got *[]string) *harness.Harness {
	t.Helper()
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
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

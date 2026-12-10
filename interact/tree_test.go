package interact_test

import (
	"testing"

	"github.com/nickheyer/matrix/interact"
)

func TestTreeStateFlattenRevealAndNavigation(t *testing.T) {
	roots := []interact.TreeNode[string]{
		{
			ID:   "src",
			Data: "src",
			Children: []interact.TreeNode[string]{
				{
					ID:   "pkg",
					Data: "pkg",
					Children: []interact.TreeNode[string]{
						{ID: "leaf.go", Data: "leaf.go"},
					},
				},
			},
		},
		{ID: "README.md", Data: "README.md"},
	}

	ts := interact.NewTreeState()
	if rows := interact.FlattenTree(ts, roots); len(rows) != 2 {
		t.Fatalf("expected 2 collapsed root rows, got %d", len(rows))
	}

	ts = interact.RevealNode(ts, roots, "leaf.go")
	rows := interact.FlattenTree(ts, roots)
	if len(rows) != 4 {
		t.Fatalf("expected 4 revealed rows, got %d", len(rows))
	}
	idx := interact.RowIndexByID(rows, "leaf.go")
	if idx != 2 || rows[idx].Depth != 2 {
		t.Fatalf("leaf row = idx=%d row=%+v", idx, rows[idx])
	}
	if pidx := interact.ParentRowIndex(rows, idx); pidx != 1 {
		t.Fatalf("ParentRowIndex(leaf.go) = %d, want 1", pidx)
	}

	ts = ts.Toggle("src")
	if ts.IsExpanded("src") {
		t.Fatal("expected Toggle('src') to collapse")
	}
	ts = interact.ExpandAll(ts.CollapseAll(), roots)
	if len(interact.FlattenTree(ts, roots)) != 4 {
		t.Fatal("ExpandAll should expose all rows")
	}
}

package editor_test

import (
	"testing"

	"github.com/nickheyer/matrix/editor"
)

func TestWorkspaceLifecycle(t *testing.T) {
	var ws editor.Workspace
	ws = ws.Open("main.go", "", "go", "package main\n")
	ws = ws.Open("README.md", "", "markdown", "# Matrix\n")
	if len(ws.Tabs) != 2 || ws.Active != 1 {
		t.Fatalf("unexpected workspace state after Open: tabs=%d active=%d", len(ws.Tabs), ws.Active)
	}

	// Re-opening existing path selects it without duplicating.
	ws = ws.Open("main.go", "", "go", "ignored")
	if len(ws.Tabs) != 2 || ws.Active != 0 {
		t.Fatalf("expected existing tab activation, got tabs=%d active=%d", len(ws.Tabs), ws.Active)
	}

	tab, ok := ws.ActiveTab()
	if !ok || tab.Dirty() {
		t.Fatalf("expected clean initial active tab, ok=%v dirty=%v", ok, tab.Dirty())
	}
	tab.Doc.Insert("// hi\n")
	if !tab.Dirty() {
		t.Fatal("expected tab to be dirty after edit")
	}
	ws = ws.MarkSaved(ws.Active)
	tab, _ = ws.ActiveTab()
	if tab.Dirty() {
		t.Fatal("expected MarkSaved to clear dirty state")
	}

	ws = ws.Next()
	if ws.Active != 1 {
		t.Fatalf("Next -> %d, want 1", ws.Active)
	}
	ws = ws.Prev()
	if ws.Active != 0 {
		t.Fatalf("Prev -> %d, want 0", ws.Active)
	}
	ws = ws.Close(0)
	if len(ws.Tabs) != 1 || ws.Active != 0 || ws.Tabs[0].Path != "README.md" {
		t.Fatalf("unexpected state after Close(0): %+v", ws)
	}
	ws = ws.Close(0)
	if len(ws.Tabs) != 0 || ws.Active != -1 {
		t.Fatalf("expected empty workspace after closing last tab, got %+v", ws)
	}
}

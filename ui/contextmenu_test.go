package ui_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

// After a right-click ContextMenu is dismissed, keyboard focus returns to the widget that had
// it, so the list keeps receiving keys.
func TestContextMenuRestoresFocusOnClose(t *testing.T) {
	pr := &listProbe{}
	invoked := 0
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return ui.ContextMenu(ui.ContextMenuProps{
			Items: []ui.MenuItem{{ID: "a", Label: "Alpha", OnSelect: func() { invoked++ }}},
		}, probeList(pr, "list", true))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	rightClick := func() {
		h.Engine().InjectEvent(term.MouseEvent{X: 4, Y: 2, Button: term.MouseRight, Action: term.MousePress})
		h.Flush()
		h.Engine().InjectEvent(term.MouseEvent{X: 4, Y: 2, Button: term.MouseRight, Action: term.MouseRelease})
		h.Flush()
		if !h.Contains("Alpha") {
			t.Fatalf("context menu did not open:\n%s", h.ScreenText())
		}
	}

	rightClick()
	h.Press(term.KeyEscape)
	if h.Contains("Alpha") {
		t.Fatalf("menu still open after Escape")
	}
	h.Press(term.KeyDown)
	if pr.selected != 1 {
		t.Fatalf("after closing the menu with Escape, Down did not reach the list (selected=%d, focus=%q)", pr.selected, h.Engine().ActiveFocusID())
	}

	rightClick()
	h.Press(term.KeyEnter) // invoke Alpha
	if invoked != 1 {
		t.Fatalf("menu item not invoked")
	}
	h.Press(term.KeyDown)
	if pr.selected != 2 {
		t.Fatalf("after invoking a menu item, Down did not reach the list (selected=%d, focus=%q)", pr.selected, h.Engine().ActiveFocusID())
	}
}

func TestContextMenuOpensOnRightClickAndInvokesAction(t *testing.T) {
	chosen := ""
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return ui.ContextMenu(ui.ContextMenuProps{
			TestID: "ctx-menu",
			Style:  style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			Items: []ui.MenuItem{
				{ID: "copy", Label: "Copy", Shortcut: "Ctrl+C", OnSelect: func() { chosen = "copy" }},
				{ID: "disabled", Label: "Locked", Disabled: true, OnSelect: func() { chosen = "locked" }},
				{Separator: true},
				{ID: "delete", Label: "Delete", Danger: true, Shortcut: "Del", OnSelect: func() { chosen = "delete" }},
			},
		}, matrix.Box(
			matrix.HostProps{TestID: "canvas-area", Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text("Right-click anywhere"),
		))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Right-click at (10, 5) opens the context menu.
	h.Engine().InjectEvent(term.MouseEvent{X: 10, Y: 5, Button: term.MouseRight, Action: term.MousePress})
	h.Flush()
	if !strings.Contains(h.ScreenText(), "Copy") || !strings.Contains(h.ScreenText(), "Delete") {
		t.Fatalf("expected context menu items visible after right-click:\n%s", h.ScreenText())
	}

	// Down once skips disabled item and separator to land on "Delete", then Enter invokes it!
	h.SendKey(term.KeyEvent{Key: term.KeyDown})
	h.SendKey(term.KeyEvent{Key: term.KeyEnter})
	if chosen != "delete" {
		t.Fatalf("expected 'delete' invoked (skipping disabled & separator), got %q", chosen)
	}
	if strings.Contains(h.ScreenText(), "Ctrl+C") {
		t.Fatalf("expected context menu closed after selection:\n%s", h.ScreenText())
	}
}

package dock_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// The selected tab of a group too narrow for all its tabs is kept in view in the tab bar,
// with its float and close buttons on screen and clickable, also when it is wider than the bar.
func TestSelectedTabStaysInNarrowTabBar(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "side", Title: "Explorer", Floatable: true},
		dock.PaneSpec{ID: "tool", Title: "Tools", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "wide", Title: "A Very Long Tool Window Title", Closable: true, Floatable: true},
	).SplitPane("side", dock.SplitHorizontal, dock.PaneSpec{ID: "main", Title: "Main"}, false, 0.25).SelectTab("side")

	var current dock.Layout
	app := func(c *matrix.Ctx) matrix.Node {
		l, setL := matrix.UseState(c, initial)
		current = l
		return dock.Workspace(dock.WorkspaceProps{
			Layout:       l,
			OnChange:     func(next dock.Layout) { current = next; setL(next) },
			EnableKeymap: true,
		})
	}
	h, err := matrixtest.New(app, 80, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	groupID := current.Root.First.ID

	inBar := func(paneID string, ids ...string) {
		t.Helper()
		bar := h.FindByTestID("dock-tabbar-" + groupID)
		maxBtn := h.FindByTestID("dock-group-max-" + groupID)
		if bar == nil || maxBtn == nil {
			t.Fatalf("no tab bar for %s:\n%s", groupID, h.ScreenText())
		}
		for _, id := range ids {
			n := h.FindByTestID(id)
			if n == nil {
				t.Fatalf("no %s:\n%s", id, h.ScreenText())
			}
			if n.Rect.X < bar.Rect.X || n.Rect.X+n.Rect.W > maxBtn.Rect.X {
				t.Fatalf("%s of selected tab %s at %+v, outside tab bar %+v (max button at %d)\n%s",
					id, paneID, n.Rect, bar.Rect, maxBtn.Rect.X, h.ScreenText())
			}
		}
	}

	for _, paneID := range []string{"tool", "wide", "side", "tool"} {
		h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: ']', Mod: term.ModAlt})
		if current.ActivePaneID != paneID {
			t.Fatalf("alt+] selected %q, want %q", current.ActivePaneID, paneID)
		}
		ids := []string{"dock-tab-float-" + paneID}
		if paneID != "side" {
			ids = append(ids, "dock-tab-close-"+paneID)
		}
		if paneID != "wide" {
			ids = append(ids, "dock-tab-"+paneID)
		}
		inBar(paneID, ids...)
	}

	// The float button of the scrolled-in tab works.
	if !h.ClickTestID("dock-tab-float-tool") {
		t.Fatal("no float button")
	}
	if len(current.Floating) != 1 || current.Floating[0].PaneID != "tool" {
		t.Fatalf("clicking the selected tab's float button did not float it: %+v\n%s", current.Floating, h.ScreenText())
	}
}

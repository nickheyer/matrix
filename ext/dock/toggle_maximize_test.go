package dock_test

import (
	"testing"

	"github.com/nickheyer/matrix/ext/dock"
)

// ToggleMaximize("") maximizes the active pane - also of a layout that has not been
// normalized and names none (the one Normalize makes active).
func TestToggleMaximizeOnUnnormalizedLayout(t *testing.T) {
	l := dock.NewLayout(dock.PaneSpec{ID: "a", Title: "A"}, dock.PaneSpec{ID: "b", Title: "B"})
	l.ActivePaneID = "" // as a hand-built or stored layout may be
	want := l.Normalize().ActivePaneID
	if want == "" {
		t.Fatalf("test setup: Normalize picks no active pane")
	}

	got := l.ToggleMaximize("")
	if got.MaximizedPaneID != want || got.ActivePaneID != want {
		t.Fatalf("ToggleMaximize(\"\") on a layout without an active pane: maximized %q, active %q; want %q",
			got.MaximizedPaneID, got.ActivePaneID, want)
	}
	if back := got.ToggleMaximize(""); back.MaximizedPaneID != "" {
		t.Fatalf("toggling again did not restore: maximized %q", back.MaximizedPaneID)
	}

	// A maximized pane that no longer exists is no reason to "restore": the pane asked for
	// is maximized.
	stale := dock.NewLayout(dock.PaneSpec{ID: "a", Title: "A"}, dock.PaneSpec{ID: "b", Title: "B"})
	stale.MaximizedPaneID = "gone"
	if got := stale.ToggleMaximize("b"); got.MaximizedPaneID != "b" {
		t.Fatalf("ToggleMaximize(b) with a stale maximized pane: maximized %q", got.MaximizedPaneID)
	}
	// Named panes, as before.
	n := dock.NewLayout(dock.PaneSpec{ID: "a", Title: "A"}, dock.PaneSpec{ID: "b", Title: "B"})
	if got := n.ToggleMaximize("b"); got.MaximizedPaneID != "b" {
		t.Fatalf("ToggleMaximize(b): maximized %q", got.MaximizedPaneID)
	} else if back := got.ToggleMaximize("b"); back.MaximizedPaneID != "" {
		t.Fatalf("ToggleMaximize(b) twice: maximized %q", back.MaximizedPaneID)
	}
	if got := n.ToggleMaximize("nope"); got.MaximizedPaneID != "" {
		t.Fatalf("ToggleMaximize of an unknown pane maximized %q", got.MaximizedPaneID)
	}
	// An empty layout has nothing to maximize.
	if got := (dock.Layout{}).ToggleMaximize(""); got.MaximizedPaneID != "" {
		t.Fatalf("empty layout: maximized %q", got.MaximizedPaneID)
	}
}

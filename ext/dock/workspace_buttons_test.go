package dock_test

import (
	"fmt"
	"sort"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func press(h *matrixtest.Harness, testID string, btn term.MouseButton) bool {
	n := h.FindByTestID(testID)
	if n == nil {
		return false
	}
	x, y := n.Rect.X, n.Rect.Y
	h.Engine().InjectEvent(term.MouseEvent{X: x, Y: y, Button: btn, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: x, Y: y, Button: btn, Action: term.MouseRelease})
	h.Flush()
	return true
}

// layoutShape is what the workspace's buttons change about a layout: which panes there are,
// which of them float and which of those are minimized, and what is maximized. (Not which
// pane is active or on top: any press on a window focuses it.)
func layoutShape(l dock.Layout) string {
	ids := make([]string, 0, len(l.Panes))
	for id := range l.Panes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	floats := make([]string, 0, len(l.Floating))
	for _, fw := range l.Floating {
		floats = append(floats, fmt.Sprintf("%s:%v", fw.PaneID, fw.Minimized))
	}
	sort.Strings(floats)
	return fmt.Sprintf("panes=%v floats=%v max=%q", ids, floats, l.MaximizedPaneID)
}

// The workspace's buttons act on the left button only: a right or middle press on close,
// float, maximize, restore, minimize or a tray item changes nothing.
func TestWorkspaceActionButtonsIgnoreNonLeftButtons(t *testing.T) {
	base := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "b", Title: "B", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "f", Title: "F", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "m", Title: "M", Closable: true, Floatable: true},
	).UndockToFloat("f", term.Rect{X: 30, Y: 5, W: 30, H: 8}).
		UndockToFloat("m", term.Rect{X: 5, Y: 5, W: 20, H: 6})
	var mID, fID string
	for _, fw := range base.Floating {
		if fw.PaneID == "m" {
			mID = fw.ID
		} else {
			fID = fw.ID
		}
	}
	base = base.MinimizeFloating(mID)
	groupID := ""
	var find func(n *dock.Node)
	find = func(n *dock.Node) {
		if n == nil {
			return
		}
		if n.Kind == dock.KindTabs {
			groupID = n.ID
		}
		find(n.First)
		find(n.Second)
	}
	find(base.Root)

	check := func(name string, layout dock.Layout, testID string) {
		t.Helper()
		aw := newTestWorkspace(t, layout, 100, 30)
		defer aw.h.Close()
		before := layoutShape(aw.current)
		for _, btn := range []term.MouseButton{term.MouseRight, term.MouseMiddle} {
			if !press(aw.h, testID, btn) {
				t.Fatalf("%s: %q not found:\n%s", name, testID, aw.h.ScreenText())
			}
			if after := layoutShape(aw.current); after != before {
				t.Errorf("%s: button %v on %s changed the layout\nbefore %s\nafter  %s", name, btn, testID, before, after)
				return
			}
		}
		if !press(aw.h, testID, term.MouseLeft) {
			t.Fatalf("%s: %q not found for the left press", name, testID)
		}
		if after := layoutShape(aw.current); after == before {
			t.Errorf("%s: the left button on %s did nothing", name, testID)
		}
	}
	check("tab close", base, "dock-tab-close-b")
	check("tab float", base, "dock-tab-float-b")
	check("group maximize", base, "dock-group-max-"+groupID)
	check("float minimize", base, "dock-float-min-"+fID)
	check("float close", base, "dock-float-close-"+fID)
	check("tray item", base, "dock-min-item-"+mID)
	check("restore maximize", base.ToggleMaximize("a"), "dock-restore-maximize")
}

// A floating window stays clear of the tray bar at the bottom of the workspace: the bar's row
// is not part of the area windows are kept in.
func TestFloatingWindowsStayAboveTheTrayBar(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A"},
		dock.PaneSpec{ID: "f", Title: "F", Floatable: true},
		dock.PaneSpec{ID: "m", Title: "M", Floatable: true},
	).UndockToFloat("f", term.Rect{X: 10, Y: 22, W: 30, H: 8}). // reaches the last row of a 30-row workspace
									UndockToFloat("m", term.Rect{X: 50, Y: 2, W: 20, H: 6})
	var mID, fID string
	for _, fw := range initial.Floating {
		if fw.PaneID == "m" {
			mID = fw.ID
		} else {
			fID = fw.ID
		}
	}
	aw := newTestWorkspace(t, initial, 100, 30)
	defer aw.h.Close()
	if r := aw.h.FindByTestID("dock-float-" + fID).Rect; r.Y+r.H != 30 {
		t.Fatalf("test setup: without a tray bar the window should reach the bottom row, is %+v", r)
	}

	aw.apply(aw.current.MinimizeFloating(mID)) // the tray bar appears
	bar := aw.h.FindByTestID("dock-min-bar")
	if bar == nil {
		t.Fatalf("no tray bar:\n%s", aw.h.ScreenText())
	}
	win := aw.h.FindByTestID("dock-float-" + fID).Rect
	if win.Y+win.H > bar.Rect.Y {
		t.Fatalf("floating window %+v covers the tray bar at row %d:\n%s", win, bar.Rect.Y, aw.h.ScreenText())
	}
	// Dragged down, it stops at the bar.
	title := aw.h.FindByTestID("dock-float-title-" + fID)
	aw.h.Drag(title.Rect.X+2, title.Rect.Y, title.Rect.X+2, title.Rect.Y+10)
	win = aw.h.FindByTestID("dock-float-" + fID).Rect
	if win.Y+win.H > bar.Rect.Y {
		t.Fatalf("after dragging down, floating window %+v covers the tray bar at row %d", win, bar.Rect.Y)
	}
	if !aw.h.ClickTestID("dock-min-item-" + mID) {
		t.Fatalf("the tray item cannot be clicked")
	}
	if aw.current.Floating[0].Minimized && aw.current.Floating[1].Minimized {
		t.Fatalf("clicking the tray item did not restore the window")
	}
}

// A maximized pane whose floating window is then minimized is not on screen; the workspace
// shows its normal layout (and the tray to get the window back from), not an empty one.
func TestMaximizedPaneInMinimizedFloatDoesNotBlankTheWorkspace(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A"},
		dock.PaneSpec{ID: "f", Title: "F", Floatable: true},
	).UndockToFloat("f", term.Rect{X: 10, Y: 4, W: 30, H: 8})
	fID := initial.Floating[0].ID
	// As a layout arrives from storage or an application's own bookkeeping: maximized and
	// minimized at once.
	initial.MaximizedPaneID = "f"
	initial.Floating[0].Minimized = true

	aw := newTestWorkspace(t, initial, 80, 24)
	defer aw.h.Close()
	if !aw.h.Contains("a=0") {
		t.Fatalf("the tiled layout is hidden behind a maximized pane that is minimized:\n%s", aw.h.ScreenText())
	}
	if aw.h.FindByTestID("dock-min-item-"+fID) == nil {
		t.Fatalf("no tray item to restore the minimized window with:\n%s", aw.h.ScreenText())
	}
}

// Panes floated from the keyboard do not all land on the same spot.
func TestKeyboardFloatedWindowsCascade(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A", Floatable: true},
		dock.PaneSpec{ID: "b", Title: "B", Floatable: true},
		dock.PaneSpec{ID: "c", Title: "C", Floatable: true},
		dock.PaneSpec{ID: "d", Title: "D"},
	)
	var current dock.Layout
	var set func(dock.Layout)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		l, setL := matrix.UseState(c, initial)
		current = l
		set = func(next dock.Layout) { current = next; setL(next) }
		return dock.Workspace(dock.WorkspaceProps{
			Layout:       l,
			EnableKeymap: true,
			OnChange:     func(next dock.Layout) { set(next) },
			RenderPane: func(_ *matrix.Ctx, pane dock.PaneMeta, _ bool) matrix.Node {
				return matrix.Text("body:" + pane.ID)
			},
		})
	}, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	for _, id := range []string{"a", "b", "c"} {
		set(current.SelectTab(id))
		h.Flush()
		if current.ActivePaneID != id {
			t.Fatalf("test setup: active pane is %q, want %q", current.ActivePaneID, id)
		}
		h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
		h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f'})
	}
	if len(current.Floating) != 3 {
		t.Fatalf("%d floating windows after floating three panes: %+v", len(current.Floating), current.Floating)
	}
	seen := map[[2]int]string{}
	for _, fw := range current.Floating {
		at := [2]int{fw.Rect.X, fw.Rect.Y}
		if other, dup := seen[at]; dup {
			t.Fatalf("panes %s and %s were floated onto the same spot %v: %+v", other, fw.PaneID, at, current.Floating)
		}
		seen[at] = fw.PaneID
		if fw.Rect.X < 0 || fw.Rect.Y < 0 || fw.Rect.X+fw.Rect.W > 100 || fw.Rect.Y+fw.Rect.H > 30 {
			t.Fatalf("pane %s was floated outside the workspace: %+v", fw.PaneID, fw.Rect)
		}
	}
}

// The exported bindings, used without a Workspace, cascade as well.
func TestKeymapBindingsFloatCascadesWithoutAWorkspace(t *testing.T) {
	l := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A", Floatable: true},
		dock.PaneSpec{ID: "b", Title: "B", Floatable: true},
		dock.PaneSpec{ID: "d", Title: "D"},
	)
	var float func()
	for _, b := range dock.KeymapBindings(func() dock.Layout { return l }, func(next dock.Layout) { l = next }) {
		if b.ID == "dock.float" {
			float = b.Run
		}
	}
	if float == nil {
		t.Fatal("no dock.float binding")
	}
	l = l.SelectTab("a")
	float()
	l = l.SelectTab("b")
	float()
	if len(l.Floating) != 2 {
		t.Fatalf("floating: %+v", l.Floating)
	}
	if a, b := l.Floating[0].Rect, l.Floating[1].Rect; a.X == b.X && a.Y == b.Y {
		t.Fatalf("both panes were floated at (%d,%d)", a.X, a.Y)
	}
}

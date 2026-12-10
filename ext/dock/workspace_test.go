package dock_test

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func TestWorkspaceSplitterDrag(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "left", Title: "Explorer"},
	).SplitPane("left", dock.SplitHorizontal, dock.PaneSpec{
		ID: "right", Title: "Editor",
	}, false, 0.50).SplitPane("right", dock.SplitVertical, dock.PaneSpec{
		ID: "bottom", Title: "Terminal",
	}, false, 0.50)

	var current dock.Layout
	var setCurrent func(dock.Layout)
	app := func(c *matrix.Ctx) matrix.Node {
		l, setL := matrix.UseState(c, initial)
		current = l
		setCurrent = func(next dock.Layout) {
			current = next
			setL(next)
		}
		return dock.Workspace(dock.WorkspaceProps{
			Layout:   l,
			OnChange: setCurrent,
			RenderPane: func(_ *matrix.Ctx, pane dock.PaneMeta, _ bool) matrix.Node {
				return matrix.Text("body:" + pane.ID)
			},
		})
	}

	h, err := matrixtest.New(app, 80, 24)
	if err != nil {
		t.Fatalf("matrixtest.New: %v", err)
	}
	defer h.Close()

	// Horizontal splitter drag from ~40 to 24 (ratio 0.30).
	hSplitID := current.Root.ID
	hDiv := h.FindByTestID("dock-splitter-" + hSplitID)
	if hDiv == nil {
		t.Fatalf("missing horizontal splitter %q", hSplitID)
	}
	h.Drag(hDiv.Rect.X, hDiv.Rect.Y+4, 24, hDiv.Rect.Y+4)
	if math.Abs(current.Root.Ratio-0.30) > 0.05 {
		t.Fatalf("expected horizontal split ratio near 0.30, got %v", current.Root.Ratio)
	}

	// Vertical splitter drag on right side from y ~12 to y=16.
	vSplitID := current.Root.Second.ID
	vDiv := h.FindByTestID("dock-splitter-" + vSplitID)
	if vDiv == nil {
		t.Fatalf("missing vertical splitter %q", vSplitID)
	}
	h.Drag(vDiv.Rect.X+4, vDiv.Rect.Y, vDiv.Rect.X+4, 16)
	if math.Abs(current.Root.Second.Ratio-0.666) > 0.08 {
		t.Fatalf("expected vertical split ratio near 0.67, got %v", current.Root.Second.Ratio)
	}
}

func TestWorkspaceActivityPreservesTabStateAndIsolatesFocus(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "tab1", Title: "CounterA", Closable: true},
		dock.PaneSpec{ID: "tab2", Title: "CounterB", Closable: true},
	)

	var current dock.Layout
	var setCurrent func(dock.Layout)
	app := func(c *matrix.Ctx) matrix.Node {
		l, setL := matrix.UseState(c, initial)
		current = l
		setCurrent = func(next dock.Layout) {
			current = next
			setL(next)
		}
		return dock.Workspace(dock.WorkspaceProps{
			Layout:   l,
			OnChange: setCurrent,
			RenderPane: func(c *matrix.Ctx, pane dock.PaneMeta, _ bool) matrix.Node {
				count, setCount := matrix.UseState(c, 0)
				focus := matrix.UseFocus(c, matrix.FocusOpts{ID: "focus-" + pane.ID})
				return matrix.Row(
					matrix.HostProps{
						FocusID:   focus.ID,
						Focusable: true,
						TestID:    "inc-" + pane.ID,
						Handlers: matrix.EventHandlers{
							OnClick: func(_ *matrix.SyntheticMouseEvent) {
								setCount(count + 1)
							},
						},
					},
					matrix.Text(fmt.Sprintf("%s=%d focused=%v", pane.ID, count, focus.Focused)),
				)
			},
		})
	}

	h, err := matrixtest.New(app, 60, 12)
	if err != nil {
		t.Fatalf("matrixtest.New: %v", err)
	}
	defer h.Close()

	// Increment tab1 twice.
	if !h.ClickTestID("inc-tab1") {
		t.Fatal("failed clicking inc-tab1")
	}
	if !h.ClickTestID("inc-tab1") {
		t.Fatal("failed clicking inc-tab1")
	}
	if !h.Contains("tab1=2") {
		t.Fatalf("expected tab1=2, got:\n%s", h.ScreenText())
	}

	// Verify tab2 focus ID is NOT in the active focus ring while ActivityHidden.
	h.Press(term.KeyTab)
	if active := h.Engine().ActiveFocusID(); active == "focus-tab2" {
		t.Fatalf("hidden tab2 polluted focus ring! active=%q", active)
	}

	// Switch to tab2 by clicking its tab header.
	if !h.ClickTestID("dock-tab-tab2") {
		t.Fatal("failed clicking dock-tab-tab2")
	}
	if current.ActivePaneID != "tab2" || !h.Contains("tab2=0") {
		t.Fatalf("expected tab2=0 active, active=%q screen:\n%s", current.ActivePaneID, h.ScreenText())
	}

	// Increment tab2 once.
	if !h.ClickTestID("inc-tab2") {
		t.Fatal("failed clicking inc-tab2")
	}
	if !h.Contains("tab2=1") {
		t.Fatalf("expected tab2=1, got:\n%s", h.ScreenText())
	}

	// Switch back to tab1 -> tab1 state MUST still be 2!
	if !h.ClickTestID("dock-tab-tab1") {
		t.Fatal("failed clicking dock-tab-tab1")
	}
	if !h.Contains("tab1=2") {
		t.Fatalf("expected preserved tab1=2 after Activity switch, got:\n%s", h.ScreenText())
	}
}

func TestWorkspaceFloatingLifecycleDragResizeZIndexMinTray(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "ed", Title: "Editor", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "term", Title: "Terminal", Closable: true, Floatable: true, MinW: 16, MinH: 5},
		dock.PaneSpec{ID: "logs", Title: "Logs", Closable: true, Floatable: true},
	)

	var current dock.Layout
	var setCurrent func(dock.Layout)
	app := func(c *matrix.Ctx) matrix.Node {
		l, setL := matrix.UseState(c, initial)
		current = l
		setCurrent = func(next dock.Layout) {
			current = next
			setL(next)
		}
		return dock.Workspace(dock.WorkspaceProps{
			Layout:     l,
			ShowMinBar: true,
			OnChange:   setCurrent,
			RenderPane: func(_ *matrix.Ctx, pane dock.PaneMeta, active bool) matrix.Node {
				return matrix.Text(fmt.Sprintf("pane(%s,active=%v)", pane.ID, active), style.Style{})
			},
		})
	}

	h, err := matrixtest.New(app, 80, 24)
	if err != nil {
		t.Fatalf("matrixtest.New: %v", err)
	}
	defer h.Close()

	// 1) Tear-off "term" via ⧉ button click.
	if !h.ClickTestID("dock-tab-float-term") {
		t.Fatal("missing float button for term")
	}
	if len(current.Floating) != 1 || current.Floating[0].PaneID != "term" {
		t.Fatalf("expected 1 floating window for term, got %+v", current.Floating)
	}
	f1ID := current.Floating[0].ID

	// 2) Move floating window by dragging its titlebar inside workspace interior (stays floating!).
	origRect := current.Floating[0].Rect
	titleNode := h.FindByTestID("dock-float-title-" + f1ID)
	if titleNode == nil {
		t.Fatal("missing floating titlebar")
	}
	h.Drag(titleNode.Rect.X+1, titleNode.Rect.Y, titleNode.Rect.X+7, titleNode.Rect.Y+3)
	if len(current.Floating) != 1 {
		t.Fatalf("expected window to remain floating after interior drag, got %d", len(current.Floating))
	}
	if current.Floating[0].Rect.X != origRect.X+6 || current.Floating[0].Rect.Y != origRect.Y+3 {
		t.Fatalf("expected floating moved by (+6,+3) from %+v, got %+v", origRect, current.Floating[0].Rect)
	}

	// 3) Resize floating window via bottom-right resize handle (◢).
	beforeResize := current.Floating[0].Rect
	resNode := h.FindByTestID("dock-float-resize-" + f1ID)
	if resNode == nil {
		t.Fatal("missing floating resize handle")
	}
	h.Drag(resNode.Rect.X, resNode.Rect.Y, resNode.Rect.X+5, resNode.Rect.Y+2)
	afterResize := current.Floating[0].Rect
	if afterResize.W != beforeResize.W+5 || afterResize.H != beforeResize.H+2 {
		t.Fatalf("expected resized by (+5,+2) from %+v, got %+v", beforeResize, afterResize)
	}

	// 4) Tear-off "logs" too so we have 2 floating windows and test click-to-raise ZIndex.
	if !h.ClickTestID("dock-tab-float-logs") {
		t.Fatal("missing float button for logs")
	}
	if len(current.Floating) != 2 {
		t.Fatalf("expected 2 floating windows, got %d", len(current.Floating))
	}
	// Move f2 partially over the right side of f1, then click f1's exposed left titlebar to raise it above f2!
	setCurrent(current.MoveFloating(current.Floating[1].ID, 42, 10))
	h.Flush()

	z2 := current.Floating[1].ZIndex
	f1Title := h.FindByTestID("dock-float-title-" + f1ID)
	if f1Title == nil {
		t.Fatal("missing f1 titlebar")
	}
	h.Click(f1Title.Rect.X+1, f1Title.Rect.Y)
	if current.Floating[0].ZIndex <= z2 {
		t.Fatalf("expected f1 ZIndex raised above %d, got %d", z2, current.Floating[0].ZIndex)
	}
	if current.Floating[1].ZIndex != z2 {
		t.Fatalf("expected f2 ZIndex unchanged (%d), got %d", z2, current.Floating[1].ZIndex)
	}

	// 5) Minimize f1 via '_' button and verify it appears in bottom dock tray bar & restores on click!
	if !h.ClickTestID("dock-float-min-" + f1ID) {
		t.Fatal("failed clicking minimize on f1")
	}
	if !current.Floating[0].Minimized {
		t.Fatal("expected f1 minimized")
	}
	if h.FindByTestID("dock-min-item-"+f1ID) == nil {
		t.Fatalf("expected minimized chip in tray bar:\n%s", h.ScreenText())
	}
	if !h.ClickTestID("dock-min-item-" + f1ID) {
		t.Fatal("failed clicking restore chip in tray bar")
	}
	if current.Floating[0].Minimized || current.ActivePaneID != "term" {
		t.Fatalf("expected f1 restored and active, got %+v active=%q", current.Floating[0], current.ActivePaneID)
	}

	// 6) Close f1 via '×' button on floating window.
	if !h.ClickTestID("dock-float-close-" + f1ID) {
		t.Fatal("failed clicking close on f1")
	}
	if len(current.Floating) != 1 || current.Panes["term"].ID != "" {
		t.Fatalf("expected term closed, remaining=%+v", current.Floating)
	}
}

func TestWorkspaceDropZonePreviewAndDocking(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "p1", Title: "Alpha", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "p2", Title: "Beta", Closable: true, Floatable: true},
	).SplitPane("p1", dock.SplitHorizontal, dock.PaneSpec{
		ID: "p3", Title: "Gamma", Closable: true, Floatable: true,
	}, false, 0.50)

	var current dock.Layout
	var setCurrent func(dock.Layout)
	app := func(c *matrix.Ctx) matrix.Node {
		l, setL := matrix.UseState(c, initial)
		current = l
		setCurrent = func(next dock.Layout) {
			current = next
			setL(next)
		}
		return dock.Workspace(dock.WorkspaceProps{
			Layout:   l,
			OnChange: setCurrent,
			RenderPane: func(_ *matrix.Ctx, pane dock.PaneMeta, _ bool) matrix.Node {
				return matrix.Text("pane:" + pane.ID)
			},
		})
	}

	h, err := matrixtest.New(app, 80, 24)
	if err != nil {
		t.Fatalf("matrixtest.New: %v", err)
	}
	defer h.Close()

	// Find group 2 ("Gamma") bounds.
	g2ID := current.Root.Second.ID
	g2Node := h.FindByTestID("dock-group-" + g2ID)
	if g2Node == nil {
		t.Fatalf("missing group %q", g2ID)
	}
	g2 := g2Node.Rect

	// Test dragging tab "p2" onto every zone of group 2 (Left, Right, Top, Bottom, Center)
	// verifying live drop-preview Portal appears mid-drag and docks cleanly on release!
	zones := []struct {
		name string
		tx   int
		ty   int
		want string
	}{
		{"left", g2.X + 1, g2.Y + g2.H/2, "Dock Left"},
		{"right", g2.X + g2.W - 2, g2.Y + g2.H/2, "Dock Right"},
		{"top", g2.X + g2.W/2, g2.Y + 1, "Dock Top"},
		{"bottom", g2.X + g2.W/2, g2.Y + g2.H - 2, "Dock Bottom"},
		{"center", g2.X + g2.W/2, g2.Y + g2.H/2, "Add Tab"},
	}

	for _, z := range zones {
		t.Run("tab-drag-"+z.name, func(t *testing.T) {
			// Reset layout to initial before each drag case.
			setCurrent(initial)
			h.Flush()

			tabNode := h.FindByTestID("dock-tab-p2")
			if tabNode == nil {
				t.Fatal("missing dock-tab-p2")
			}
			sx, sy := tabNode.Rect.X+1, tabNode.Rect.Y
			h.Engine().InjectEvent(term.MouseEvent{X: sx, Y: sy, Button: term.MouseLeft, Action: term.MousePress})
			h.Flush()
			h.Engine().InjectEvent(term.MouseEvent{X: z.tx, Y: z.ty, Button: term.MouseLeft, Action: term.MouseDrag})
			h.Flush()

			if preview := h.FindByTestID("dock-drop-preview"); preview == nil || !h.Contains(z.want) {
				t.Fatalf("expected live drop preview %q during drag, screen:\n%s", z.want, h.ScreenText())
			}

			h.Engine().InjectEvent(term.MouseEvent{X: z.tx, Y: z.ty, Button: term.MouseLeft, Action: term.MouseRelease})
			h.Flush()

			if h.FindByTestID("dock-drop-preview") != nil {
				t.Fatal("expected drop preview cleared after release")
			}
			if err := current.Validate(); err != nil {
				t.Fatalf("post-drop Validate: %v", err)
			}
			if current.ActivePaneID != "p2" {
				t.Fatalf("expected p2 active after drop, got %q", current.ActivePaneID)
			}
			if z.name == "center" {
				if len(current.Root.Second.Tabs) != 2 {
					t.Fatalf("expected p2 merged into g2 tabs, got %+v", current.Root.Second.Tabs)
				}
			} else {
				if current.Root.Second.Kind != dock.KindSplit {
					t.Fatalf("expected g2 split into KindSplit after %s drop, got %+v", z.name, current.Root.Second)
				}
			}
		})
	}

	// Test drag-to-tear-off: drag p2 straight down from tab bar into group 1's center past tear-off threshold.
	setCurrent(initial)
	h.Flush()
	tabNode := h.FindByTestID("dock-tab-p2")
	sx, sy := tabNode.Rect.X+1, tabNode.Rect.Y
	h.Engine().InjectEvent(term.MouseEvent{X: sx, Y: sy, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: sx, Y: sy + 8, Button: term.MouseLeft, Action: term.MouseDrag})
	h.Flush()
	if h.FindByTestID("dock-tearoff-preview") == nil {
		t.Fatalf("expected tear-off preview Portal during drag, screen:\n%s", h.ScreenText())
	}
	h.Engine().InjectEvent(term.MouseEvent{X: sx, Y: sy + 8, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	if len(current.Floating) != 1 || current.Floating[0].PaneID != "p2" {
		t.Fatalf("expected p2 torn off to float, got %+v", current.Floating)
	}

	// Test snap-to-edge docking of floating window by dragging titlebar to screen edge (x=0).
	fID := current.Floating[0].ID
	ft := h.FindByTestID("dock-float-title-" + fID)
	h.Engine().InjectEvent(term.MouseEvent{X: ft.Rect.X + 1, Y: ft.Rect.Y, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: 0, Y: 10, Button: term.MouseLeft, Action: term.MouseDrag})
	h.Flush()
	if h.FindByTestID("dock-drop-preview") == nil || !h.Contains("Dock Left") {
		t.Fatalf("expected snap-to-edge Dock Left preview, screen:\n%s", h.ScreenText())
	}
	h.Engine().InjectEvent(term.MouseEvent{X: 0, Y: 10, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	if len(current.Floating) != 0 {
		t.Fatalf("expected floating window docked back on edge release, got %+v", current.Floating)
	}

	// Test dock-back button (⊞) single click & drag-to-dock.
	setCurrent(current.UndockToFloat("p2", term.Rect{X: 18, Y: 4, W: 28, H: 10}))
	h.Flush()
	fID = current.Floating[0].ID
	if !h.ClickTestID("dock-float-dock-" + fID) {
		t.Fatal("failed clicking dock-back ⊞ button")
	}
	if len(current.Floating) != 0 {
		t.Fatalf("expected floating window docked back on ⊞ click, got %+v", current.Floating)
	}

	// Test dragging ⊞ dock-back handle onto ZoneRight of remaining group.
	setCurrent(initial.UndockToFloat("p2", term.Rect{X: 10, Y: 4, W: 26, H: 9}))
	h.Flush()
	fID = current.Floating[0].ID
	dockBtn := h.FindByTestID("dock-float-dock-" + fID)
	if dockBtn == nil {
		t.Fatal("missing dock-float-dock button")
	}
	g2Node = h.FindByTestID("dock-group-" + current.Root.Second.ID)
	dropX, dropY := g2Node.Rect.X+g2Node.Rect.W-2, g2Node.Rect.Y+g2Node.Rect.H/2
	h.Engine().InjectEvent(term.MouseEvent{X: dockBtn.Rect.X, Y: dockBtn.Rect.Y, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: dropX, Y: dropY, Button: term.MouseLeft, Action: term.MouseDrag})
	h.Flush()
	if h.FindByTestID("dock-drop-preview") == nil || !h.Contains("Dock Right") {
		t.Fatalf("expected Dock Right preview when dragging ⊞, screen:\n%s", h.ScreenText())
	}
	h.Engine().InjectEvent(term.MouseEvent{X: dropX, Y: dropY, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	if len(current.Floating) != 0 || current.Root.Second.Kind != dock.KindSplit {
		t.Fatalf("expected floating docked right via ⊞ drag, layout=%+v", current)
	}

	// Test Shift+drag floating titlebar onto ZoneCenter + clicking unfocused pane body to focus.
	setCurrent(initial.UndockToFloat("p2", term.Rect{X: 10, Y: 4, W: 26, H: 9}))
	h.Flush()
	fID = current.Floating[0].ID
	ft = h.FindByTestID("dock-float-title-" + fID)
	g2Node = h.FindByTestID("dock-group-" + current.Root.Second.ID)
	cx, cy := g2Node.Rect.X+g2Node.Rect.W/2, g2Node.Rect.Y+g2Node.Rect.H/2
	h.Engine().InjectEvent(term.MouseEvent{X: ft.Rect.X + 1, Y: ft.Rect.Y, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: cx, Y: cy, Button: term.MouseLeft, Action: term.MouseDrag, Mod: term.ModShift})
	h.Flush()
	if h.FindByTestID("dock-drop-preview") == nil || !h.Contains("Add Tab") {
		t.Fatalf("expected Add Tab preview on Shift+drag titlebar, screen:\n%s", h.ScreenText())
	}
	h.Engine().InjectEvent(term.MouseEvent{X: cx, Y: cy, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	if len(current.Floating) != 0 || current.ActivePaneID != "p2" {
		t.Fatalf("expected docked center on Shift+drag release, layout=%+v", current)
	}
	// Clicking inside unfocused pane p1's body focuses p1.
	if !h.ClickTestID("dock-pane-p1") || current.ActivePaneID != "p1" {
		t.Fatalf("expected clicking dock-pane-p1 to activate p1, active=%q", current.ActivePaneID)
	}
}

func TestWorkspaceMaximizeRestoreAndKeymap(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "ed", Title: "Editor", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "cfg", Title: "Config", Closable: true, Floatable: true},
	).SplitPane("ed", dock.SplitHorizontal, dock.PaneSpec{
		ID: "term", Title: "Terminal", Closable: true, Floatable: true,
	}, false, 0.50)

	var current dock.Layout
	app := func(c *matrix.Ctx) matrix.Node {
		l, setL := matrix.UseState(c, initial)
		current = l
		return dock.Workspace(dock.WorkspaceProps{
			Layout:       l,
			EnableKeymap: true,
			OnChange: func(next dock.Layout) {
				current = next
				setL(next)
			},
			RenderPane: func(_ *matrix.Ctx, pane dock.PaneMeta, active bool) matrix.Node {
				return matrix.Text(fmt.Sprintf("content:%s:%v", pane.ID, active))
			},
		})
	}

	h, err := matrixtest.New(app, 80, 20)
	if err != nil {
		t.Fatalf("matrixtest.New: %v", err)
	}
	defer h.Close()

	// Select "ed" first, then click maximize button on first group.
	h.ClickTestID("dock-tab-ed")
	firstGrpID := current.Root.First.ID
	if !h.ClickTestID("dock-group-max-" + firstGrpID) {
		t.Fatal("failed clicking maximize button")
	}
	if current.MaximizedPaneID != "ed" || !h.Contains("MAXIMIZED") {
		t.Fatalf("expected ed maximized, state=%q screen:\n%s", current.MaximizedPaneID, h.ScreenText())
	}
	if h.Contains("content:term") {
		t.Fatal("expected other panes hidden while maximized")
	}

	// Restore via banner button.
	if !h.ClickTestID("dock-restore-maximize") {
		t.Fatal("failed clicking restore maximize button")
	}
	if current.MaximizedPaneID != "" || !h.Contains("content:term") {
		t.Fatalf("expected layout restored, max=%q screen:\n%s", current.MaximizedPaneID, h.ScreenText())
	}

	// Keymap: alt+] / alt+[ next/prev tab in active group.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: ']', Mod: term.ModAlt})
	if current.ActivePaneID != "cfg" {
		t.Fatalf("expected alt+] to switch to cfg, got %q", current.ActivePaneID)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '[', Mod: term.ModAlt})
	if current.ActivePaneID != "ed" {
		t.Fatalf("expected alt+[ to switch back to ed, got %q", current.ActivePaneID)
	}

	// Keymap: ctrl+tab / ctrl+shift+tab cycle panes.
	h.SendKey(term.KeyEvent{Key: term.KeyTab, Mod: term.ModCtrl})
	if current.ActivePaneID != "term" {
		t.Fatalf("expected ctrl+tab to cycle to term, got %q", current.ActivePaneID)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyTab, Mod: term.ModCtrl | term.ModShift})
	if current.ActivePaneID != "ed" {
		t.Fatalf("expected ctrl+shift+tab to cycle back to ed, got %q", current.ActivePaneID)
	}

	// Keymap: ctrl+w m (maximize toggle).
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'm'})
	if current.MaximizedPaneID != "ed" {
		t.Fatalf("expected ctrl+w m to maximize ed, got %q", current.MaximizedPaneID)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'm'})
	if current.MaximizedPaneID != "" {
		t.Fatalf("expected ctrl+w m again to restore, got %q", current.MaximizedPaneID)
	}

	// Keymap: ctrl+w f (float toggle).
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f'})
	if len(current.Floating) != 1 || current.Floating[0].PaneID != "ed" {
		t.Fatalf("expected ctrl+w f to float ed, got %+v", current.Floating)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f'})
	if len(current.Floating) != 0 {
		t.Fatalf("expected ctrl+w f again to dock ed back, got %+v", current.Floating)
	}

	// Keymap: ctrl+w c (close active pane).
	closing := current.ActivePaneID
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'c'})
	if _, ok := current.Panes[closing]; ok {
		t.Fatalf("expected ctrl+w c to close %q", closing)
	}

	// Also verify close button '×' on tiled tab works and empty workspace renders cleanly when all closed.
	for len(current.Panes) > 0 {
		id := current.ActivePaneID
		if !h.ClickTestID("dock-tab-close-" + id) {
			t.Fatalf("failed clicking close on %q", id)
		}
	}
	if !strings.Contains(h.ScreenText(), "Empty Workspace") {
		t.Fatalf("expected Empty Workspace placeholder, got:\n%s", h.ScreenText())
	}
}

func TestWorkspaceNilRenderPaneFallback(t *testing.T) {
	initial := dock.NewLayout(dock.PaneSpec{ID: "solo", Title: "FallbackPane"})
	app := func(c *matrix.Ctx) matrix.Node {
		return dock.Workspace(dock.WorkspaceProps{
			Layout: initial,
		})
	}
	h, err := matrixtest.New(app, 40, 8)
	if err != nil {
		t.Fatalf("matrixtest.New: %v", err)
	}
	defer h.Close()
	if !h.Contains("FallbackPane") {
		t.Fatalf("expected default fallback title rendered, got:\n%s", h.ScreenText())
	}
}

func TestWorkspaceMaximizePreservesStateAndMidDragCleanup(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "ed", Title: "Editor", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "cfg", Title: "Config", Closable: true, Floatable: true},
	).SplitPane("ed", dock.SplitHorizontal, dock.PaneSpec{
		ID: "term", Title: "Terminal", Closable: true, Floatable: true,
	}, false, 0.50).SplitPane("term", dock.SplitVertical, dock.PaneSpec{
		ID: "flt", Title: "Floating", Closable: true, Floatable: true,
	}, false, 0.50).UndockToFloat("flt", term.Rect{X: 45, Y: 10, W: 26, H: 8})

	var current dock.Layout
	var setCurrent func(dock.Layout)
	app := func(c *matrix.Ctx) matrix.Node {
		l, setL := matrix.UseState(c, initial)
		current = l
		setCurrent = func(next dock.Layout) {
			current = next
			setL(next)
		}
		return dock.Workspace(dock.WorkspaceProps{
			Layout:     l,
			ShowMinBar: true,
			OnChange:   setCurrent,
			RenderPane: func(c *matrix.Ctx, pane dock.PaneMeta, _ bool) matrix.Node {
				count, setCount := matrix.UseState(c, 0)
				return matrix.Row(
					matrix.HostProps{
						TestID: "pane-inc-" + pane.ID,
						Handlers: matrix.EventHandlers{
							OnClick: func(_ *matrix.SyntheticMouseEvent) {
								setCount(count + 1)
							},
						},
					},
					matrix.Text(fmt.Sprintf("state:%s=%d", pane.ID, count)),
				)
			},
		})
	}

	h, err := matrixtest.New(app, 80, 22)
	if err != nil {
		t.Fatalf("matrixtest.New: %v", err)
	}
	defer h.Close()

	// Increment ed=2, cfg=1, term=3, flt=4.
	h.ClickTestID("pane-inc-ed")
	h.ClickTestID("pane-inc-ed")
	h.ClickTestID("dock-tab-cfg")
	h.ClickTestID("pane-inc-cfg")
	h.ClickTestID("dock-tab-ed")
	h.ClickTestID("pane-inc-term")
	h.ClickTestID("pane-inc-term")
	h.ClickTestID("pane-inc-term")
	h.ClickTestID("pane-inc-flt")
	h.ClickTestID("pane-inc-flt")
	h.ClickTestID("pane-inc-flt")
	h.ClickTestID("pane-inc-flt")
	if !h.Contains("state:ed=2") || !h.Contains("state:term=3") || !h.Contains("state:flt=4") {
		t.Fatalf("unexpected initial pane counts:\n%s", h.ScreenText())
	}

	// Maximize tiled "ed": ed MUST preserve state=2 and increment to 4 while maximized!
	setCurrent(current.MaximizePane("ed"))
	h.Flush()
	if !h.Contains("state:ed=2") || h.Contains("state:term=3") || h.Contains("state:flt=4") {
		t.Fatalf("expected ed=2 preserved and other panes hidden while maximized:\n%s", h.ScreenText())
	}
	h.ClickTestID("pane-inc-ed")
	h.ClickTestID("pane-inc-ed")
	if !h.Contains("state:ed=4") {
		t.Fatalf("expected ed incremented to 4 while maximized:\n%s", h.ScreenText())
	}

	// Restore: ed MUST stay 4, term MUST stay 3, flt MUST stay 4, cfg MUST stay 1!
	if !h.ClickTestID("dock-restore-maximize") {
		t.Fatal("missing dock-restore-maximize")
	}
	if !h.Contains("state:ed=4") || !h.Contains("state:term=3") || !h.Contains("state:flt=4") {
		t.Fatalf("expected all pane states preserved after restore:\n%s", h.ScreenText())
	}
	h.ClickTestID("dock-tab-cfg")
	if !h.Contains("state:cfg=1") {
		t.Fatalf("expected background tab cfg=1 preserved across maximize/restore:\n%s", h.ScreenText())
	}

	// Also maximize floating pane "flt": preserves flt=4, increments to 5, restores with all preserved!
	setCurrent(current.MaximizePane("flt"))
	h.Flush()
	if !h.Contains("state:flt=4") || h.Contains("state:ed=4") {
		t.Fatalf("expected floating flt=4 preserved when maximized:\n%s", h.ScreenText())
	}
	h.ClickTestID("pane-inc-flt")
	h.ClickTestID("dock-restore-maximize")
	if !h.Contains("state:flt=5") || !h.Contains("state:term=3") {
		t.Fatalf("expected floating and tiled state preserved after float restore:\n%s", h.ScreenText())
	}

	// Mid-drag cleanup: start dragging tab "cfg" to produce drop preview, then close "cfg" mid-drag!
	tabCfg := h.FindByTestID("dock-tab-cfg")
	gTerm := h.FindByTestID("dock-group-" + current.Root.Second.ID)
	sx, sy := tabCfg.Rect.X+1, tabCfg.Rect.Y
	tx, ty := gTerm.Rect.X+gTerm.Rect.W/2, gTerm.Rect.Y+gTerm.Rect.H/2
	h.Engine().InjectEvent(term.MouseEvent{X: sx, Y: sy, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: tx, Y: ty, Button: term.MouseLeft, Action: term.MouseDrag})
	h.Flush()
	if h.FindByTestID("dock-drop-preview") == nil {
		t.Fatalf("expected drop preview active before mid-drag close")
	}
	setCurrent(current.ClosePane("cfg"))
	h.Flush()
	if h.FindByTestID("dock-drop-preview") != nil {
		t.Fatalf("expected mid-drag preview cleared after dragged pane closed")
	}
	// Release after close must be a clean no-op.
	h.Engine().InjectEvent(term.MouseEvent{X: tx, Y: ty, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	if _, ok := current.Panes["cfg"]; ok {
		t.Fatal("stale release resurrected closed pane")
	}

	// Mid-drag splitter unmount cleanup.
	splitID := current.Root.ID
	div := h.FindByTestID("dock-splitter-" + splitID)
	h.Engine().InjectEvent(term.MouseEvent{X: div.Rect.X, Y: div.Rect.Y + 2, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	setCurrent(current.ClosePane("term"))
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: div.Rect.X + 5, Y: div.Rect.Y + 2, Button: term.MouseLeft, Action: term.MouseDrag})
	h.Engine().InjectEvent(term.MouseEvent{X: div.Rect.X + 5, Y: div.Rect.Y + 2, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()

	// Mid-drag floating dock handle cleanup + drag-to-dock on empty workspace.
	fID := current.Floating[0].ID
	dockBtn := h.FindByTestID("dock-float-dock-" + fID)
	h.Engine().InjectEvent(term.MouseEvent{X: dockBtn.Rect.X, Y: dockBtn.Rect.Y, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	// Close the last tiled pane "ed" so Root becomes nil while dragging floating dock handle!
	setCurrent(current.ClosePane("ed"))
	h.Flush()
	if current.Root != nil {
		t.Fatalf("expected empty Root, got %+v", current.Root)
	}
	// Dragging and releasing on empty workspace (now Root == nil) docks flt as new root via ZoneNone!
	dockBtn = h.FindByTestID("dock-float-dock-" + fID)
	h.Engine().InjectEvent(term.MouseEvent{X: dockBtn.Rect.X, Y: dockBtn.Rect.Y, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: 20, Y: 10, Button: term.MouseLeft, Action: term.MouseDrag})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: 20, Y: 10, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	if current.Root == nil || len(current.Floating) != 0 || current.ActivePaneID != "flt" {
		t.Fatalf("expected empty-workspace drag-dock to dock flt as root, root=%+v floating=%+v active=%q",
			current.Root, current.Floating, current.ActivePaneID)
	}
}

// paneSlotRect returns where the Workspace must show paneID's body on screen in layout l: the
// body of its tab group below the tab bar, the inside of its floating window's frame between
// title bar and resize footer, or the workspace below the banner while maximized.
func paneSlotRect(t *testing.T, h *matrixtest.Harness, l dock.Layout, paneID string) term.Rect {
	t.Helper()
	var r term.Rect
	switch {
	case l.MaximizedPaneID == paneID:
		ws := h.FindByTestID("dock-workspace").Rect
		r = term.Rect{X: ws.X, Y: ws.Y + 1, W: ws.W, H: ws.H - 1}
	case testGroupOf(l, paneID) != nil:
		g := h.FindByTestID("dock-group-" + testGroupOf(l, paneID).ID).Rect
		r = term.Rect{X: g.X, Y: g.Y + 1, W: g.W, H: g.H - 1}
	default:
		for _, fw := range l.Floating {
			if fw.PaneID == paneID {
				f := h.FindByTestID("dock-float-" + fw.ID).Rect
				r = term.Rect{X: f.X + 1, Y: f.Y + 2, W: f.W - 2, H: f.H - 4}
			}
		}
	}
	r.W, r.H = max(0, r.W), max(0, r.H)
	return r
}

// Random sequences of layout operations and terminal resizes: after every step each visible
// pane body is mounted exactly over its group's or window's slot, and keeps the state it had
// when it was last shown (its body is never remounted by a change of layout shape).
func TestWorkspacePaneBodiesFollowSlotsAndKeepStateUnderRandomOperations(t *testing.T) {
	for seed := 0; seed < 10; seed++ {
		rng := rand.New(rand.NewSource(int64(seed)))
		aw := newTestWorkspace(t, dock.NewLayout(
			dock.PaneSpec{ID: "p0", Title: "P0", Closable: true, Floatable: true},
			dock.PaneSpec{ID: "p1", Title: "P1", Closable: true, Floatable: true},
		), 100, 30)
		next := 2
		counts := map[string]int{}
		for step := 0; step < 30; step++ {
			l := aw.current
			panes := testPaneSet(l)
			pane := panes[rng.Intn(len(panes))]
			group := ""
			if g := testGroupOf(l, panes[rng.Intn(len(panes))]); g != nil {
				group = g.ID
			}
			float := ""
			if len(l.Floating) > 0 {
				float = l.Floating[rng.Intn(len(l.Floating))].ID
			}
			spec := dock.PaneSpec{ID: fmt.Sprintf("p%d", next), Closable: true, Floatable: true}
			var desc string
			switch op := rng.Intn(13); op {
			case 0, 1:
				next++
				desc = "split " + pane
				l = l.SplitPane(pane, dock.SplitDir(rng.Intn(2)), spec, rng.Intn(2) == 0, 0.3+rng.Float64()*0.4)
			case 2:
				next++
				desc = "add tab to " + group
				l = l.AddTab(group, spec, rng.Intn(2) == 0)
			case 3:
				desc = "select " + pane
				l = l.SelectTab(pane)
			case 4:
				zone := dock.DropZone(1 + rng.Intn(5))
				desc = fmt.Sprintf("move %s to %s %v", pane, group, zone)
				l = l.MoveTab(pane, group, zone)
			case 5:
				if len(panes) > 3 {
					desc = "close " + pane
					l = l.ClosePane(pane)
				}
			case 6:
				desc = "float " + pane
				l = l.UndockToFloat(pane, term.Rect{X: rng.Intn(90), Y: rng.Intn(25), W: 14 + rng.Intn(40), H: 5 + rng.Intn(20)})
			case 7:
				desc = "dock " + float
				l = l.DockFloating(float, group, dock.DropZone(1+rng.Intn(5)))
			case 8:
				desc = "toggle maximize " + pane
				l = l.ToggleMaximize(pane)
			case 9:
				desc = "minimize " + float
				l = l.MinimizeFloating(float)
			case 10:
				desc = "restore " + float
				l = l.RestoreFloating(float)
			default:
				w, hgt := 10+rng.Intn(110), 6+rng.Intn(34)
				desc = fmt.Sprintf("resize %dx%d", w, hgt)
				aw.h.Resize(w, hgt)
			}
			aw.apply(l)
			l = aw.current
			where := fmt.Sprintf("seed %d step %d (%s)", seed, step, desc)

			vis := testVisiblePanes(l)
			visible := make([]string, 0, len(vis))
			for pid := range vis {
				visible = append(visible, pid)
			}
			sort.Strings(visible)
			for _, pid := range visible {
				body := aw.h.FindByTestID("dock-pane-" + pid)
				if body == nil {
					t.Fatalf("%s: visible pane %s not mounted\n%s", where, pid, aw.h.ScreenText())
				}
				if want := paneSlotRect(t, aw.h, l, pid); body.Rect != want {
					t.Fatalf("%s: pane %s body at %+v, slot at %+v\nlayout=%s\n%s", where, pid, body.Rect, want, mustEncode(l), aw.h.ScreenText())
				}
				if n, ok := counts[pid]; ok && aw.h.FindByText(fmt.Sprintf("%s=%d", pid, n)) == nil {
					t.Fatalf("%s: pane %s lost its state (want %s=%d)\nlayout=%s\n%s", where, pid, pid, n, mustEncode(l), aw.h.ScreenText())
				}
			}
			// Click some visible counters; a click may land on a window covering the pane, so
			// read back which counter it reached.
			for _, pid := range visible {
				if _, ok := counts[pid]; !ok {
					counts[pid] = 0
				}
				if rng.Intn(2) == 0 {
					continue
				}
				aw.h.ClickTestID("count-" + pid)
				for _, q := range visible {
					if aw.h.FindByText(fmt.Sprintf("%s=%d", q, counts[q]+1)) != nil {
						counts[q]++
					}
				}
			}
		}
		aw.h.Close()
	}
}

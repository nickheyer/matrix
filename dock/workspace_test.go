package dock_test

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/dock"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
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

	h, err := harness.New(app, 80, 24)
	if err != nil {
		t.Fatalf("harness.New: %v", err)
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

	h, err := harness.New(app, 80, 24)
	if err != nil {
		t.Fatalf("harness.New: %v", err)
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

	h, err := harness.New(app, 80, 24)
	if err != nil {
		t.Fatalf("harness.New: %v", err)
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

	h, err := harness.New(app, 80, 20)
	if err != nil {
		t.Fatalf("harness.New: %v", err)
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
	h, err := harness.New(app, 40, 8)
	if err != nil {
		t.Fatalf("harness.New: %v", err)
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

	h, err := harness.New(app, 80, 22)
	if err != nil {
		t.Fatalf("harness.New: %v", err)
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
func paneSlotRect(t *testing.T, h *harness.Harness, l dock.Layout, paneID string) term.Rect {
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

func testGroupOf(l dock.Layout, pane string) *dock.Node {
	var found *dock.Node
	var walk func(n *dock.Node)
	walk = func(n *dock.Node) {
		if n == nil || found != nil {
			return
		}
		if n.Kind == dock.KindTabs {
			for _, p := range n.Tabs {
				if p == pane {
					found = n
				}
			}
			return
		}
		walk(n.First)
		walk(n.Second)
	}
	walk(l.Root)
	return found
}

func press(h *harness.Harness, testID string, btn term.MouseButton) bool {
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

// testWorkspace mounts a controlled Workspace whose panes are click counters ("<id>=<n>").
type testWorkspace struct {
	h       *harness.Harness
	current dock.Layout
	set     func(dock.Layout)
	renders map[string]*atomic.Int64
	overlay func(c *matrix.Ctx) matrix.Node
}

func newTestWorkspace(t *testing.T, initial dock.Layout, w, hgt int) *testWorkspace {
	t.Helper()
	aw := &testWorkspace{renders: map[string]*atomic.Int64{}}
	for id := range initial.Panes {
		aw.renders[id] = &atomic.Int64{}
	}
	app := func(c *matrix.Ctx) matrix.Node {
		l, setL := matrix.UseState(c, initial)
		aw.current = l
		aw.set = func(next dock.Layout) {
			aw.current = next
			setL(next)
		}
		// A stable render prop, as a React app would pass with useCallback.
		renderPane := matrix.UseCallback(c, func(c *matrix.Ctx, pane dock.PaneMeta, _ bool) matrix.Node {
			if r := aw.renders[pane.ID]; r != nil {
				r.Add(1)
			}
			n, setN := matrix.UseState(c, 0)
			return matrix.Box(
				matrix.HostProps{
					TestID: "count-" + pane.ID,
					Handlers: matrix.EventHandlers{OnClick: func(*matrix.SyntheticMouseEvent) {
						setN(n + 1)
					}},
				},
				matrix.Text(fmt.Sprintf("%s=%d", pane.ID, n)),
			)
		}, matrix.OnMount)
		var extra matrix.Node
		if aw.overlay != nil {
			extra = matrix.FC0(aw.overlay)
		}
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			dock.Workspace(dock.WorkspaceProps{
				Layout:     l,
				OnChange:   func(next dock.Layout) { aw.set(next) },
				RenderPane: renderPane,
			}),
			extra,
		)
	}
	h, err := harness.New(app, w, hgt)
	if err != nil {
		t.Fatal(err)
	}
	aw.h = h
	return aw
}

func (aw *testWorkspace) apply(next dock.Layout) {
	aw.set(next)
	aw.h.Flush()
}

// Moving a splitter or a floating window does not re-render the bodies of panes whose
// props did not change; the per-move cost must not grow with every pane on screen.
func TestDragDoesNotRerenderUnchangedPanes(t *testing.T) {
	l := dock.NewLayout(dock.PaneSpec{ID: "p0", Title: "P0"})
	for i := 1; i < 8; i++ {
		l = l.SplitPane(fmt.Sprintf("p%d", i-1), dock.SplitDir((i+1)%2), dock.PaneSpec{ID: fmt.Sprintf("p%d", i), Title: fmt.Sprintf("P%d", i)}, false, 0.5)
	}
	l = l.AddTab(testGroupOf(l, "p0").ID, dock.PaneSpec{ID: "hidden", Title: "Hidden"}, false)
	aw := newTestWorkspace(t, l, 120, 40)
	defer aw.h.Close()
	before := map[string]int64{}
	for id, r := range aw.renders {
		before[id] = r.Load()
	}
	div := aw.h.FindByTestID("dock-splitter-" + aw.current.Root.ID)
	x, y := div.Rect.X, div.Rect.Y+2
	aw.h.Engine().InjectEvent(term.MouseEvent{X: x, Y: y, Button: term.MouseLeft, Action: term.MousePress})
	aw.h.Flush()
	for i := 1; i <= 10; i++ {
		aw.h.Engine().InjectEvent(term.MouseEvent{X: x - i, Y: y, Button: term.MouseLeft, Action: term.MouseDrag})
		aw.h.Flush()
	}
	aw.h.Engine().InjectEvent(term.MouseEvent{X: x - 10, Y: y, Button: term.MouseLeft, Action: term.MouseRelease})
	aw.h.Flush()
	if aw.current.Root.Ratio >= 0.5 {
		t.Fatalf("splitter did not move: ratio %v", aw.current.Root.Ratio)
	}
	total := int64(0)
	for id, r := range aw.renders {
		total += r.Load() - before[id]
	}
	if total != 0 {
		var parts []string
		for id, r := range aw.renders {
			parts = append(parts, fmt.Sprintf("%s:%d", id, r.Load()-before[id]))
		}
		t.Fatalf("10 splitter moves re-rendered unchanged pane bodies %d times (%s)", total, strings.Join(parts, " "))
	}
}

// Tiny and degenerate viewports never panic and never produce negative geometry.
func TestTinyViewportsAreSafe(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A", MinW: 30, MinH: 10, Floatable: true},
		dock.PaneSpec{ID: "f", Title: "F", MinW: 40, MinH: 12, Floatable: true},
	).SplitPane("a", dock.SplitHorizontal, dock.PaneSpec{ID: "b", Title: "B", MinW: 30}, false, 0.5).
		UndockToFloat("f", term.Rect{X: 5, Y: 5, W: 40, H: 12})
	aw := newTestWorkspace(t, initial, 80, 24)
	defer aw.h.Close()
	for _, size := range [][2]int{{10, 5}, {3, 2}, {1, 1}, {2, 30}, {120, 1}} {
		aw.h.Resize(size[0], size[1])
		if div := aw.h.FindByTestID("dock-splitter-" + aw.current.Root.ID); div != nil {
			aw.h.Drag(div.Rect.X, div.Rect.Y, div.Rect.X+50, div.Rect.Y)
			aw.h.Drag(div.Rect.X, div.Rect.Y, -5, div.Rect.Y)
		}
		if err := aw.current.Validate(); err != nil {
			t.Fatalf("%v: %v", size, err)
		}
		if fw := aw.h.FindByTestID("dock-float-" + aw.current.Floating[0].ID); fw != nil && (fw.Rect.W < 0 || fw.Rect.H < 0) {
			t.Fatalf("%v: negative floating geometry %+v", size, fw.Rect)
		}
	}
}

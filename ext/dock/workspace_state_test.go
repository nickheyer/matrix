package dock_test

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// testWorkspace mounts a controlled Workspace whose panes are click counters ("<id>=<n>").
type testWorkspace struct {
	h       *matrixtest.Harness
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
	h, err := matrixtest.New(app, w, hgt)
	if err != nil {
		t.Fatal(err)
	}
	aw.h = h
	return aw
}

func (aw *testWorkspace) bump(t *testing.T, id string, times int) {
	t.Helper()
	for i := 0; i < times; i++ {
		if !aw.h.ClickTestID("count-" + id) {
			t.Fatalf("pane %q not clickable:\n%s", id, aw.h.ScreenText())
		}
	}
}

func (aw *testWorkspace) apply(next dock.Layout) {
	aw.set(next)
	aw.h.Flush()
}

func (aw *testWorkspace) expect(t *testing.T, what string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !aw.h.Contains(w) {
			t.Fatalf("%s: expected %q on screen, layout=%s\n%s", what, w, mustEncode(aw.current), aw.h.ScreenText())
		}
	}
}

// Pane bodies keep their component state when the tree around them is restructured: closing
// a sibling collapses its split, splitting wraps the group, tabs move between groups, panes
// float and dock back. Each case starts from a fresh workspace with a=3, c=2, d=1.
func TestPaneStateSurvivesLayoutRestructuring(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "b", Title: "B", Closable: true, Floatable: true},
	).SplitPane("a", dock.SplitHorizontal, dock.PaneSpec{ID: "c", Title: "C", Closable: true, Floatable: true}, false, 0.5).
		SplitPane("c", dock.SplitVertical, dock.PaneSpec{ID: "d", Title: "D", Closable: true, Floatable: true}, false, 0.5).
		SelectTab("a")
	cases := []struct {
		name  string
		op    func(l dock.Layout) dock.Layout
		after func(l dock.Layout) dock.Layout
		want  []string
	}{
		{"close sibling collapses split", func(l dock.Layout) dock.Layout { return l.ClosePane("d") }, nil, []string{"a=3", "c=2"}},
		{"split wraps group", func(l dock.Layout) dock.Layout {
			return l.SplitPane("a", dock.SplitVertical, dock.PaneSpec{ID: "e", Title: "E"}, true, 0.5)
		}, nil, []string{"a=3", "c=2", "d=1", "e=0"}},
		{"move tab into another group", func(l dock.Layout) dock.Layout {
			return l.MoveTab("c", testGroupOf(l, "a").ID, dock.ZoneCenter)
		}, nil, []string{"c=2", "d=1"}},
		{"move tab onto another group's edge", func(l dock.Layout) dock.Layout {
			return l.MoveTab("d", testGroupOf(l, "a").ID, dock.ZoneLeft)
		}, nil, []string{"a=3", "c=2", "d=1"}},
		{"float pane", func(l dock.Layout) dock.Layout {
			return l.UndockToFloat("c", term.Rect{X: 10, Y: 5, W: 30, H: 10})
		}, nil, []string{"a=3", "c=2", "d=1"}},
		{"float and dock back", func(l dock.Layout) dock.Layout {
			return l.UndockToFloat("c", term.Rect{X: 10, Y: 5, W: 30, H: 10})
		}, func(l dock.Layout) dock.Layout {
			return l.DockFloating(l.Floating[0].ID, testGroupOf(l, "a").ID, dock.ZoneBottom)
		}, []string{"a=3", "c=2", "d=1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			aw := newTestWorkspace(t, initial, 100, 30)
			defer aw.h.Close()
			aw.bump(t, "a", 3)
			aw.bump(t, "c", 2)
			aw.bump(t, "d", 1)
			aw.expect(t, "setup", "a=3", "c=2", "d=1")
			aw.apply(tc.op(aw.current))
			if tc.after != nil {
				aw.apply(tc.after(aw.current))
			}
			aw.expect(t, tc.name, tc.want...)
		})
	}
}

// The same through the mouse: dragging a tab onto another group's edge.
func TestPaneStateSurvivesTabDrag(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "Alpha", Floatable: true},
		dock.PaneSpec{ID: "b", Title: "Beta", Floatable: true},
	).SplitPane("a", dock.SplitHorizontal, dock.PaneSpec{ID: "c", Title: "Gamma"}, false, 0.5).SelectTab("b")
	aw := newTestWorkspace(t, initial, 90, 24)
	defer aw.h.Close()
	aw.bump(t, "b", 4)
	aw.bump(t, "c", 2)

	tab := aw.h.FindByTestID("dock-tab-b")
	grp := aw.h.FindByTestID("dock-group-" + testGroupOf(aw.current, "c").ID)
	if tab == nil || grp == nil {
		t.Fatal("missing tab or target group")
	}
	tx, ty := grp.Rect.X+grp.Rect.W/2, grp.Rect.Y+grp.Rect.H-2
	aw.h.Engine().InjectEvent(term.MouseEvent{X: tab.Rect.X + 1, Y: tab.Rect.Y, Button: term.MouseLeft, Action: term.MousePress})
	aw.h.Flush()
	aw.h.Engine().InjectEvent(term.MouseEvent{X: tx, Y: ty, Button: term.MouseLeft, Action: term.MouseDrag})
	aw.h.Flush()
	aw.h.Engine().InjectEvent(term.MouseEvent{X: tx, Y: ty, Button: term.MouseLeft, Action: term.MouseRelease})
	aw.h.Flush()
	if g := testGroupOf(aw.current, "b"); g == nil || len(g.Tabs) != 1 {
		t.Fatalf("drag did not dock b into its own group: %s", mustEncode(aw.current))
	}
	aw.expect(t, "after dragging b below c", "b=4", "c=2")
}

// A floating window stays reachable (its title bar on screen) after the terminal shrinks.
func TestFloatingWindowStaysInViewportAfterResize(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A", Floatable: true},
		dock.PaneSpec{ID: "f", Title: "Float", Floatable: true},
	).UndockToFloat("f", term.Rect{X: 60, Y: 16, W: 30, H: 8})
	aw := newTestWorkspace(t, initial, 100, 30)
	defer aw.h.Close()
	fid := aw.current.Floating[0].ID

	for _, size := range [][2]int{{50, 14}, {20, 8}, {8, 4}} {
		aw.h.Resize(size[0], size[1])
		title := aw.h.FindByTestID("dock-float-title-" + fid)
		if title == nil {
			t.Fatalf("%dx%d: floating title bar not mounted", size[0], size[1])
		}
		r := title.Rect
		if r.X < 0 || r.Y < 0 || r.Y >= size[1] || r.X >= size[0] || r.W <= 0 {
			t.Fatalf("%dx%d: floating title bar %+v is off screen", size[0], size[1], r)
		}
	}

	// Back to a size that fits: the window is grabbed where it is shown and dragged.
	aw.h.Resize(50, 14)
	title := aw.h.FindByTestID("dock-float-title-" + fid)
	shown := aw.h.FindByTestID("dock-float-" + fid).Rect
	aw.h.Drag(title.Rect.X+1, title.Rect.Y, title.Rect.X, title.Rect.Y-1)
	got := aw.current.Floating[0].Rect
	if got.X != shown.X-1 || got.Y != shown.Y-1 {
		t.Fatalf("dragging the shown window by (-1,-1) from %+v moved the model to %+v", shown, got)
	}
}

// Floating windows stay below application overlays (dialogs at z 500 and the dock's own drop
// preview) however many times the user brings windows to the front.
func TestFloatingZOrderStaysBelowOverlays(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A", Floatable: true},
		dock.PaneSpec{ID: "f", Title: "F1", Floatable: true},
		dock.PaneSpec{ID: "g", Title: "F2", Floatable: true},
	).UndockToFloat("f", term.Rect{X: 2, Y: 2, W: 30, H: 10}).
		UndockToFloat("g", term.Rect{X: 6, Y: 4, W: 30, H: 10})
	aw := newTestWorkspace(t, initial, 80, 24)
	defer aw.h.Close()
	aw.overlay = func(c *matrix.Ctx) matrix.Node {
		return matrix.Portal(matrix.PortalProps{ZIndex: 500}, matrix.Box(
			matrix.HostProps{Style: style.Style{Position: style.PositionAbsolute, Left: style.IntPtr(8), Top: style.IntPtr(6),
				Width: style.Cells(12), Height: style.Cells(1), BG: style.RGB(200, 0, 0)}},
			matrix.Text("MODAL_DIALOG"),
		))
	}
	aw.apply(aw.current)
	if !aw.h.Contains("MODAL_DIALOG") {
		t.Fatalf("precondition: dialog above floating windows:\n%s", aw.h.ScreenText())
	}
	// A long session of clicking between two windows.
	for i := 0; i < 400; i++ {
		aw.set(aw.current.FocusFloating(aw.current.Floating[i%2].ID))
	}
	aw.h.Flush()
	if !aw.h.Contains("MODAL_DIALOG") {
		t.Fatalf("after 400 window focus changes a floating window covers the z=500 dialog (z=%d,%d):\n%s",
			aw.current.Floating[0].ZIndex, aw.current.Floating[1].ZIndex, aw.h.ScreenText())
	}
	// Window stacking still follows ZIndex.
	top := aw.current.Floating[0]
	if aw.current.Floating[1].ZIndex > top.ZIndex {
		top = aw.current.Floating[1]
	}
	if cell := aw.h.FindByTestID("dock-float-title-" + top.ID); cell == nil {
		t.Fatal("missing top window")
	}
	if !strings.Contains(aw.h.ScreenText(), aw.current.Panes[top.PaneID].Title) {
		t.Fatalf("top window title hidden:\n%s", aw.h.ScreenText())
	}
}

// Dragging a splitter respects the panes' minimum sizes on both sides.
func TestSplitterDragRespectsPaneMinimumSizes(t *testing.T) {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "left", Title: "Left", MinW: 24},
	).SplitPane("left", dock.SplitHorizontal, dock.PaneSpec{ID: "right", Title: "Right", MinW: 30}, false, 0.5).
		SplitPane("right", dock.SplitVertical, dock.PaneSpec{ID: "bottom", Title: "Bottom", MinH: 8}, false, 0.5)
	aw := newTestWorkspace(t, initial, 100, 30)
	defer aw.h.Close()

	div := aw.h.FindByTestID("dock-splitter-" + aw.current.Root.ID)
	aw.h.Drag(div.Rect.X, div.Rect.Y+3, 95, div.Rect.Y+3)
	if r := aw.h.FindByTestID("dock-pane-right").Rect; r.W < 30 {
		t.Fatalf("right pane (MinW 30) squeezed to width %d", r.W)
	}
	div = aw.h.FindByTestID("dock-splitter-" + aw.current.Root.ID)
	aw.h.Drag(div.Rect.X, div.Rect.Y+3, 2, div.Rect.Y+3)
	if r := aw.h.FindByTestID("dock-pane-left").Rect; r.W < 24 {
		t.Fatalf("left pane (MinW 24) squeezed to width %d", r.W)
	}
	vdiv := aw.h.FindByTestID("dock-splitter-" + aw.current.Root.Second.ID)
	aw.h.Drag(vdiv.Rect.X+3, vdiv.Rect.Y, vdiv.Rect.X+3, 28)
	if r := aw.h.FindByTestID("dock-group-" + aw.current.Root.Second.Second.ID).Rect; r.H < 8 {
		t.Fatalf("bottom group (pane MinH 8) squeezed to height %d", r.H)
	}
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

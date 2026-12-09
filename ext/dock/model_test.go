package dock_test

import (
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"testing"

	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/term"
)

// testVisiblePanes returns the panes the workspace actually shows: the active tab of every
// tiled group and every non-minimized floating window, or only the maximized pane.
func testVisiblePanes(l dock.Layout) map[string]bool {
	vis := map[string]bool{}
	if l.MaximizedPaneID != "" {
		vis[l.MaximizedPaneID] = true
		return vis
	}
	var walk func(n *dock.Node)
	walk = func(n *dock.Node) {
		if n == nil {
			return
		}
		if n.Kind == dock.KindTabs {
			if n.ActiveTab >= 0 && n.ActiveTab < len(n.Tabs) {
				vis[n.Tabs[n.ActiveTab]] = true
			}
			return
		}
		walk(n.First)
		walk(n.Second)
	}
	walk(l.Root)
	for _, fw := range l.Floating {
		if !fw.Minimized {
			vis[fw.PaneID] = true
		}
	}
	return vis
}

func testPaneSet(l dock.Layout) []string {
	var ids []string
	var walk func(n *dock.Node)
	walk = func(n *dock.Node) {
		if n == nil {
			return
		}
		if n.Kind == dock.KindTabs {
			ids = append(ids, n.Tabs...)
			return
		}
		walk(n.First)
		walk(n.Second)
	}
	walk(l.Root)
	for _, fw := range l.Floating {
		ids = append(ids, fw.PaneID)
	}
	sort.Strings(ids)
	return ids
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

func testCheckLayout(t *testing.T, step int, desc string, prevJSON []byte, prev, l dock.Layout) {
	t.Helper()
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("step %d %s: %s\nprev=%s\nnext=%s", step, desc, fmt.Sprintf(format, args...), prevJSON, mustEncode(l))
	}
	if err := l.Validate(); err != nil {
		fail("Validate: %v", err)
	}
	// Ops never mutate their receiver.
	if after := mustEncode(prev); string(after) != string(prevJSON) {
		fail("receiver mutated:\nbefore=%s\nafter=%s", prevJSON, after)
	}
	if !reflect.DeepEqual(l, l.Normalize()) {
		fail("Normalize not idempotent")
	}
	dec, err := dock.DecodeLayout(mustEncode(l))
	if err != nil || !reflect.DeepEqual(l, dec) {
		fail("JSON round trip: err=%v", err)
	}
	// The globally active pane is one the user can see.
	vis := testVisiblePanes(l)
	if l.ActivePaneID != "" && !vis[l.ActivePaneID] {
		fail("ActivePaneID %q is not visible (visible=%v)", l.ActivePaneID, vis)
	}
	if len(vis) > 0 && l.ActivePaneID == "" {
		fail("visible panes but no active pane")
	}
}

func mustEncode(l dock.Layout) []byte {
	b, err := dock.EncodeLayout(l)
	if err != nil {
		panic(err)
	}
	return b
}

// TestRandomOperationSequences drives long random sequences of every layout operation and
// of the standard keymap actions (including invalid and stale IDs) and checks structural,
// referential, immutability, round-trip, conservation and visibility invariants after each.
func TestRandomOperationSequences(t *testing.T) {
	seeds := 300
	steps := 120
	if testing.Short() {
		seeds = 40
	}
	for seed := 0; seed < seeds; seed++ {
		rng := rand.New(rand.NewSource(int64(seed)))
		l := dock.NewLayout(
			dock.PaneSpec{ID: "p0", Title: "P0", Closable: true, Floatable: true, MinW: rng.Intn(20)},
			dock.PaneSpec{ID: "p1", Title: "P1", Closable: true, Floatable: true},
		)
		next := 2
		var bindings = dock.KeymapBindings(func() dock.Layout { return l }, func(n dock.Layout) { l = n })
		for step := 0; step < steps; step++ {
			prev := l
			prevJSON := mustEncode(prev)
			prevPanes := testPaneSet(prev)
			panes := append(testPaneSet(prev), "ghost", "")
			pane := panes[rng.Intn(len(panes))]
			var groups []string
			var splits []string
			var walk func(n *dock.Node)
			walk = func(n *dock.Node) {
				if n == nil {
					return
				}
				if n.Kind == dock.KindTabs {
					groups = append(groups, n.ID)
					return
				}
				splits = append(splits, n.ID)
				walk(n.First)
				walk(n.Second)
			}
			walk(prev.Root)
			groups = append(groups, "ghost-group", "")
			splits = append(splits, "ghost-split")
			group := groups[rng.Intn(len(groups))]
			split := splits[rng.Intn(len(splits))]
			floats := []string{"ghost-float"}
			for _, fw := range prev.Floating {
				floats = append(floats, fw.ID)
			}
			float := floats[rng.Intn(len(floats))]
			zone := dock.DropZone(rng.Intn(7))
			added := ""
			removed := ""
			desc := ""

			switch op := rng.Intn(22); op {
			case 0:
				added = fmt.Sprintf("p%d", next)
				next++
				desc = fmt.Sprintf("SplitPane(%q, +%s)", pane, added)
				l = prev.SplitPane(pane, dock.SplitDir(rng.Intn(3)), dock.PaneSpec{ID: added, Title: added, Closable: true, Floatable: true, MinH: rng.Intn(8)}, rng.Intn(2) == 0, rng.Float64())
			case 1:
				added = fmt.Sprintf("p%d", next)
				next++
				desc = fmt.Sprintf("AddTab(%q, +%s)", group, added)
				l = prev.AddTab(group, dock.PaneSpec{ID: added, Title: added, Closable: true, Floatable: true}, rng.Intn(2) == 0)
			case 2:
				desc = fmt.Sprintf("SelectTab(%q)", pane)
				l = prev.SelectTab(pane)
			case 3:
				desc = fmt.Sprintf("SelectTabInGroup(%q)", group)
				l = prev.SelectTabInGroup(group, rng.Intn(6)-1)
			case 4:
				desc = fmt.Sprintf("MoveTab(%q, %q, %v)", pane, group, zone)
				l = prev.MoveTab(pane, group, zone)
			case 5:
				removed = pane
				desc = fmt.Sprintf("ClosePane(%q)", pane)
				l = prev.ClosePane(pane)
			case 6:
				desc = fmt.Sprintf("UndockToFloat(%q)", pane)
				l = prev.UndockToFloat(pane, term.Rect{X: rng.Intn(90) - 5, Y: rng.Intn(30) - 3, W: rng.Intn(50), H: rng.Intn(20)})
			case 7:
				desc = fmt.Sprintf("DockFloating(%q, %q, %v)", float, group, zone)
				l = prev.DockFloating(float, group, zone)
			case 8:
				desc = fmt.Sprintf("ResizeSplit(%q)", split)
				l = prev.ResizeSplit(split, rng.Float64()*1.4-0.2)
			case 9:
				desc = fmt.Sprintf("MoveFloating(%q)", float)
				l = prev.MoveFloating(float, rng.Intn(100)-10, rng.Intn(40)-10)
			case 10:
				desc = fmt.Sprintf("ResizeFloating(%q)", float)
				l = prev.ResizeFloating(float, rng.Intn(60)-5, rng.Intn(30)-5)
			case 11:
				desc = fmt.Sprintf("FocusFloating(%q)", float)
				l = prev.FocusFloating(float)
			case 12:
				desc = fmt.Sprintf("MinimizeFloating(%q)", float)
				l = prev.MinimizeFloating(float)
			case 13:
				desc = fmt.Sprintf("RestoreFloating(%q)", float)
				l = prev.RestoreFloating(float)
			case 14:
				desc = fmt.Sprintf("MaximizePane(%q)", pane)
				l = prev.MaximizePane(pane)
			case 15:
				desc = "RestoreMaximize"
				l = prev.RestoreMaximize()
			case 16:
				desc = fmt.Sprintf("ToggleMaximize(%q)", pane)
				l = prev.ToggleMaximize(pane)
			case 17:
				d := rng.Intn(5) - 2
				desc = fmt.Sprintf("CyclePane(%d)", d)
				l = prev.CyclePane(d)
			case 18:
				desc = "NextTab"
				l = prev.NextTab()
			case 19:
				desc = "PrevTab"
				l = prev.PrevTab()
			case 20:
				b := bindings[rng.Intn(len(bindings))]
				desc = "keymap " + b.ID
				if b.ID == "dock.close" {
					if meta, ok := prev.Panes[prev.ActivePaneID]; ok && meta.Closable {
						removed = prev.ActivePaneID
					}
				}
				b.Run()
			case 21:
				desc = "Normalize"
				l = prev.Normalize()
			}

			testCheckLayout(t, step, fmt.Sprintf("seed %d %s", seed, desc), prevJSON, prev, l)

			// Pane conservation: only the op's own pane may appear or disappear.
			want := map[string]bool{}
			for _, p := range prevPanes {
				want[p] = true
			}
			got := testPaneSet(l)
			gotSet := map[string]bool{}
			for _, p := range got {
				if gotSet[p] {
					t.Fatalf("seed %d step %d %s: pane %q duplicated", seed, step, desc, p)
				}
				gotSet[p] = true
			}
			for p := range want {
				if !gotSet[p] && p != removed {
					t.Fatalf("seed %d step %d %s: pane %q lost\nprev=%s\nnext=%s", seed, step, desc, p, prevJSON, mustEncode(l))
				}
			}
			for p := range gotSet {
				if !want[p] && p != added {
					t.Fatalf("seed %d step %d %s: pane %q appeared from nowhere", seed, step, desc, p)
				}
			}
			if removed != "" && removed != "ghost" && want[removed] && gotSet[removed] {
				t.Fatalf("seed %d step %d %s: closed pane still present", seed, step, desc)
			}
			if len(l.Panes) != len(got) {
				t.Fatalf("seed %d step %d %s: Panes map has %d entries for %d placed panes", seed, step, desc, len(l.Panes), len(got))
			}
		}
	}
}

// Maximizing a background tab and restoring must leave the focused pane visible: commands that
// act on the active pane (close, float) must never hit a pane the user cannot see.
func TestMaximizeBackgroundTabKeepsActivePaneVisible(t *testing.T) {
	l := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A", Closable: true},
		dock.PaneSpec{ID: "b", Title: "B", Closable: true},
	)
	if l.Root.Tabs[l.Root.ActiveTab] != "a" {
		t.Fatalf("precondition: a visible")
	}
	r := l.MaximizePane("b").RestoreMaximize()
	visible := r.Root.Tabs[r.Root.ActiveTab]
	if r.ActivePaneID != visible {
		t.Fatalf("after maximize/restore of background tab b, ActivePaneID=%q but the visible tab is %q", r.ActivePaneID, visible)
	}
	var cur dock.Layout = r
	for _, b := range dock.KeymapBindings(func() dock.Layout { return cur }, func(n dock.Layout) { cur = n }) {
		if b.ID == "dock.close" {
			b.Run()
		}
	}
	if _, ok := cur.Panes[visible]; ok {
		t.Fatalf("close-active-pane closed an invisible pane instead of visible %q; panes=%v", visible, cur.Panes)
	}
}

// While a pane is maximized it is the only visible pane, so switching tabs or cycling must not
// move focus onto a pane hidden behind it.
func TestFocusChangesWhileMaximizedStayVisible(t *testing.T) {
	base := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A"},
		dock.PaneSpec{ID: "b", Title: "B"},
	).SplitPane("a", dock.SplitHorizontal, dock.PaneSpec{ID: "c", Title: "C"}, false, 0.5).SelectTab("a")
	m := base.MaximizePane("a")
	for name, got := range map[string]dock.Layout{
		"NextTab":   m.NextTab(),
		"PrevTab":   m.PrevTab(),
		"CyclePane": m.CyclePane(1),
		"SelectTab": m.SelectTab("c"),
	} {
		vis := testVisiblePanes(got)
		if !vis[got.ActivePaneID] {
			t.Fatalf("%s while maximized: ActivePaneID %q is hidden (maximized=%q)", name, got.ActivePaneID, got.MaximizedPaneID)
		}
	}
}

// Next/previous tab acts on the active pane's tab group. When the active pane is a floating
// window there is no such group: the tiled layout and the focus must stay untouched.
func TestNextTabWithFloatingFocusIsNoOp(t *testing.T) {
	l := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A", Floatable: true},
		dock.PaneSpec{ID: "b", Title: "B", Floatable: true},
		dock.PaneSpec{ID: "f", Title: "F", Floatable: true},
	).UndockToFloat("f", term.Rect{X: 2, Y: 2, W: 30, H: 10})
	if l.ActivePaneID != "f" {
		t.Fatalf("precondition: floating f active, got %q", l.ActivePaneID)
	}
	for name, got := range map[string]dock.Layout{"NextTab": l.NextTab(), "PrevTab": l.PrevTab()} {
		if got.ActivePaneID != "f" || got.Root.ActiveTab != l.Root.ActiveTab {
			t.Fatalf("%s with floating focus changed tiled group tab %d->%d and focus f->%q",
				name, l.Root.ActiveTab, got.Root.ActiveTab, got.ActivePaneID)
		}
	}
}

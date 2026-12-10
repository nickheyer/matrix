package dock_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func floatOf(t *testing.T, l dock.Layout, paneID string) dock.FloatingWindow {
	t.Helper()
	for _, fw := range l.Floating {
		if fw.PaneID == paneID {
			return fw
		}
	}
	t.Fatalf("pane %q is not floating", paneID)
	return dock.FloatingWindow{}
}

func groupOf(n *dock.Node, paneID string) *dock.Node {
	if n == nil {
		return nil
	}
	if n.Kind == dock.KindTabs {
		for _, id := range n.Tabs {
			if id == paneID {
				return n
			}
		}
		return nil
	}
	if g := groupOf(n.First, paneID); g != nil {
		return g
	}
	return groupOf(n.Second, paneID)
}

func treeAndEditor() dock.Layout {
	return dock.NewLayout(dock.PaneSpec{ID: "editor", Title: "main.go", Floatable: true}).
		SplitPane("editor", dock.SplitHorizontal, dock.PaneSpec{ID: "tree", Title: "Explorer"}, true, 0.3)
}

// A window docked back without a named target returns to where its pane was floated from.
func TestRedockFloatingReturnsThePaneHome(t *testing.T) {
	t.Run("sole tab of its group: the split comes back", func(t *testing.T) {
		before := treeAndEditor()
		floated := before.UndockToFloat("editor", term.Rect{X: 10, Y: 2, W: 30, H: 8})
		if floated.Root == nil || floated.Root.Kind != dock.KindTabs {
			t.Fatalf("test setup: floating the editor should leave the tree group alone at the root, got %+v", floated.Root)
		}
		got := floated.RedockFloating(floatOf(t, floated, "editor").ID)
		if len(got.Floating) != 0 {
			t.Fatalf("the window is still floating: %+v", got.Floating)
		}
		root := got.Root
		if root == nil || root.Kind != dock.KindSplit || root.Direction != dock.SplitHorizontal || root.Ratio != before.Root.Ratio {
			t.Fatalf("root after redock = %+v, want the horizontal split at ratio %v back", root, before.Root.Ratio)
		}
		if groupOf(root.First, "tree") == nil || groupOf(root.Second, "editor") == nil {
			t.Fatalf("tree and editor are not back on their sides: first=%+v second=%+v", root.First, root.Second)
		}
		if got.ActivePaneID != "editor" {
			t.Fatalf("active pane = %q, want the docked one", got.ActivePaneID)
		}
	})

	t.Run("one tab of several: back into its group", func(t *testing.T) {
		l := treeAndEditor().AddTab(groupOf(treeAndEditor().Root, "editor").ID, dock.PaneSpec{ID: "readme", Title: "README.md", Floatable: true}, true)
		home := groupOf(l.Root, "readme").ID
		floated := l.UndockToFloat("readme", term.Rect{X: 4, Y: 2, W: 30, H: 8})
		got := floated.RedockFloating(floatOf(t, floated, "readme").ID)
		if g := groupOf(got.Root, "readme"); g == nil || g.ID != home || groupOf(got.Root, "editor") != g {
			t.Fatalf("readme is not back in the editor group %q: %+v", home, got.Root)
		}
	})

	t.Run("nothing of home left: the first group", func(t *testing.T) {
		floated := treeAndEditor().UndockToFloat("editor", term.Rect{X: 10, Y: 2, W: 30, H: 8})
		fw := floatOf(t, floated, "editor")
		// the node the editor stood beside is replaced by a new one
		gone := floated.SplitPane("tree", dock.SplitVertical, dock.PaneSpec{ID: "log", Title: "Log"}, false, 0.5).ClosePane("tree")
		got := gone.RedockFloating(fw.ID)
		if len(got.Floating) != 0 || groupOf(got.Root, "editor") == nil {
			t.Fatalf("the window was not docked at all: %+v / %+v", got.Floating, got.Root)
		}
	})

	t.Run("never tiled, unknown and empty ids", func(t *testing.T) {
		l := treeAndEditor()
		l.Panes["note"] = dock.PaneMeta{ID: "note", Title: "Note", Floatable: true}
		l.Floating = append(l.Floating, dock.FloatingWindow{ID: "f-note", PaneID: "note", Rect: term.Rect{X: 2, Y: 2, W: 20, H: 6}})
		got := l.RedockFloating("f-note")
		if len(got.Floating) != 0 || groupOf(got.Root, "note") == nil {
			t.Fatalf("a window that never was tiled was not docked: %+v", got)
		}
		same := l.Normalize()
		for _, id := range []string{"", "no-such-window"} {
			if got := l.RedockFloating(id); len(got.Floating) != len(same.Floating) {
				t.Fatalf("RedockFloating(%q) changed the floating windows", id)
			}
		}
	})

	t.Run("home survives JSON", func(t *testing.T) {
		floated := treeAndEditor().UndockToFloat("editor", term.Rect{X: 10, Y: 2, W: 30, H: 8})
		data, err := dock.EncodeLayout(floated)
		if err != nil {
			t.Fatal(err)
		}
		back, err := dock.DecodeLayout(data)
		if err != nil {
			t.Fatal(err)
		}
		got := back.RedockFloating(floatOf(t, back, "editor").ID)
		if got.Root == nil || got.Root.Kind != dock.KindSplit || groupOf(got.Root.Second, "editor") == nil {
			t.Fatalf("a decoded layout docked the editor to %+v, want its split back", got.Root)
		}
	})
}

// The window's dock button and the float key put a pane back where it came from, not into
// whichever tab group is first in the tree (an editor among the explorer's tabs).
func TestWorkspaceDockButtonAndFloatKeyReturnThePaneHome(t *testing.T) {
	var cur dock.Layout
	initial := treeAndEditor().SelectTab("editor")
	app := func(c *matrix.Ctx) matrix.Node {
		l, setL := matrix.UseState(c, initial)
		cur = l
		return dock.Workspace(dock.WorkspaceProps{
			Layout:       l,
			OnChange:     setL,
			EnableKeymap: true,
			RenderPane: func(_ *matrix.Ctx, p dock.PaneMeta, _ bool) matrix.Node {
				return matrix.Text("pane:" + p.ID)
			},
		})
	}
	h, err := matrixtest.New(app, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	home := func(phase string) {
		t.Helper()
		if len(cur.Floating) != 0 {
			t.Fatalf("[%s] still floating: %+v", phase, cur.Floating)
		}
		if cur.Root == nil || cur.Root.Kind != dock.KindSplit || groupOf(cur.Root.First, "tree") == nil || groupOf(cur.Root.Second, "editor") == nil {
			t.Fatalf("[%s] the editor is not back beside the tree: %+v", phase, cur.Root)
		}
	}

	// ctrl+w f floats the active pane, and again brings it home
	chord := func() {
		h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
		h.Type("f")
	}
	chord()
	if len(cur.Floating) != 1 || cur.Floating[0].PaneID != "editor" {
		t.Fatalf("ctrl+w f did not float the editor: %+v", cur.Floating)
	}
	chord()
	home("float key")

	// the window's dock button, clicked
	chord()
	if len(cur.Floating) != 1 {
		t.Fatalf("ctrl+w f did not float the editor again: %+v", cur.Floating)
	}
	if !press(h, "dock-float-dock-"+cur.Floating[0].ID, term.MouseLeft) {
		t.Fatalf("no dock button on the floating window:\n%s", h.ScreenText())
	}
	home("dock button")
}

package dock_test

import (
	"sort"

	"github.com/nickheyer/matrix/dock"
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

func mustEncode(l dock.Layout) []byte {
	b, err := dock.EncodeLayout(l)
	if err != nil {
		panic(err)
	}
	return b
}

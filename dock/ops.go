package dock

import (
	"math"
	"slices"

	"github.com/nickheyer/matrix/term"
)

// NewLayout creates a normalized single-group tabbed Layout containing panes.
// Empty pane IDs are assigned deterministic identifiers and the first pane becomes active.
func NewLayout(panes ...PaneSpec) Layout {
	l := Layout{
		Panes:      make(map[string]PaneMeta, len(panes)),
		NextZIndex: defaultBaseZIndex,
	}
	if len(panes) == 0 {
		return l.Normalize()
	}

	ids := newIDAllocator()
	for _, p := range panes {
		ids.reserve(p.ID)
	}
	tabs := make([]string, 0, len(panes))
	seen := make(map[string]bool, len(panes))
	for _, p := range panes {
		if p.ID == "" {
			p.ID = ids.alloc("pane")
		}
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		l.Panes[p.ID] = p
		tabs = append(tabs, p.ID)
	}
	if len(tabs) > 0 {
		l.Root = &Node{
			ID:        "group-1",
			Kind:      KindTabs,
			Tabs:      tabs,
			ActiveTab: 0,
		}
		l.ActivePaneID = tabs[0]
	}
	return l.Normalize()
}

// SplitPane splits the tab group containing targetPaneID along dir, placing newPane in a new
// adjacent group (before target when before is true, otherwise after) with split ratio.
func (l Layout) SplitPane(targetPaneID string, dir SplitDir, newPane PaneSpec, before bool, ratio float64) Layout {
	out := l.Normalize()
	if !dir.valid() {
		dir = SplitHorizontal
	}
	if ratio == 0 {
		ratio = defaultSplitRatio
	} else {
		ratio = clampSplitRatio(ratio)
	}

	paneIDs := newIDAllocator()
	for id := range out.Panes {
		paneIDs.reserve(id)
	}
	if newPane.ID == "" {
		newPane.ID = paneIDs.alloc("pane")
	} else if _, exists := out.Panes[newPane.ID]; exists {
		return out
	}

	treeIDs := newIDAllocator()
	treeIDs.reserveTreeIDs(out.Root)

	if out.Root == nil {
		out.Panes[newPane.ID] = newPane
		out.Root = &Node{
			ID:        treeIDs.alloc("group"),
			Kind:      KindTabs,
			Tabs:      []string{newPane.ID},
			ActiveTab: 0,
		}
		out.ActivePaneID = newPane.ID
		return out.Normalize()
	}

	// Without an explicit target the new pane goes next to the active pane, or next to the first
	// group when the active pane has none (it is a floating window).
	explicitTarget := targetPaneID != ""
	if !explicitTarget {
		targetPaneID = out.ActivePaneID
	}
	targetGroup := findGroupByPane(out.Root, targetPaneID)
	if targetGroup == nil && !explicitTarget {
		targetGroup = firstTabGroup(out.Root)
	}
	if targetGroup == nil {
		return out
	}

	out.Panes[newPane.ID] = newPane
	newGroup := &Node{
		ID:        treeIDs.alloc("group"),
		Kind:      KindTabs,
		Tabs:      []string{newPane.ID},
		ActiveTab: 0,
	}
	splitNode := wrapGroupInSplit(treeIDs.alloc("split"), targetGroup, newGroup, dir, before, ratio)
	out.Root = replaceTreeNode(out.Root, targetGroup, splitNode)
	out.ActivePaneID = newPane.ID
	return out.Normalize()
}

// AddTab appends pane to the tab group identified by groupID (or the active/first group
// when groupID is empty) and optionally activates it.
func (l Layout) AddTab(groupID string, pane PaneSpec, activate bool) Layout {
	out := l.Normalize()
	paneIDs := newIDAllocator()
	for id := range out.Panes {
		paneIDs.reserve(id)
	}
	if pane.ID == "" {
		pane.ID = paneIDs.alloc("pane")
	} else if _, exists := out.Panes[pane.ID]; exists {
		return out
	}

	treeIDs := newIDAllocator()
	treeIDs.reserveTreeIDs(out.Root)

	if out.Root == nil {
		out.Panes[pane.ID] = pane
		out.Root = &Node{
			ID:        treeIDs.alloc("group"),
			Kind:      KindTabs,
			Tabs:      []string{pane.ID},
			ActiveTab: 0,
		}
		out.ActivePaneID = pane.ID
		return out.Normalize()
	}

	var target *Node
	if groupID != "" {
		target = findGroupByID(out.Root, groupID)
	} else {
		target = findGroupByPane(out.Root, out.ActivePaneID)
		if target == nil {
			target = firstTabGroup(out.Root)
		}
	}
	if target == nil {
		return out
	}

	out.Panes[pane.ID] = pane
	target.Tabs = append(target.Tabs, pane.ID)
	if activate {
		target.ActiveTab = len(target.Tabs) - 1
		out.ActivePaneID = pane.ID
	}
	return out.Normalize()
}

// SelectTab activates paneID in its containing tab group (or focuses it if floating).
func (l Layout) SelectTab(paneID string) Layout {
	out := l.Normalize()
	if paneID == "" {
		return out
	}
	if grp := findGroupByPane(out.Root, paneID); grp != nil {
		for i, pid := range grp.Tabs {
			if pid == paneID {
				grp.ActiveTab = i
				out.ActivePaneID = paneID
				return out.Normalize()
			}
		}
	}
	for _, fw := range out.Floating {
		if fw.PaneID == paneID {
			return out.FocusFloating(fw.ID)
		}
	}
	return out
}

// SelectTabInGroup activates tab index idx inside tab group groupID.
func (l Layout) SelectTabInGroup(groupID string, idx int) Layout {
	out := l.Normalize()
	grp := findGroupByID(out.Root, groupID)
	if grp == nil || len(grp.Tabs) == 0 {
		return out
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(grp.Tabs) {
		idx = len(grp.Tabs) - 1
	}
	grp.ActiveTab = idx
	out.ActivePaneID = grp.Tabs[idx]
	return out.Normalize()
}

// MoveTab moves paneID into or adjacent to targetGroupID according to zone.
func (l Layout) MoveTab(paneID string, targetGroupID string, zone DropZone) Layout {
	out := l.Normalize()
	if paneID == "" || zone == ZoneNone || !zone.valid() {
		return out
	}

	// If paneID is currently floating, dock it into targetGroupID.
	for _, fw := range out.Floating {
		if fw.PaneID == paneID {
			return out.DockFloating(fw.ID, targetGroupID, zone)
		}
	}

	srcGroup := findGroupByPane(out.Root, paneID)
	if srcGroup == nil {
		return out
	}
	targetGroup := findGroupByID(out.Root, targetGroupID)
	if targetGroup == nil {
		return out
	}

	if srcGroup == targetGroup {
		if zone == ZoneCenter {
			return out.SelectTab(paneID)
		}
		if len(srcGroup.Tabs) <= 1 {
			return out
		}
	}

	removeTabFromGroup(srcGroup, paneID)
	treeIDs := newIDAllocator()
	treeIDs.reserveTreeIDs(out.Root)

	if zone == ZoneCenter {
		targetGroup.Tabs = append(targetGroup.Tabs, paneID)
		targetGroup.ActiveTab = len(targetGroup.Tabs) - 1
	} else {
		dir, before := dropZoneToSplit(zone)
		newGroup := &Node{
			ID:        treeIDs.alloc("group"),
			Kind:      KindTabs,
			Tabs:      []string{paneID},
			ActiveTab: 0,
		}
		splitNode := wrapGroupInSplit(treeIDs.alloc("split"), targetGroup, newGroup, dir, before, defaultSplitRatio)
		out.Root = replaceTreeNode(out.Root, targetGroup, splitNode)
	}

	out.ActivePaneID = paneID
	return out.Normalize()
}

// ClosePane removes paneID and its metadata from whichever tiled tab group or floating window owns it.
func (l Layout) ClosePane(paneID string) Layout {
	out := l.Normalize()
	if paneID == "" {
		return out
	}

	if grp := findGroupByPane(out.Root, paneID); grp != nil {
		removeTabFromGroup(grp, paneID)
		delete(out.Panes, paneID)
		if out.MaximizedPaneID == paneID {
			out.MaximizedPaneID = ""
		}
		if out.ActivePaneID == paneID {
			if len(grp.Tabs) > 0 {
				out.ActivePaneID = grp.Tabs[grp.ActiveTab]
			} else {
				out.ActivePaneID = ""
			}
		}
		return out.Normalize()
	}

	for i, fw := range out.Floating {
		if fw.PaneID == paneID {
			out.Floating = append(out.Floating[:i], out.Floating[i+1:]...)
			delete(out.Panes, paneID)
			if out.MaximizedPaneID == paneID {
				out.MaximizedPaneID = ""
			}
			if out.ActivePaneID == paneID {
				out.ActivePaneID = ""
			}
			return out.Normalize()
		}
	}

	return out
}

// UndockToFloat detaches tiled paneID from its tab group and places it in a new [FloatingWindow] at rect.
func (l Layout) UndockToFloat(paneID string, rect term.Rect) Layout {
	out := l.Normalize()
	if paneID == "" {
		return out
	}

	// If already floating, update bounds and raise/restore it.
	for i := range out.Floating {
		if out.Floating[i].PaneID == paneID {
			out.Floating[i].Rect = rect
			out.Floating[i].Minimized = false
			return out.FocusFloating(out.Floating[i].ID)
		}
	}

	grp := findGroupByPane(out.Root, paneID)
	if grp == nil {
		return out
	}
	meta := out.Panes[paneID]
	home := homeOf(out.Root, grp)
	removeTabFromGroup(grp, paneID)

	floatIDs := newIDAllocator()
	maxZ := 0
	for _, fw := range out.Floating {
		floatIDs.reserve(fw.ID)
		if fw.ZIndex > maxZ {
			maxZ = fw.ZIndex
		}
	}
	z := max(out.NextZIndex, maxZ+1, defaultBaseZIndex)
	out.NextZIndex = z + 1

	out.Floating = append(out.Floating, FloatingWindow{
		ID:     floatIDs.alloc("float"),
		PaneID: paneID,
		Rect:   rect,
		MinW:   meta.MinW,
		MinH:   meta.MinH,
		ZIndex: z,
		Home:   home,
	})
	if out.MaximizedPaneID == paneID {
		out.MaximizedPaneID = ""
	}
	out.ActivePaneID = paneID
	return out.Normalize()
}

// DockFloating docks floating window floatID back into targetGroupID according to zone
// (or creates a new root tab group when no tiled groups exist, even with ZoneNone).
func (l Layout) DockFloating(floatID string, targetGroupID string, zone DropZone) Layout {
	out := l.Normalize()
	if floatID == "" || !zone.valid() {
		return out
	}
	if out.Root != nil && zone == ZoneNone {
		return out
	}

	fwIdx := -1
	for i, fw := range out.Floating {
		if fw.ID == floatID {
			fwIdx = i
			break
		}
	}
	if fwIdx < 0 {
		return out
	}
	fw := out.Floating[fwIdx]

	treeIDs := newIDAllocator()
	treeIDs.reserveTreeIDs(out.Root)

	if out.Root == nil {
		out.Floating = append(out.Floating[:fwIdx], out.Floating[fwIdx+1:]...)
		out.Root = &Node{
			ID:        treeIDs.alloc("group"),
			Kind:      KindTabs,
			Tabs:      []string{fw.PaneID},
			ActiveTab: 0,
		}
		out.ActivePaneID = fw.PaneID
		return out.Normalize()
	}

	var target *Node
	if targetGroupID != "" {
		target = findGroupByID(out.Root, targetGroupID)
	} else {
		target = firstTabGroup(out.Root)
	}
	if target == nil {
		return out
	}

	out.Floating = append(out.Floating[:fwIdx], out.Floating[fwIdx+1:]...)

	if zone == ZoneCenter {
		target.Tabs = append(target.Tabs, fw.PaneID)
		target.ActiveTab = len(target.Tabs) - 1
	} else {
		dir, before := dropZoneToSplit(zone)
		newGroup := &Node{
			ID:        treeIDs.alloc("group"),
			Kind:      KindTabs,
			Tabs:      []string{fw.PaneID},
			ActiveTab: 0,
		}
		splitNode := wrapGroupInSplit(treeIDs.alloc("split"), target, newGroup, dir, before, defaultSplitRatio)
		out.Root = replaceTreeNode(out.Root, target, splitNode)
	}

	out.ActivePaneID = fw.PaneID
	return out.Normalize()
}

// RedockFloating docks floating window floatID back where its pane was floated from: as a tab
// of the group it left while that group exists, else beside the node its own group stood next
// to, split as the two were. A window with neither left, or that never was tiled, joins the
// first tab group (and becomes the root group of an empty tree).
func (l Layout) RedockFloating(floatID string) Layout {
	out := l.Normalize()
	idx := -1
	for i, fw := range out.Floating {
		if fw.ID == floatID {
			idx = i
			break
		}
	}
	if floatID == "" || idx < 0 {
		return out
	}
	fw := out.Floating[idx]

	if findGroupByID(out.Root, fw.Home.GroupID) != nil {
		return out.DockFloating(floatID, fw.Home.GroupID, ZoneCenter)
	}
	sibling := findNode(out.Root, fw.Home.SiblingID)
	if sibling == nil {
		target := ""
		if grp := firstTabGroup(out.Root); grp != nil {
			target = grp.ID
		}
		return out.DockFloating(floatID, target, ZoneCenter)
	}

	treeIDs := newIDAllocator()
	treeIDs.reserveTreeIDs(out.Root)
	group := &Node{ID: treeIDs.alloc("group"), Kind: KindTabs, Tabs: []string{fw.PaneID}}
	split := wrapGroupInSplit(treeIDs.alloc("split"), sibling, group, fw.Home.Direction, fw.Home.Before, fw.Home.Ratio)
	out.Root = replaceTreeNode(out.Root, sibling, split)
	out.Floating = append(out.Floating[:idx], out.Floating[idx+1:]...)
	out.ActivePaneID = fw.PaneID
	return out.Normalize()
}

// ResizeSplit updates the split ratio of splitID, clamped to [0.10, 0.90].
func (l Layout) ResizeSplit(splitID string, ratio float64) Layout {
	out := l.Normalize()
	if splitID == "" || math.IsNaN(ratio) {
		return out
	}
	if split := findSplitByID(out.Root, splitID); split != nil {
		split.Ratio = clampSplitRatio(ratio)
	}
	return out.Normalize()
}

// MoveFloating moves floating window floatID to screen origin (x, y), clamped to non-negative coordinates.
func (l Layout) MoveFloating(floatID string, x, y int) Layout {
	out := l.Normalize()
	for i := range out.Floating {
		if out.Floating[i].ID == floatID {
			out.Floating[i].Rect.X = max(0, x)
			out.Floating[i].Rect.Y = max(0, y)
			break
		}
	}
	return out.Normalize()
}

// ResizeFloating resizes floating window floatID to (w, h), respecting minimum bounds.
func (l Layout) ResizeFloating(floatID string, w, h int) Layout {
	out := l.Normalize()
	for i := range out.Floating {
		if out.Floating[i].ID == floatID {
			out.Floating[i].Rect.W = max(out.Floating[i].MinW, w)
			out.Floating[i].Rect.H = max(out.Floating[i].MinH, h)
			break
		}
	}
	return out.Normalize()
}

// FocusFloating raises floating window floatID to the highest monotonic ZIndex (without mutating
// other floating windows) and makes its pane active when visible.
func (l Layout) FocusFloating(floatID string) Layout {
	out := l.Normalize()
	targetIdx := -1
	maxZ := 0
	maxCount := 0
	for i, fw := range out.Floating {
		if fw.ID == floatID {
			targetIdx = i
		}
		if fw.ZIndex > maxZ {
			maxZ = fw.ZIndex
			maxCount = 1
		} else if fw.ZIndex == maxZ {
			maxCount++
		}
	}
	if targetIdx < 0 {
		return out
	}

	fw := &out.Floating[targetIdx]
	alreadyTop := fw.ZIndex == maxZ && maxCount == 1 && fw.ZIndex > 0
	if !alreadyTop {
		nextZ := max(out.NextZIndex, maxZ+1, defaultBaseZIndex)
		fw.ZIndex = nextZ
		out.NextZIndex = nextZ + 1
	}
	if !fw.Minimized {
		out.ActivePaneID = fw.PaneID
	}
	return out.Normalize()
}

// MinimizeFloating collapses floating window floatID into the minimized tray bar.
func (l Layout) MinimizeFloating(floatID string) Layout {
	out := l.Normalize()
	for i := range out.Floating {
		if out.Floating[i].ID == floatID {
			out.Floating[i].Minimized = true
			if out.MaximizedPaneID == out.Floating[i].PaneID {
				out.MaximizedPaneID = ""
			}
			if out.ActivePaneID == out.Floating[i].PaneID {
				out.ActivePaneID = ""
			}
			break
		}
	}
	return out.Normalize()
}

// RestoreFloating unminimizes floating window floatID, brings it to front, and activates its pane.
func (l Layout) RestoreFloating(floatID string) Layout {
	out := l.Normalize()
	for i := range out.Floating {
		if out.Floating[i].ID == floatID {
			out.Floating[i].Minimized = false
			return out.FocusFloating(floatID)
		}
	}
	return out
}

// MaximizePane maximizes paneID to occupy the full workspace viewport.
func (l Layout) MaximizePane(paneID string) Layout {
	out := l.Normalize()
	if paneID == "" {
		return out
	}
	if _, ok := out.Panes[paneID]; !ok {
		return out
	}
	for i := range out.Floating {
		if out.Floating[i].PaneID == paneID && out.Floating[i].Minimized {
			out.Floating[i].Minimized = false
		}
	}
	out.MaximizedPaneID = paneID
	out.ActivePaneID = paneID
	return out.Normalize()
}

// RestoreMaximize exits maximized pane mode, restoring the tiled and floating layout.
func (l Layout) RestoreMaximize() Layout {
	out := l.Normalize()
	out.MaximizedPaneID = ""
	return out.Normalize()
}

// ToggleMaximize toggles maximized mode for paneID (or the active pane when paneID is empty).
func (l Layout) ToggleMaximize(paneID string) Layout {
	// Decided on the normalized layout: a layout put together by hand or read from storage
	// may name no active pane (Normalize picks one) or a maximized pane that is not there
	// any more (Normalize drops it), and the toggle acts on what such a layout means.
	out := l.Normalize()
	if paneID == "" {
		paneID = out.ActivePaneID
	}
	if paneID == "" {
		return out
	}
	if out.MaximizedPaneID == paneID {
		return out.RestoreMaximize()
	}
	return out.MaximizePane(paneID)
}

// CyclePane moves focus across visible pane groups and non-minimized floating windows by delta.
func (l Layout) CyclePane(delta int) Layout {
	out := l.Normalize()
	type slot struct {
		paneID  string
		floatID string
	}
	var slots []slot
	var walk func(n *Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		if n.Kind == KindTabs {
			if len(n.Tabs) > 0 {
				idx := max(0, min(len(n.Tabs)-1, n.ActiveTab))
				slots = append(slots, slot{paneID: n.Tabs[idx]})
			}
			return
		}
		walk(n.First)
		walk(n.Second)
	}
	walk(out.Root)
	for _, fw := range out.Floating {
		if !fw.Minimized {
			slots = append(slots, slot{paneID: fw.PaneID, floatID: fw.ID})
		}
	}
	if len(slots) <= 1 || delta == 0 {
		return out
	}
	cur := 0
	for i, s := range slots {
		if s.paneID == out.ActivePaneID {
			cur = i
			break
		}
	}
	n := len(slots)
	next := ((cur+delta)%n + n) % n
	chosen := slots[next]
	if chosen.floatID != "" {
		return out.FocusFloating(chosen.floatID)
	}
	out.ActivePaneID = chosen.paneID
	return out.Normalize()
}

// NextTab activates the next tab in the active tab group (wrapping around).
func (l Layout) NextTab() Layout {
	return l.stepTab(+1)
}

// PrevTab activates the previous tab in the active tab group (wrapping around).
func (l Layout) PrevTab() Layout {
	return l.stepTab(-1)
}

func (l Layout) stepTab(delta int) Layout {
	out := l.Normalize()
	// Only the active pane's own tab group is stepped; a focused floating window has none.
	grp := findGroupByPane(out.Root, out.ActivePaneID)
	if grp == nil || len(grp.Tabs) <= 1 {
		return out
	}
	n := len(grp.Tabs)
	idx := ((grp.ActiveTab+delta)%n + n) % n
	grp.ActiveTab = idx
	out.ActivePaneID = grp.Tabs[idx]
	return out.Normalize()
}

func dropZoneToSplit(zone DropZone) (dir SplitDir, before bool) {
	switch zone {
	case ZoneLeft:
		return SplitHorizontal, true
	case ZoneRight:
		return SplitHorizontal, false
	case ZoneTop:
		return SplitVertical, true
	case ZoneBottom:
		return SplitVertical, false
	default:
		return SplitHorizontal, false
	}
}

func wrapGroupInSplit(splitID string, existing, inserted *Node, dir SplitDir, before bool, ratio float64) *Node {
	first, second := existing, inserted
	if before {
		first, second = inserted, existing
	}
	return &Node{
		ID:        splitID,
		Kind:      KindSplit,
		Direction: dir,
		Ratio:     clampSplitRatio(ratio),
		First:     first,
		Second:    second,
	}
}

func removeTabFromGroup(grp *Node, paneID string) {
	if grp == nil {
		return
	}
	idx := -1
	for i, pid := range grp.Tabs {
		if pid == paneID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	grp.Tabs = append(grp.Tabs[:idx], grp.Tabs[idx+1:]...)
	if len(grp.Tabs) == 0 {
		grp.ActiveTab = 0
		return
	}
	if idx < grp.ActiveTab {
		grp.ActiveTab--
	} else if grp.ActiveTab >= len(grp.Tabs) {
		grp.ActiveTab = len(grp.Tabs) - 1
	}
}

// homeOf describes where grp stands in the tree for a pane about to leave it.
func homeOf(root, grp *Node) FloatHome {
	if len(grp.Tabs) > 1 {
		return FloatHome{GroupID: grp.ID}
	}
	// the last tab takes its group with it: remember what the group stood beside
	parent := parentOf(root, grp)
	if parent == nil {
		return FloatHome{}
	}
	sibling, before := parent.Second, true
	if parent.Second == grp {
		sibling, before = parent.First, false
	}
	if sibling == nil {
		return FloatHome{}
	}
	return FloatHome{SiblingID: sibling.ID, Direction: parent.Direction, Before: before, Ratio: parent.Ratio}
}

func parentOf(n, child *Node) *Node {
	if n == nil || n.Kind != KindSplit {
		return nil
	}
	if n.First == child || n.Second == child {
		return n
	}
	if p := parentOf(n.First, child); p != nil {
		return p
	}
	return parentOf(n.Second, child)
}

func findNode(n *Node, id string) *Node {
	if n == nil || id == "" {
		return nil
	}
	if n.ID == id {
		return n
	}
	if f := findNode(n.First, id); f != nil {
		return f
	}
	return findNode(n.Second, id)
}

func firstTabGroup(n *Node) *Node {
	if n == nil {
		return nil
	}
	if n.Kind == KindTabs {
		return n
	}
	if left := firstTabGroup(n.First); left != nil {
		return left
	}
	return firstTabGroup(n.Second)
}

func findGroupByID(n *Node, groupID string) *Node {
	if n == nil || groupID == "" {
		return nil
	}
	if n.Kind == KindTabs && n.ID == groupID {
		return n
	}
	if found := findGroupByID(n.First, groupID); found != nil {
		return found
	}
	return findGroupByID(n.Second, groupID)
}

func findGroupByPane(n *Node, paneID string) *Node {
	if n == nil || paneID == "" {
		return nil
	}
	if n.Kind == KindTabs {
		for _, pid := range n.Tabs {
			if pid == paneID {
				return n
			}
		}
		return nil
	}
	if found := findGroupByPane(n.First, paneID); found != nil {
		return found
	}
	return findGroupByPane(n.Second, paneID)
}

func findSplitByID(n *Node, splitID string) *Node {
	if n == nil || splitID == "" {
		return nil
	}
	if n.Kind == KindSplit {
		if n.ID == splitID {
			return n
		}
		if found := findSplitByID(n.First, splitID); found != nil {
			return found
		}
		return findSplitByID(n.Second, splitID)
	}
	return nil
}

// GroupByID returns the [KindTabs] leaf node with groupID, or nil if not found.
func (l Layout) GroupByID(groupID string) *Node {
	return findGroupByID(l.Root, groupID)
}

// GroupOf returns the [KindTabs] leaf node containing paneID, or nil if paneID is floating or absent.
func (l Layout) GroupOf(paneID string) *Node {
	return findGroupByPane(l.Root, paneID)
}

// FloatOf returns the ID of the [FloatingWindow] hosting paneID, or "" if paneID is not floating.
func (l Layout) FloatOf(paneID string) string {
	for _, fw := range l.Floating {
		if fw.PaneID == paneID {
			return fw.ID
		}
	}
	return ""
}

// Counts returns the number of tiled tab groups, total floating windows, and minimized floating
// windows in the layout.
func (l Layout) Counts() (groups, floating, minimized int) {
	var countGroups func(n *Node) int
	countGroups = func(n *Node) int {
		if n == nil {
			return 0
		}
		if n.Kind == KindTabs {
			return 1
		}
		return countGroups(n.First) + countGroups(n.Second)
	}
	groups = countGroups(l.Root)
	floating = len(l.Floating)
	for _, fw := range l.Floating {
		if fw.Minimized {
			minimized++
		}
	}
	return groups, floating, minimized
}

// PaneIDs returns the sorted list of all pane IDs registered in the layout.
func (l Layout) PaneIDs() []string {
	ids := make([]string, 0, len(l.Panes))
	for id := range l.Panes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func replaceTreeNode(root, target, replacement *Node) *Node {
	if root == nil {
		return nil
	}
	if root == target {
		return replacement
	}
	if root.Kind == KindSplit {
		root.First = replaceTreeNode(root.First, target, replacement)
		root.Second = replaceTreeNode(root.Second, target, replacement)
	}
	return root
}

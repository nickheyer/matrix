package dock

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/nickheyer/matrix/term"
)

const (
	minSplitRatio     = 0.10
	maxSplitRatio     = 0.90
	defaultSplitRatio = 0.50

	defaultBaseZIndex = 200
	// maxFloatZIndex bounds floating window z-order values so raising a window never overflows.
	maxFloatZIndex = math.MaxInt / 2

	minFloatFloorW   = 6
	minFloatFloorH   = 4
	defaultFloatMinW = 14
	defaultFloatMinH = 5
)

// SplitDir identifies the axis of a binary [KindSplit] layout container.
type SplitDir uint8

// SplitDir constants enumerate supported split container orientations.
const (
	// SplitHorizontal places First on the left and Second on the right.
	SplitHorizontal SplitDir = iota
	// SplitVertical places First on the top and Second on the bottom.
	SplitVertical
)

// String returns the canonical string name of the split direction.
func (d SplitDir) String() string {
	switch d {
	case SplitHorizontal:
		return "horizontal"
	case SplitVertical:
		return "vertical"
	default:
		return fmt.Sprintf("SplitDir(%d)", d)
	}
}

func (d SplitDir) valid() bool {
	return d == SplitHorizontal || d == SplitVertical
}

// NodeKind classifies a tiled layout tree [Node].
type NodeKind uint8

// NodeKind constants identify the layout tree node variants.
const (
	// KindSplit is an internal binary split node containing First and Second children.
	KindSplit NodeKind = iota + 1
	// KindTabs is a leaf tab-group container holding one or more pane IDs.
	KindTabs
)

// String returns the canonical string name of the node kind.
func (k NodeKind) String() string {
	switch k {
	case KindSplit:
		return "split"
	case KindTabs:
		return "tabs"
	default:
		return fmt.Sprintf("NodeKind(%d)", k)
	}
}

func (k NodeKind) valid() bool {
	return k == KindSplit || k == KindTabs
}

// DropZone identifies where a dragged pane or floating window will dock on release.
type DropZone uint8

// DropZone constants represent candidate docking targets inside a tab group.
const (
	// ZoneNone indicates no active drop target.
	ZoneNone DropZone = iota
	// ZoneLeft splits the target group horizontally, placing the dropped pane on the left.
	ZoneLeft
	// ZoneRight splits the target group horizontally, placing the dropped pane on the right.
	ZoneRight
	// ZoneTop splits the target group vertically, placing the dropped pane on top.
	ZoneTop
	// ZoneBottom splits the target group vertically, placing the dropped pane on bottom.
	ZoneBottom
	// ZoneCenter merges the dropped pane as a new tab inside the target group.
	ZoneCenter
)

// String returns the canonical string name of the drop zone.
func (z DropZone) String() string {
	switch z {
	case ZoneNone:
		return "none"
	case ZoneLeft:
		return "left"
	case ZoneRight:
		return "right"
	case ZoneTop:
		return "top"
	case ZoneBottom:
		return "bottom"
	case ZoneCenter:
		return "center"
	default:
		return fmt.Sprintf("DropZone(%d)", z)
	}
}

func (z DropZone) valid() bool {
	return z >= ZoneNone && z <= ZoneCenter
}

// PaneMeta describes metadata and capability bounds for a dockable pane.
type PaneMeta struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Icon      string `json:"icon,omitempty"`
	Closable  bool   `json:"closable,omitempty"`
	Floatable bool   `json:"floatable,omitempty"`
	MinW      int    `json:"min_w,omitempty"`
	MinH      int    `json:"min_h,omitempty"`
}

// PaneSpec describes a pane specification passed to layout constructors and mutation ops;
// it aliases [PaneMeta].
type PaneSpec = PaneMeta

// Node represents a node in the recursive binary split and tab-group tree.
type Node struct {
	ID        string   `json:"id"`
	Kind      NodeKind `json:"kind"`
	Direction SplitDir `json:"direction,omitempty"`
	Ratio     float64  `json:"ratio,omitempty"`
	First     *Node    `json:"first,omitempty"`
	Second    *Node    `json:"second,omitempty"`
	Tabs      []string `json:"tabs,omitempty"`
	ActiveTab int      `json:"active_tab,omitempty"`
}

// Clone returns a deep copy of n and its descendant tree.
func (n *Node) Clone() *Node {
	if n == nil {
		return nil
	}
	cp := *n
	if len(n.Tabs) > 0 {
		cp.Tabs = make([]string, len(n.Tabs))
		copy(cp.Tabs, n.Tabs)
	} else {
		cp.Tabs = nil
	}
	cp.First = n.First.Clone()
	cp.Second = n.Second.Clone()
	return &cp
}

// FloatingWindow describes a free-floating window managed by a [Layout]; Rect is in screen
// coordinates.
type FloatingWindow struct {
	ID        string    `json:"id"`
	PaneID    string    `json:"pane_id"`
	Rect      term.Rect `json:"rect"`
	MinW      int       `json:"min_w,omitempty"`
	MinH      int       `json:"min_h,omitempty"`
	ZIndex    int       `json:"z_index"`
	Minimized bool      `json:"minimized,omitempty"`
	// Home is where the pane was tiled before [Layout.UndockToFloat] floated it, which is
	// where [Layout.RedockFloating] puts it back. Zero for a window that never was tiled.
	Home FloatHome `json:"home,omitzero"`
}

// FloatHome records the place in the tiled tree that a floated pane came from: the tab group
// it was one tab of, or, when it was the only tab and its group went with it, the node that
// group stood beside and how the two were split.
type FloatHome struct {
	GroupID   string   `json:"group_id,omitempty"`
	SiblingID string   `json:"sibling_id,omitempty"`
	Direction SplitDir `json:"direction,omitempty"`
	Before    bool     `json:"before,omitempty"` // The pane's group was the split's first child
	Ratio     float64  `json:"ratio,omitempty"`
}

// Layout holds the complete state of a tiled and floating window workspace.
type Layout struct {
	Root            *Node               `json:"root,omitempty"`
	Floating        []FloatingWindow    `json:"floating,omitempty"`
	Panes           map[string]PaneMeta `json:"panes,omitempty"`
	ActivePaneID    string              `json:"active_pane_id,omitempty"`
	MaximizedPaneID string              `json:"maximized_pane_id,omitempty"`
	NextZIndex      int                 `json:"next_z_index,omitempty"`
}

// Clone returns a deep copy of the Layout without shared mutable slices, maps, or tree nodes.
func (l Layout) Clone() Layout {
	cp := l
	cp.Root = l.Root.Clone()
	if len(l.Floating) > 0 {
		cp.Floating = make([]FloatingWindow, len(l.Floating))
		copy(cp.Floating, l.Floating)
	} else {
		cp.Floating = nil
	}
	if l.Panes != nil {
		cp.Panes = make(map[string]PaneMeta, len(l.Panes))
		for k, v := range l.Panes {
			cp.Panes[k] = v
		}
	} else {
		cp.Panes = make(map[string]PaneMeta)
	}
	return cp
}

type idAllocator struct {
	used map[string]bool
	seq  map[string]int
}

func newIDAllocator() *idAllocator {
	return &idAllocator{
		used: make(map[string]bool),
		seq:  make(map[string]int),
	}
}

func (a *idAllocator) reserve(id string) {
	if id != "" {
		a.used[id] = true
	}
}

func (a *idAllocator) alloc(prefix string) string {
	for {
		a.seq[prefix]++
		cand := fmt.Sprintf("%s-%d", prefix, a.seq[prefix])
		if !a.used[cand] {
			a.used[cand] = true
			return cand
		}
	}
}

func (a *idAllocator) reserveTreeIDs(n *Node) {
	if n == nil {
		return
	}
	a.reserve(n.ID)
	a.reserveTreeIDs(n.First)
	a.reserveTreeIDs(n.Second)
}

func clampSplitRatio(r float64) float64 {
	if math.IsNaN(r) {
		return defaultSplitRatio
	}
	if r < minSplitRatio {
		return minSplitRatio
	}
	if r > maxSplitRatio {
		return maxSplitRatio
	}
	return r
}

// Normalize returns a deep-copied, canonicalized Layout:
//   - collapses single-child [KindSplit] nodes
//   - prunes empty [KindTabs] groups, duplicate pane references, and orphaned [Layout.Panes] entries
//   - clamps split ratios to [0.10, 0.90] and ActiveTab indices to valid bounds
//   - normalizes floating window minimum bounds and monotonic positive ZIndex values
//   - ensures ActivePaneID and MaximizedPaneID point to valid visible panes
func (l Layout) Normalize() Layout {
	out := l.Clone()
	if out.Panes == nil {
		out.Panes = make(map[string]PaneMeta)
	}
	delete(out.Panes, "")
	for id, meta := range out.Panes {
		meta.ID = id
		if meta.MinW < 0 {
			meta.MinW = 0
		}
		if meta.MinH < 0 {
			meta.MinH = 0
		}
		out.Panes[id] = meta
	}

	treeIDs := newIDAllocator()
	treeIDs.reserveTreeIDs(out.Root)
	seenTreeIDs := make(map[string]bool)
	seenPanes := make(map[string]bool)

	var normalizeNode func(n *Node) *Node
	normalizeNode = func(n *Node) *Node {
		if n == nil {
			return nil
		}
		switch n.Kind {
		case KindTabs:
			origActiveID := ""
			if n.ActiveTab >= 0 && n.ActiveTab < len(n.Tabs) {
				origActiveID = n.Tabs[n.ActiveTab]
			}
			kept := make([]string, 0, len(n.Tabs))
			for _, pid := range n.Tabs {
				if pid == "" || seenPanes[pid] {
					continue
				}
				if _, ok := out.Panes[pid]; !ok {
					continue
				}
				seenPanes[pid] = true
				kept = append(kept, pid)
			}
			if len(kept) == 0 {
				return nil
			}
			activeIdx := n.ActiveTab
			if origActiveID != "" {
				for i, pid := range kept {
					if pid == origActiveID {
						activeIdx = i
						break
					}
				}
			}
			if activeIdx < 0 {
				activeIdx = 0
			}
			if activeIdx >= len(kept) {
				activeIdx = len(kept) - 1
			}
			id := n.ID
			if id == "" || seenTreeIDs[id] {
				id = treeIDs.alloc("group")
			}
			seenTreeIDs[id] = true
			return &Node{
				ID:        id,
				Kind:      KindTabs,
				Tabs:      kept,
				ActiveTab: activeIdx,
			}

		case KindSplit:
			first := normalizeNode(n.First)
			second := normalizeNode(n.Second)
			if first == nil && second == nil {
				return nil
			}
			if first == nil {
				return second
			}
			if second == nil {
				return first
			}
			dir := n.Direction
			if !dir.valid() {
				dir = SplitHorizontal
			}
			id := n.ID
			if id == "" || seenTreeIDs[id] {
				id = treeIDs.alloc("split")
			}
			seenTreeIDs[id] = true
			return &Node{
				ID:        id,
				Kind:      KindSplit,
				Direction: dir,
				Ratio:     clampSplitRatio(n.Ratio),
				First:     first,
				Second:    second,
			}

		default:
			return nil
		}
	}

	out.Root = normalizeNode(out.Root)

	// Normalize floating windows.
	floatIDs := newIDAllocator()
	for _, fw := range out.Floating {
		floatIDs.reserve(fw.ID)
	}
	seenFloatIDs := make(map[string]bool)
	keptFloating := make([]FloatingWindow, 0, len(out.Floating))
	maxZ := 0
	usedZ := make(map[int]bool, len(out.Floating))

	for _, fw := range out.Floating {
		if fw.PaneID == "" || seenPanes[fw.PaneID] {
			continue
		}
		meta, ok := out.Panes[fw.PaneID]
		if !ok {
			continue
		}
		seenPanes[fw.PaneID] = true

		if fw.ID == "" || seenFloatIDs[fw.ID] {
			fw.ID = floatIDs.alloc("float")
		}
		seenFloatIDs[fw.ID] = true

		minW := max(fw.MinW, meta.MinW)
		if minW <= 0 {
			minW = defaultFloatMinW
		}
		minW = max(minW, minFloatFloorW)

		minH := max(fw.MinH, meta.MinH)
		if minH <= 0 {
			minH = defaultFloatMinH
		}
		minH = max(minH, minFloatFloorH)

		fw.MinW = minW
		fw.MinH = minH
		if fw.Rect.W < minW {
			fw.Rect.W = minW
		}
		if fw.Rect.H < minH {
			fw.Rect.H = minH
		}
		if fw.Rect.X < 0 {
			fw.Rect.X = 0
		}
		if fw.Rect.Y < 0 {
			fw.Rect.Y = 0
		}
		if fw.ZIndex > maxZ {
			maxZ = fw.ZIndex
		}
		keptFloating = append(keptFloating, fw)
	}

	// Raising a window takes the next ZIndex, so z-order values near the top of the int range
	// (only found in corrupted or hostile input) would overflow: renumber the windows from
	// defaultBaseZIndex, keeping their stacking order (unset and colliding values on top, as
	// below).
	if maxZ > maxFloatZIndex || out.NextZIndex > maxFloatZIndex {
		order := make([]int, len(keptFloating))
		for i := range order {
			order[i] = i
		}
		stackZ := func(i int) int {
			if z := keptFloating[i].ZIndex; z > 0 {
				return z
			}
			return math.MaxInt
		}
		sort.SliceStable(order, func(a, b int) bool { return stackZ(order[a]) < stackZ(order[b]) })
		for rank, i := range order {
			keptFloating[i].ZIndex = defaultBaseZIndex + rank
		}
		maxZ = defaultBaseZIndex + len(keptFloating) - 1
		out.NextZIndex = defaultBaseZIndex + len(keptFloating)
	}

	// Preserve existing distinct positive ZIndex values without mutating other windows;
	// only allocate monotonic ZIndex for unset (<=0) or colliding entries.
	for i := range keptFloating {
		z := keptFloating[i].ZIndex
		if z > 0 && !usedZ[z] {
			usedZ[z] = true
			continue
		}
		nextZ := max(out.NextZIndex, maxZ+1, defaultBaseZIndex)
		for usedZ[nextZ] {
			nextZ++
		}
		keptFloating[i].ZIndex = nextZ
		usedZ[nextZ] = true
		if nextZ > maxZ {
			maxZ = nextZ
		}
		out.NextZIndex = nextZ + 1
	}

	if out.NextZIndex <= maxZ {
		out.NextZIndex = maxZ + 1
	}
	if out.NextZIndex < defaultBaseZIndex {
		out.NextZIndex = defaultBaseZIndex
	}

	if len(keptFloating) > 0 {
		out.Floating = keptFloating
	} else {
		out.Floating = nil
	}

	// Prune orphaned pane definitions.
	for pid := range out.Panes {
		if !seenPanes[pid] {
			delete(out.Panes, pid)
		}
	}

	// Track which panes are currently visible (not minimized floating).
	minimizedPanes := make(map[string]bool)
	for _, fw := range out.Floating {
		if fw.Minimized {
			minimizedPanes[fw.PaneID] = true
		}
	}

	if out.MaximizedPaneID != "" {
		if !seenPanes[out.MaximizedPaneID] || minimizedPanes[out.MaximizedPaneID] {
			out.MaximizedPaneID = ""
		}
	}

	if out.ActivePaneID == "" || !seenPanes[out.ActivePaneID] || minimizedPanes[out.ActivePaneID] {
		if out.MaximizedPaneID != "" {
			out.ActivePaneID = out.MaximizedPaneID
		} else {
			out.ActivePaneID = out.firstVisiblePaneID()
		}
	}

	// The active pane is always one the user can see, so commands acting on it never hit a
	// hidden pane. While a pane is maximized it is the only pane on screen: activating another
	// tab of its group moves the maximization to that tab (the group stays maximized), and
	// activating any other pane leaves maximized mode.
	if out.MaximizedPaneID != "" && out.ActivePaneID != out.MaximizedPaneID {
		if grp := findGroupByPane(out.Root, out.MaximizedPaneID); grp != nil && grp == findGroupByPane(out.Root, out.ActivePaneID) {
			out.MaximizedPaneID = out.ActivePaneID
		} else {
			out.MaximizedPaneID = ""
		}
	}
	// A tiled active pane is the selected tab of its group.
	if grp := findGroupByPane(out.Root, out.ActivePaneID); grp != nil {
		for i, pid := range grp.Tabs {
			if pid == out.ActivePaneID {
				grp.ActiveTab = i
				break
			}
		}
	}

	return out
}

func (l Layout) firstVisiblePaneID() string {
	if id := firstActiveTiledPane(l.Root); id != "" {
		return id
	}
	bestIdx := -1
	for i := range l.Floating {
		if l.Floating[i].Minimized {
			continue
		}
		if bestIdx == -1 || l.Floating[i].ZIndex > l.Floating[bestIdx].ZIndex {
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		return l.Floating[bestIdx].PaneID
	}
	return ""
}

func firstActiveTiledPane(n *Node) string {
	if n == nil {
		return ""
	}
	if n.Kind == KindTabs {
		if len(n.Tabs) == 0 {
			return ""
		}
		idx := n.ActiveTab
		if idx < 0 || idx >= len(n.Tabs) {
			idx = 0
		}
		return n.Tabs[idx]
	}
	if id := firstActiveTiledPane(n.First); id != "" {
		return id
	}
	return firstActiveTiledPane(n.Second)
}

// Validate checks all structural, referential, bounds, and z-order invariants of the Layout.
func (l Layout) Validate() error {
	var errs []error
	seenNodeIDs := make(map[string]bool)
	seenPanes := make(map[string]bool)

	var validateNode func(n, parent *Node, second bool)
	validateNode = func(n, parent *Node, second bool) {
		if n == nil {
			return
		}
		if n.ID == "" {
			errs = append(errs, fmt.Errorf("dock: %s has empty ID", nodePosition(parent, second)))
		} else if seenNodeIDs[n.ID] {
			errs = append(errs, fmt.Errorf("dock: duplicate node ID %q", n.ID))
		} else {
			seenNodeIDs[n.ID] = true
		}

		switch n.Kind {
		case KindSplit:
			if !n.Direction.valid() {
				errs = append(errs, fmt.Errorf("dock: split %q has invalid direction %d", n.ID, n.Direction))
			}
			if math.IsNaN(n.Ratio) || math.IsInf(n.Ratio, 0) || n.Ratio < minSplitRatio || n.Ratio > maxSplitRatio {
				errs = append(errs, fmt.Errorf("dock: split %q ratio %v out of [%v, %v]", n.ID, n.Ratio, minSplitRatio, maxSplitRatio))
			}
			if n.First == nil || n.Second == nil {
				errs = append(errs, fmt.Errorf("dock: split %q must have both First and Second children", n.ID))
			}
			if len(n.Tabs) > 0 {
				errs = append(errs, fmt.Errorf("dock: split %q must not contain tabs", n.ID))
			}
			validateNode(n.First, n, false)
			validateNode(n.Second, n, true)

		case KindTabs:
			if n.First != nil || n.Second != nil {
				errs = append(errs, fmt.Errorf("dock: tab group %q must not have split children", n.ID))
			}
			if len(n.Tabs) == 0 {
				errs = append(errs, fmt.Errorf("dock: tab group %q is empty", n.ID))
			}
			if n.ActiveTab < 0 || n.ActiveTab >= len(n.Tabs) {
				errs = append(errs, fmt.Errorf("dock: tab group %q ActiveTab %d out of range [0, %d)", n.ID, n.ActiveTab, len(n.Tabs)))
			}
			for _, pid := range n.Tabs {
				if pid == "" {
					errs = append(errs, fmt.Errorf("dock: tab group %q contains empty pane ID", n.ID))
					continue
				}
				if _, ok := l.Panes[pid]; !ok {
					errs = append(errs, fmt.Errorf("dock: tab group %q references unknown pane %q", n.ID, pid))
				}
				if seenPanes[pid] {
					errs = append(errs, fmt.Errorf("dock: pane %q referenced more than once", pid))
				}
				seenPanes[pid] = true
			}

		default:
			errs = append(errs, fmt.Errorf("dock: node %q has invalid kind %d", n.ID, n.Kind))
		}
	}

	validateNode(l.Root, nil, false)

	seenFloatIDs := make(map[string]bool)
	seenZ := make(map[int]bool)
	maxZ := 0
	minimizedPanes := make(map[string]bool)
	visibleCount := 0

	var countTiledVisible func(n *Node)
	countTiledVisible = func(n *Node) {
		if n == nil {
			return
		}
		if n.Kind == KindTabs && len(n.Tabs) > 0 {
			visibleCount++
			return
		}
		countTiledVisible(n.First)
		countTiledVisible(n.Second)
	}
	countTiledVisible(l.Root)

	for i, fw := range l.Floating {
		if fw.ID == "" {
			errs = append(errs, fmt.Errorf("dock: floating[%d] has empty ID", i))
		} else if seenFloatIDs[fw.ID] {
			errs = append(errs, fmt.Errorf("dock: duplicate floating ID %q", fw.ID))
		} else {
			seenFloatIDs[fw.ID] = true
		}

		if fw.PaneID == "" {
			errs = append(errs, fmt.Errorf("dock: floating %q has empty PaneID", fw.ID))
		} else {
			if _, ok := l.Panes[fw.PaneID]; !ok {
				errs = append(errs, fmt.Errorf("dock: floating %q references unknown pane %q", fw.ID, fw.PaneID))
			}
			if seenPanes[fw.PaneID] {
				errs = append(errs, fmt.Errorf("dock: pane %q referenced more than once", fw.PaneID))
			}
			seenPanes[fw.PaneID] = true
		}

		if fw.MinW < minFloatFloorW || fw.MinH < minFloatFloorH {
			errs = append(errs, fmt.Errorf("dock: floating %q min bounds (%d,%d) below minimum (%d,%d)", fw.ID, fw.MinW, fw.MinH, minFloatFloorW, minFloatFloorH))
		}
		if fw.Rect.W < fw.MinW || fw.Rect.H < fw.MinH {
			errs = append(errs, fmt.Errorf("dock: floating %q rect %dx%d smaller than min %dx%d", fw.ID, fw.Rect.W, fw.Rect.H, fw.MinW, fw.MinH))
		}
		if fw.Rect.X < 0 || fw.Rect.Y < 0 {
			errs = append(errs, fmt.Errorf("dock: floating %q has negative origin (%d,%d)", fw.ID, fw.Rect.X, fw.Rect.Y))
		}
		if fw.ZIndex <= 0 {
			errs = append(errs, fmt.Errorf("dock: floating %q ZIndex %d must be > 0", fw.ID, fw.ZIndex))
		} else if seenZ[fw.ZIndex] {
			errs = append(errs, fmt.Errorf("dock: duplicate floating ZIndex %d", fw.ZIndex))
		} else {
			seenZ[fw.ZIndex] = true
		}
		if fw.ZIndex > maxZ {
			maxZ = fw.ZIndex
		}
		if fw.Minimized {
			minimizedPanes[fw.PaneID] = true
		} else {
			visibleCount++
		}
	}

	if len(l.Floating) > 0 && l.NextZIndex <= maxZ {
		errs = append(errs, fmt.Errorf("dock: NextZIndex %d must exceed max floating ZIndex %d", l.NextZIndex, maxZ))
	}

	// Deterministic pane map validation order.
	paneIDs := make([]string, 0, len(l.Panes))
	for pid := range l.Panes {
		paneIDs = append(paneIDs, pid)
	}
	sort.Strings(paneIDs)
	for _, pid := range paneIDs {
		meta := l.Panes[pid]
		if pid == "" {
			errs = append(errs, errors.New("dock: Panes map contains empty key"))
			continue
		}
		if meta.ID != pid {
			errs = append(errs, fmt.Errorf("dock: pane %q metadata ID mismatch (%q)", pid, meta.ID))
		}
		if meta.MinW < 0 || meta.MinH < 0 {
			errs = append(errs, fmt.Errorf("dock: pane %q has negative min bounds (%d,%d)", pid, meta.MinW, meta.MinH))
		}
		if !seenPanes[pid] {
			errs = append(errs, fmt.Errorf("dock: orphaned pane metadata %q", pid))
		}
	}

	if visibleCount > 0 {
		if l.ActivePaneID == "" {
			errs = append(errs, errors.New("dock: ActivePaneID must be set when visible panes exist"))
		} else if !seenPanes[l.ActivePaneID] {
			errs = append(errs, fmt.Errorf("dock: ActivePaneID %q does not exist in layout", l.ActivePaneID))
		} else if minimizedPanes[l.ActivePaneID] {
			errs = append(errs, fmt.Errorf("dock: ActivePaneID %q points to minimized floating window", l.ActivePaneID))
		}
	} else if l.ActivePaneID != "" {
		errs = append(errs, fmt.Errorf("dock: ActivePaneID %q invalid when no visible panes exist", l.ActivePaneID))
	}

	if l.MaximizedPaneID != "" {
		if !seenPanes[l.MaximizedPaneID] {
			errs = append(errs, fmt.Errorf("dock: MaximizedPaneID %q does not exist in layout", l.MaximizedPaneID))
		} else if minimizedPanes[l.MaximizedPaneID] {
			errs = append(errs, fmt.Errorf("dock: MaximizedPaneID %q points to minimized floating window", l.MaximizedPaneID))
		}
	}

	return errors.Join(errs...)
}

// nodePosition names a node's place in the tree for Validate's messages by its parent alone,
// so the cost of describing a node does not grow with its depth.
func nodePosition(parent *Node, second bool) string {
	if parent == nil {
		return "root node"
	}
	side := "first"
	if second {
		side = "second"
	}
	return fmt.Sprintf("%s child of split %q", side, parent.ID)
}

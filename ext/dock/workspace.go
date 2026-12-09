package dock

import (
	"sort"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// PaneRenderer renders the body of a dockable pane given its [PaneMeta] and active state.
type PaneRenderer func(c *matrix.Ctx, pane PaneMeta, active bool) matrix.Node

// WorkspaceProps configures the [Workspace] tiling and floating window manager component.
type WorkspaceProps struct {
	Layout       Layout
	OnChange     func(Layout)
	RenderPane   PaneRenderer
	Style        style.Style
	ShowMinBar   bool
	EnableKeymap bool
}

type splitDragState struct {
	splitID  string
	lastCell int
	extent   int
}

type tabDragState struct {
	active        bool
	dragging      bool
	paneID        string
	sourceGroupID string
	tabCount      int
	floatable     bool
	minW          int
	minH          int
	startX        int
	startY        int
	tabBarRect    term.Rect
}

// dockController is the Workspace's stable (per mount) handle on its latest Layout and
// OnChange, shared by event handlers and memoized pane hosts.
type dockController struct {
	layoutRef   *matrix.Ref[Layout]
	onChangeRef *matrix.Ref[func(Layout)]
}

func (d *dockController) emit(next Layout) {
	d.layoutRef.Current = next
	if fn := d.onChangeRef.Current; fn != nil {
		fn(next)
	}
}

// focusPane activates paneID after a pointer press inside its body: a floating window is
// raised, a tiled tab becomes the active pane.
func (d *dockController) focusPane(paneID string) {
	cur := d.layoutRef.Current
	for _, fw := range cur.Floating {
		if fw.PaneID != paneID {
			continue
		}
		top := true
		for _, o := range cur.Floating {
			if o.ID != fw.ID && o.ZIndex >= fw.ZIndex {
				top = false
			}
		}
		if !top || cur.ActivePaneID != paneID {
			d.emit(cur.FocusFloating(fw.ID))
		}
		return
	}
	if cur.ActivePaneID != paneID {
		d.emit(cur.SelectTab(paneID))
	}
}

// paneSlots records where the chrome left room for pane bodies. Pane bodies are not rendered
// inside the split/tab-group/window chrome: they all live in one flat keyed list under the
// workspace root and are positioned over the measured slot of the group or window that shows
// them. Restructuring the tree (splitting, closing a sibling, moving a tab, floating or docking
// a pane, maximizing) therefore never changes a pane body's parent, so its component state,
// effects and scroll offsets survive every layout operation.
type paneSlots struct {
	root  term.Rect            // workspace root rect (screen coordinates)
	slots map[string]term.Rect // slot key ("g:"+groupID / "f:"+floatID) -> body rect
	last  map[string]term.Rect // pane ID -> rect it was last shown at
	bump  func()
}

func (m *paneSlots) report(key string, r term.Rect) {
	if old, ok := m.slots[key]; ok && old == r {
		return
	}
	m.slots[key] = r
	m.bump()
}

func (m *paneSlots) reportRoot(r term.Rect) {
	if m.root == r {
		return
	}
	m.root = r
	m.bump()
}

// retain drops measurements of groups, windows and panes that no longer exist.
func (m *paneSlots) retain(l Layout, groups map[string]bool) {
	for k := range m.slots {
		if strings.HasPrefix(k, "g:") && groups[k[2:]] {
			continue
		}
		if strings.HasPrefix(k, "f:") && floatingByID(l, k[2:]) {
			continue
		}
		delete(m.slots, k)
	}
	for pid := range m.last {
		if _, ok := l.Panes[pid]; !ok {
			delete(m.last, pid)
		}
	}
}

func floatingByID(l Layout, id string) bool {
	for _, fw := range l.Floating {
		if fw.ID == id {
			return true
		}
	}
	return false
}

type workspaceRuntime struct {
	ctl               *dockController
	slots             *paneSlots
	dropReg           *DropRegistry
	layoutRef         *matrix.Ref[Layout]
	emitLayout        func(Layout)
	area              term.Rect // visible workspace area (screen coordinates) floating windows live in
	renderPane        PaneRenderer
	splitRectsRef     *matrix.Ref[map[string]term.Rect]
	activeSplitRef    *matrix.Ref[splitDragState]
	draggingSplitID   string
	setDraggingSplit  func(string)
	tabBarRectsRef    *matrix.Ref[map[string]term.Rect]
	tabDragRef        *matrix.Ref[tabDragState]
	dropPreviewRef    *matrix.Ref[DropPreview]
	setDropPreview    func(DropPreview)
	tearOffPreviewRef *matrix.Ref[term.Rect]
	setTearOffPreview func(term.Rect)
	floatDragRef      *matrix.Ref[floatDragState]
	floatResizeRef    *matrix.Ref[floatResizeState]
	floatDockDragRef  *matrix.Ref[floatDockDragState]
}

// Workspace renders an IDE-style workspace of binary splits, tabbed pane groups,
// interactive draggable splitters, [matrix.Activity]-preserved tab bodies,
// z-ordered floating windows, minimized dock tray bar, and drop-zone previews.
func Workspace(props WorkspaceProps) matrix.Node {
	return matrix.FC(workspaceComponent, props)
}

func workspaceComponent(c *matrix.Ctx, props WorkspaceProps) matrix.Node {
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)

	dropRegRef := matrix.UseRef(c, (*DropRegistry)(nil))
	if dropRegRef.Current == nil {
		dropRegRef.Current = NewDropRegistry()
	}
	layoutRef := matrix.UseRef(c, props.Layout)
	layoutRef.Current = props.Layout
	onChangeRef := matrix.UseRef(c, props.OnChange)
	onChangeRef.Current = props.OnChange

	ctlRef := matrix.UseRef(c, (*dockController)(nil))
	if ctlRef.Current == nil {
		ctlRef.Current = &dockController{layoutRef: layoutRef, onChangeRef: onChangeRef}
	}
	ctl := ctlRef.Current
	emitLayout := ctl.emit

	_, bumpSlots := matrix.UseStateFunc(c, uint64(0))
	slotsRef := matrix.UseRef(c, (*paneSlots)(nil))
	if slotsRef.Current == nil {
		slotsRef.Current = &paneSlots{
			slots: make(map[string]term.Rect),
			last:  make(map[string]term.Rect),
			bump:  func() { bumpSlots(func(n uint64) uint64 { return n + 1 }) },
		}
	}
	slots := slotsRef.Current

	areaRef := matrix.UseRef(c, term.Rect{}) // where floating windows go, as of the last render
	reg := matrix.UseMemo(c, func() *keymap.Registry {
		return keymap.MustNewStrict(keymapBindings(
			func() Layout { return layoutRef.Current },
			emitLayout,
			func() term.Rect { return areaRef.Current },
		)...)
	}, matrix.OnMount)
	keymap.UseKeymap(c, reg, keymap.WithEnabled(props.EnableKeymap))

	splitRectsRef := matrix.UseRef(c, map[string]term.Rect(nil))
	if splitRectsRef.Current == nil {
		splitRectsRef.Current = make(map[string]term.Rect)
	}
	activeSplitRef := matrix.UseRef(c, splitDragState{})
	draggingSplitID, setDraggingSplit := matrix.UseState(c, "")

	tabBarRectsRef := matrix.UseRef(c, map[string]term.Rect(nil))
	if tabBarRectsRef.Current == nil {
		tabBarRectsRef.Current = make(map[string]term.Rect)
	}
	tabDragRef := matrix.UseRef(c, tabDragState{})
	dropPreviewRef := matrix.UseRef(c, DropPreview{})
	dropPreview, setDropPreview := matrix.UseState(c, DropPreview{})
	tearOffPreviewRef := matrix.UseRef(c, term.Rect{})
	tearOffPreview, setTearOffPreview := matrix.UseState(c, term.Rect{})

	floatDragRef := matrix.UseRef(c, floatDragState{})
	floatResizeRef := matrix.UseRef(c, floatResizeState{})
	floatDockDragRef := matrix.UseRef(c, floatDockDragState{})

	l := props.Layout
	maxPaneID := l.MaximizedPaneID
	maxInRoot := false
	maxInFloating := false
	if maxPaneID != "" {
		if _, ok := l.Panes[maxPaneID]; ok {
			maxInRoot = subtreeContainsPane(l.Root, maxPaneID)
			for _, fw := range l.Floating {
				// A minimized window is in the tray, not on screen: its pane cannot be the one
				// that fills the workspace. (Taken for maximized, it would hide the tiled
				// layout and the tray and show nothing in their place.)
				if fw.PaneID == maxPaneID && !fw.Minimized {
					maxInFloating = true
					break
				}
			}
		}
		if !maxInRoot && !maxInFloating {
			maxPaneID = ""
		}
	}

	activeGroups := make(map[string]bool)
	activeSplits := make(map[string]bool)
	collectTreeIDs(l.Root, activeGroups, activeSplits)
	slots.retain(l, activeGroups)
	if maxPaneID != "" {
		dropRegRef.Current.RetainGroups(nil)
		pruneRectMap(splitRectsRef.Current, nil)
		pruneRectMap(tabBarRectsRef.Current, nil)
	} else {
		dropRegRef.Current.RetainGroups(activeGroups)
		pruneRectMap(splitRectsRef.Current, activeSplits)
		pruneRectMap(tabBarRectsRef.Current, activeGroups)
	}

	activeFloats := make(map[string]bool, len(l.Floating))
	for _, fw := range l.Floating {
		if !fw.Minimized {
			activeFloats[fw.ID] = true
		}
	}

	// Reconcile mid-drag state if the dragged pane, split, or floating window was removed/minimized/maximized.
	if tabDragRef.Current.active && (maxPaneID != "" || !subtreeContainsPane(l.Root, tabDragRef.Current.paneID)) {
		tabDragRef.Current = tabDragState{}
	}
	if activeSplitRef.Current.splitID != "" && (maxPaneID != "" || !activeSplits[activeSplitRef.Current.splitID]) {
		activeSplitRef.Current = splitDragState{}
	}
	staleSplitDrag := draggingSplitID != "" && (maxPaneID != "" || !activeSplits[draggingSplitID])
	effDraggingSplitID := draggingSplitID
	if staleSplitDrag {
		effDraggingSplitID = ""
	}
	if floatDragRef.Current.active && (maxPaneID != "" || !activeFloats[floatDragRef.Current.floatID]) {
		floatDragRef.Current = floatDragState{}
	}
	if floatResizeRef.Current.active && (maxPaneID != "" || !activeFloats[floatResizeRef.Current.floatID]) {
		floatResizeRef.Current = floatResizeState{}
	}
	if floatDockDragRef.Current.active && (maxPaneID != "" || !activeFloats[floatDockDragRef.Current.floatID]) {
		floatDockDragRef.Current = floatDockDragState{}
	}

	anyPreviewDrag := (tabDragRef.Current.active && tabDragRef.Current.dragging) ||
		floatDragRef.Current.active ||
		floatDockDragRef.Current.active
	effDropPreview := dropPreview
	effTearOffPreview := tearOffPreview
	if !anyPreviewDrag {
		dropPreviewRef.Current = DropPreview{}
		tearOffPreviewRef.Current = term.Rect{}
		effDropPreview = DropPreview{}
		effTearOffPreview = term.Rect{}
	}

	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if staleSplitDrag {
			setDraggingSplit("")
		}
		if !anyPreviewDrag {
			if dropPreview.Zone != ZoneNone {
				setDropPreview(DropPreview{})
			}
			if !tearOffPreview.Empty() {
				setTearOffPreview(term.Rect{})
			}
		}
		return nil
	}, staleSplitDrag, anyPreviewDrag, dropPreview.Zone, tearOffPreview)

	area := slots.root
	if area.Empty() {
		area = term.Rect{W: win.W, H: win.H}
	}
	// Floating windows are kept inside the area, and the tray bar's row at the bottom of the
	// workspace is not part of it: a window there would cover the bar, or be covered by it.
	if maxPaneID == "" && minTrayBarShown(l, props.ShowMinBar) {
		area.H = max(0, area.H-minTrayBarHeight)
	}
	areaRef.Current = area

	rt := &workspaceRuntime{
		ctl:               ctl,
		slots:             slots,
		dropReg:           dropRegRef.Current,
		layoutRef:         layoutRef,
		emitLayout:        emitLayout,
		area:              area,
		renderPane:        props.RenderPane,
		splitRectsRef:     splitRectsRef,
		activeSplitRef:    activeSplitRef,
		draggingSplitID:   effDraggingSplitID,
		setDraggingSplit:  setDraggingSplit,
		tabBarRectsRef:    tabBarRectsRef,
		tabDragRef:        tabDragRef,
		dropPreviewRef:    dropPreviewRef,
		setDropPreview:    setDropPreview,
		tearOffPreviewRef: tearOffPreviewRef,
		setTearOffPreview: setTearOffPreview,
		floatDragRef:      floatDragRef,
		floatResizeRef:    floatResizeRef,
		floatDockDragRef:  floatDockDragRef,
	}

	rootStyle := props.Style
	if rootStyle.Width.IsAuto() {
		rootStyle.Width = style.Pct(100)
	}
	if rootStyle.Height.IsAuto() {
		rootStyle.Height = style.Pct(100)
	}
	rootStyle.FlexDirection = style.Column
	rootStyle.Overflow = style.OverflowHidden
	if !rootStyle.BG.IsSet() {
		rootStyle.BG = th.Canvas
	}

	var mainContent matrix.Node
	if l.Root != nil {
		mainContent = renderTreeNode(l, l.Root, th, rt)
	} else {
		mainContent = matrix.Box(
			matrix.HostProps{
				TestID: "dock-empty",
				Style: style.Style{
					FlexGrow:       1,
					JustifyContent: style.JustifyCenter,
					AlignItems:     style.AlignCenter,
				},
			},
			matrix.Text("Empty Workspace", style.Style{FG: th.TextMuted}),
		)
	}
	mainMode := matrix.ActivityVisible
	if maxInFloating {
		mainMode = matrix.ActivityHidden
	}

	children := make([]matrix.Node, 0, 3+len(l.Panes)+len(l.Floating))
	children = append(children, matrix.Box(
		matrix.HostProps{
			Style: style.Style{
				FlexGrow:  1,
				FlexBasis: style.Cells(0),
				Overflow:  style.OverflowHidden,
			},
		},
		matrix.Activity(mainMode, mainContent).WithKey("dock-main-tree"),
	).WithKey("dock-main"))

	var minBar matrix.Node
	if maxPaneID == "" {
		minBar = renderMinTrayBar(l, props.ShowMinBar, th, rt)
	}
	children = append(children, minBar)
	children = append(children, renderPaneLayer(l, maxPaneID, maxInFloating, th, rt)...)

	if maxPaneID == "" {
		if previewPortal := renderDragPreviewPortal(th, effDropPreview, effTearOffPreview); previewPortal != nil {
			children = append(children, previewPortal)
		}
	}

	return matrix.Box(
		matrix.HostProps{TestID: "dock-workspace", Style: rootStyle, OnLayout: slots.reportRoot},
		children...,
	)
}

// renderPaneLayer renders every pane body as a positioned item directly under the workspace
// root, in paint order: tiled panes (tree order) first, then each floating window's chrome
// followed by its pane, from the lowest ZIndex to the highest. Floating windows therefore stack
// by ZIndex above the tiled layout and below application overlays (Portals), and later windows
// are hit-tested first.
func renderPaneLayer(l Layout, maxPaneID string, maxInFloating bool, th *style.Theme, rt *workspaceRuntime) []matrix.Node {
	var nodes []matrix.Node
	var walk func(n *Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		if n.Kind == KindTabs {
			activeIdx := max(0, min(len(n.Tabs)-1, n.ActiveTab))
			for i, pid := range n.Tabs {
				shown := !maxInFloating && i == activeIdx
				if maxPaneID != "" {
					shown = !maxInFloating && pid == maxPaneID
				}
				nodes = append(nodes, renderPaneItem(l, pid, "g:"+n.ID, th.Surface, shown, rt))
			}
			return
		}
		walk(n.First)
		walk(n.Second)
	}
	walk(l.Root)

	floats := make([]FloatingWindow, len(l.Floating))
	copy(floats, l.Floating)
	sort.SliceStable(floats, func(i, j int) bool { return floats[i].ZIndex < floats[j].ZIndex })
	for _, fw := range floats {
		isMax := maxInFloating && fw.PaneID == maxPaneID
		shown := !fw.Minimized && (maxPaneID == "" || isMax)
		mode := matrix.ActivityHidden
		if shown {
			mode = matrix.ActivityVisible
		}
		nodes = append(nodes, matrix.Activity(mode, renderFloatingWindow(l, fw, isMax, th, rt)).WithKey("dock-float-act-"+fw.ID))
		bg := floatingWindowBG(th)
		if isMax {
			bg = th.Canvas
		}
		nodes = append(nodes, renderPaneItem(l, fw.PaneID, "f:"+fw.ID, bg, shown, rt))
	}
	return nodes
}

// renderPaneItem positions paneID's body over the measured slot. Until a new slot has been
// measured (for example right after a move) the body stays where it was last shown; the
// measurement re-renders the workspace before the frame is painted.
func renderPaneItem(l Layout, paneID, slot string, bg style.Color, shown bool, rt *workspaceRuntime) matrix.Node {
	m := rt.slots
	rect, ok := m.slots[slot]
	if !ok {
		rect, ok = m.last[paneID]
	}
	if ok && shown {
		m.last[paneID] = rect
	}
	mode := matrix.ActivityHidden
	if shown {
		mode = matrix.ActivityVisible
	}
	host := matrix.Memo(paneHostComponent, paneHostProps{
		pane:       l.Panes[paneID],
		active:     paneID == l.ActivePaneID,
		renderPane: rt.renderPane,
		ctl:        rt.ctl,
	}, nil)
	return matrix.Activity(mode, matrix.Box(
		matrix.HostProps{
			Style: style.Style{
				Position: style.PositionAbsolute,
				Left:     style.IntPtr(rect.X - m.root.X),
				Top:      style.IntPtr(rect.Y - m.root.Y),
				Width:    style.Cells(rect.W),
				Height:   style.Cells(rect.H),
				BG:       bg,
				Overflow: style.OverflowHidden,
			},
		},
		host,
	)).WithKey("dock-pane-item-" + paneID)
}

func renderMaxBanner(th *style.Theme, pane PaneMeta, rt *workspaceRuntime) matrix.Node {
	title := paneDisplayLabel(pane)
	return matrix.Row(
		matrix.HostProps{
			TestID: "dock-max-banner",
			Style: style.Style{
				Height:         style.Cells(1),
				BG:             th.SurfaceElevated,
				Padding:        style.PadXY(1, 0),
				JustifyContent: style.JustifySpaceBetween,
				NoShrink:       true,
			},
		},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			matrix.Text(title, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
			matrix.Box(
				matrix.HostProps{Style: style.Style{BG: th.AccentSubtle, Padding: style.PadXY(1, 0), Height: style.Cells(1), NoShrink: true}},
				matrix.Text("MAXIMIZED", style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
			),
		),
		matrix.Box(
			matrix.HostProps{
				TestID: "dock-restore-maximize",
				Style: style.Style{
					BG:       th.SurfaceHover,
					Padding:  style.PadXY(1, 0),
					Height:   style.Cells(1),
					NoShrink: true,
				},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button != term.MouseLeft {
							return // the button acts on the left mouse button only
						}
						ev.StopPropagation()
						rt.emitLayout(rt.layoutRef.Current.RestoreMaximize())
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
					},
				},
			},
			matrix.Text("⤢ Restore", style.Style{FG: th.TextPrimary, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		),
	)
}

func renderTreeNode(l Layout, n *Node, th *style.Theme, rt *workspaceRuntime) matrix.Node {
	if n == nil {
		return nil
	}
	if n.Kind == KindTabs {
		return renderTabGroup(l, n, th, rt)
	}
	return renderSplitNode(l, n, th, rt)
}

// minExtent returns the smallest size, along the horizontal (width) or vertical (height) axis,
// that n's panes accept: a tab group needs the largest MinW/MinH of its tabs, a split along the
// same axis needs both sides plus its divider, a split across it the larger side.
func minExtent(l Layout, n *Node, horiz bool) int {
	if n == nil {
		return 0
	}
	if n.Kind == KindTabs {
		m := 0
		for _, pid := range n.Tabs {
			meta := l.Panes[pid]
			if horiz {
				m = max(m, meta.MinW)
			} else {
				m = max(m, meta.MinH)
			}
		}
		return m
	}
	a, b := minExtent(l, n.First, horiz), minExtent(l, n.Second, horiz)
	if (n.Direction == SplitHorizontal) == horiz {
		return a + 1 + b
	}
	return max(a, b)
}

// splitFirstCells clamps the size of a split's first side, for a pointer at rel cells into a
// split of extent cells, so both sides keep their panes' minimum sizes. When the minimums
// cannot both fit, the space left by the divider is shared in proportion to them.
func splitFirstCells(rel, extent, minFirst, minSecond int) int {
	avail := extent - 1
	if avail <= 0 {
		return 0
	}
	if minFirst+minSecond > avail {
		return avail * minFirst / (minFirst + minSecond)
	}
	return max(minFirst, min(rel, avail-minSecond))
}

func renderSplitNode(l Layout, n *Node, th *style.Theme, rt *workspaceRuntime) matrix.Node {
	isHoriz := n.Direction == SplitHorizontal
	ratio := clampSplitRatio(n.Ratio)
	pct := ratio * 100.0

	maxID := l.MaximizedPaneID
	firstHasMax := maxID != "" && subtreeContainsPane(n.First, maxID)
	secondHasMax := maxID != "" && subtreeContainsPane(n.Second, maxID)
	hideFirst := maxID != "" && secondHasMax && !firstHasMax
	hideSecond := maxID != "" && firstHasMax && !secondHasMax

	var firstStyle, secondStyle, divStyle style.Style
	divChar := '│'
	if isHoriz {
		firstStyle = style.Style{Width: style.Pct(pct), Height: style.Pct(100), NoShrink: true, Overflow: style.OverflowHidden}
		secondStyle = style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Height: style.Pct(100), Overflow: style.OverflowHidden}
		divStyle = style.Style{Width: style.Cells(1), Height: style.Pct(100), NoShrink: true}
	} else {
		divChar = '─'
		firstStyle = style.Style{Height: style.Pct(pct), Width: style.Pct(100), NoShrink: true, Overflow: style.OverflowHidden}
		secondStyle = style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Width: style.Pct(100), Overflow: style.OverflowHidden}
		divStyle = style.Style{Height: style.Cells(1), Width: style.Pct(100), NoShrink: true}
	}
	if hideFirst {
		firstStyle = style.Style{Width: style.Cells(0), Height: style.Cells(0), Overflow: style.OverflowHidden}
		secondStyle = style.Style{Width: style.Pct(100), Height: style.Pct(100), FlexGrow: 1, Overflow: style.OverflowHidden}
	} else if hideSecond {
		firstStyle = style.Style{Width: style.Pct(100), Height: style.Pct(100), FlexGrow: 1, Overflow: style.OverflowHidden}
		secondStyle = style.Style{Width: style.Cells(0), Height: style.Cells(0), Overflow: style.OverflowHidden}
	}

	divColor := th.Border
	if rt.draggingSplitID == n.ID {
		divColor = th.Accent
	}

	splitID := n.ID
	updateSplitFromPointer := func(mx, my int) {
		rect := rt.splitRectsRef.Current[splitID]
		var extent, rel int
		if isHoriz && rect.W > 2 {
			extent = rect.W
			rel = mx - rect.X
		} else if !isHoriz && rect.H > 2 {
			extent = rect.H
			rel = my - rect.Y
		} else {
			return
		}
		cur := rt.layoutRef.Current
		split := findSplitByID(cur.Root, splitID)
		if split == nil {
			return
		}
		cell := splitFirstCells(rel, extent,
			minExtent(cur, split.First, isHoriz), minExtent(cur, split.Second, isHoriz))
		// The first side is laid out as floor(ratio*extent) cells: aim at the middle of the
		// target cell so floating-point error never lands one cell short.
		nextRatio := clampSplitRatio((float64(cell) + 0.5) / float64(extent))
		if rt.activeSplitRef.Current.splitID == splitID &&
			rt.activeSplitRef.Current.extent == extent &&
			rt.activeSplitRef.Current.lastCell == cell {
			return
		}
		rt.activeSplitRef.Current = splitDragState{
			splitID:  splitID,
			extent:   extent,
			lastCell: cell,
		}
		rt.emitLayout(cur.ResizeSplit(splitID, nextRatio))
	}

	var divider matrix.Node
	if !hideFirst && !hideSecond {
		divider = matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
			for y := r.Y; y < r.Y+r.H; y++ {
				for x := r.X; x < r.X+r.W; x++ {
					buf.SetCell(x, y, term.Cell{Rune: divChar, Width: 1, FG: divColor})
				}
			}
		}, matrix.HostProps{
			TestID: "dock-splitter-" + splitID,
			Style:  divStyle,
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Button != term.MouseLeft {
						return
					}
					ev.StopPropagation()
					rect := rt.splitRectsRef.Current[splitID]
					extent := rect.H
					if isHoriz {
						extent = rect.W
					}
					rt.activeSplitRef.Current = splitDragState{
						splitID:  splitID,
						extent:   extent,
						lastCell: int(ratio * float64(extent)),
					}
					rt.setDraggingSplit(splitID)
				},
				OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Action == term.MouseDrag && rt.activeSplitRef.Current.splitID == splitID {
						ev.StopPropagation()
						updateSplitFromPointer(ev.X, ev.Y)
					}
				},
				OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
					if rt.activeSplitRef.Current.splitID == splitID {
						ev.StopPropagation()
						rt.activeSplitRef.Current = splitDragState{}
						rt.setDraggingSplit("")
					}
				},
			},
		}).WithKey("split-div-" + splitID)
	}

	dir := style.Column
	if isHoriz {
		dir = style.Row
	}

	firstMode := matrix.ActivityVisible
	if hideFirst {
		firstMode = matrix.ActivityHidden
	}
	secondMode := matrix.ActivityVisible
	if hideSecond {
		secondMode = matrix.ActivityHidden
	}

	return matrix.Box(
		matrix.HostProps{
			TestID: "dock-split-" + splitID,
			OnLayout: func(r term.Rect) {
				if rt.layoutRef.Current.MaximizedPaneID == "" {
					rt.splitRectsRef.Current[splitID] = r
				}
			},
			Style: style.Style{
				FlexDirection: dir,
				FlexGrow:      1,
				FlexBasis:     style.Cells(0),
				Overflow:      style.OverflowHidden,
			},
		},
		matrix.Box(
			matrix.HostProps{Style: firstStyle},
			matrix.Activity(firstMode, renderTreeNode(l, n.First, th, rt)).WithKey("split-first-act-"+splitID),
		).WithKey("split-first-"+splitID),
		divider,
		matrix.Box(
			matrix.HostProps{Style: secondStyle},
			matrix.Activity(secondMode, renderTreeNode(l, n.Second, th, rt)).WithKey("split-second-act-"+splitID),
		).WithKey("split-second-"+splitID),
	).WithKey("split-" + splitID)
}

func renderTabGroup(l Layout, group *Node, th *style.Theme, rt *workspaceRuntime) matrix.Node {
	if len(group.Tabs) == 0 {
		return nil
	}
	activeIdx := max(0, min(len(group.Tabs)-1, group.ActiveTab))
	activeTabID := group.Tabs[activeIdx]
	groupFocused := activeTabID == l.ActivePaneID
	groupID := group.ID
	maxID := l.MaximizedPaneID
	groupHasMax := maxID != "" && groupContainsPane(group, maxID)

	var topBar matrix.Node
	if groupHasMax {
		topBar = renderMaxBanner(th, l.Panes[maxID], rt)
	} else {
		// The bar is as wide as the group's body slot, less the maximize button.
		stripW := 0
		if body, ok := rt.slots.slots["g:"+groupID]; ok {
			stripW = body.W - groupMaxButtonWidth
		}
		scrollX, selectedMaxW := tabStripView(l, group, activeIdx, stripW)

		tabButtons := make([]matrix.Node, 0, len(group.Tabs))
		for i, pid := range group.Tabs {
			pane := l.Panes[pid]
			isSelected := i == activeIdx
			isGlobalActive := pid == l.ActivePaneID
			maxW := 0
			if isSelected {
				maxW = selectedMaxW
			}
			tabButtons = append(tabButtons, renderTabHeaderButton(pane, groupID, len(group.Tabs), isSelected, isGlobalActive, maxW, th, rt))
		}

		tabBarLeft := matrix.Row(
			matrix.HostProps{
				ScrollX: scrollX,
				Style: style.Style{
					FlexGrow:  1,
					FlexBasis: style.Cells(0),
					Gap:       1,
					Overflow:  style.OverflowHidden,
				},
			},
			tabButtons...,
		)

		maxBtn := matrix.Box(
			matrix.HostProps{
				TestID: "dock-group-max-" + groupID,
				Style: style.Style{
					Padding:  style.PadXY(1, 0),
					Height:   style.Cells(1),
					NoShrink: true,
				},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button != term.MouseLeft {
							return // the button acts on the left mouse button only
						}
						ev.StopPropagation()
						rt.emitLayout(rt.layoutRef.Current.ToggleMaximize(activeTabID))
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
					},
				},
			},
			matrix.Text("⤢", style.Style{FG: th.TextSecondary, TextWrap: style.WrapNone, NoShrink: true}),
		)

		barBG := th.SurfaceElevated
		if groupFocused {
			barBG = th.SurfaceActive
		}
		topBar = matrix.Row(
			matrix.HostProps{
				TestID: "dock-tabbar-" + groupID,
				OnLayout: func(r term.Rect) {
					if rt.layoutRef.Current.MaximizedPaneID == "" {
						rt.tabBarRectsRef.Current[groupID] = r
					}
				},
				Style: style.Style{
					Height:         style.Cells(1),
					BG:             barBG,
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				},
			},
			tabBarLeft,
			maxBtn,
		).WithKey("tabbar-" + groupID)
	}

	// The body is an empty slot: the group's tab bodies are rendered by renderPaneLayer and
	// positioned over it, every tab in an Activity so inactive tabs keep their Hook state and
	// scroll offsets offscreen while staying invisible to the FocusManager.
	bodyBox := matrix.Box(
		matrix.HostProps{
			OnLayout: func(r term.Rect) { rt.slots.report("g:"+groupID, r) },
			Style: style.Style{
				FlexGrow:  1,
				FlexBasis: style.Cells(0),
				BG:        th.Surface,
				Overflow:  style.OverflowHidden,
			},
		},
	).WithKey("group-body-" + groupID)

	return matrix.Col(
		matrix.HostProps{
			TestID: "dock-group-" + groupID,
			OnLayout: func(r term.Rect) {
				if rt.layoutRef.Current.MaximizedPaneID == "" {
					rt.dropReg.RegisterGroup(groupID, r)
				}
			},
			Style: style.Style{
				FlexGrow:  1,
				FlexBasis: style.Cells(0),
				BG:        th.Surface,
				Overflow:  style.OverflowHidden,
			},
		},
		topBar,
		bodyBox,
	).WithKey("group-" + groupID)
}

// groupMaxButtonWidth is the width of a tab bar's maximize button (padding and glyph).
const groupMaxButtonWidth = 3

// tabHeaderWidth is the width renderTabHeaderButton lays pane's tab out at: padding, label,
// and a gap and a glyph for each of the float and close buttons.
func tabHeaderWidth(pane PaneMeta) int {
	w := 2 + term.StringWidth(paneDisplayLabel(pane))
	if pane.Floatable {
		w += 2
	}
	if pane.Closable {
		w += 2
	}
	return w
}

// tabStripView keeps the selected tab of group (index activeIdx) in a tab strip stripW cells
// wide: it returns how far to scroll the strip, and the width to cap the selected tab at (0
// for none) when the tab alone is wider than the strip. An unmeasured strip is not scrolled.
func tabStripView(l Layout, group *Node, activeIdx, stripW int) (scrollX, selectedMaxW int) {
	if stripW <= 0 {
		return 0, 0
	}
	end, x := 0, 0
	for i, pid := range group.Tabs {
		w := tabHeaderWidth(l.Panes[pid])
		if i == activeIdx {
			if w > stripW {
				w, selectedMaxW = stripW, stripW
			}
			end = x + w
		}
		x += w + 1 // the strip's gap
	}
	return max(0, end-stripW), selectedMaxW
}

func renderTabHeaderButton(pane PaneMeta, groupID string, tabCount int, selected, globalActive bool, maxW int, th *style.Theme, rt *workspaceRuntime) matrix.Node {
	fg := th.TextSecondary
	bg := style.NoColor
	attrs := style.AttrNone
	if selected {
		bg = th.Surface
		fg = th.TextPrimary
		attrs = style.AttrBold
	}
	if globalActive {
		fg = th.Accent
		bg = th.Surface
		attrs = style.AttrBold
	}

	paneID := pane.ID
	label := paneDisplayLabel(pane)
	labelStyle := style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone, NoShrink: true}
	if maxW > 0 {
		// A tab capped to the strip shortens its label, never its buttons.
		labelStyle.TextWrap, labelStyle.NoShrink = style.WrapTruncate, false
	}
	var items []matrix.Node
	items = append(items, matrix.Text(label, labelStyle))

	if pane.Floatable {
		items = append(items, matrix.Box(
			matrix.HostProps{
				TestID: "dock-tab-float-" + paneID,
				Style:  style.Style{Height: style.Cells(1), NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button != term.MouseLeft {
							return // the button acts on the left mouse button only
						}
						ev.StopPropagation()
						rect := defaultFloatRectForPane(pane, len(rt.layoutRef.Current.Floating), rt.area)
						rt.emitLayout(rt.layoutRef.Current.UndockToFloat(paneID, rect))
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
					},
				},
			},
			matrix.Text("⧉", style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
		))
	}

	if pane.Closable {
		items = append(items, matrix.Box(
			matrix.HostProps{
				TestID: "dock-tab-close-" + paneID,
				Style:  style.Style{Height: style.Cells(1), NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button != term.MouseLeft {
							return // the button acts on the left mouse button only
						}
						ev.StopPropagation()
						rt.emitLayout(rt.layoutRef.Current.ClosePane(paneID))
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
					},
				},
			},
			matrix.Text("×", style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
		))
	}

	return matrix.Row(
		matrix.HostProps{
			TestID: "dock-tab-" + paneID,
			Style: style.Style{
				BG:       bg,
				Padding:  style.PadXY(1, 0),
				Gap:      1,
				Height:   style.Cells(1),
				MaxWidth: maxW,
				NoShrink: true,
			},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Button != term.MouseLeft {
						return
					}
					ev.StopPropagation()
					rt.emitLayout(rt.layoutRef.Current.SelectTab(paneID))
					rt.tabDragRef.Current = tabDragState{
						active:        true,
						paneID:        paneID,
						sourceGroupID: groupID,
						tabCount:      tabCount,
						floatable:     pane.Floatable,
						minW:          pane.MinW,
						minH:          pane.MinH,
						startX:        ev.X,
						startY:        ev.Y,
						tabBarRect:    rt.tabBarRectsRef.Current[groupID],
					}
				},
				OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Action != term.MouseDrag {
						return
					}
					st := &rt.tabDragRef.Current
					if !st.active || st.paneID != paneID {
						return
					}
					ev.StopPropagation()
					dx := absInt(ev.X - st.startX)
					dy := absInt(ev.Y - st.startY)
					outsideBar := st.tabBarRect.Empty() || !st.tabBarRect.Contains(ev.X, ev.Y)
					if !st.dragging && (dx >= 2 || dy >= 2 || outsideBar) {
						st.dragging = true
					}
					if !st.dragging {
						return
					}

					preview := rt.dropReg.ComputeDropTarget(ev.X, ev.Y, st.sourceGroupID)
					if preview.Zone == ZoneNone && st.tabCount > 1 {
						self := rt.dropReg.ComputeDropTarget(ev.X, ev.Y, "")
						if self.TargetGroupID == st.sourceGroupID && self.Zone != ZoneCenter && self.Zone != ZoneNone {
							preview = self
						}
					}

					if preview.Zone != ZoneNone {
						rt.dropPreviewRef.Current = preview
						rt.setDropPreview(preview)
						if !rt.tearOffPreviewRef.Current.Empty() {
							rt.tearOffPreviewRef.Current = term.Rect{}
							rt.setTearOffPreview(term.Rect{})
						}
						return
					}

					if rt.dropPreviewRef.Current.Zone != ZoneNone {
						rt.dropPreviewRef.Current = DropPreview{}
						rt.setDropPreview(DropPreview{})
					}
					if st.floatable && outsideBar && (dx >= 3 || dy >= 3) {
						rect := computeTearOffRect(ev.X, ev.Y, st.minW, st.minH, rt.area)
						rt.tearOffPreviewRef.Current = rect
						rt.setTearOffPreview(rect)
					} else if !rt.tearOffPreviewRef.Current.Empty() {
						rt.tearOffPreviewRef.Current = term.Rect{}
						rt.setTearOffPreview(term.Rect{})
					}
				},
				OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
					st := rt.tabDragRef.Current
					if !st.active || st.paneID != paneID {
						return
					}
					ev.StopPropagation()
					rt.tabDragRef.Current = tabDragState{}
					prev := rt.dropPreviewRef.Current
					tear := rt.tearOffPreviewRef.Current
					rt.dropPreviewRef.Current = DropPreview{}
					rt.tearOffPreviewRef.Current = term.Rect{}
					rt.setDropPreview(DropPreview{})
					rt.setTearOffPreview(term.Rect{})

					if !st.dragging {
						return
					}
					if prev.Zone != ZoneNone {
						rt.emitLayout(rt.layoutRef.Current.MoveTab(st.paneID, prev.TargetGroupID, prev.Zone))
					} else if !tear.Empty() && st.floatable {
						rt.emitLayout(rt.layoutRef.Current.UndockToFloat(st.paneID, tear))
					}
				},
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
				},
			},
		},
		items...,
	).WithKey("tab-" + paneID)
}

type paneHostProps struct {
	pane       PaneMeta
	active     bool
	renderPane PaneRenderer
	ctl        *dockController
}

// paneHostComponent is memoized on its props (pane metadata, active flag, render function and
// the Workspace's stable controller): moving a splitter or a window re-renders no pane body
// whose props are unchanged, provided RenderPane keeps its identity (for example UseCallback).
func paneHostComponent(c *matrix.Ctx, p paneHostProps) matrix.Node {
	var body matrix.Node
	if p.renderPane != nil {
		body = p.renderPane(c, p.pane, p.active)
	} else {
		body = matrix.FC(defaultPaneFallback, p.pane)
	}
	paneID := p.pane.ID
	ctl := p.ctl
	activate := func(_ *matrix.SyntheticMouseEvent) {
		if ctl != nil {
			ctl.focusPane(paneID)
		}
	}
	return matrix.Box(
		matrix.HostProps{
			TestID: "dock-pane-" + paneID,
			Style: style.Style{
				Width:    style.Pct(100),
				Height:   style.Pct(100),
				FlexGrow: 1,
				Overflow: style.OverflowHidden,
			},
			// A press activates the pane. Content that keeps the mouse-down to itself (an editor
			// placing its caret) still lets the click that follows it through, and content that
			// takes the click (a button) lets the mouse-down through, so both are listened to.
			Handlers: matrix.EventHandlers{
				OnMouseDown: activate,
				OnClick:     activate,
			},
		},
		body,
	)
}

func defaultPaneFallback(c *matrix.Ctx, pane PaneMeta) matrix.Node {
	th := matrix.UseTheme(c)
	return matrix.Box(
		matrix.HostProps{Style: style.Style{Padding: style.PadXY(1, 0), FlexGrow: 1}},
		matrix.Text(paneDisplayLabel(pane), style.Style{FG: th.TextPrimary}),
	)
}

func paneDisplayLabel(p PaneMeta) string {
	title := p.Title
	if title == "" {
		title = p.ID
	}
	if p.Icon != "" {
		return p.Icon + " " + title
	}
	return title
}

func collectTreeIDs(n *Node, groups, splits map[string]bool) {
	if n == nil {
		return
	}
	if n.Kind == KindTabs {
		groups[n.ID] = true
		return
	}
	if n.Kind == KindSplit {
		splits[n.ID] = true
	}
	collectTreeIDs(n.First, groups, splits)
	collectTreeIDs(n.Second, groups, splits)
}

func pruneRectMap(m map[string]term.Rect, keep map[string]bool) {
	for id := range m {
		if !keep[id] {
			delete(m, id)
		}
	}
}

func subtreeContainsPane(n *Node, paneID string) bool {
	if n == nil || paneID == "" {
		return false
	}
	if n.Kind == KindTabs {
		return groupContainsPane(n, paneID)
	}
	return subtreeContainsPane(n.First, paneID) || subtreeContainsPane(n.Second, paneID)
}

func groupContainsPane(group *Node, paneID string) bool {
	if group == nil || group.Kind != KindTabs || paneID == "" {
		return false
	}
	for _, pid := range group.Tabs {
		if pid == paneID {
			return true
		}
	}
	return false
}

// defaultFloatRectForPane places a new floating window for pane inside area (the workspace's
// screen rect; zero-origin window size when not yet measured), cascading by existingCount.
func defaultFloatRectForPane(pane PaneMeta, existingCount int, area term.Rect) term.Rect {
	w := max(pane.MinW, defaultFloatMinW)
	h := max(pane.MinH, defaultFloatMinH)
	if area.W > 0 {
		w = max(w, min(36, max(defaultFloatMinW, area.W/2)))
		w = min(w, max(defaultFloatMinW, area.W-4))
	} else {
		w = max(w, 32)
	}
	if area.H > 0 {
		h = max(h, min(12, max(defaultFloatMinH, area.H/2)))
		h = min(h, max(defaultFloatMinH, area.H-4))
	} else {
		h = max(h, 10)
	}
	x := 4 + (existingCount*2)%8
	y := 2 + (existingCount % 4)
	if area.W > 0 {
		x = min(max(0, (area.W-w)/2+(existingCount%3)*2), max(0, area.W-w))
	}
	if area.H > 0 {
		y = min(max(0, (area.H-h)/2+(existingCount%3)), max(0, area.H-h))
	}
	return term.Rect{X: area.X + x, Y: area.Y + y, W: w, H: h}
}

// computeTearOffRect returns the floating window rect previewed (and created) when a tab is
// torn off at screen point (mx, my), kept inside area.
func computeTearOffRect(mx, my, minW, minH int, area term.Rect) term.Rect {
	w := max(minW, 30)
	h := max(minH, 10)
	if area.W > 0 {
		w = min(w, max(defaultFloatMinW, area.W-2))
	}
	if area.H > 0 {
		h = min(h, max(defaultFloatMinH, area.H-2))
	}
	x := max(area.X, mx-w/2)
	y := max(area.Y, my-1)
	if area.W > 0 {
		x = min(x, max(area.X, area.X+area.W-w))
	}
	if area.H > 0 {
		y = min(y, max(area.Y, area.Y+area.H-h))
	}
	return term.Rect{X: x, Y: y, W: w, H: h}
}

// clampRectInto returns r moved (and, only when it is larger than area, shrunk) so that it
// lies inside area. A zero area leaves r unchanged.
func clampRectInto(r, area term.Rect) term.Rect {
	if area.W <= 0 || area.H <= 0 {
		return r
	}
	r.W = max(0, min(r.W, area.W))
	r.H = max(0, min(r.H, area.H))
	r.X = max(area.X, min(r.X, area.X+area.W-r.W))
	r.Y = max(area.Y, min(r.Y, area.Y+area.H-r.H))
	return r
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// KeymapBindings returns standard IDE window-management [keymap.Binding] definitions
// wired to getLayout and onChange:
//   - ctrl+w c: close active pane (when Closable)
//   - ctrl+w m: toggle maximize active pane
//   - ctrl+w f: toggle float/dock active pane (when Floatable or already floating)
//   - ctrl+tab / ctrl+w w: cycle to next pane
//   - ctrl+shift+tab: cycle to previous pane
//   - alt+]: next tab in active group
//   - alt+[: previous tab in active group
func KeymapBindings(getLayout func() Layout, onChange func(Layout)) []keymap.Binding {
	return keymapBindings(getLayout, onChange, nil)
}

// keymapBindings is KeymapBindings for a caller that knows the area floating windows are
// placed in (the Workspace does; getArea may be nil).
func keymapBindings(getLayout func() Layout, onChange func(Layout), getArea func() term.Rect) []keymap.Binding {
	apply := func(fn func(Layout) Layout) {
		if getLayout == nil || onChange == nil {
			return
		}
		cur := getLayout()
		next := fn(cur)
		onChange(next)
	}

	return []keymap.Binding{
		{
			ID:         "dock.close",
			Keys:       []string{"ctrl+w c"},
			Category:   "Window",
			Title:      "Close Active Pane",
			ShortLabel: "Close",
			Run: func() {
				apply(func(l Layout) Layout {
					if l.ActivePaneID == "" {
						return l
					}
					meta, ok := l.Panes[l.ActivePaneID]
					if !ok || !meta.Closable {
						return l
					}
					return l.ClosePane(l.ActivePaneID)
				})
			},
		},
		{
			ID:         "dock.maximize",
			Keys:       []string{"ctrl+w m"},
			Category:   "Window",
			Title:      "Toggle Maximize Pane",
			ShortLabel: "Max",
			Run: func() {
				apply(func(l Layout) Layout {
					return l.ToggleMaximize(l.ActivePaneID)
				})
			},
		},
		{
			ID:         "dock.float",
			Keys:       []string{"ctrl+w f"},
			Category:   "Window",
			Title:      "Toggle Float Pane",
			ShortLabel: "Float",
			Run: func() {
				apply(func(l Layout) Layout {
					if l.ActivePaneID == "" {
						return l
					}
					for _, fw := range l.Floating {
						if fw.PaneID == l.ActivePaneID {
							targetGrp := ""
							if grp := firstTabGroup(l.Root); grp != nil {
								targetGrp = grp.ID
							}
							return l.DockFloating(fw.ID, targetGrp, ZoneCenter)
						}
					}
					meta, ok := l.Panes[l.ActivePaneID]
					if !ok || !meta.Floatable {
						return l
					}
					// Placed like a window floated with the mouse: sized for the workspace and
					// stepped away from the windows already floating, not always on one spot.
					var area term.Rect
					if getArea != nil {
						area = getArea()
					}
					rect := defaultFloatRectForPane(meta, len(l.Floating), area)
					return l.UndockToFloat(l.ActivePaneID, rect)
				})
			},
		},
		{
			ID:         "dock.cycle-next",
			Keys:       []string{"ctrl+tab", "ctrl+w w"},
			Category:   "Window",
			Title:      "Cycle Next Pane",
			ShortLabel: "Next Pane",
			Run: func() {
				apply(func(l Layout) Layout {
					return l.CyclePane(+1)
				})
			},
		},
		{
			ID:         "dock.cycle-prev",
			Keys:       []string{"ctrl+shift+tab"},
			Category:   "Window",
			Title:      "Cycle Previous Pane",
			ShortLabel: "Prev Pane",
			Run: func() {
				apply(func(l Layout) Layout {
					return l.CyclePane(-1)
				})
			},
		},
		{
			ID:         "dock.next-tab",
			Keys:       []string{"alt+]"},
			Category:   "Window",
			Title:      "Next Tab",
			ShortLabel: "Next Tab",
			Run: func() {
				apply(func(l Layout) Layout {
					return l.NextTab()
				})
			},
		},
		{
			ID:         "dock.prev-tab",
			Keys:       []string{"alt+["},
			Category:   "Window",
			Title:      "Previous Tab",
			ShortLabel: "Prev Tab",
			Run: func() {
				apply(func(l Layout) Layout {
					return l.PrevTab()
				})
			},
		},
	}
}

package ui

import (
	"fmt"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// TabItem defines one tab in a Tabs strip.
type TabItem struct {
	ID    string
	Label string
	Badge string
}

// TabsProps configures an interactive horizontal tab bar.
type TabsProps struct {
	Items    []TabItem
	ActiveID string
	OnChange func(id string)
	TestID   string      // names the strip; the tab of item X is "<TestID>-tab-X" ("tab-X" without a TestID)
	Style    style.Style // laid over the strip's own style
}

// Tabs renders a sleek modern tab strip with active accent underline and click support.
func Tabs(props TabsProps) matrix.Node {
	return matrix.FC(tabsComponent, props)
}

func tabsComponent(c *matrix.Ctx, p TabsProps) matrix.Node {
	th := matrix.UseTheme(c)
	nodes := make([]matrix.Node, 0, len(p.Items))
	for _, item := range p.Items {
		it := item
		active := it.ID == p.ActiveID
		fg := th.TextSecondary
		bg := style.NoColor
		attrs := style.AttrNone
		indicator := " "
		indColor := th.BorderSubtle
		if active {
			fg = th.Accent
			bg = th.SurfaceElevated
			attrs = style.AttrBold
			indicator = "━"
			indColor = th.Accent
		}
		label := it.Label
		if it.Badge != "" {
			label += " (" + it.Badge + ")"
		}
		indLine := strings.Repeat(indicator, max(1, term.StringWidth(label)+2))

		nodes = append(nodes, matrix.Col(
			matrix.HostProps{
				TestID: subTestID(p.TestID, "tab-"+it.ID),
				Style:  style.Style{BG: bg, NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if p.OnChange != nil {
							p.OnChange(it.ID)
						}
					},
				},
			},
			matrix.Box(
				matrix.HostProps{Style: style.Style{Padding: style.PadXY(1, 0), Height: style.Cells(1)}},
				matrix.Text(label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone, NoShrink: true}),
			),
			matrix.Text(indLine, style.Style{FG: indColor, Height: style.Cells(1), TextWrap: style.WrapNone, NoShrink: true}),
		).WithKey("tab-"+it.ID))
	}
	return matrix.Row(
		matrix.HostProps{
			TestID: p.TestID,
			Style: style.Style{
				Height:   style.Cells(2),
				Gap:      1,
				BG:       th.Surface,
				NoShrink: true,
			}.Merge(p.Style),
		},
		nodes...,
	)
}

// TreeItem represents one node in a hierarchical TreeView.
type TreeItem struct {
	ID       string
	Label    string
	Icon     string
	Meta     string
	Children []TreeItem
}

// TreeViewProps configures an interactive expandable TreeView.
type TreeViewProps struct {
	Items      []TreeItem
	SelectedID string
	FocusID    string
	TestID     string
	Style      style.Style
	OnSelect   func(item TreeItem)
}

type flatTreeRow struct {
	item     TreeItem
	depth    int
	hasChild bool
	expanded bool
}

// TreeView renders a keyboard & mouse navigable hierarchical tree with expand/collapse state.
func TreeView(props TreeViewProps) matrix.Node {
	return matrix.FC(treeViewComponent, props)
}

func treeViewComponent(c *matrix.Ctx, p TreeViewProps) matrix.Node {
	th := matrix.UseTheme(c)
	// The VirtualList below is the focusable element and registers p.FocusID (or an id of its
	// own); registering it here as well would only subscribe the tree to every focus move and
	// re-flatten all of it each time.
	expanded, setExpanded := matrix.UseStateFunc(c, map[string]bool{})

	// Auto-expand the top level on initial mount (merged with any ancestors already expanded to
	// reveal the initial SelectedID).
	matrix.UseEffect(c, func() matrix.Cleanup {
		if len(p.Items) > 0 {
			setExpanded(func(prev map[string]bool) map[string]bool {
				m := make(map[string]bool, len(p.Items)+len(prev))
				for k, v := range prev {
					m[k] = v
				}
				for _, it := range p.Items {
					if len(it.Children) > 0 {
						m[it.ID] = true
					}
				}
				return m
			})
		}
		return nil
	}, matrix.OnMount)

	var flat []flatTreeRow
	var walk func(items []TreeItem, depth int)
	walk = func(items []TreeItem, depth int) {
		for _, it := range items {
			hasCh := len(it.Children) > 0
			exp := expanded[it.ID]
			flat = append(flat, flatTreeRow{item: it, depth: depth, hasChild: hasCh, expanded: exp})
			if hasCh && exp {
				walk(it.Children, depth+1)
			}
		}
	}
	walk(p.Items, 0)

	// No SelectedID puts the cursor on the first row; a SelectedID that is not a visible row
	// selects nothing (-1) instead of silently highlighting and activating row 0.
	selIdx := 0
	if p.SelectedID != "" {
		selIdx = -1
		for i, r := range flat {
			if r.item.ID == p.SelectedID {
				selIdx = i
				break
			}
		}
	}

	// A controlled selection that lands inside collapsed nodes reveals it by expanding its
	// ancestors (only when SelectedID changes, so user collapses are never fought).
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if p.SelectedID == "" || selIdx >= 0 {
			return nil
		}
		if path, ok := treePathTo(p.Items, p.SelectedID, nil); ok && len(path) > 0 {
			setExpanded(func(prev map[string]bool) map[string]bool {
				next := make(map[string]bool, len(prev)+len(path))
				for k, v := range prev {
					next[k] = v
				}
				for _, id := range path {
					next[id] = true
				}
				return next
			})
		}
		return nil
	}, p.SelectedID)

	toggleExpand := func(id string) {
		setExpanded(func(prev map[string]bool) map[string]bool {
			next := make(map[string]bool, len(prev)+1)
			for k, v := range prev {
				next[k] = v
			}
			next[id] = !next[id]
			return next
		})
	}

	return VirtualList(VirtualListProps{
		ItemCount:  len(flat),
		Selected:   selIdx,
		FocusID:    p.FocusID,
		TestID:     p.TestID,
		ShowScroll: true,
		Style:      p.Style,
		OnSelect: func(idx int) {
			if idx >= 0 && idx < len(flat) && p.OnSelect != nil {
				p.OnSelect(flat[idx].item)
			}
		},
		OnActivate: func(idx int) {
			if idx >= 0 && idx < len(flat) {
				if flat[idx].hasChild {
					toggleExpand(flat[idx].item.ID)
				}
				if p.OnSelect != nil {
					p.OnSelect(flat[idx].item)
				}
			}
		},
		RenderRow: func(index int, selected bool) matrix.Node {
			r := flat[index]
			indent := strings.Repeat("  ", r.depth)
			chevron := "  "
			if r.hasChild {
				if r.expanded {
					chevron = "▾ "
				} else {
					chevron = "▸ "
				}
			}
			icon := r.item.Icon
			if icon != "" {
				icon += " "
			}
			bg := style.NoColor
			fg := th.TextPrimary
			if selected {
				bg = th.SelectionBG
				fg = th.SelectionFG
			}
			return matrix.Row(
				matrix.HostProps{
					Style: style.Style{BG: bg, Height: style.Cells(1), Padding: style.PadXY(1, 0), JustifyContent: style.JustifySpaceBetween},
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							if r.hasChild {
								toggleExpand(r.item.ID)
							}
							if p.OnSelect != nil {
								p.OnSelect(r.item)
							}
						},
					},
				},
				matrix.Text(indent+chevron+icon+r.item.Label, style.Style{FG: fg, TextWrap: style.WrapTruncate}),
				func() matrix.Node {
					if r.item.Meta == "" {
						return nil
					}
					return matrix.Text(r.item.Meta, style.Style{FG: th.TextMuted, NoShrink: true})
				}(),
			)
		},
	})
}

// listWindow is the highlighted index and first visible row of a scrolled option list, kept in
// ONE state value so relative moves (wheel notches, key repeats) compose functionally even when
// several are handled before the next render.
type listWindow struct{ sel, top int }

func (w listWindow) clamp(n, visible int) listWindow {
	if n <= 0 {
		return listWindow{}
	}
	visible = max(1, visible)
	w.sel = max(0, min(n-1, w.sel))
	w.top = max(0, min(max(0, n-visible), w.top))
	return w
}

// moveTo highlights sel, scrolling minimally to keep it visible.
func (w listWindow) moveTo(sel, n, visible int) listWindow {
	w.sel = sel
	w = w.clamp(n, visible)
	visible = max(1, visible)
	if w.sel < w.top {
		w.top = w.sel
	} else if w.sel >= w.top+visible {
		w.top = w.sel - visible + 1
	}
	return w
}

func (w listWindow) moveBy(delta, n, visible int) listWindow {
	return w.moveTo(w.clamp(n, visible).sel+delta, n, visible)
}

// scrollTo scrolls the window to top, dragging the highlight along to stay inside it.
func (w listWindow) scrollTo(top, n, visible int) listWindow {
	w = w.clamp(n, visible)
	if n <= 0 {
		return w
	}
	visible = max(1, visible)
	w.top = max(0, min(max(0, n-visible), top))
	if w.sel < w.top {
		w.sel = w.top
	} else if w.sel >= w.top+visible {
		w.sel = min(n-1, w.top+visible-1)
	}
	return w
}

// treePathTo returns the IDs of the ancestors of id (root first).
func treePathTo(items []TreeItem, id string, path []string) ([]string, bool) {
	for _, it := range items {
		if it.ID == id {
			return path, true
		}
		if len(it.Children) > 0 {
			if p, ok := treePathTo(it.Children, id, append(path, it.ID)); ok {
				return p, true
			}
		}
	}
	return nil, false
}

// SplitPaneProps configures a mouse-draggable horizontal or vertical split container.
type SplitPaneProps struct {
	Direction     style.FlexDirection // style.Row (left/right) or style.Column (top/bottom)
	InitialRatio  float64             // 0.1 .. 0.9 (default 0.35)
	Ratio         float64             // Optional controlled ratio (0 < Ratio < 1)
	OnRatioChange func(float64)       // Optional callback fired when divider moves
	MinRatio      float64
	MaxRatio      float64
	First         matrix.Node
	Second        matrix.Node
	Style         style.Style
	// TestID names the pane container for tests; the divider is "<TestID>-split-divider"
	// ("split-divider" when TestID is empty).
	TestID string
}

// SplitPane renders two panes separated by a mouse-draggable divider bar.
func SplitPane(props SplitPaneProps) matrix.Node {
	return matrix.FC(splitPaneComponent, props)
}

func splitPaneComponent(c *matrix.Ctx, p SplitPaneProps) matrix.Node {
	th := matrix.UseTheme(c)
	initR := p.InitialRatio
	if initR <= 0 || initR >= 1 {
		initR = 0.35
	}
	minR := p.MinRatio
	if minR <= 0 {
		minR = 0.15
	}
	maxR := p.MaxRatio
	if maxR <= 0 || maxR >= 1 {
		maxR = 0.85
	}

	ratio, setRatio := matrix.UseState(c, initR)
	dragging, setDragging := matrix.UseState(c, false)
	draggingRef := matrix.UseRef(c, false)
	type splitDragPos struct {
		extent int
		cell   int
	}
	lastPosRef := matrix.UseRef(c, splitDragPos{extent: -1, cell: -1})
	// The split axis is measured from the two panes themselves: it runs from the start of the
	// first to the end of the second, whatever border and padding the container has.
	firstRectRef := matrix.UseRef(c, term.Rect{})
	secondRectRef := matrix.UseRef(c, term.Rect{})
	onFirstLayout := matrix.UseCallback(c, func(r term.Rect) { firstRectRef.Current = r }, matrix.OnMount)
	onSecondLayout := matrix.UseCallback(c, func(r term.Rect) { secondRectRef.Current = r }, matrix.OnMount)

	isRow := p.Direction == style.Row || p.Direction == style.RowReverse
	if !isRow && p.Direction != style.Column && p.Direction != style.ColumnReverse {
		isRow = true
	}
	splitAxis := func() (origin, extent int) {
		f, sec := firstRectRef.Current, secondRectRef.Current
		if isRow {
			return f.X, sec.X + sec.W - f.X
		}
		return f.Y, sec.Y + sec.H - f.Y
	}

	curRatio := ratio
	if p.Ratio > 0 && p.Ratio < 1 {
		curRatio = max(minR, min(maxR, p.Ratio))
	}

	updateFromPos := func(mx, my int) {
		origin, extent := splitAxis()
		if extent <= 2 {
			return
		}
		rel := mx - origin
		if !isRow {
			rel = my - origin
		}
		// The first pane is floor(ratio * extent) cells, and the divider sits right after it.
		// Aiming at the middle of the pointer's cell puts the divider under the pointer however
		// the multiplication rounds.
		r := max(minR, min(maxR, (float64(rel)+0.5)/float64(extent)))
		cell := int(r * float64(extent))
		if lastPosRef.Current.extent == extent && lastPosRef.Current.cell == cell {
			return
		}
		lastPosRef.Current = splitDragPos{extent: extent, cell: cell}
		setRatio(r)
		if p.OnRatioChange != nil {
			p.OnRatioChange(r)
		}
	}

	firstPct := curRatio * 100.0
	var firstStyle, secondStyle, divStyle style.Style
	divChar := '│'
	if isRow {
		firstStyle = style.Style{Width: style.Pct(firstPct), NoShrink: true, Overflow: style.OverflowHidden}
		secondStyle = style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Overflow: style.OverflowHidden}
		divStyle = style.Style{Width: style.Cells(1), NoShrink: true, MouseShape: style.MouseShapeResizeEW}
	} else {
		divChar = '─'
		firstStyle = style.Style{Height: style.Pct(firstPct), NoShrink: true, Overflow: style.OverflowHidden}
		secondStyle = style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Overflow: style.OverflowHidden}
		divStyle = style.Style{Height: style.Cells(1), NoShrink: true, MouseShape: style.MouseShapeResizeNS}
	}

	divColor := th.Border
	if dragging {
		divColor = th.Accent
	}

	divider := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		for y := r.Y; y < r.Y+r.H; y++ {
			for x := r.X; x < r.X+r.W; x++ {
				buf.SetCell(x, y, term.Cell{Rune: divChar, Width: 1, FG: divColor})
			}
		}
	}, matrix.HostProps{
		Style:  divStyle,
		TestID: subTestID(p.TestID, "split-divider"),
		Handlers: matrix.EventHandlers{
			OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Button != term.MouseLeft {
					return // only the left button drags the divider
				}
				ev.StopPropagation()
				draggingRef.Current = true
				_, extent := splitAxis()
				lastPosRef.Current = splitDragPos{extent: extent, cell: int(curRatio * float64(extent))}
				setDragging(true)
			},
			OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
				if draggingRef.Current && ev.Action == term.MouseDrag {
					ev.StopPropagation()
					updateFromPos(ev.X, ev.Y)
				}
			},
			OnMouseUp: func(_ *matrix.SyntheticMouseEvent) {
				draggingRef.Current = false
				setDragging(false)
			},
		},
	})

	st := p.Style
	if isRow {
		st.FlexDirection = style.Row
	} else {
		st.FlexDirection = style.Column
	}
	st.Overflow = style.OverflowHidden

	return matrix.Box(
		matrix.HostProps{
			Style:  st,
			TestID: p.TestID,
			Handlers: matrix.EventHandlers{
				OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
					if draggingRef.Current && ev.Action == term.MouseDrag {
						updateFromPos(ev.X, ev.Y)
					}
				},
				OnMouseUp: func(_ *matrix.SyntheticMouseEvent) {
					if draggingRef.Current {
						draggingRef.Current = false
						setDragging(false)
					}
				},
			},
		},
		matrix.Box(matrix.HostProps{Style: firstStyle, OnLayout: onFirstLayout}, p.First),
		divider,
		matrix.Box(matrix.HostProps{Style: secondStyle, OnLayout: onSecondLayout}, p.Second),
	)
}

// ScrollViewProps configures a clipped, wheel- and keyboard-scrollable container.
type ScrollViewProps struct {
	FocusID string
	TestID  string
	Style   style.Style
}

type scrollViewComponentProps struct {
	props    ScrollViewProps
	children []matrix.Node
}

// ScrollView wraps arbitrary children in a clipped scrollable viewport with an interactive scrollbar.
func ScrollView(props ScrollViewProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(scrollViewComponent, scrollViewComponentProps{props: props, children: children})
}

func scrollViewComponent(c *matrix.Ctx, sp scrollViewComponentProps) matrix.Node {
	p := sp.props
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	scrollY, setScrollYFn := matrix.UseStateFunc(c, 0)
	onViewMeasure, viewRect := matrix.UseMeasure(c)
	onContentMeasure, contentRect := matrix.UseMeasure(c)

	insetH := p.Style.BorderInsets().Vertical() + p.Style.Padding.Vertical()
	viewH := max(1, viewRect.H-insetH)
	totalH := max(viewH, contentRect.H)
	maxScroll := max(0, totalH-viewH)
	if scrollY > maxScroll {
		scrollY = maxScroll
	}
	// Relative scrolls compose functionally so several wheel notches or key repeats handled
	// in one input burst all apply.
	scrollBy := func(delta int) {
		setScrollYFn(func(prev int) int { return max(0, min(maxScroll, min(maxScroll, prev)+delta)) })
	}
	setScrollY := func(v int) { setScrollYFn(func(int) int { return v }) }

	st := p.Style
	st.FlexDirection = style.Row
	st.Overflow = style.OverflowHidden
	if focus.Focused && st.Border != style.BorderNone {
		st.BorderColor = th.BorderFocused
	}

	var scrollbar matrix.Node
	if totalH > viewH {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:   scrollY,
			Visible:  viewH,
			Total:    totalH,
			Focused:  focus.Focused,
			OnScroll: setScrollY,
		})
	}

	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style:     st,
			OnLayout:  onViewMeasure,
			Handlers: matrix.EventHandlers{
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch ev.Action {
					case term.MouseWheelUp:
						scrollBy(-3)
					case term.MouseWheelDown:
						scrollBy(3)
					}
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					switch ev.Key {
					case term.KeyUp:
						ev.StopPropagation()
						scrollBy(-1)
					case term.KeyDown:
						ev.StopPropagation()
						scrollBy(1)
					case term.KeyPageUp:
						ev.StopPropagation()
						scrollBy(-viewH)
					case term.KeyPageDown:
						ev.StopPropagation()
						scrollBy(viewH)
					case term.KeyHome:
						ev.StopPropagation()
						setScrollY(0)
					case term.KeyEnd:
						ev.StopPropagation()
						setScrollY(maxScroll)
					}
				},
			},
		},
		matrix.Box(
			matrix.HostProps{
				ScrollY: scrollY,
				Style:   style.Style{FlexGrow: 1, Overflow: style.OverflowScroll},
			},
			matrix.Col(
				matrix.HostProps{
					OnLayout: onContentMeasure,
					Style:    style.Style{NoShrink: true},
				},
				sp.children...,
			),
		),
		scrollbar,
	)
}

// SelectOption defines one choice in a Select dropdown.
type SelectOption struct {
	Value string
	Label string
}

// SelectProps configures a compact dropdown selector powered by a Portal.
type SelectProps struct {
	Options  []SelectOption
	Value    string
	FocusID  string
	TestID   string      // names the Select; its popup is "<TestID>-select-popup"
	Style    style.Style // laid over the style of the Select itself (not its popup)
	OnChange func(value string)
}

// Select renders a clean dropdown button that opens a floating Portal menu.
// Opening pre-highlights the current Value; supports Up/Down/Enter/Esc, mouse wheel
// scrolling to move selection, and pointer hover/click.
func Select(props SelectProps) matrix.Node {
	return matrix.FC(selectComponent, props)
}

func selectComponent(c *matrix.Ctx, p SelectProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	screen := matrix.UseWindowSize(c)
	open, setOpen := matrix.UseState(c, false)
	win, setWin := matrix.UseStateFunc(c, listWindow{})
	// The open popup takes keyboard focus while it is open and hands it back to the Select
	// when it closes. It does not hold focus captive (Tab moves on, see popupKeys; the
	// application may focus something else): focus found elsewhere when the popup closes
	// stays there, which is what the non-modal kind of overlay focus does.
	popFocus := useOverlayFocus(c, open, true, true)

	// Close the popup when keyboard focus is neither on the Select nor on its popup any more
	// (focus moved by the application, or by spatial navigation), like a native select.
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if open && !focus.Focused && !popFocus.TabStop {
			setOpen(false)
		}
		return nil
	}, open, focus.Focused, popFocus.TabStop)
	idx, scrollTop := win.sel, win.top

	// The popup fits the terminal: no wider than it, and with no more rows than it has room
	// for beside the popup's border and padding (two rows each) and a row of margin above and
	// below.
	maxVisible := 10
	popupW := 40
	if screen.W > 0 {
		popupW = max(8, min(popupW, screen.W-2))
	}
	if screen.H > 0 {
		maxVisible = max(1, min(maxVisible, screen.H-6))
	}

	selectedOptionIdx := 0
	currentLabel := p.Value
	for i, opt := range p.Options {
		if opt.Value == p.Value {
			currentLabel = opt.Label
			selectedOptionIdx = i
			break
		}
	}

	visibleCount := min(maxVisible, len(p.Options))
	maxScroll := max(0, len(p.Options)-maxVisible)
	if idx >= len(p.Options) {
		idx = max(0, len(p.Options)-1)
	}
	if scrollTop > maxScroll {
		scrollTop = maxScroll
	}
	if scrollTop < 0 {
		scrollTop = 0
	}

	nOpts := len(p.Options)
	setIdx := func(i int) { setWin(func(w listWindow) listWindow { w.sel = i; return w }) }
	setScrollTop := func(t int) { setWin(func(w listWindow) listWindow { w.top = t; return w }) }
	moveBy := func(delta int) {
		setWin(func(w listWindow) listWindow { return w.moveBy(delta, nOpts, maxVisible) })
	}
	moveTo := func(i int) {
		setWin(func(w listWindow) listWindow { return w.moveTo(i, nOpts, maxVisible) })
	}

	openMenu := func() {
		startIdx := selectedOptionIdx
		top := 0
		if startIdx >= maxVisible {
			top = min(maxScroll, startIdx-maxVisible+1)
		}
		setWin(func(listWindow) listWindow { return listWindow{sel: startIdx, top: top} })
		// However it was opened, the Select is what focus returns to when the popup closes.
		focus.Focus()
		setOpen(true)
	}

	commitIdx := func(targetIdx int) {
		if targetIdx >= 0 && targetIdx < len(p.Options) && p.OnChange != nil {
			p.OnChange(p.Options[targetIdx].Value)
		}
		setOpen(false)
	}

	// Capture navigation keys globally while the dropdown Portal is open so keyboard + wheel
	// selection + Enter work seamlessly regardless of how the dropdown was opened. The handler
	// is subscribed only while open (see overlayKeys) so it takes precedence over enclosing
	// overlays such as a Modal.
	popupKeys := func(ev *matrix.SyntheticKeyEvent) {
		switch ev.Key {
		case term.KeyEscape:
			ev.StopPropagation()
			setOpen(false)
		case term.KeyUp:
			ev.StopPropagation()
			moveBy(-1)
		case term.KeyDown:
			ev.StopPropagation()
			moveBy(1)
		case term.KeyPageUp:
			ev.StopPropagation()
			moveBy(-maxVisible)
		case term.KeyPageDown:
			ev.StopPropagation()
			moveBy(maxVisible)
		case term.KeyHome:
			ev.StopPropagation()
			moveTo(0)
		case term.KeyEnd:
			ev.StopPropagation()
			moveTo(nOpts - 1)
		case term.KeyEnter, term.KeySpace:
			ev.StopPropagation()
			commitIdx(idx)
		case term.KeyTab, term.KeyBackTab:
			// Tab leaves an open select: the popup closes and focus moves on from the Select
			// (not from the popup, which has no place in the page's Tab order). The event is
			// left to the focus ring, which makes that move.
			focus.Focus()
			setOpen(false)
		}
	}

	var popup matrix.Node
	if open {
		endIdx := min(len(p.Options), scrollTop+maxVisible)
		items := make([]matrix.Node, 0, max(0, endIdx-scrollTop))
		for i := scrollTop; i < endIdx; i++ {
			optIdx := i
			o := p.Options[optIdx]
			isCurrent := o.Value == p.Value
			isHighlighted := optIdx == idx
			bg := style.NoColor
			fg := th.TextPrimary
			attrs := style.AttrNone
			if isHighlighted {
				bg = th.SelectionBG
				fg = th.SelectionFG
				attrs = style.AttrBold
			} else if isCurrent {
				fg = th.Accent
			}
			marker := "  "
			if isCurrent {
				marker = "✓ "
			}
			items = append(items, matrix.Row(
				matrix.HostProps{
					Style: style.Style{BG: bg, Height: style.Cells(1), Padding: style.PadXY(1, 0), NoShrink: true},
					Handlers: matrix.EventHandlers{
						// Highlight follows real pointer motion only: an enter caused by the list
						// scrolling under a still pointer (wheel) must not fight the wheel.
						OnMouseMove: func(_ *matrix.SyntheticMouseEvent) {
							if idx != optIdx {
								setIdx(optIdx)
							}
						},
						OnClick: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							commitIdx(optIdx)
						},
					},
				},
				matrix.Text(marker, style.Style{FG: func() style.Color {
					if isHighlighted {
						return th.SelectionFG
					}
					return th.Accent
				}(), TextWrap: style.WrapNone, NoShrink: true}),
				matrix.Text(o.Label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapTruncate}),
			).WithKey(fmt.Sprintf("sel-%d", optIdx)))
		}
		var sb matrix.Node
		if len(p.Options) > maxVisible {
			sb = Scrollbar(ScrollbarProps{
				Offset:   scrollTop,
				Visible:  maxVisible,
				Total:    len(p.Options),
				Focused:  true,
				OnScroll: setScrollTop,
			})
		}
		popup = matrix.Portal(
			// Above Modal (500), Popover (600) and the Combobox dropdown (650), so a Select
			// inside any of them opens on top of it instead of underneath. The popup holds
			// focus while it is open (see popFocus) but is not a FocusTrap: Tab is meant to
			// move on to the field after the Select, which closes the popup (see popupKeys).
			matrix.PortalProps{ZIndex: 700},
			popFocus.Tracker,
			overlayKeys(popupKeys),
			matrix.Box(
				matrix.HostProps{
					Style: style.Style{
						Width:          style.Pct(100),
						Height:         style.Pct(100),
						BG:             th.Backdrop,
						JustifyContent: style.JustifyCenter,
						AlignItems:     style.AlignCenter,
					},
					Handlers: matrix.EventHandlers{
						OnMouseDown: popFocus.NotePress,
						OnClick:     func(_ *matrix.SyntheticMouseEvent) { setOpen(false) },
						OnWheel: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							switch ev.Action {
							case term.MouseWheelUp:
								moveBy(-1)
							case term.MouseWheelDown:
								moveBy(1)
							}
						},
					},
				},
				matrix.Box(
					matrix.HostProps{
						TestID:    subTestID(p.TestID, "select-popup"),
						FocusID:   popFocus.ID,
						Focusable: popFocus.TabStop,
						Style: style.Style{
							Width:       style.Cells(popupW),
							BG:          th.SurfaceOverlay,
							Border:      th.BorderPreset,
							BorderColor: th.BorderFocused,
							BorderTitle: "Select Option",
							Shadow:      true,
							ShadowColor: th.Shadow,
							Padding:     style.PadXY(1, 1),
						},
						Handlers: matrix.EventHandlers{
							OnClick: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
							OnWheel: func(ev *matrix.SyntheticMouseEvent) {
								ev.StopPropagation()
								switch ev.Action {
								case term.MouseWheelUp:
									moveBy(-1)
								case term.MouseWheelDown:
									moveBy(1)
								}
							},
						},
					},
					matrix.Row(
						matrix.HostProps{Style: style.Style{Height: style.Cells(max(1, visibleCount)), NoShrink: true}},
						matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, items...),
						sb,
					),
				),
			),
		)
	}

	return matrix.Fragment(
		matrix.Row(
			matrix.HostProps{
				FocusID:   focus.ID,
				Focusable: true,
				TestID:    p.TestID,
				Style: style.Style{
					BG:     th.SurfaceElevated,
					Border: th.BorderPreset,
					BorderColor: func() style.Color {
						if focus.Focused {
							return th.BorderFocused
						}
						return th.Border
					}(),
					Padding:        style.PadXY(1, 0),
					Height:         style.Cells(3),
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				}.Merge(p.Style),
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if open {
							setOpen(false)
						} else {
							openMenu()
						}
					},
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						if !open && (ev.Key == term.KeyEnter || ev.Key == term.KeySpace) {
							ev.StopPropagation()
							openMenu()
						}
					},
				},
			},
			matrix.Text(currentLabel, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
			matrix.Text("▾", style.Style{FG: th.Accent, TextWrap: style.WrapNone, NoShrink: true}),
		),
		popup,
	)
}

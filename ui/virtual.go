package ui

import (
	"fmt"
	"math"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// VirtualListProps configures an O(viewport) virtualized list capable of 1,000,000+ rows at 60fps.
// Supports both uniform fixed-height rows (RowHeight) and O(log N) variable-height rows
// via RowHeightAt or automatic post-layout measurement (VariableHeight).
type VirtualListProps struct {
	ItemCount      int
	RowHeight      int                 // Default / estimated height per row in cells (default 1)
	RowHeightAt    func(index int) int // Optional variable row height callback (O(log N) Fenwick tree)
	VariableHeight bool                // Measure dynamic row heights automatically via OnLayout
	HeightVersion  int                 // Bump to rebuild cached heights when RowHeightAt values change
	Overscan       int                 // Extra rows rendered outside viewport in variable-height mode (default 2)
	Selected       int
	FocusID        string
	AutoFocus      bool
	ShowScroll     bool
	TestID         string
	Style          style.Style
	RenderRow      func(index int, selected bool) matrix.Node
	OnSelect       func(index int)
	OnActivate     func(index int)
}

// VirtualList renders only the visible slice of items + scrollbar, achieving O(viewport) performance
// for both fixed-height and variable-height lists.
func VirtualList(props VirtualListProps) matrix.Node {
	return matrix.FC(virtualListComponent, props)
}

type vlTreeCache struct {
	tree    *heightTree
	count   int
	estH    int
	version int
	hasFn   bool
}

func virtualListComponent(c *matrix.Ctx, p VirtualListProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})
	scrollPos, setScrollPos := matrix.UseState(c, 0) // Row index in fixed mode; cell Y offset in variable mode
	prevSelectedRef := matrix.UseRef(c, p.Selected)
	_, setMeasureVer := matrix.UseStateFunc(c, 0)

	// VirtualList only depends on viewport height; ignore horizontal-only resizes (e.g. SplitPane drags)
	// so dragging a sidebar divider never triggers a redundant full-tree re-render!
	measuredH, setMeasuredH := matrix.UseState(c, 0)
	measuredHRef := matrix.UseRef(c, 0)
	onMeasure := func(r term.Rect) {
		if r.H != measuredHRef.Current {
			measuredHRef.Current = r.H
			setMeasuredH(r.H)
		}
	}

	rowH := p.RowHeight
	if rowH <= 0 {
		rowH = 1
	}
	insetH := p.Style.BorderInsets().Vertical() + p.Style.Padding.Vertical()
	viewH := max(1, measuredH-insetH)

	isVariable := p.RowHeightAt != nil || p.VariableHeight
	treeCacheRef := matrix.UseRef(c, vlTreeCache{})
	var htree *heightTree
	if isVariable {
		cache := treeCacheRef.Current
		hasFn := p.RowHeightAt != nil
		if cache.tree == nil || cache.count != p.ItemCount || cache.estH != rowH || cache.version != p.HeightVersion || cache.hasFn != hasFn {
			htree = newHeightTree(p.ItemCount, rowH, p.RowHeightAt)
			treeCacheRef.Current = vlTreeCache{
				tree:    htree,
				count:   p.ItemCount,
				estH:    rowH,
				version: p.HeightVersion,
				hasFn:   hasFn,
			}
		} else {
			htree = cache.tree
		}
	}

	// Fixed-height fast path vs variable-height Fenwick path.
	var maxScroll int
	var scrollVisible int
	var scrollTotal int
	if !isVariable {
		visibleCount := max(1, viewH/rowH)
		maxScroll = max(0, p.ItemCount-visibleCount)
		scrollVisible = visibleCount
		scrollTotal = p.ItemCount
	} else {
		totalH := htree.totalHeight()
		maxScroll = max(0, totalH-viewH)
		scrollVisible = viewH
		scrollTotal = totalH
	}

	scrollForIndex := func(idx int, curScroll int) int {
		if p.ItemCount <= 0 {
			return 0
		}
		idx = max(0, min(p.ItemCount-1, idx))
		if !isVariable {
			visibleCount := max(1, viewH/rowH)
			if idx < curScroll {
				return idx
			}
			if idx >= curScroll+visibleCount {
				return min(maxScroll, idx-visibleCount+1)
			}
			return curScroll
		}
		top := htree.offsetOf(idx)
		h := htree.rowHeight(idx)
		if top < curScroll {
			return top
		}
		if top+h > curScroll+viewH {
			return min(maxScroll, top+h-viewH)
		}
		return curScroll
	}

	// When Selected jumps externally (e.g. via keymap "g g" or "G"), keep it scrolled into view
	// without fighting independent mouse-wheel scrolling.
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if p.Selected == prevSelectedRef.Current {
			return nil
		}
		prevSelectedRef.Current = p.Selected
		nextScroll := scrollForIndex(p.Selected, scrollPos)
		if nextScroll != scrollPos {
			setScrollPos(nextScroll)
		}
		return nil
	}, p.Selected, viewH, isVariable)

	if scrollPos > maxScroll {
		scrollPos = maxScroll
	}
	if scrollPos < 0 {
		scrollPos = 0
	}

	pageStepRows := func() int {
		if !isVariable {
			return max(1, viewH/rowH)
		}
		if p.ItemCount == 0 {
			return 1
		}
		curTop := htree.offsetOf(max(0, min(p.ItemCount-1, p.Selected)))
		nextIdx, _ := htree.indexAtOffset(curTop + viewH)
		return max(1, nextIdx-p.Selected)
	}

	moveSelection := func(next int) {
		if p.ItemCount <= 0 {
			return
		}
		next = max(0, min(p.ItemCount-1, next))
		nextScroll := scrollForIndex(next, scrollPos)
		if nextScroll != scrollPos {
			setScrollPos(nextScroll)
		}
		if p.OnSelect != nil {
			p.OnSelect(next)
		}
	}

	handleKey := func(ev *matrix.SyntheticKeyEvent) {
		switch {
		case ev.Key == term.KeyUp || (ev.Key == term.KeyRune && ev.Rune == 'k'):
			ev.StopPropagation()
			moveSelection(p.Selected - 1)
		case ev.Key == term.KeyDown || (ev.Key == term.KeyRune && ev.Rune == 'j'):
			ev.StopPropagation()
			moveSelection(p.Selected + 1)
		case ev.Key == term.KeyPageUp || ev.Matches("ctrl+u"):
			ev.StopPropagation()
			moveSelection(p.Selected - pageStepRows())
		case ev.Key == term.KeyPageDown || ev.Matches("ctrl+d"):
			ev.StopPropagation()
			moveSelection(p.Selected + pageStepRows())
		case ev.Key == term.KeyHome:
			ev.StopPropagation()
			moveSelection(0)
		case ev.Key == term.KeyEnd || (ev.Key == term.KeyRune && ev.Rune == 'G'):
			ev.StopPropagation()
			moveSelection(p.ItemCount - 1)
		case ev.Key == term.KeyEnter:
			ev.StopPropagation()
			if p.OnActivate != nil && p.ItemCount > 0 {
				p.OnActivate(p.Selected)
			}
		}
	}

	var startIdx, endIdx, innerScrollY int
	if !isVariable {
		visibleCount := max(1, viewH/rowH)
		startIdx = scrollPos
		endIdx = min(p.ItemCount, scrollPos+visibleCount)
	} else if p.ItemCount > 0 {
		overscan := p.Overscan
		if overscan <= 0 {
			overscan = 2
		}
		firstIdx, _ := htree.indexAtOffset(scrollPos)
		lastIdx, _ := htree.indexAtOffset(scrollPos + viewH - 1)
		startIdx = max(0, firstIdx-overscan)
		endIdx = min(p.ItemCount, lastIdx+1+overscan)
		firstRenderedTop := htree.offsetOf(startIdx)
		innerScrollY = max(0, scrollPos-firstRenderedTop)
	}

	rows := make([]matrix.Node, 0, max(0, endIdx-startIdx))
	for i := startIdx; i < endIdx; i++ {
		idx := i
		isSel := idx == p.Selected
		var content matrix.Node
		if p.RenderRow != nil {
			content = p.RenderRow(idx, isSel)
		}
		rowStyle := style.Style{NoShrink: true}
		var onRowLayout func(term.Rect)
		if !isVariable {
			rowStyle.Height = style.Cells(rowH)
		} else if p.RowHeightAt != nil {
			rowStyle.Height = style.Cells(htree.rowHeight(idx))
		} else {
			// Dynamic auto-measured row height via OnLayout!
			rowStyle.Height = style.Auto()
			onRowLayout = func(r term.Rect) {
				if r.H > 0 && htree.setHeight(idx, r.H) {
					setMeasureVer(func(v int) int { return v + 1 })
				}
			}
		}
		rows = append(rows, matrix.Box(
			matrix.HostProps{
				Style:    rowStyle,
				OnLayout: onRowLayout,
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if p.OnSelect != nil {
							p.OnSelect(idx)
						}
					},
				},
			},
			content,
		).WithKey(fmt.Sprintf("vl-%d", idx)))
	}

	var scrollbar matrix.Node
	if p.ShowScroll && scrollTotal > scrollVisible {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:   scrollPos,
			Visible:  scrollVisible,
			Total:    scrollTotal,
			Focused:  focus.Focused,
			OnScroll: setScrollPos,
		})
	}

	st := p.Style
	st.FlexDirection = style.Row
	st.Overflow = style.OverflowHidden
	if focus.Focused && st.Border != style.BorderNone {
		st.BorderColor = th.BorderFocused
	}

	wheelStep := 3
	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style:     st,
			OnLayout:  onMeasure,
			Handlers: matrix.EventHandlers{
				OnKeyDown: handleKey,
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch ev.Action {
					case term.MouseWheelUp:
						setScrollPos(max(0, scrollPos-wheelStep))
					case term.MouseWheelDown:
						setScrollPos(min(maxScroll, scrollPos+wheelStep))
					}
				},
			},
		},
		matrix.Col(matrix.HostProps{
			ScrollY: innerScrollY,
			Style:   style.Style{FlexGrow: 1, Overflow: style.OverflowHidden},
		}, rows...),
		scrollbar,
	)
}

// ColumnPin controls whether a VirtualTable column stays pinned to the left or right viewport edge.
type ColumnPin uint8

const (
	PinNone ColumnPin = iota
	PinLeft
	PinRight
)

// Column defines one column in a VirtualTable.
type Column struct {
	Key       string
	Title     string
	Width     style.Dimension // Fixed Cells(n) or Auto/Flex
	FlexGrow  float64
	MinWidth  int // Minimum width in cells when resized (default 4)
	MaxWidth  int // Optional maximum width in cells when resized
	Align     style.TextAlign
	Sortable  bool
	Pin       ColumnPin // PinLeft or PinRight keeps column visible during horizontal scroll
	Resizable bool      // Allow mouse-dragging the right header edge to resize
	Editable  bool      // Allow inline editing of cells in this column
}

// VirtualTableProps configures a high-speed enterprise virtualized data grid.
// Handles 1,000,000+ rows at 60fps with optional variable row heights, mouse-draggable column
// resizing and reordering, pinned left/right columns with horizontal scrolling, and inline cell editing.
type VirtualTableProps struct {
	Columns            []Column
	RowCount           int
	RowHeightAt        func(row int) int // Optional variable height per row (default 1 cell)
	HeightVersion      int
	Selected           int
	SortKey            string
	SortDesc           bool
	FocusID            string
	AutoFocus          bool
	TestID             string
	Zebra              bool
	ResizableColumns   bool // Enable drag-resizing on all columns
	ReorderableColumns bool // Enable drag-reordering on column headers
	Editable           bool // Enable inline cell editing on all columns (Enter/F2/double-click)
	ColumnWidths       map[string]int
	Style              style.Style
	CellValue          func(row int, colKey string) (text string, color style.Color, attrs style.TextAttr)
	RenderCell         func(row int, colKey string, selected bool) matrix.Node // Optional rich cell renderer
	OnSelect           func(row int)
	OnActivate         func(row int)
	OnSort             func(colKey string, desc bool)
	OnColumnResize     func(colKey string, width int)
	OnColumnReorder    func(order []string)
	OnCellEdit         func(row int, colKey string, newValue string)
}

// VirtualTable renders a pinned sortable header + O(viewport) virtualized rows + scrollbar.
// Handles 1,000,000+ rows effortlessly at 60fps.
func VirtualTable(props VirtualTableProps) matrix.Node {
	return matrix.FC(virtualTableComponent, props)
}

type colResizeDrag struct {
	active bool
	colKey string
	startX int
	startW int
	minW   int
	maxW   int
}

type colReorderDrag struct {
	pending  bool
	active   bool
	colKey   string
	pin      ColumnPin
	startX   int
	curX     int
	hoverKey string
}

type cellEditState struct {
	active bool
	row    int
	colKey string
	value  string
	cursor int
}

type lastCellClick struct {
	row    int
	colKey string
	at     time.Time
}

func virtualTableComponent(c *matrix.Ctx, p VirtualTableProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})
	scrollPos, setScrollPos := matrix.UseState(c, 0)
	scrollX, setScrollX := matrix.UseState(c, 0)
	activeColIdx, setActiveColIdx := matrix.UseState(c, 0)
	prevSelRef := matrix.UseRef(c, p.Selected)

	measuredSize, setMeasuredSize := matrix.UseState(c, term.Rect{})
	measuredRef := matrix.UseRef(c, term.Rect{})
	onMeasure := func(r term.Rect) {
		if r.W != measuredRef.Current.W || r.H != measuredRef.Current.H {
			measuredRef.Current = r
			setMeasuredSize(r)
		}
	}

	// Internal uncontrolled column width overrides & column order.
	localWidths, setLocalWidths := matrix.UseState(c, map[string]int{})
	localOrder, setLocalOrder := matrix.UseState(c, []string(nil))
	resizeDrag, setResizeDrag := matrix.UseState(c, colResizeDrag{})
	reorderDrag, setReorderDrag := matrix.UseState(c, colReorderDrag{})
	editSt, setEditSt := matrix.UseState(c, cellEditState{})
	headerRectsRef := matrix.UseRef(c, map[string]term.Rect{})
	lastClickRef := matrix.UseRef(c, lastCellClick{})

	// Build ordered column map reconciling p.Columns with localOrder.
	colByKey := make(map[string]Column, len(p.Columns))
	for _, col := range p.Columns {
		colByKey[col.Key] = col
	}
	orderedCols := make([]Column, 0, len(p.Columns))
	seen := make(map[string]bool, len(p.Columns))
	for _, key := range localOrder {
		if col, ok := colByKey[key]; ok && !seen[key] {
			orderedCols = append(orderedCols, col)
			seen[key] = true
		}
	}
	for _, col := range p.Columns {
		if !seen[col.Key] {
			orderedCols = append(orderedCols, col)
			seen[col.Key] = true
		}
	}

	// Partition into PinLeft, PinNone (scrollable middle), PinRight.
	var leftCols, midCols, rightCols []Column
	for _, col := range orderedCols {
		switch col.Pin {
		case PinLeft:
			leftCols = append(leftCols, col)
		case PinRight:
			rightCols = append(rightCols, col)
		default:
			midCols = append(midCols, col)
		}
	}
	displayCols := make([]Column, 0, len(orderedCols))
	displayCols = append(displayCols, leftCols...)
	displayCols = append(displayCols, midCols...)
	displayCols = append(displayCols, rightCols...)

	if activeColIdx >= len(displayCols) {
		activeColIdx = max(0, len(displayCols)-1)
	}

	hasPinned := len(leftCols) > 0 || len(rightCols) > 0

	// Resolve effective column widths (controlled > local override > style.Width / FlexGrow).
	insetW := p.Style.BorderInsets().Horizontal() + p.Style.Padding.Horizontal()
	insetH := p.Style.BorderInsets().Vertical() + p.Style.Padding.Vertical() + 2 // header + divider
	viewW := max(1, measuredSize.W-insetW)
	viewH := max(1, measuredSize.H-insetH)

	isVariable := p.RowHeightAt != nil
	treeCacheRef := matrix.UseRef(c, vlTreeCache{})
	var htree *heightTree
	if isVariable {
		cache := treeCacheRef.Current
		if cache.tree == nil || cache.count != p.RowCount || cache.version != p.HeightVersion {
			htree = newHeightTree(p.RowCount, 1, p.RowHeightAt)
			treeCacheRef.Current = vlTreeCache{
				tree:    htree,
				count:   p.RowCount,
				version: p.HeightVersion,
				hasFn:   true,
			}
		} else {
			htree = cache.tree
		}
	}

	var maxScroll, scrollVisible, scrollTotal int
	if !isVariable {
		maxScroll = max(0, p.RowCount-viewH)
		scrollVisible = viewH
		scrollTotal = p.RowCount
	} else {
		totalH := htree.totalHeight()
		maxScroll = max(0, totalH-viewH)
		scrollVisible = viewH
		scrollTotal = totalH
	}
	hasVScroll := scrollTotal > scrollVisible
	availTableW := viewW
	if hasVScroll {
		availTableW = max(1, availTableW-1)
	}

	resolvedW := make(map[string]int, len(displayCols))
	hasFixedWidthOverride := func(col Column) (int, bool) {
		if p.ColumnWidths != nil {
			if w, ok := p.ColumnWidths[col.Key]; ok && w > 0 {
				return w, true
			}
		}
		if w, ok := localWidths[col.Key]; ok && w > 0 {
			return w, true
		}
		if !col.Width.IsAuto() {
			if w, ok := col.Width.Resolve(availTableW); ok && w > 0 {
				return w, true
			}
		}
		return 0, false
	}

	fixedSum := 0
	flexSum := 0.0
	for _, col := range displayCols {
		if w, ok := hasFixedWidthOverride(col); ok {
			resolvedW[col.Key] = w
			fixedSum += w
		} else {
			g := col.FlexGrow
			if g <= 0 {
				g = 1
			}
			flexSum += g
		}
	}
	remW := max(0, availTableW-fixedSum)
	for _, col := range displayCols {
		if _, ok := resolvedW[col.Key]; !ok {
			g := col.FlexGrow
			if g <= 0 {
				g = 1
			}
			w := int(math.Floor(float64(remW) * g / max(1.0, flexSum)))
			minW := col.MinWidth
			if minW <= 0 {
				minW = max(6, term.StringWidth(col.Title)+4)
			}
			if w < minW {
				w = minW
			}
			resolvedW[col.Key] = w
		}
	}

	leftPinnedW, midTotalW, rightPinnedW := 0, 0, 0
	for _, col := range leftCols {
		leftPinnedW += resolvedW[col.Key]
	}
	for _, col := range midCols {
		midTotalW += resolvedW[col.Key]
	}
	for _, col := range rightCols {
		rightPinnedW += resolvedW[col.Key]
	}
	pinSepW := 0
	if len(leftCols) > 0 {
		pinSepW++
	}
	if len(rightCols) > 0 {
		pinSepW++
	}
	midViewportW := max(1, availTableW-leftPinnedW-rightPinnedW-pinSepW)
	maxScrollX := max(0, midTotalW-midViewportW)
	if scrollX > maxScrollX {
		scrollX = maxScrollX
	}
	if scrollX < 0 {
		scrollX = 0
	}

	// Adjust vertical scroll viewport height if horizontal indicator bar is shown.
	showHBar := maxScrollX > 0
	if showHBar {
		viewH = max(1, viewH-1)
		if !isVariable {
			maxScroll = max(0, p.RowCount-viewH)
			scrollVisible = viewH
		} else {
			maxScroll = max(0, htree.totalHeight()-viewH)
			scrollVisible = viewH
		}
	}

	scrollForRow := func(row, cur int) int {
		if p.RowCount <= 0 {
			return 0
		}
		row = max(0, min(p.RowCount-1, row))
		if !isVariable {
			if row < cur {
				return row
			}
			if row >= cur+viewH {
				return min(maxScroll, row-viewH+1)
			}
			return cur
		}
		top := htree.offsetOf(row)
		h := htree.rowHeight(row)
		if top < cur {
			return top
		}
		if top+h > cur+viewH {
			return min(maxScroll, top+h-viewH)
		}
		return cur
	}

	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if p.Selected == prevSelRef.Current {
			return nil
		}
		prevSelRef.Current = p.Selected
		nextScroll := scrollForRow(p.Selected, scrollPos)
		if nextScroll != scrollPos {
			setScrollPos(nextScroll)
		}
		return nil
	}, p.Selected, viewH, isVariable)

	if scrollPos > maxScroll {
		scrollPos = maxScroll
	}
	if scrollPos < 0 {
		scrollPos = 0
	}

	moveSel := func(next int) {
		if p.RowCount <= 0 {
			return
		}
		next = max(0, min(p.RowCount-1, next))
		nextScroll := scrollForRow(next, scrollPos)
		if nextScroll != scrollPos {
			setScrollPos(nextScroll)
		}
		if p.OnSelect != nil {
			p.OnSelect(next)
		}
	}

	isColEditable := func(col Column) bool {
		return (p.Editable || col.Editable) && p.OnCellEdit != nil
	}

	startEdit := func(row int, col Column) {
		if !isColEditable(col) || row < 0 || row >= p.RowCount {
			return
		}
		initial := ""
		if p.CellValue != nil {
			initial, _, _ = p.CellValue(row, col.Key)
		}
		setEditSt(cellEditState{
			active: true,
			row:    row,
			colKey: col.Key,
			value:  initial,
			cursor: len([]rune(initial)),
		})
	}

	commitEdit := func() {
		if !editSt.active {
			return
		}
		r, k, val := editSt.row, editSt.colKey, editSt.value
		setEditSt(cellEditState{})
		if p.OnCellEdit != nil {
			p.OnCellEdit(r, k, val)
		}
	}

	cancelEdit := func() {
		if editSt.active {
			setEditSt(cellEditState{})
		}
	}

	applyResize := func(colKey string, nextW int) {
		next := make(map[string]int, len(localWidths)+1)
		for k, v := range localWidths {
			next[k] = v
		}
		next[colKey] = nextW
		setLocalWidths(next)
		if p.OnColumnResize != nil {
			p.OnColumnResize(colKey, nextW)
		}
	}

	applyReorder := func(srcKey, dstKey string) {
		if srcKey == "" || dstKey == "" || srcKey == dstKey {
			return
		}
		keys := make([]string, len(orderedCols))
		srcIdx, dstIdx := -1, -1
		for i, col := range orderedCols {
			keys[i] = col.Key
			if col.Key == srcKey {
				srcIdx = i
			}
			if col.Key == dstKey {
				dstIdx = i
			}
		}
		if srcIdx < 0 || dstIdx < 0 || srcIdx == dstIdx {
			return
		}
		// Only reorder within the same pin group so pinned columns stay cleanly grouped.
		if orderedCols[srcIdx].Pin != orderedCols[dstIdx].Pin {
			return
		}
		moving := keys[srcIdx]
		keys = append(keys[:srcIdx], keys[srcIdx+1:]...)
		keys = append(keys[:dstIdx], append([]string{moving}, keys[dstIdx:]...)...)
		setLocalOrder(keys)
		if p.OnColumnReorder != nil {
			p.OnColumnReorder(keys)
		}
	}

	findHeaderAtX := func(x int, pin ColumnPin) string {
		best := ""
		bestDist := math.MaxInt
		for _, col := range displayCols {
			if col.Pin != pin {
				continue
			}
			r, ok := headerRectsRef.Current[col.Key]
			if !ok || r.Empty() {
				continue
			}
			if x >= r.X && x < r.X+r.W {
				return col.Key
			}
			cx := r.X + r.W/2
			d := absInt(x - cx)
			if d < bestDist {
				bestDist = d
				best = col.Key
			}
		}
		return best
	}

	// Style helper for each column (supports exact width when overridden, resized, or horizontally scrollable).
	useExactWidths := hasPinned || maxScrollX > 0 || p.ResizableColumns || len(localWidths) > 0 || len(p.ColumnWidths) > 0
	colWidthStyle := func(col Column) (style.Dimension, float64, bool) {
		if useExactWidths || !col.Width.IsAuto() {
			if w, ok := resolvedW[col.Key]; ok && w > 0 {
				return style.Cells(w), 0, true
			}
		}
		return col.Width, col.FlexGrow, !col.Width.IsAuto()
	}

	// Build header cell helper.
	buildHeaderCell := func(col Column) matrix.Node {
		colCopy := col
		title := col.Title
		if p.SortKey == col.Key {
			if p.SortDesc {
				title += " ▼"
			} else {
				title += " ▲"
			}
		}
		fg := th.TextSecondary
		bg := style.NoColor
		if p.SortKey == col.Key {
			fg = th.Accent
		}
		if reorderDrag.active && reorderDrag.colKey == col.Key {
			bg = th.AccentSubtle
			fg = th.Accent
		} else if reorderDrag.active && reorderDrag.hoverKey == col.Key && reorderDrag.colKey != col.Key {
			bg = th.SurfaceHover
		}

		wDim, grow, noShrink := colWidthStyle(col)
		resizable := p.ResizableColumns || col.Resizable
		var gripNode matrix.Node
		if resizable {
			gripColor := th.BorderSubtle
			gripChar := "│"
			if resizeDrag.active && resizeDrag.colKey == col.Key {
				gripColor = th.Accent
				gripChar = "┃"
			}
			minW := col.MinWidth
			if minW <= 0 {
				minW = 4
			}
			maxW := col.MaxWidth
			gripNode = matrix.Box(
				matrix.HostProps{
					TestID: "col-resize-" + col.Key,
					Style:  style.Style{Width: style.Cells(1), Height: style.Cells(1), NoShrink: true},
					Handlers: matrix.EventHandlers{
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
							if ev.Button != term.MouseLeft {
								return
							}
							ev.StopPropagation()
							curW := resolvedW[colCopy.Key]
							if r, ok := headerRectsRef.Current[colCopy.Key]; ok && r.W > 0 {
								curW = r.W
							}
							setResizeDrag(colResizeDrag{
								active: true,
								colKey: colCopy.Key,
								startX: ev.X,
								startW: curW,
								minW:   minW,
								maxW:   maxW,
							})
						},
						OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
							if resizeDrag.active && resizeDrag.colKey == colCopy.Key {
								ev.StopPropagation()
								nw := max(resizeDrag.startW+(ev.X-resizeDrag.startX), resizeDrag.minW)
								if resizeDrag.maxW > 0 && nw > resizeDrag.maxW {
									nw = resizeDrag.maxW
								}
								if nw != resolvedW[colCopy.Key] {
									applyResize(colCopy.Key, nw)
								}
							}
						},
						OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
							if resizeDrag.active && resizeDrag.colKey == colCopy.Key {
								ev.StopPropagation()
								setResizeDrag(colResizeDrag{})
							}
						},
					},
				},
				matrix.Text(gripChar, style.Style{FG: gripColor, TextWrap: style.WrapNone}),
			)
		}

		cellStyle := style.Style{
			Width:          wDim,
			FlexGrow:       grow,
			NoShrink:       noShrink,
			Height:         style.Cells(1),
			BG:             bg,
			FlexDirection:  style.Row,
			JustifyContent: style.JustifySpaceBetween,
			Overflow:       style.OverflowHidden,
		}
		pad := style.PadXY(1, 0)
		if resizable {
			pad.Right = 0
		}

		return matrix.Box(
			matrix.HostProps{
				TestID: "col-hdr-" + col.Key,
				Style:  cellStyle,
				OnLayout: func(r term.Rect) {
					headerRectsRef.Current[colCopy.Key] = r
				},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button != term.MouseLeft || !p.ReorderableColumns {
							return
						}
						ev.StopPropagation()
						setReorderDrag(colReorderDrag{
							pending:  true,
							colKey:   colCopy.Key,
							pin:      colCopy.Pin,
							startX:   ev.X,
							curX:     ev.X,
							hoverKey: colCopy.Key,
						})
					},
					OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
						if (reorderDrag.pending || reorderDrag.active) && reorderDrag.colKey == colCopy.Key && ev.Action == term.MouseDrag {
							ev.StopPropagation()
							active := reorderDrag.active || absInt(ev.X-reorderDrag.startX) >= 2
							hk := findHeaderAtX(ev.X, reorderDrag.pin)
							setReorderDrag(colReorderDrag{
								pending:  true,
								active:   active,
								colKey:   reorderDrag.colKey,
								pin:      reorderDrag.pin,
								startX:   reorderDrag.startX,
								curX:     ev.X,
								hoverKey: hk,
							})
						}
					},
					OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
						if (reorderDrag.pending || reorderDrag.active) && reorderDrag.colKey == colCopy.Key {
							ev.StopPropagation()
							wasDragging := reorderDrag.active
							src := reorderDrag.colKey
							dst := findHeaderAtX(ev.X, reorderDrag.pin)
							setReorderDrag(colReorderDrag{})
							if wasDragging && dst != "" && dst != src {
								applyReorder(src, dst)
								return
							}
							// Short click without drag -> sort!
							if colCopy.Sortable && p.OnSort != nil {
								desc := false
								if p.SortKey == colCopy.Key {
									desc = !p.SortDesc
								}
								p.OnSort(colCopy.Key, desc)
							}
						}
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						if p.ReorderableColumns {
							return // Handled in OnMouseUp to distinguish drag vs click
						}
						if !colCopy.Sortable || p.OnSort == nil {
							return
						}
						ev.StopPropagation()
						desc := false
						if p.SortKey == colCopy.Key {
							desc = !p.SortDesc
						}
						p.OnSort(colCopy.Key, desc)
					},
				},
			},
			matrix.Box(
				matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: pad, Height: style.Cells(1), Overflow: style.OverflowHidden}},
				matrix.Text(title, style.Style{FG: fg, Attrs: style.AttrBold, TextAlign: col.Align, TextWrap: style.WrapTruncate}),
			),
			gripNode,
		).WithKey("hdr-" + col.Key)
	}

	buildStrip := func(cols []Column, fn func(col Column) matrix.Node) []matrix.Node {
		out := make([]matrix.Node, 0, len(cols))
		for _, col := range cols {
			out = append(out, fn(col))
		}
		return out
	}

	pinDivider := func(height int, key string) matrix.Node {
		return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
			for y := r.Y; y < r.Y+r.H; y++ {
				buf.SetCell(r.X, y, term.Cell{Rune: '│', Width: 1, FG: th.Border})
			}
		}, matrix.HostProps{Style: style.Style{Width: style.Cells(1), Height: style.Cells(height), NoShrink: true}}).WithKey(key)
	}

	var header matrix.Node
	if hasPinned || maxScrollX > 0 {
		var hParts []matrix.Node
		if len(leftCols) > 0 {
			hParts = append(hParts, matrix.Row(matrix.HostProps{Style: style.Style{NoShrink: true, Height: style.Cells(1)}}, buildStrip(leftCols, buildHeaderCell)...).WithKey("hl"))
			hParts = append(hParts, pinDivider(1, "hsep-l"))
		}
		hParts = append(hParts, matrix.Row(
			matrix.HostProps{
				ScrollX: scrollX,
				Style:   style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Height: style.Cells(1), Overflow: style.OverflowHidden},
			},
			buildStrip(midCols, buildHeaderCell)...,
		).WithKey("hm"))
		if len(rightCols) > 0 {
			hParts = append(hParts, pinDivider(1, "hsep-r"))
			hParts = append(hParts, matrix.Row(matrix.HostProps{Style: style.Style{NoShrink: true, Height: style.Cells(1)}}, buildStrip(rightCols, buildHeaderCell)...).WithKey("hr"))
		}
		header = matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, NoShrink: true}},
			hParts...,
		)
	} else {
		header = matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, NoShrink: true}},
			buildStrip(displayCols, buildHeaderCell)...,
		)
	}

	// Determine visible row range!
	var startRow, endRow, innerScrollY int
	if !isVariable {
		startRow = scrollPos
		endRow = min(p.RowCount, scrollPos+viewH)
	} else if p.RowCount > 0 {
		firstIdx, _ := htree.indexAtOffset(scrollPos)
		lastIdx, _ := htree.indexAtOffset(scrollPos + viewH - 1)
		startRow = max(0, firstIdx-1)
		endRow = min(p.RowCount, lastIdx+2)
		innerScrollY = max(0, scrollPos-htree.offsetOf(startRow))
	}

	colIndexMap := make(map[string]int, len(displayCols))
	for i, col := range displayCols {
		colIndexMap[col.Key] = i
	}

	// Build ONLY visible rows!
	rowNodes := make([]matrix.Node, 0, max(0, endRow-startRow))
	for i := startRow; i < endRow; i++ {
		rowIdx := i
		isSel := rowIdx == p.Selected
		rowH := 1
		if isVariable {
			rowH = htree.rowHeight(rowIdx)
		}
		bg := style.NoColor
		if isSel {
			if focus.Focused {
				bg = th.SelectionBG
			} else {
				bg = th.SurfaceActive
			}
		} else if p.Zebra && rowIdx%2 == 1 {
			bg = th.SurfaceElevated.WithAlpha(90)
		}

		buildDataCell := func(col Column) matrix.Node {
			colCopy := col
			cIdx := colIndexMap[col.Key]
			wDim, grow, noShrink := colWidthStyle(col)
			isEditingThis := editSt.active && editSt.row == rowIdx && editSt.colKey == col.Key

			cs := style.Style{
				Width:    wDim,
				FlexGrow: grow,
				NoShrink: noShrink,
				Padding:  style.PadXY(1, 0),
				Height:   style.Cells(rowH),
				Overflow: style.OverflowHidden,
			}

			if isEditingThis {
				cs.BG = th.SurfaceElevated
				return matrix.Box(
					matrix.HostProps{
						TestID: fmt.Sprintf("cell-edit-%d-%s", rowIdx, col.Key),
						Style:  cs,
						Cursor: matrix.CursorRequest{
							Active: true,
							X:      editSt.cursor,
							Y:      0,
							Shape:  term.CursorBar,
						},
					},
					matrix.Text(editSt.value, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
				).WithKey(col.Key)
			}

			var cellContent matrix.Node
			if p.RenderCell != nil {
				cellContent = p.RenderCell(rowIdx, col.Key, isSel)
			}
			if cellContent == nil {
				txt := ""
				fg := th.TextPrimary
				var attrs style.TextAttr
				if p.CellValue != nil {
					txt, fg, attrs = p.CellValue(rowIdx, col.Key)
					if !fg.IsSet() {
						fg = th.TextPrimary
					}
				}
				if isSel && focus.Focused && fg == th.TextPrimary {
					fg = th.SelectionFG
				}
				if isSel && focus.Focused && p.Editable && cIdx == activeColIdx {
					attrs |= style.AttrUnderline
				}
				wrap := style.WrapTruncate
				if rowH > 1 {
					wrap = style.WrapWord
				}
				cellContent = matrix.Text(txt, style.Style{
					FG:        fg,
					Attrs:     attrs,
					TextAlign: col.Align,
					TextWrap:  wrap,
				})
			}

			var cellHandlers matrix.EventHandlers
			if isColEditable(colCopy) {
				cellHandlers.OnClick = func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					setActiveColIdx(cIdx)
					if p.OnSelect != nil {
						p.OnSelect(rowIdx)
					}
					now := time.Now()
					prev := lastClickRef.Current
					lastClickRef.Current = lastCellClick{row: rowIdx, colKey: colCopy.Key, at: now}
					if prev.row == rowIdx && prev.colKey == colCopy.Key && now.Sub(prev.at) <= 400*time.Millisecond {
						startEdit(rowIdx, colCopy)
					}
				}
			}

			return matrix.Box(
				matrix.HostProps{Style: cs, Handlers: cellHandlers},
				cellContent,
			).WithKey(col.Key)
		}

		var rowChildren []matrix.Node
		if hasPinned || maxScrollX > 0 {
			if len(leftCols) > 0 {
				rowChildren = append(rowChildren, matrix.Row(matrix.HostProps{Style: style.Style{NoShrink: true, Height: style.Cells(rowH)}}, buildStrip(leftCols, buildDataCell)...).WithKey("rl"))
				rowChildren = append(rowChildren, pinDivider(rowH, "rsep-l"))
			}
			rowChildren = append(rowChildren, matrix.Row(
				matrix.HostProps{
					ScrollX: scrollX,
					Style:   style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Height: style.Cells(rowH), Overflow: style.OverflowHidden},
				},
				buildStrip(midCols, buildDataCell)...,
			).WithKey("rm"))
			if len(rightCols) > 0 {
				rowChildren = append(rowChildren, pinDivider(rowH, "rsep-r"))
				rowChildren = append(rowChildren, matrix.Row(matrix.HostProps{Style: style.Style{NoShrink: true, Height: style.Cells(rowH)}}, buildStrip(rightCols, buildDataCell)...).WithKey("rr"))
			}
		} else {
			rowChildren = buildStrip(displayCols, buildDataCell)
		}

		rowNodes = append(rowNodes, matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					Height:   style.Cells(rowH),
					BG:       bg,
					NoShrink: true,
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if editSt.active && editSt.row != rowIdx {
							commitEdit()
						}
						if p.OnSelect != nil {
							p.OnSelect(rowIdx)
						}
					},
				},
			},
			rowChildren...,
		).WithKey(fmt.Sprintf("row-%d", rowIdx)))
	}

	var scrollbar matrix.Node
	if hasVScroll {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:   scrollPos,
			Visible:  scrollVisible,
			Total:    scrollTotal,
			Focused:  focus.Focused,
			TestID:   "table-scrollbar",
			OnScroll: setScrollPos,
		})
	}

	var hBar matrix.Node
	if showHBar {
		hBar = matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
			if r.Empty() || midTotalW <= midViewportW {
				return
			}
			thumbW := max(2, int(math.Round(float64(r.W)*float64(midViewportW)/float64(midTotalW))))
			if thumbW > r.W {
				thumbW = r.W
			}
			scrollable := max(1, r.W-thumbW)
			thumbStart := int(math.Round(float64(scrollX) / float64(max(1, maxScrollX)) * float64(scrollable)))
			for x := 0; x < r.W; x++ {
				ch := '─'
				fg := th.BorderSubtle
				if x >= thumbStart && x < thumbStart+thumbW {
					ch = '━'
					fg = th.Accent
				}
				buf.SetCell(r.X+x, r.Y, term.Cell{Rune: ch, Width: 1, FG: fg})
			}
		}, matrix.HostProps{
			TestID: "table-hscrollbar",
			Style:  style.Style{Height: style.Cells(1), NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Button != term.MouseLeft || availTableW <= 1 {
						return
					}
					ev.StopPropagation()
					ratio := float64(ev.LocalX) / float64(max(1, availTableW-1))
					setScrollX(max(0, min(maxScrollX, int(math.Round(ratio*float64(maxScrollX))))))
				},
			},
		})
	}

	handleTableKey := func(ev *matrix.SyntheticKeyEvent) {
		if editSt.active {
			runes := []rune(editSt.value)
			cur := max(0, min(len(runes), editSt.cursor))
			switch {
			case ev.Key == term.KeyEscape:
				ev.StopPropagation()
				cancelEdit()
			case ev.Key == term.KeyEnter:
				ev.StopPropagation()
				commitEdit()
			case ev.Key == term.KeyLeft:
				ev.StopPropagation()
				if cur > 0 {
					e := editSt
					e.cursor = cur - 1
					setEditSt(e)
				}
			case ev.Key == term.KeyRight:
				ev.StopPropagation()
				if cur < len(runes) {
					e := editSt
					e.cursor = cur + 1
					setEditSt(e)
				}
			case ev.Key == term.KeyBackspace:
				ev.StopPropagation()
				if cur > 0 {
					next := append(append([]rune{}, runes[:cur-1]...), runes[cur:]...)
					e := editSt
					e.value = string(next)
					e.cursor = cur - 1
					setEditSt(e)
				}
			case ev.Key == term.KeyDelete:
				ev.StopPropagation()
				if cur < len(runes) {
					next := append(append([]rune{}, runes[:cur]...), runes[cur+1:]...)
					e := editSt
					e.value = string(next)
					setEditSt(e)
				}
			case ev.Key == term.KeySpace && ev.Mod == term.ModNone:
				ev.StopPropagation()
				next := insertRunes(runes, cur, []rune{' '})
				e := editSt
				e.value = string(next)
				e.cursor = cur + 1
				setEditSt(e)
			case ev.Key == term.KeyRune && !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt):
				ev.StopPropagation()
				next := insertRunes(runes, cur, []rune{ev.Rune})
				e := editSt
				e.value = string(next)
				e.cursor = cur + 1
				setEditSt(e)
			}
			return
		}

		switch {
		case ev.Key == term.KeyUp || (ev.Key == term.KeyRune && ev.Rune == 'k'):
			ev.StopPropagation()
			moveSel(p.Selected - 1)
		case ev.Key == term.KeyDown || (ev.Key == term.KeyRune && ev.Rune == 'j'):
			ev.StopPropagation()
			moveSel(p.Selected + 1)
		case ev.Key == term.KeyLeft:
			if maxScrollX > 0 || p.Editable {
				ev.StopPropagation()
				if activeColIdx > 0 {
					setActiveColIdx(activeColIdx - 1)
				}
				if maxScrollX > 0 {
					setScrollX(max(0, scrollX-4))
				}
			}
		case ev.Key == term.KeyRight:
			if maxScrollX > 0 || p.Editable {
				ev.StopPropagation()
				if activeColIdx < len(displayCols)-1 {
					setActiveColIdx(activeColIdx + 1)
				}
				if maxScrollX > 0 {
					setScrollX(min(maxScrollX, scrollX+4))
				}
			}
		case ev.Key == term.KeyPageUp:
			ev.StopPropagation()
			moveSel(p.Selected - viewH)
		case ev.Key == term.KeyPageDown:
			ev.StopPropagation()
			moveSel(p.Selected + viewH)
		case ev.Key == term.KeyHome:
			ev.StopPropagation()
			moveSel(0)
		case ev.Key == term.KeyEnd || (ev.Key == term.KeyRune && ev.Rune == 'G'):
			ev.StopPropagation()
			moveSel(p.RowCount - 1)
		case ev.Key == term.KeyF2:
			if len(displayCols) > 0 && activeColIdx < len(displayCols) && isColEditable(displayCols[activeColIdx]) {
				ev.StopPropagation()
				startEdit(p.Selected, displayCols[activeColIdx])
			}
		case ev.Key == term.KeyEnter:
			ev.StopPropagation()
			if len(displayCols) > 0 && activeColIdx < len(displayCols) && isColEditable(displayCols[activeColIdx]) && p.OnActivate == nil {
				startEdit(p.Selected, displayCols[activeColIdx])
				return
			}
			if p.OnActivate != nil && p.RowCount > 0 {
				p.OnActivate(p.Selected)
			}
		}
	}

	st := p.Style
	if !st.BG.IsSet() {
		st.BG = th.Surface
	}
	if st.Border != style.BorderNone && focus.Focused {
		st.BorderColor = th.BorderFocused
	}
	st.FlexDirection = style.Column
	st.Overflow = style.OverflowHidden

	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style:     st,
			OnLayout:  onMeasure,
			Handlers: matrix.EventHandlers{
				OnKeyDown: handleTableKey,
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch ev.Action {
					case term.MouseWheelUp:
						if ev.Mod.Has(term.ModShift) && maxScrollX > 0 {
							setScrollX(max(0, scrollX-4))
						} else {
							setScrollPos(max(0, scrollPos-3))
						}
					case term.MouseWheelDown:
						if ev.Mod.Has(term.ModShift) && maxScrollX > 0 {
							setScrollX(min(maxScrollX, scrollX+4))
						} else {
							setScrollPos(min(maxScroll, scrollPos+3))
						}
					case term.MouseWheelLeft:
						if maxScrollX > 0 {
							setScrollX(max(0, scrollX-4))
						}
					case term.MouseWheelRight:
						if maxScrollX > 0 {
							setScrollX(min(maxScrollX, scrollX+4))
						}
					}
				},
			},
		},
		header,
		Divider(""),
		matrix.Row(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
			matrix.Col(matrix.HostProps{
				ScrollY: innerScrollY,
				Style:   style.Style{FlexGrow: 1, Overflow: style.OverflowHidden},
			}, rowNodes...),
			scrollbar,
		),
		hBar,
	)
}

// ScrollbarProps configures an interactive, draggable vertical scrollbar with stepper arrows.
type ScrollbarProps struct {
	Offset   int
	Visible  int
	Total    int
	Focused  bool
	Step     int // Lines stepped per ▲/▼ arrow click (default 1)
	TestID   string
	OnScroll func(nextOffset int)
}

// Scrollbar renders an interactive vertical scrollbar supporting:
//   - ▲ / ▼ stepper arrow clicks (when height >= 5)
//   - Direct track click to jump thumb to that position & start scrubbing
//   - Smooth pointer-captured thumb dragging (works even when cursor drifts horizontally)
//   - Mouse wheel scrolling and hover/drag visual feedback
func Scrollbar(props ScrollbarProps) matrix.Node {
	return matrix.FC(scrollbarComponent, props)
}

func scrollbarComponent(c *matrix.Ctx, p ScrollbarProps) matrix.Node {
	th := matrix.UseTheme(c)
	dragging, setDragging := matrix.UseState(c, false)
	grabOffset, setGrabOffset := matrix.UseState(c, 0)
	hoverY, setHoverY := matrix.UseState(c, -1)
	rectRef := matrix.UseRef(c, term.Rect{})
	onMeasure := func(r term.Rect) {
		rectRef.Current = r
	}

	if p.Total <= p.Visible {
		return nil
	}

	step := p.Step
	if step <= 0 {
		step = 1
	}
	maxOff := max(1, p.Total-p.Visible)
	offset := max(0, min(maxOff, p.Offset))

	// Compute track and thumb geometry for height h.
	geom := func(h int) (hasArrows bool, trackTop, trackH, thumbStart, thumbH, scrollable int) {
		if h <= 0 {
			return false, 0, 0, 0, 0, 0
		}
		hasArrows = h >= 5
		trackTop = 0
		trackH = h
		if hasArrows {
			trackTop = 1
			trackH = h - 2
		}
		thumbH = max(1, int(math.Round(float64(trackH)*float64(p.Visible)/float64(p.Total))))
		if thumbH > trackH {
			thumbH = trackH
		}
		scrollable = trackH - thumbH
		thumbPos := 0
		if scrollable > 0 {
			thumbPos = int(math.Round(float64(offset) / float64(maxOff) * float64(scrollable)))
		}
		thumbStart = trackTop + thumbPos
		return
	}

	offsetFromPos := func(pos, scrollable int) int {
		if scrollable <= 0 {
			return 0
		}
		pos = max(0, min(scrollable, pos))
		ratio := float64(pos) / float64(scrollable)
		return max(0, min(maxOff, int(math.Round(ratio*float64(maxOff)))))
	}

	emit := func(next int) {
		next = max(0, min(maxOff, next))
		if p.OnScroll != nil && next != offset {
			p.OnScroll(next)
		}
	}

	return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		rectRef.Current = r
		if r.Empty() || p.Total <= p.Visible {
			return
		}
		hasArrows, trackTop, trackH, thumbStart, thumbH, _ := geom(r.H)
		thumbEnd := thumbStart + thumbH

		// Stepper arrows (top & bottom cells)
		if hasArrows {
			upCol := th.TextMuted
			if hoverY == 0 {
				upCol = th.Accent
			} else if p.Focused {
				upCol = th.TextSecondary
			}
			downCol := th.TextMuted
			if hoverY == r.H-1 {
				downCol = th.Accent
			} else if p.Focused {
				downCol = th.TextSecondary
			}
			buf.SetCell(r.X, r.Y, term.Cell{Rune: '▲', Width: 1, FG: upCol})
			buf.SetCell(r.X, r.Y+r.H-1, term.Cell{Rune: '▼', Width: 1, FG: downCol})
		}

		// Track and thumb
		thumbColor := th.Border
		thumbRune := '┃'
		if dragging {
			thumbColor = th.AccentHover
			thumbRune = '█'
		} else if hoverY >= thumbStart && hoverY < thumbEnd {
			thumbColor = th.Accent
			thumbRune = '█'
		} else if p.Focused {
			thumbColor = th.Accent
		}

		trackColor := th.BorderSubtle
		if hoverY >= trackTop && hoverY < trackTop+trackH {
			trackColor = th.Border
		}

		for y := trackTop; y < trackTop+trackH; y++ {
			ch := '│'
			fg := trackColor
			if y >= thumbStart && y < thumbEnd {
				ch = thumbRune
				fg = thumbColor
			}
			buf.SetCell(r.X, r.Y+y, term.Cell{Rune: ch, Width: 1, FG: fg})
		}
	}, matrix.HostProps{
		TestID:   p.TestID,
		OnLayout: onMeasure,
		Style:    style.Style{Width: style.Cells(1), NoShrink: true},
		Handlers: matrix.EventHandlers{
			OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Button != term.MouseLeft {
					return
				}
				ev.StopPropagation()
				h := rectRef.Current.H
				if h <= 0 {
					return
				}
				hasArrows, trackTop, _, thumbStart, thumbH, scrollable := geom(h)
				ly := ev.LocalY

				// Click on ▲ arrow
				if hasArrows && ly == 0 {
					emit(offset - step)
					return
				}
				// Click on ▼ arrow
				if hasArrows && ly == h-1 {
					emit(offset + step)
					return
				}
				// Click directly on thumb: preserve grab offset for zero-jump drag
				if ly >= thumbStart && ly < thumbStart+thumbH {
					setDragging(true)
					setGrabOffset(ly - thumbStart)
					return
				}
				// Click anywhere on track: jump thumb center to click point and begin dragging!
				centerOff := thumbH / 2
				targetPos := (ly - trackTop) - centerOff
				emit(offsetFromPos(targetPos, scrollable))
				setDragging(true)
				setGrabOffset(centerOff)
			},
			OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
				if dragging {
					ev.StopPropagation()
					h := rectRef.Current.H
					if h <= 0 {
						return
					}
					_, trackTop, _, _, _, scrollable := geom(h)
					targetPos := (ev.LocalY - trackTop) - grabOffset
					emit(offsetFromPos(targetPos, scrollable))
					return
				}
				if hoverY != ev.LocalY {
					setHoverY(ev.LocalY)
				}
			},
			OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
				if dragging {
					ev.StopPropagation()
					setDragging(false)
				}
			},
			OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) {
				if !dragging && hoverY != -1 {
					setHoverY(-1)
				}
			},
			OnWheel: func(ev *matrix.SyntheticMouseEvent) {
				ev.StopPropagation()
				switch ev.Action {
				case term.MouseWheelUp:
					emit(offset - 3)
				case term.MouseWheelDown:
					emit(offset + 3)
				}
			},
		},
	})
}

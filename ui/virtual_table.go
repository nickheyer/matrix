package ui

import (
	"fmt"
	"math"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ColumnPin controls whether a VirtualTable column stays pinned to the left or right viewport edge.
type ColumnPin uint8

// ColumnPin constants control horizontal column pinning inside a [VirtualTable].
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
	Columns  []Column
	RowCount int
	// RowKey optionally names the row at index row: unique among the rows, and the same for as
	// long as the row exists. With it the table follows rows rather than indexes when rows are
	// inserted, removed or reordered: the row at the top of the viewport (and the offset into it)
	// stays where it is on screen, also when the table is scrolled to its start; each row node
	// (and any state inside it, such as a cell from RenderCell) stays with its row; and a cell
	// edit in progress stays on its row, wherever the row goes, until the row is removed. A
	// render costs O(rendered rows) key lookups, plus O(RowCount) when the row being edited moved
	// other than with the rows around the viewport (a sort). Selected and the row arguments of
	// the callbacks remain indexes.
	RowKey             func(row int) string
	RowHeight          int               // Default / estimated height per row in cells (default 1)
	RowHeightAt        func(row int) int // Optional variable height per row (default 1 cell)
	VariableHeight     bool              // Measure dynamic row heights automatically via OnLayout
	HeightVersion      int               // Bump to rebuild cached heights when RowHeightAt values change
	Overscan           int               // Extra rows rendered outside viewport in variable-height mode (default 2)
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
	row    int    // the edited row's index when the edit started
	key    string // the edited row's RowKey, in a keyed table
	colKey string
	value  string
	cursor int // byte offset of the caret in value (snapped to grapheme-cluster boundaries)
}

type lastCellClick struct {
	nodeKey string
	colKey  string
	at      time.Time
}

func virtualTableComponent(c *matrix.Ctx, p VirtualTableProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})
	// Scroll offsets and the active column are updated functionally so several wheel notches or
	// key repeats handled in one input burst all apply. The vertical offset shown is the state
	// plus keep.shift, the corrections a keyed table makes while rendering to keep its top row
	// in place (0 without RowKey), as in VirtualList.
	scrollState, setScrollPosFn := matrix.UseStateFunc(c, 0)
	keep := matrix.UseRef(c, vlKeep{editRow: -1})
	_, setMeasureVer := matrix.UseStateFunc(c, 0)
	anchorRef := matrix.UseRef(c, 0)
	revealRef := matrix.UseRef(c, -1)

	// Roll back any in-place mutations from a previously aborted/preempted render before reading
	// committed keyed/tree state.
	if keep.Current.keyed != nil && keep.Current.keyed.pendingUndo != nil {
		keep.Current.keyed.rollback()
	}
	if keep.Current.unkeyedUndo != nil {
		keep.Current.unkeyedUndo.rollback()
		keep.Current.unkeyedUndo = nil
	}

	committedShift := keep.Current.shift
	committedKeyed := keep.Current.keyed
	scrollPos := scrollState + committedShift
	scrollX, setScrollXFn := matrix.UseStateFunc(c, 0)
	activeColIdx, setActiveColIdxFn := matrix.UseStateFunc(c, 0)
	setScrollX := func(v int) { setScrollXFn(func(int) int { return v }) }
	setActiveColIdx := func(v int) { setActiveColIdxFn(func(int) int { return v }) }
	prevSelRef := matrix.UseRef(c, p.Selected)
	mountRevealedRef := matrix.UseRef(c, false) // the selection the table mounted with has been revealed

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
	editSt, setEditStFn := matrix.UseStateFunc(c, cellEditState{})
	// liveEdit is the edit as the handlers have left it, readable at once: several of them can
	// run before the next render (two keys in one read, a key and the Enter that commits it),
	// and each has to build on what the one before it did, not on the state of the last render.
	liveEdit := matrix.UseRef(c, cellEditState{})
	headerRectsRef := matrix.UseRef(c, map[string]term.Rect{})
	lastClickRef := matrix.UseRef(c, lastCellClick{})
	clockNow := runtimeNow(c) // double-click timing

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

	rowH := p.RowHeight
	if rowH <= 0 {
		rowH = 1
	}
	overscan := p.Overscan
	if overscan <= 0 {
		overscan = 2
	}
	isVariable := p.RowHeightAt != nil || p.VariableHeight
	autoMeasured := isVariable && p.RowHeightAt == nil
	treeCacheRef := matrix.UseRef(c, vlTreeCache{})
	committedTreeCache := treeCacheRef.Current
	nextKeyed := keyedState(committedKeyed, p.RowKey != nil)
	layoutAnchor := anchorRef.Current
	nextAnchor := anchorRef.Current
	nextReveal := revealRef.Current

	// A keyed table works out where the rows went since the previous render (with the previous
	// height tree) before the tree is rebuilt for the rows now.
	var moved vlFollow
	var nextFrame, nextGen uint64
	if nextKeyed != nil {
		nextFrame = nextKeyed.frame + 1
		nextGen = nextKeyed.gen
		moved = nextKeyed.follow(p.RowKey, p.RowCount, scrollPos, !isVariable, committedTreeCache.tree)
	}
	htree, nextTreeCache, resetHeights, nextGenBump, renderUndo := vlPrepareTree(
		&keep.Current,
		committedTreeCache,
		p.RowCount,
		rowH,
		p.HeightVersion,
		p.RowHeightAt,
		p.RowKey,
		isVariable,
		autoMeasured,
		nextKeyed,
		moved,
	)
	if nextGenBump {
		nextGen++
	}
	if moved.moved {
		switch {
		case moved.anchor && isVariable:
			scrollPos = moved.scroll(htree) // keep the anchor row where it was on screen
			layoutAnchor = moved.now
		case moved.anchor:
			scrollPos = moved.scroll(nil)
		case isVariable:
			layoutAnchor, _ = htree.indexAtOffset(scrollPos)
		}
		if nextReveal >= 0 {
			nextReveal = nextKeyed.remap(p.RowKey, p.RowCount, nextReveal, moved)
		}
	}
	if nextKeyed != nil && autoMeasured && p.RowCount > 0 {
		scrollPos, renderUndo = vlApplyAutoMeasuredWindow(
			htree, nextKeyed, p.RowKey, p.RowCount, rowH, viewH, overscan,
			nextFrame, resetHeights, renderUndo, layoutAnchor, scrollPos, nextReveal,
		)
	}
	if nextKeyed != nil && renderUndo != nil && renderUndo.hasChanges() {
		nextKeyed.pendingUndo = renderUndo
	}

	var maxScroll, scrollVisible, scrollTotal int
	if !isVariable {
		visibleCount := max(1, viewH/rowH)
		maxScroll = max(0, p.RowCount-visibleCount)
		scrollVisible = visibleCount
		scrollTotal = p.RowCount
	} else {
		totalH := htree.totalHeight()
		maxScroll = max(0, totalH-viewH)
		scrollVisible = viewH
		scrollTotal = totalH
	}
	// Column widths depend on the width left beside the vertical scrollbar; the horizontal
	// scrollbar the columns may need takes a row, and with one row less the rows may no longer
	// fit - which brings in the vertical scrollbar after all, and makes the columns narrower.
	// So the columns are resolved for a given availTableW, and resolved again if the vertical
	// scrollbar turns out to be needed only because of the horizontal one.
	hasVScroll := scrollTotal > scrollVisible
	var availTableW int
	var resolvedW map[string]int
	var leftPinnedW, midTotalW, rightPinnedW, pinSepW, midViewportW, maxScrollX int
	// flexGrow is, for each flexible column, the flex-grow its cells are laid out with where
	// the layout engine rather than resolvedW sizes them: its weight, scaled so that the
	// weights of all flexible columns add up to their number. (Flexbox hands out only part of
	// the free space when the factors sum to less than one; the columns of a table always
	// share all of it.)
	flexGrow := make(map[string]float64, len(displayCols))
	resolveColumns := func() {
		availTableW = viewW
		if hasVScroll {
			availTableW = max(1, availTableW-1)
		}
		resolvedW = make(map[string]int, len(displayCols))
		fixedWidth := func(col Column) (int, bool) {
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
		flexOf := func(col Column) float64 {
			if col.FlexGrow <= 0 {
				return 1
			}
			return col.FlexGrow
		}

		fixedSum := 0
		flexSum, flexCount := 0.0, 0
		for _, col := range displayCols {
			if w, ok := fixedWidth(col); ok {
				resolvedW[col.Key] = w
				fixedSum += w
			} else {
				flexSum += flexOf(col)
				flexCount++
			}
		}
		clear(flexGrow)
		for _, col := range displayCols {
			if _, ok := resolvedW[col.Key]; !ok {
				flexGrow[col.Key] = flexOf(col) / flexSum * float64(flexCount)
			}
		}
		remW := max(0, availTableW-fixedSum)
		for _, col := range displayCols {
			if _, ok := resolvedW[col.Key]; ok {
				continue
			}
			// FlexGrow values are weights: each flexible column gets its share of the width
			// that is left, whatever the weights add up to (two columns of 0.5 fill it like
			// two columns of 1 do). flexSum is positive: every weight is.
			w := int(math.Floor(float64(remW) * flexOf(col) / flexSum))
			minW := col.MinWidth
			if minW <= 0 {
				minW = max(6, term.StringWidth(col.Title)+4)
			}
			if w < minW {
				w = minW
			}
			resolvedW[col.Key] = w
		}

		leftPinnedW, midTotalW, rightPinnedW = 0, 0, 0
		for _, col := range leftCols {
			leftPinnedW += resolvedW[col.Key]
		}
		for _, col := range midCols {
			midTotalW += resolvedW[col.Key]
		}
		for _, col := range rightCols {
			rightPinnedW += resolvedW[col.Key]
		}
		pinSepW = 0
		if len(leftCols) > 0 {
			pinSepW++
		}
		if len(rightCols) > 0 {
			pinSepW++
		}
		midViewportW = max(1, availTableW-leftPinnedW-rightPinnedW-pinSepW)
		maxScrollX = max(0, midTotalW-midViewportW)
	}
	resolveColumns()

	// Adjust vertical scroll viewport height if horizontal indicator bar is shown.
	showHBar := maxScrollX > 0
	if showHBar {
		viewH = max(1, viewH-1)
		if !isVariable {
			visibleCount := max(1, viewH/rowH)
			maxScroll = max(0, p.RowCount-visibleCount)
			scrollVisible = visibleCount
		} else {
			maxScroll = max(0, htree.totalHeight()-viewH)
			scrollVisible = viewH
		}
		if !hasVScroll && scrollTotal > scrollVisible {
			// The rows fitted until the horizontal bar took its row. The vertical scrollbar
			// takes a column in turn; that leaves the columns no less in need of the
			// horizontal bar (the viewport shrinks by the full column, the columns by at most
			// as much), so this settles it.
			hasVScroll = true
			resolveColumns()
		}
		if nextKeyed != nil && autoMeasured && p.RowCount > 0 && nextReveal >= 0 {
			scrollPos = revealOffset(htree, nextReveal, scrollPos, viewH)
		}
	}
	if scrollX > maxScrollX {
		scrollX = maxScrollX
	}
	if scrollX < 0 {
		scrollX = 0
	}

	if scrollPos > maxScroll {
		scrollPos = maxScroll
	}
	if scrollPos < 0 {
		scrollPos = 0
	}
	nextShift := committedShift
	if nextKeyed != nil {
		nextShift = scrollPos - scrollState
	}
	shift := nextShift
	setScrollPos := func(v int) {
		revealRef.Current = -1
		setScrollPosFn(func(int) int { return v - shift })
	}

	nextEditRow := keep.Current.editRow
	var nextWinKeys []string
	var nextWinStart, nextCount, nextMaxScroll int

	committed := false
	commitRender := func() {
		if committed {
			return
		}
		committed = true
		keep.Current.shift = nextShift
		keep.Current.keyed = nextKeyed
		keep.Current.editRow = nextEditRow
		keep.Current.unkeyedUndo = nil
		anchorRef.Current = nextAnchor
		revealRef.Current = nextReveal
		treeCacheRef.Current = nextTreeCache
		if nextKeyed != nil {
			if resetHeights {
				nextKeyed.reset()
			}
			nextKeyed.pendingUndo = nil
			nextKeyed.undoBuf.clear()
			nextKeyed.frame = nextFrame
			nextKeyed.gen = nextGen
			nextKeyed.winKeys = nextWinKeys
			nextKeyed.winStart = nextWinStart
			nextKeyed.count = nextCount
			nextKeyed.maxScroll = nextMaxScroll
		}
	}

	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		commitRender()
		return nil
	})

	scrollForRow := func(row, cur int) int {
		if p.RowCount <= 0 {
			return 0
		}
		row = max(0, min(p.RowCount-1, row))
		if !isVariable {
			visibleCount := max(1, viewH/rowH)
			if row < cur {
				return row
			}
			if row >= cur+visibleCount {
				return min(maxScroll, row-visibleCount+1)
			}
			return cur
		}
		return revealOffset(htree, row, cur, viewH)
	}

	// A selection that changes is scrolled into view, and so is the one the table mounts with,
	// once: when the viewport has been measured, which the first render does not know the
	// height of.
	measured := measuredSize.H > 0
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		mountReveal := measured && !mountRevealedRef.Current
		if measured {
			mountRevealedRef.Current = true
		}
		if p.Selected == prevSelRef.Current && !mountReveal {
			return nil
		}
		prevSelRef.Current = p.Selected
		if p.Selected < 0 {
			return nil
		}
		if autoMeasured {
			revealRef.Current = p.Selected
		}
		nextScroll := scrollForRow(p.Selected, scrollPos)
		if nextScroll != scrollPos {
			setScrollPosFn(func(int) int { return nextScroll - shift })
		}
		return nil
	}, p.Selected, viewH, isVariable, measured)

	scrollYBy := func(delta int) {
		revealRef.Current = -1
		setScrollPosFn(func(prev int) int {
			s := keep.Current.shift
			curMax := vlScrollMaxForStep(htree, prev+s, delta, viewH, maxScroll)
			return max(0, min(curMax, max(0, min(curMax, prev+s))+delta)) - s
		})
	}
	scrollXBy := func(delta int) {
		if maxScrollX > 0 {
			setScrollXFn(func(prev int) int { return max(0, min(maxScrollX, min(maxScrollX, prev)+delta)) })
		}
	}

	// pageRows is how many rows PageUp (dir < 0) or PageDown (dir > 0) move: a viewport's worth
	// of rows in that direction, counted by their heights when rows are taller than one cell.
	pageRows := func(dir int) int {
		if !isVariable || p.RowCount <= 0 {
			return max(1, viewH/rowH)
		}
		cur := max(0, min(p.RowCount-1, p.Selected))
		if dir < 0 {
			prev, _ := htree.indexAtOffset(max(0, htree.offsetOf(cur)-viewH))
			return max(1, cur-prev)
		}
		next, _ := htree.indexAtOffset(htree.offsetOf(cur) + viewH)
		return max(1, next-cur)
	}

	moveSel := func(next int) {
		if p.RowCount <= 0 {
			return
		}
		next = max(0, min(p.RowCount-1, next))
		if autoMeasured {
			revealRef.Current = next
		}
		nextScroll := scrollForRow(next, scrollPos)
		if nextScroll != scrollPos {
			setScrollPosFn(func(int) int { return nextScroll - shift })
		}
		if p.OnSelect != nil {
			p.OnSelect(next)
		}
	}

	isColEditable := func(col Column) bool {
		return (p.Editable || col.Editable) && p.OnCellEdit != nil
	}
	// Left/Right pick the active (editable) column when any column can be edited.
	anyEditable := p.Editable
	for _, col := range p.Columns {
		anyEditable = anyEditable || col.Editable
	}

	// The row of the edit in progress: in a keyed table the row with its key, wherever rows
	// inserted, removed or reordered took it; else its index. An edit whose row is gone, or
	// whose column is gone or no longer editable, has nowhere to be committed: it is dropped
	// rather than reported for a row or column that is not there.
	editRow := -1
	switch {
	case !editSt.active:
	case nextKeyed != nil:
		editRow = nextKeyed.find(p.RowKey, p.RowCount, editSt.key, keep.Current.editRow, moved)
		nextEditRow = editRow
	case editSt.row < p.RowCount:
		editRow = editSt.row
	}
	editCol, editColOK := colByKey[editSt.colKey]
	editStale := editSt.active && (editRow < 0 || !editColOK || !isColEditable(editCol))
	if editStale {
		editSt = cellEditState{}
	}
	liveEdit.Current = editSt
	// applyEdit changes the edit in progress: at once in liveEdit, and as a functional state
	// update, so that every change is applied to the one before it in the order they were made.
	applyEdit := func(fn func(cellEditState) cellEditState) {
		liveEdit.Current = fn(liveEdit.Current)
		setEditStFn(fn)
	}
	endEdit := func(cellEditState) cellEditState { return cellEditState{} }
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if editStale {
			setEditStFn(endEdit)
		}
		return nil
	}, editStale)

	startEdit := func(row int, col Column) {
		if !isColEditable(col) || row < 0 || row >= p.RowCount {
			return
		}
		initial := ""
		if p.CellValue != nil {
			initial, _, _ = p.CellValue(row, col.Key)
		}
		// The field edits one line of text. A value with line breaks, tabs or other control
		// characters in it is edited as the single line it is shown as - what typing and
		// pasting into the field are held to as well.
		initial = sanitizeSingleLine(initial)
		key := ""
		if nextKeyed != nil {
			key = p.RowKey(row)
			keep.Current.editRow = row
		}
		started := cellEditState{
			active: true,
			row:    row,
			key:    key,
			colKey: col.Key,
			value:  initial,
			cursor: len(initial),
		}
		applyEdit(func(cellEditState) cellEditState { return started })
	}

	commitEdit := func() {
		e := liveEdit.Current
		if !e.active {
			return
		}
		r := editRow
		if !editSt.active || editSt.key != e.key || editSt.colKey != e.colKey {
			r = e.row // started since the last render: its row has not been followed anywhere yet
		}
		applyEdit(endEdit)
		if p.OnCellEdit != nil {
			p.OnCellEdit(r, e.colKey, e.value)
		}
	}

	cancelEdit := func() {
		if liveEdit.Current.active {
			applyEdit(endEdit)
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
		return col.Width, flexGrow[col.Key], !col.Width.IsAuto()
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
					TestID: subTestID(p.TestID, "col-resize-"+col.Key),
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
				TestID: subTestID(p.TestID, "col-hdr-"+col.Key),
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
								commitEdit() // a header click ends the edit, on its row as it is before the sort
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
						commitEdit() // a header click ends the edit, on its row as it is before the sort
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
		st := style.Style{Width: style.Cells(1), NoShrink: true}
		if height > 0 {
			st.Height = style.Cells(height)
		} else {
			st.AlignSelf = style.AlignStretch
			st.HasAlignSelf = true
		}
		return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
			for y := r.Y; y < r.Y+r.H; y++ {
				buf.SetCell(r.X, y, term.Cell{Rune: '│', Width: 1, FG: th.Border})
			}
		}, matrix.HostProps{Style: st}).WithKey(key)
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
		visibleCount := max(1, viewH/rowH)
		startRow = scrollPos
		endRow = min(p.RowCount, scrollPos+visibleCount)
	} else if p.RowCount > 0 {
		startRow, endRow = vlWindow(htree, scrollPos, viewH, overscan)
		innerScrollY = max(0, scrollPos-htree.offsetOf(startRow))
	}
	if isVariable && p.RowCount > 0 {
		nextAnchor, _ = htree.indexAtOffset(scrollPos)
	}
	rowAnchor := layoutAnchor // rows measured below compare against it

	colIndexMap := make(map[string]int, len(displayCols))
	for i, col := range displayCols {
		colIndexMap[col.Key] = i
	}

	// Build ONLY visible rows! A keyed table keys each row node by its row (rows sharing a key
	// after the first are keyed by index), so the row and any state inside it follow the row.
	var used map[string]bool
	if nextKeyed != nil {
		nVis := max(0, endRow-startRow)
		nextWinKeys = make([]string, 0, nVis)
		used = make(map[string]bool, nVis)
	}
	nextWinStart = startRow
	nextCount = p.RowCount
	nextMaxScroll = maxScroll
	rowNodes := make([]matrix.Node, 0, max(0, endRow-startRow))
	for i := startRow; i < endRow; i++ {
		rowIdx := i
		rawKey, nodeKey := "", ""
		if nextKeyed != nil {
			rawKey = p.RowKey(rowIdx)
			nodeKey = vlRowKey(used, &nextWinKeys, rawKey)
		}
		ownKey := nodeKey != ""
		if nodeKey == "" {
			nodeKey = fmt.Sprintf("row-%d", rowIdx)
		}
		isSel := rowIdx == p.Selected
		cellH := rowH
		if isVariable && !autoMeasured {
			cellH = htree.rowHeight(rowIdx)
		}
		cellDim := style.Cells(cellH)
		if autoMeasured {
			cellDim = style.Auto()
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
			isEditingThis := editSt.active && editRow == rowIdx && editSt.colKey == col.Key

			cs := style.Style{
				Width:    wDim,
				FlexGrow: grow,
				NoShrink: noShrink,
				Padding:  style.PadXY(1, 0),
				Height:   cellDim,
				Overflow: style.OverflowHidden,
			}

			if isEditingThis {
				cs.BG = th.SurfaceElevated
				// Window the value by display cells so the caret always stays inside the cell.
				segs := segmentClusters(editSt.value)
				cur := segs.boundaryAtOrAfter(editSt.cursor)
				availW := max(1, resolvedW[col.Key]-cs.Padding.Horizontal())
				start := 0
				for start < cur && segs.col[cur]-segs.col[start] > availW-1 {
					start++
				}
				end := start
				for end < segs.count() && segs.col[end+1]-segs.col[start] <= availW {
					end++
				}
				return matrix.Box(
					matrix.HostProps{
						TestID: subTestID(p.TestID, fmt.Sprintf("cell-edit-%d-%s", rowIdx, col.Key)),
						Style:  cs,
						Cursor: matrix.CursorRequest{
							Active: true,
							X:      segs.col[cur] - segs.col[start],
							Y:      0,
							Shape:  term.CursorBar,
						},
					},
					matrix.Text(editSt.value[segs.off[start]:segs.off[end]], style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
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
				if isSel && focus.Focused && anyEditable && cIdx == activeColIdx {
					attrs |= style.AttrUnderline
				}
				wrap := style.WrapTruncate
				if autoMeasured || cellH > 1 {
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
					// This handler stops the click before the row's, so it commits an edit in
					// progress elsewhere itself (the cell being edited has no handler).
					commitEdit()
					setActiveColIdx(cIdx)
					if p.OnSelect != nil {
						p.OnSelect(rowIdx)
					}
					now := clockNow()
					prev := lastClickRef.Current
					lastClickRef.Current = lastCellClick{nodeKey: nodeKey, colKey: colCopy.Key, at: now}
					sameRow := prev.nodeKey != "" && prev.nodeKey == nodeKey
					if sameRow && prev.colKey == colCopy.Key && now.Sub(prev.at) <= 400*time.Millisecond {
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
			divH := cellH
			if autoMeasured {
				divH = 0
			}
			if len(leftCols) > 0 {
				rowChildren = append(rowChildren, matrix.Row(matrix.HostProps{Style: style.Style{NoShrink: true, Height: cellDim}}, buildStrip(leftCols, buildDataCell)...).WithKey("rl"))
				rowChildren = append(rowChildren, pinDivider(divH, "rsep-l"))
			}
			rowChildren = append(rowChildren, matrix.Row(
				matrix.HostProps{
					ScrollX: scrollX,
					Style:   style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Height: cellDim, Overflow: style.OverflowHidden},
				},
				buildStrip(midCols, buildDataCell)...,
			).WithKey("rm"))
			if len(rightCols) > 0 {
				rowChildren = append(rowChildren, pinDivider(divH, "rsep-r"))
				rowChildren = append(rowChildren, matrix.Row(matrix.HostProps{Style: style.Style{NoShrink: true, Height: cellDim}}, buildStrip(rightCols, buildDataCell)...).WithKey("rr"))
			}
		} else {
			rowChildren = buildStrip(displayCols, buildDataCell)
		}

		var onRowLayout func(term.Rect)
		if autoMeasured {
			onRowLayout = vlRowMeasureHandler(
				commitRender, keep, treeCacheRef, revealRef, setScrollPosFn, setMeasureVer,
				htree, rowIdx, rowH, rowAnchor, viewH, rawKey, ownKey, nextKeyed != nil, nextGen,
			)
		}
		rowNodes = append(rowNodes, matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					Height:   cellDim,
					BG:       bg,
					NoShrink: true,
				},
				OnLayout: onRowLayout,
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if editSt.active && editRow != rowIdx {
							commitEdit()
						}
						if p.OnSelect != nil {
							p.OnSelect(rowIdx)
						}
					},
				},
			},
			rowChildren...,
		).WithKey(nodeKey))
	}

	var scrollbar matrix.Node
	if hasVScroll {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:   scrollPos,
			Visible:  scrollVisible,
			Total:    scrollTotal,
			Focused:  focus.Focused,
			TestID:   subTestID(p.TestID, "table-scrollbar"),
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
			TestID: subTestID(p.TestID, "table-hscrollbar"),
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
		if liveEdit.Current.active {
			// Every key is a function of the edit as the key before it left it (see applyEdit):
			// the caret position and the clusters around it are worked out from that edit, not
			// from the one this render was made of.
			change := func(fn func(e cellEditState, segs lineClusters, cur int) cellEditState) {
				applyEdit(func(e cellEditState) cellEditState {
					if !e.active {
						return e
					}
					segs := segmentClusters(e.value)
					return fn(e, segs, segs.boundaryAtOrAfter(e.cursor))
				})
			}
			// replace puts ins in place of the clusters [cur+from, cur+to) and the caret after it.
			replace := func(from, to int, ins string) {
				change(func(e cellEditState, segs lineClusters, cur int) cellEditState {
					lo, hi := cur+from, cur+to
					if lo < 0 || hi > segs.count() {
						return e
					}
					a, b := segs.off[lo], segs.off[hi]
					e.value = e.value[:a] + ins + e.value[b:]
					e.cursor = a + len(ins)
					return e
				})
			}
			move := func(delta int) {
				change(func(e cellEditState, segs lineClusters, cur int) cellEditState {
					if to := cur + delta; to >= 0 && to <= segs.count() {
						e.cursor = segs.off[to]
					}
					return e
				})
			}
			switch {
			case ev.Key == term.KeyEscape:
				ev.StopPropagation()
				cancelEdit()
			case ev.Key == term.KeyEnter:
				ev.StopPropagation()
				commitEdit()
			case ev.Key == term.KeyLeft:
				ev.StopPropagation()
				move(-1)
			case ev.Key == term.KeyRight:
				ev.StopPropagation()
				move(1)
			case ev.Key == term.KeyBackspace:
				ev.StopPropagation()
				replace(-1, 0, "")
			case ev.Key == term.KeyDelete:
				ev.StopPropagation()
				replace(0, 1, "")
			case ev.Key == term.KeySpace && ev.Mod == term.ModNone:
				ev.StopPropagation()
				replace(0, 0, " ")
			case ev.Key == term.KeyRune && !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt):
				ev.StopPropagation()
				replace(0, 0, sanitizeSingleLine(string(ev.Rune)))
			}
			return
		}

		switch {
		case ev.Key == term.KeyUp || letterKey(ev, 'k'):
			ev.StopPropagation()
			moveSel(p.Selected - 1)
		case ev.Key == term.KeyDown || letterKey(ev, 'j'):
			ev.StopPropagation()
			moveSel(p.Selected + 1)
		case ev.Key == term.KeyLeft:
			if maxScrollX > 0 || anyEditable {
				ev.StopPropagation()
				setActiveColIdxFn(func(prev int) int { return max(0, min(len(displayCols)-1, prev)-1) })
				scrollXBy(-4)
			}
		case ev.Key == term.KeyRight:
			if maxScrollX > 0 || anyEditable {
				ev.StopPropagation()
				setActiveColIdxFn(func(prev int) int { return max(0, min(len(displayCols)-1, prev+1)) })
				scrollXBy(4)
			}
		case ev.Key == term.KeyPageUp:
			ev.StopPropagation()
			moveSel(p.Selected - pageRows(-1))
		case ev.Key == term.KeyPageDown:
			ev.StopPropagation()
			moveSel(p.Selected + pageRows(1))
		case ev.Key == term.KeyHome:
			ev.StopPropagation()
			moveSel(0)
		case ev.Key == term.KeyEnd || letterKey(ev, 'G'):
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
			if p.OnActivate != nil && p.Selected >= 0 && p.Selected < p.RowCount {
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
				OnPaste: func(ev term.PasteEvent) {
					if !liveEdit.Current.active {
						return
					}
					ins := sanitizeSingleLine(ev.Text)
					applyEdit(func(e cellEditState) cellEditState {
						if !e.active {
							return e
						}
						segs := segmentClusters(e.value)
						at := segs.off[segs.boundaryAtOrAfter(e.cursor)]
						e.value = e.value[:at] + ins + e.value[at:]
						e.cursor = at + len(ins)
						return e
					})
				},
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch ev.Action {
					case term.MouseWheelUp:
						if ev.Mod.Has(term.ModShift) && maxScrollX > 0 {
							scrollXBy(-4)
						} else {
							scrollYBy(-3)
						}
					case term.MouseWheelDown:
						if ev.Mod.Has(term.ModShift) && maxScrollX > 0 {
							scrollXBy(4)
						} else {
							scrollYBy(3)
						}
					case term.MouseWheelLeft:
						scrollXBy(-4)
					case term.MouseWheelRight:
						scrollXBy(4)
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


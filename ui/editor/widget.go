package editor

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Props configures the Piece-Table-backed CodeEditor widget.
type Props struct {
	// Document supplies a directly managed *Document (recommended for 10MB+ files so edits never
	// materialize a full string copy). When nil, Value + OnChange act as a controlled string prop.
	Document *Document
	Value    string
	OnChange func(string)
	OnCursor func(line, runeCol int)

	ReadOnly    bool
	LineNumbers bool
	SoftWrap    bool
	TabSize     int
	TabIndents  bool
	Highlighter Highlighter
	Diagnostics []Diagnostic
	GutterMarks map[int]GutterMark

	FocusID   string
	AutoFocus bool
	Style     style.Style
	TestID    string
}

type findMode uint8

const (
	findClosed findMode = iota
	findOnly
	findReplace
)

type visualRow struct {
	line      int
	segIdx    int
	startRune int
	endRune   int
	startByte int
	endByte   int
	lastRow   bool   // final visual row of the logical line
	text      string // full logical line text
}

// findState is the inline Find & Replace bar. It lives in a ref rather than component state so that
// every key handled within one input batch (before the next render) sees the previous keys' edits.
type findState struct {
	mode          findMode
	focusReplace  bool
	query         string
	repl          string
	regex         bool
	caseSensitive bool
	wholeWord     bool
	active        int // index of the highlighted match, or -1
}

func (f *findState) searchQuery() SearchQuery {
	return SearchQuery{Pattern: f.query, Regex: f.regex, CaseSensitive: f.caseSensitive, WholeWord: f.wholeWord}
}

// matchCache memoizes FindAll per (document revision, query) so caret movement, scrolling and mouse
// input with the Find bar open never rescan the whole document.
type matchCache struct {
	valid   bool
	pt      *PieceTable
	version uint64
	length  int
	q       SearchQuery
	matches []Match
	err     error
	byLine  map[int][]int
}

type editorViewState struct {
	lastDoc         *Document
	lastSyncedValue string

	// Viewport, kept in the ref so handlers composing within one batch see each other's effect:
	// first visible logical line, first visible wrapped row of it (SoftWrap), horizontal cell offset.
	scrollY   int
	scrollSeg int
	scrollX   int
	reveal    bool // scroll the primary caret into view on the next render

	find findState
	mc   matchCache
	wc   rowLayoutCache
	ri   *rowIndex // soft wrap: visual rows per line, for the vertical scrollbar

	dragActive    bool
	dragAnchor    int
	scrollDrag    bool
	hScrollDrag   bool
	lastClickTime time.Time
	lastClickX    int
	lastClickY    int
	clickCount    int

	// Geometry of the last render (used by mouse/keyboard handlers).
	visibleRows   []visualRow
	gutterW       int
	textStartX    int
	textW         int
	tabSize       int
	softWrap      bool
	hasScrollbar  bool
	barX          int
	viewH         int
	hasHScrollbar bool
	hBarY         int
	maxScrollX    int
	maxScrollY    int
}

// matches returns the (memoized) matches of the open Find bar against doc's current revision.
func (vs *editorViewState) matches(doc *Document) ([]Match, error) {
	f := &vs.find
	if f.mode == findClosed || f.query == "" {
		return nil, nil
	}
	q := f.searchQuery()
	mc := &vs.mc
	if mc.valid && mc.pt == doc.pt && mc.version == doc.Version() && mc.length == doc.Len() && mc.q == q {
		return mc.matches, mc.err
	}
	ms, err := FindAll(doc, q)
	*mc = matchCache{valid: true, pt: doc.pt, version: doc.Version(), length: doc.Len(), q: q, matches: ms, err: err}
	return ms, err
}

// matchesByLine indexes the cached matches by every line they cover (multi-line matches included).
func (vs *editorViewState) matchesByLine(doc *Document) map[int][]int {
	mc := &vs.mc
	if mc.byLine != nil || len(mc.matches) == 0 {
		return mc.byLine
	}
	mc.byLine = make(map[int][]int, len(mc.matches))
	for mi, m := range mc.matches {
		endLine := m.Line
		if m.End-m.Start > 1 {
			endLine, _ = doc.pt.PositionAt(m.End - 1)
		}
		for ln := m.Line; ln <= endLine; ln++ {
			mc.byLine[ln] = append(mc.byLine[ln], mi)
		}
	}
	return mc.byLine
}

const maxRowLayoutCacheEntries = 512

// rowLayoutCache memoizes soft-wrap layouts per (document revision, width, tabSize)
// so scrolling, caret motion, and re-renders reuse wrapped lines instead of re-wrapping
// unmodified lines on every scroll tick or render.
type rowLayoutCache struct {
	doc     *Document
	pt      *PieceTable
	version uint64
	length  int
	rl      *rowLayout
}

func (vs *editorViewState) rowLayout(doc *Document, textW, tabSize int) *rowLayout {
	w := max(1, textW)
	wc := &vs.wc
	if wc.rl != nil && wc.doc == doc && wc.pt == doc.pt &&
		wc.version == doc.Version() && wc.length == doc.Len() &&
		wc.rl.textW == w && wc.rl.tabSize == tabSize {
		return wc.rl
	}
	rl := newRowLayout(doc, w, tabSize)
	*wc = rowLayoutCache{doc: doc, pt: doc.pt, version: doc.Version(), length: doc.Len(), rl: rl}
	return rl
}

// rowLayout lazily soft-wraps document lines at a fixed width, caching up to maxRowLayoutCacheEntries lines.
type rowLayout struct {
	doc     *Document
	textW   int
	tabSize int
	cache   map[int]rowEntry
}

type rowEntry struct {
	text string
	segs []WrapSegment
}

func newRowLayout(doc *Document, textW, tabSize int) *rowLayout {
	return &rowLayout{doc: doc, textW: max(1, textW), tabSize: tabSize, cache: make(map[int]rowEntry)}
}

// rows returns line's visual rows. A line whose final row fills the width exactly gets one extra
// empty row, so a caret at its end has a cell to be drawn in.
func (rl *rowLayout) rows(line int) rowEntry {
	if e, ok := rl.cache[line]; ok {
		return e
	}
	text := rl.doc.Line(line)
	e := rowEntry{text: text, segs: wrapRows(line, text, rl.textW, rl.tabSize)}
	if len(rl.cache) >= maxRowLayoutCacheEntries {
		clear(rl.cache)
	}
	rl.cache[line] = e
	return e
}

// wrapRows soft-wraps one line into its visual rows. A line whose final row fills the width
// exactly gets one extra empty row, so a caret at its end has a cell to be drawn in.
func wrapRows(line int, text string, textW, tabSize int) []WrapSegment {
	segs := WrapLine(line, text, textW, tabSize)
	if last := segs[len(segs)-1]; text != "" && last.VisualWidth >= textW {
		segs = append(segs, WrapSegment{
			Line: line, SegIdx: len(segs),
			StartRune: last.EndRune, EndRune: last.EndRune,
			StartByte: len(text), EndByte: len(text),
		})
	}
	return segs
}

// rowIndex knows how many visual rows every logical line of a soft-wrapped document takes at
// one text width, and with that the height of the whole document in rows and the row any line
// starts at: what a vertical scrollbar needs (logical lines say nothing about either - three
// long paragraphs can be a hundred rows).
//
// Wrapping every line is work proportional to the document, so it is done once per width and
// then kept up with the edits: the piece table journals which lines each edit replaced, and
// only those are wrapped again.
type rowIndex struct {
	pt      *PieceTable
	seq     uint64 // pt.spliceSeq the index is up to date with
	textW   int
	tabSize int
	rows    []uint32 // visual rows of each logical line (never 0 once synced)
	blocks  []int    // rows of each run of rowIndexBlock lines
	total   int
}

const rowIndexBlock = 1024

// rowIndex returns the row index of doc at textW, brought up to date.
func (vs *editorViewState) rowIndex(doc *Document, textW, tabSize int) *rowIndex {
	w := max(1, textW)
	ri := vs.ri
	if ri == nil || ri.pt != doc.pt || ri.textW != w || ri.tabSize != tabSize {
		ri = &rowIndex{pt: doc.pt, textW: w, tabSize: tabSize}
		vs.ri = ri
		ri.rebuild()
		return ri
	}
	ri.sync()
	return ri
}

func (ri *rowIndex) lineRows(line int) uint32 {
	// A line this short cannot reach the width whatever it holds (a byte is at most a tab
	// wide): it is one row, and its text need not be fetched to know.
	ls, le := ri.pt.LineBounds(line)
	tab := ri.tabSize
	if tab <= 0 {
		tab = 4 // WrapLine's default
	}
	if (le-ls)*max(tab, 2) < ri.textW {
		return 1
	}
	return uint32(len(wrapRows(line, ri.pt.Line(line), ri.textW, ri.tabSize)))
}

func (ri *rowIndex) rebuild() {
	n := ri.pt.LineCount()
	ri.rows = slices.Grow(ri.rows[:0], n)[:n]
	for i := range ri.rows {
		ri.rows[i] = ri.lineRows(i)
	}
	ri.seq = ri.pt.spliceSeq
	ri.sum()
}

// sync applies the edits made since the index was last brought up to date.
func (ri *rowIndex) sync() {
	if ri.seq == ri.pt.spliceSeq {
		return
	}
	splices, ok := ri.pt.splicesSince(ri.seq)
	if !ok {
		ri.rebuild()
		return
	}
	for _, sp := range splices {
		if sp.line < 0 || sp.removed < 0 || sp.line+sp.removed > len(ri.rows) {
			ri.rebuild()
			return
		}
		// The replaced lines become unknown (0) entries; they are wrapped once all splices
		// are in, when their final text is what the document holds.
		ri.rows = slices.Replace(ri.rows, sp.line, sp.line+sp.removed, make([]uint32, sp.inserted)...)
	}
	if len(ri.rows) != ri.pt.LineCount() {
		ri.rebuild()
		return
	}
	for i, r := range ri.rows {
		if r == 0 {
			ri.rows[i] = ri.lineRows(i)
		}
	}
	ri.seq = ri.pt.spliceSeq
	ri.sum()
}

func (ri *rowIndex) sum() {
	nb := (len(ri.rows) + rowIndexBlock - 1) / rowIndexBlock
	ri.blocks = slices.Grow(ri.blocks[:0], nb)[:nb]
	ri.total = 0
	for b := range ri.blocks {
		s := 0
		for _, r := range ri.rows[b*rowIndexBlock : min(len(ri.rows), (b+1)*rowIndexBlock)] {
			s += int(r)
		}
		ri.blocks[b] = s
		ri.total += s
	}
}

// rowsBefore returns the number of visual rows above logical line.
func (ri *rowIndex) rowsBefore(line int) int {
	line = clampInt(line, 0, len(ri.rows))
	n := 0
	b := line / rowIndexBlock
	for i := 0; i < b; i++ {
		n += ri.blocks[i]
	}
	for _, r := range ri.rows[b*rowIndexBlock : line] {
		n += int(r)
	}
	return n
}

// locate returns the logical line and the row within it of visual row (clamped to the document).
func (ri *rowIndex) locate(row int) (line, seg int) {
	if len(ri.rows) == 0 {
		return 0, 0
	}
	row = clampInt(row, 0, max(0, ri.total-1))
	b := 0
	for b < len(ri.blocks)-1 && row >= ri.blocks[b] {
		row -= ri.blocks[b]
		b++
	}
	line = b * rowIndexBlock
	for line < len(ri.rows)-1 && row >= int(ri.rows[line]) {
		row -= int(ri.rows[line])
		line++
	}
	return line, min(row, int(ri.rows[line])-1)
}

// rowOfByte returns the row that displays a caret at byteCol: a caret on a wrap boundary is drawn at
// the start of the following row.
func rowOfByte(segs []WrapSegment, byteCol int) int {
	for i, s := range segs {
		if byteCol < s.EndByte {
			return i
		}
	}
	return len(segs) - 1
}

// step moves (line,row) by delta visual rows. ok is false when the document edge was reached first.
func (rl *rowLayout) step(line, row, delta int) (int, int, bool) {
	lineCount := rl.doc.LineCount()
	for ; delta > 0; delta-- {
		if row+1 < len(rl.rows(line).segs) {
			row++
		} else if line+1 < lineCount {
			line, row = line+1, 0
		} else {
			return line, row, false
		}
	}
	for ; delta < 0; delta++ {
		if row > 0 {
			row--
		} else if line > 0 {
			line--
			row = len(rl.rows(line).segs) - 1
		} else {
			return line, row, false
		}
	}
	return line, row, true
}

// maxTop returns the top (line,row) that puts the document's last visual row at the bottom of a
// viewH-row viewport.
func (rl *rowLayout) maxTop(viewH int) (int, int) {
	last := rl.doc.LineCount() - 1
	l, r, _ := rl.step(last, len(rl.rows(last).segs)-1, -(viewH - 1))
	return l, r
}

func posBefore(l1, r1, l2, r2 int) bool { return l1 < l2 || (l1 == l2 && r1 < r2) }

// moveRows moves every caret delta visual rows of the soft-wrap layout rl, keeping each caret's sticky
// visual column within its row (Up/Down/PageUp/PageDown with SoftWrap).
func (d *Document) moveRows(delta int, extend bool, rl *rowLayout) {
	if len(d.preferredCols) != len(d.Cursors) {
		d.resetPreferredCols()
	}
	d.groupBroken = true
	for i := range d.Cursors {
		cur := d.Cursors[i]
		line, byteCol := d.pt.PositionAt(cur.Active)
		e := rl.rows(line)
		r := rowOfByte(e.segs, byteCol)
		pref := d.preferredCols[i]
		if pref < 0 {
			seg := e.segs[r]
			pref = visualColAtByte(e.text[seg.StartByte:seg.EndByte], byteCol-seg.StartByte, rl.tabSize)
			d.preferredCols[i] = pref
		}
		var next int
		if tl, tr, ok := rl.step(line, r, delta); !ok {
			next = 0
			if delta > 0 {
				next = d.pt.Len()
			}
		} else {
			te := rl.rows(tl)
			ts := te.segs[tr]
			segText := te.text[ts.StartByte:ts.EndByte]
			b := byteAtVisualCol(segText, pref, rl.tabSize)
			if tr < len(te.segs)-1 && b >= len(segText) && segText != "" {
				b = lastClusterStart(segText) // stay on this row instead of wrapping to the next
			}
			next = d.pt.LineOffset(tl) + ts.StartByte + b
		}
		if extend {
			d.Cursors[i].Active = next
		} else {
			d.Cursors[i] = Selection{Anchor: next, Active: next}
		}
	}
	d.normalizeCursors()
}

// CodeEditor renders a high-performance, Piece-Table-backed IDE code/text editor supporting
// multi-cursor, selections, grouped undo/redo, soft-wrap, inline regex Find & Replace,
// gutter slots (line numbers, signs, git diff bars), pluggable syntax highlighting, and
// native curly colored diagnostic underlines (SGR 4:3 + 58:2).
func CodeEditor(props Props) matrix.Node {
	return matrix.FC(codeEditorComponent, props)
}

// editorDims is the viewport geometry derived from the container size and the current scroll.
type editorDims struct {
	viewH         int
	textW         int
	hasScrollbar  bool
	hasHScrollbar bool
	maxLineW      int
	maxScrollY    int
}

func codeEditorComponent(c *matrix.Ctx, p Props) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})
	clip := matrix.UseClipboard(c)
	onMeasure, rect := matrix.UseMeasure(c)
	// Double/triple-click timing and typing coalescing follow the runtime Clock (a FakeClock in
	// headless tests).
	clockNow := time.Now
	if svc := c.Services(); svc != nil {
		if clk := svc.Clock(); clk != nil {
			clockNow = clk.Now
		}
	}

	// Maintain internal Document when caller uses controlled Value mode.
	docRef := matrix.UseRef[*Document](c, nil)
	vs := matrix.UseRef(c, &editorViewState{lastSyncedValue: p.Value, find: findState{active: -1}})
	st := vs.Current

	doc := p.Document
	if doc == nil {
		if docRef.Current == nil {
			docRef.Current = NewDocument(p.Value)
			st.lastSyncedValue = p.Value
		} else if p.Value != st.lastSyncedValue {
			docRef.Current.SetText(p.Value)
			st.lastSyncedValue = p.Value
		}
		doc = docRef.Current
	}
	doc.ReadOnly = p.ReadOnly
	doc.nowFn = clockNow
	if !cursorsNormalized(doc.Cursors) {
		doc.normalizeCursors() // Cursors was assigned directly; painting relies on sorted cursors
	}
	if p.TabSize > 0 {
		doc.TabSize = p.TabSize
	} else if doc.TabSize <= 0 {
		doc.TabSize = 4
	}
	tabSize := doc.TabSize

	// Every handler mutates the Document / view ref and then requests a render with a fresh tick.
	_, setTick := matrix.UseStateFunc(c, uint64(0))
	refresh := func() { setTick(func(n uint64) uint64 { return n + 1 }) }

	// Swapping Documents (e.g. switching files without a .WithKey) starts at the top-left.
	if st.lastDoc != doc {
		if st.lastDoc != nil {
			st.scrollY, st.scrollSeg, st.scrollX = 0, 0, 0
			st.reveal = false
			st.find.active = -1
			st.dragActive, st.scrollDrag, st.hScrollDrag = false, false, false
		}
		st.lastDoc = doc
	}

	bump := func(emitChange bool) {
		refresh()
		if emitChange && p.OnChange != nil {
			txt := doc.Text()
			st.lastSyncedValue = txt
			p.OnChange(txt)
		}
		if p.OnCursor != nil {
			ln, col := doc.PrimaryLineCol()
			p.OnCursor(ln, col)
		}
	}
	revealCaret := func() { st.reveal = true }

	matches, searchErr := st.matches(doc)
	if st.find.active >= len(matches) {
		st.find.active = len(matches) - 1
	}
	fs := st.find

	// Index diagnostics by line for O(1) rendering lookup (skip allocation when empty).
	var diagsByLine map[int][]Diagnostic
	if len(p.Diagnostics) > 0 {
		diagsByLine = make(map[int][]Diagnostic, len(p.Diagnostics))
		for _, d := range p.Diagnostics {
			diagsByLine[d.Line] = append(diagsByLine[d.Line], d)
		}
	}

	primLine, primCol := doc.PrimaryLineCol()
	var activeDiag *Diagnostic
	if lineDiags := diagsByLine[primLine]; len(lineDiags) > 0 {
		for i := range lineDiags {
			d := &lineDiags[i]
			endCol := d.EndCol
			if endCol <= d.StartCol {
				endCol = 1 << 30
			}
			if primCol >= d.StartCol && primCol <= endCol {
				activeDiag = d
				break
			}
		}
		if activeDiag == nil {
			activeDiag = &lineDiags[0]
		}
	}

	// Resolve final outer container style first so BorderInsets/Padding match actual rendered Canvas bounds.
	outer := p.Style
	if !outer.BG.IsSet() {
		outer.BG = th.Surface
	}
	if outer.Border == style.BorderNone {
		outer.Border = th.BorderPreset
	}
	if focus.Focused {
		outer.BorderColor = th.BorderFocused
	} else if !outer.BorderColor.IsSet() {
		outer.BorderColor = th.Border
	}
	outer.FlexDirection = style.Column
	outer.Overflow = style.OverflowHidden

	// Calculate viewport dimensions inside border/padding and optional Find/Diagnostic bars.
	insetH := outer.BorderInsets().Vertical() + outer.Padding.Vertical()
	insetW := outer.BorderInsets().Horizontal() + outer.Padding.Horizontal()
	findBarH := 0
	if fs.mode == findOnly {
		findBarH = 1
	} else if fs.mode == findReplace {
		findBarH = 2
	}
	diagBarH := 0
	if activeDiag != nil {
		diagBarH = 1
	}

	innerW := max(8, rect.W-insetW)
	canvasH := max(1, rect.H-insetH-findBarH-diagBarH)
	lineCount := doc.LineCount()

	// Compute gutter widths (sign column + line numbers + git diff bar).
	hasSigns := len(p.Diagnostics) > 0
	hasDiff := false
	for _, gm := range p.GutterMarks {
		if gm.Sign != 0 {
			hasSigns = true
		}
		if gm.Diff != DiffNone {
			hasDiff = true
		}
	}
	signW := 0
	if hasSigns {
		signW = 2
	}
	numW := 0
	if p.LineNumbers {
		numW = len(strconv.Itoa(lineCount)) + 1
	}
	diffW := 0
	if hasDiff {
		diffW = 1
	}
	gutterW := signW + numW + diffW
	if gutterW > 0 {
		gutterW++ // 1-cell breathing room before code text
	}

	// Viewport geometry for a given top line, in O(visible lines): the horizontal scrollbar depends
	// on the widest visible line, which steals a row and can in turn require the vertical scrollbar.
	// Per-render cache of visible line texts and widths (the reveal loop may re-measure).
	type lineInfo struct {
		text  string
		width int
	}
	lineCache := make(map[int]lineInfo, canvasH)
	lineAt := func(ln int) lineInfo {
		li, ok := lineCache[ln]
		if !ok {
			li.text = doc.Line(ln)
			li.width = visualWidth(li.text, tabSize)
			lineCache[ln] = li
		}
		return li
	}
	dimsFor := func(scrollY, scrollX int) editorDims {
		var d editorDims
		if !p.SoftWrap {
			endLn := min(lineCount, scrollY+canvasH)
			for ln := scrollY; ln < endLn; ln++ {
				d.maxLineW = max(d.maxLineW, lineAt(ln).width)
			}
		}
		textWFor := func(viewH int) (int, bool) {
			sb := lineCount > viewH
			w := innerW - gutterW
			if !sb && p.SoftWrap {
				// No more lines than rows - but with soft wrap what has to fit is the rows
				// the lines wrap into. There are at most viewH lines to wrap to find out, and
				// the count stops as soon as it is over. (They are wrapped at the width
				// without the scrollbar: needing it there, they need it all the more at the
				// narrower width with it.)
				rows := 0
				for ln := 0; ln < lineCount && rows <= viewH; ln++ {
					rows += len(wrapRows(ln, lineAt(ln).text, max(4, w), tabSize))
				}
				sb = rows > viewH
			}
			if sb {
				w--
			}
			return max(4, w), sb
		}
		d.viewH = canvasH
		d.textW, d.hasScrollbar = textWFor(d.viewH)
		if !p.SoftWrap && canvasH > 1 && (d.maxLineW > d.textW || scrollX > 0) {
			d.hasHScrollbar = true
			d.viewH = canvasH - 1
			d.textW, d.hasScrollbar = textWFor(d.viewH)
		}
		d.maxScrollY = max(0, lineCount-d.viewH)
		return d
	}

	var dims editorDims
	var rl *rowLayout
	if !p.SoftWrap {
		st.scrollSeg = 0
		st.scrollY = clampInt(st.scrollY, 0, max(0, lineCount-1))
		st.scrollX = max(0, st.scrollX)
		dims = dimsFor(st.scrollY, st.scrollX)
		for range 3 {
			sy := clampInt(st.scrollY, 0, dims.maxScrollY)
			if st.reveal && !rect.Empty() {
				if primLine < sy {
					sy = primLine
				} else if primLine >= sy+dims.viewH {
					sy = min(dims.maxScrollY, primLine-dims.viewH+1)
				}
			}
			if sy == st.scrollY {
				break
			}
			st.scrollY = sy
			dims = dimsFor(st.scrollY, st.scrollX)
		}
		if st.reveal && !rect.Empty() {
			vCol := VisualColOfRune(lineAt(primLine).text, primCol, tabSize)
			// Scrolling sideways can add the horizontal scrollbar (taking a row), which can add the
			// vertical one (taking a column): repeat until the caret fits the final geometry.
			for range 3 {
				sx, sy := st.scrollX, st.scrollY
				if vCol < st.scrollX {
					st.scrollX = vCol
				} else if vCol >= st.scrollX+dims.textW {
					st.scrollX = vCol - dims.textW + 1
				}
				dims = dimsFor(st.scrollY, st.scrollX)
				if primLine >= st.scrollY+dims.viewH { // the horizontal scrollbar just took a row
					st.scrollY = min(dims.maxScrollY, primLine-dims.viewH+1)
					dims = dimsFor(st.scrollY, st.scrollX)
				}
				if st.scrollX == sx && st.scrollY == sy {
					break
				}
			}
			st.reveal = false
		}
	} else {
		st.scrollX = 0
		dims = dimsFor(0, 0)
		rl = st.rowLayout(doc, dims.textW, tabSize)
		st.scrollY = clampInt(st.scrollY, 0, lineCount-1)
		st.scrollSeg = clampInt(st.scrollSeg, 0, len(rl.rows(st.scrollY).segs)-1)
		if st.scrollY >= lineCount-dims.viewH { // only the tail of the document can over-scroll
			if ml, mr := rl.maxTop(dims.viewH); posBefore(ml, mr, st.scrollY, st.scrollSeg) {
				st.scrollY, st.scrollSeg = ml, mr
			}
		}
		if st.reveal && !rect.Empty() {
			pl, pb := doc.pt.PositionAt(doc.PrimaryCursor().Active)
			pr := rowOfByte(rl.rows(pl).segs, pb)
			if posBefore(pl, pr, st.scrollY, st.scrollSeg) {
				st.scrollY, st.scrollSeg = pl, pr
			} else {
				// Rows between the top and the caret, stopping early once past the viewport.
				n, l, r := 0, st.scrollY, st.scrollSeg
				for n < dims.viewH && posBefore(l, r, pl, pr) {
					l, r, _ = rl.step(l, r, 1)
					n++
				}
				if n >= dims.viewH {
					st.scrollY, st.scrollSeg, _ = rl.step(pl, pr, -(dims.viewH - 1))
				}
			}
			st.reveal = false
		}
	}
	viewH, textW := dims.viewH, dims.textW
	hasScrollbar, hasHScrollbar := dims.hasScrollbar, dims.hasHScrollbar
	maxLineW, maxScrollY := dims.maxLineW, dims.maxScrollY
	scrollY, scrollX := st.scrollY, st.scrollX

	// What the vertical scrollbar shows: the extent of the document, the position of the
	// viewport's top in it and the last position the top can take - in logical lines, or with
	// soft wrap in the visual rows the lines wrap into (three long paragraphs are three lines
	// and can be a hundred rows).
	barTotal, barTop, barMaxTop := lineCount, scrollY, maxScrollY
	if p.SoftWrap && hasScrollbar {
		ri := st.rowIndex(doc, textW, tabSize)
		barTotal = ri.total
		barTop = ri.rowsBefore(scrollY) + st.scrollSeg
		barMaxTop = max(0, ri.total-viewH)
	}

	maxScrollX := 0
	if !p.SoftWrap {
		if maxLineW > textW {
			maxScrollX = maxLineW - textW + 1
		}
		if scrollX > maxScrollX {
			maxScrollX = scrollX
		}
	}

	// Build lazily wrapped visible rows for O(viewH) rendering and click hit-testing.
	visRows := make([]visualRow, 0, viewH)
	if p.SoftWrap {
		for ln, seg := scrollY, st.scrollSeg; ln < lineCount && len(visRows) < viewH; ln, seg = ln+1, 0 {
			e := rl.rows(ln)
			for ; seg < len(e.segs) && len(visRows) < viewH; seg++ {
				s := e.segs[seg]
				visRows = append(visRows, visualRow{
					line: ln, segIdx: s.SegIdx,
					startRune: s.StartRune, endRune: s.EndRune,
					startByte: s.StartByte, endByte: s.EndByte,
					lastRow: seg == len(e.segs)-1,
					text:    e.text,
				})
			}
		}
	} else {
		for ln := scrollY; ln < lineCount && len(visRows) < viewH; ln++ {
			txt := lineAt(ln).text
			visRows = append(visRows, visualRow{
				line: ln, endRune: -1, endByte: len(txt), lastRow: true, text: txt,
			})
		}
	}

	st.visibleRows = visRows
	st.gutterW = gutterW
	st.textStartX = gutterW
	st.textW = textW
	st.tabSize = tabSize
	st.softWrap = p.SoftWrap
	st.hasScrollbar = hasScrollbar
	st.barX = innerW - 1
	st.viewH = viewH
	st.hasHScrollbar = hasHScrollbar
	st.hBarY = viewH
	st.maxScrollX = maxScrollX
	st.maxScrollY = maxScrollY

	// Helper converting Canvas local (x, y) -> document byte offset (always a grapheme boundary).
	offsetFromCanvasXY := func(localX, localY int) (int, int) {
		rows := st.visibleRows
		if len(rows) == 0 {
			return 0, 0
		}
		vr := rows[clampInt(localY, 0, len(rows)-1)]
		relX := max(0, localX-st.textStartX)
		ls := doc.pt.LineOffset(vr.line)
		if st.softWrap {
			segText := vr.text[vr.startByte:vr.endByte]
			b := byteAtVisualCol(segText, relX, st.tabSize)
			if !vr.lastRow && b >= len(segText) && segText != "" {
				b = lastClusterStart(segText) // stay on the clicked row
			}
			return ls + vr.startByte + b, vr.line
		}
		return ls + byteAtVisualCol(vr.text, st.scrollX+relX, st.tabSize), vr.line
	}

	scrollRowsBy := func(delta int) {
		if !st.softWrap {
			st.scrollY = clampInt(st.scrollY+delta, 0, st.maxScrollY)
			return
		}
		lay := st.rowLayout(doc, st.textW, st.tabSize)
		l, r, _ := lay.step(st.scrollY, st.scrollSeg, delta)
		// Only a top within the last viewH lines can over-scroll (every line is at least one row), so
		// the tail of the document is wrapped only when the viewport is actually near it.
		if delta > 0 && l >= doc.LineCount()-st.viewH {
			if ml, mr := lay.maxTop(st.viewH); posBefore(ml, mr, l, r) {
				l, r = ml, mr
				if posBefore(l, r, st.scrollY, st.scrollSeg) {
					l, r = st.scrollY, st.scrollSeg
				}
			}
		}
		st.scrollY, st.scrollSeg = l, r
	}

	// scrollToBar maps a vertical scrollbar row onto the scroll range. With soft wrap the last lines
	// may span several rows, so the bottom of the track is the top that shows the document's last row.
	scrollToBar := func(localY int) {
		if st.viewH <= 1 {
			return
		}
		if st.softWrap {
			// The track stands for the document's visual rows; its last row for the top that
			// shows the document's last row at the bottom of the viewport.
			ri := st.rowIndex(doc, st.textW, st.tabSize)
			maxTop := max(0, ri.total-st.viewH)
			st.scrollY, st.scrollSeg = ri.locate(clampInt((localY*maxTop)/(st.viewH-1), 0, maxTop))
			refresh()
			return
		}
		st.scrollY = clampInt((localY*st.maxScrollY)/(st.viewH-1), 0, st.maxScrollY)
		st.scrollSeg = 0
		refresh()
	}

	jumpToMatch := func(next bool) {
		ms, _ := st.matches(doc)
		if len(ms) == 0 {
			return
		}
		cur := doc.PrimaryCursor()
		var m Match
		var idx int
		var ok bool
		if next {
			from := cur.End()
			if cur.Empty() {
				from = cur.Active
			}
			m, idx, ok = FindNext(ms, from)
		} else {
			m, idx, ok = FindPrev(ms, cur.Start())
		}
		if !ok {
			return
		}
		doc.SetSelection(m.Start, m.End)
		st.find.active = idx
		revealCaret()
		bump(false)
	}

	// pasteIntoFind appends pasted text (flattened to one line) to the active Find or Replace field.
	pasteIntoFind := func(text string) {
		f := &st.find
		clean := strings.ReplaceAll(normalizeLineEndings(text), "\n", "")
		if f.mode == findReplace && f.focusReplace {
			f.repl += clean
		} else {
			f.query += clean
			f.active = -1
		}
		refresh()
	}

	// Keyboard handler for Find/Replace bar when open. The bar owns text entry while it is open (the
	// document caret is hidden): typing, Space, Backspace, Delete, cut and paste edit the active field
	// and never the document; navigation, selection, copy and undo/redo still act on the document.
	handleFindKey := func(ev *matrix.SyntheticKeyEvent) bool {
		f := &st.find
		if f.mode == findClosed {
			return false
		}
		if ev.Key == term.KeyEscape {
			ev.StopPropagation()
			f.mode = findClosed
			f.active = -1
			refresh()
			return true
		}
		toggle := func(b *bool) bool {
			ev.StopPropagation()
			*b = !*b
			f.active = -1
			refresh()
			return true
		}
		switch {
		case ev.Matches("alt+r"):
			return toggle(&f.regex)
		case ev.Matches("alt+c"):
			return toggle(&f.caseSensitive)
		case ev.Matches("alt+w"):
			return toggle(&f.wholeWord)
		case ev.Key == term.KeyTab && f.mode == findReplace:
			ev.StopPropagation()
			f.focusReplace = !f.focusReplace // the matches are unchanged: keep the current one
			refresh()
			return true
		case ev.Matches("ctrl+f"):
			ev.StopPropagation()
			f.mode, f.focusReplace = findOnly, false
			refresh()
			return true
		case ev.Matches("ctrl+h"):
			ev.StopPropagation()
			f.mode, f.focusReplace = findReplace, true
			refresh()
			return true
		case ev.Matches("ctrl+v"):
			ev.StopPropagation()
			if txt, ok := clip.Read(); ok && txt != "" {
				pasteIntoFind(txt)
			}
			return true
		case ev.Key == term.KeyDelete, ev.Matches("ctrl+x"):
			ev.StopPropagation() // the field has no text after its caret and no selection to remove
			return true
		}
		if ev.Key == term.KeyEnter {
			ev.StopPropagation()
			if f.mode == findReplace && f.focusReplace {
				if p.ReadOnly {
					return true
				}
				q := f.searchQuery()
				if ev.Mod.Has(term.ModCtrl) || ev.Mod.Has(term.ModAlt) {
					if cnt, err := ReplaceAll(doc, q, f.repl); err == nil && cnt > 0 {
						f.active = -1
						revealCaret()
						bump(true)
					}
				} else if ms, _ := st.matches(doc); len(ms) > 0 {
					idx := f.active
					if idx < 0 || idx >= len(ms) {
						_, idx, _ = FindNext(ms, doc.PrimaryCursor().Start())
					}
					if idx >= 0 && idx < len(ms) && ReplaceMatch(doc, q, ms[idx], f.repl) == nil {
						// The next Enter replaces the first match after this replacement: make it current.
						f.active = -1
						if next, _ := st.matches(doc); len(next) > 0 {
							_, f.active, _ = FindNext(next, doc.PrimaryCursor().Active)
						}
						revealCaret()
						bump(true)
					}
				}
			} else {
				jumpToMatch(!ev.Mod.Has(term.ModShift))
			}
			return true
		}
		// Route printable edits to the active Find or Replace text field.
		field := &f.query
		if f.mode == findReplace && f.focusReplace {
			field = &f.repl
		}
		edited := func() {
			if field == &f.query {
				f.active = -1 // a new query means new matches; the replacement text changes none
			}
			refresh()
		}
		switch ev.Key {
		case term.KeyBackspace:
			ev.StopPropagation()
			if *field != "" {
				*field = (*field)[:lastClusterStart(*field)]
				edited()
			}
			return true
		case term.KeySpace:
			if ev.Mod == term.ModNone {
				ev.StopPropagation()
				*field += " "
				edited()
				return true
			}
		case term.KeyRune:
			if !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt) {
				ev.StopPropagation()
				*field += string(ev.Rune)
				edited()
				return true
			}
		}
		return false
	}

	softRows := func() *rowLayout { return st.rowLayout(doc, st.textW, st.tabSize) }

	handleKey := func(ev *matrix.SyntheticKeyEvent) {
		if handleFindKey(ev) {
			return
		}
		f := &st.find
		switch {
		case ev.Matches("ctrl+f"), ev.Matches("ctrl+h"):
			ev.StopPropagation()
			if sel := doc.SelectedText(); sel != "" && !strings.ContainsRune(sel, '\n') {
				f.query = sel
			}
			f.mode, f.focusReplace, f.active = findOnly, false, -1
			if ev.Matches("ctrl+h") {
				f.mode = findReplace
			}
			refresh()
			return
		case ev.Matches("ctrl+a"):
			ev.StopPropagation()
			doc.SelectAll()
			bump(false)
			return
		case ev.Matches("ctrl+d"):
			ev.StopPropagation()
			if doc.SelectNextOccurrence() {
				revealCaret()
				bump(false)
			}
			return
		case ev.Matches("ctrl+c"):
			if sel := doc.SelectedText(); sel != "" {
				ev.StopPropagation()
				clip.Copy(sel)
			}
			return
		case ev.Matches("ctrl+x"):
			if !p.ReadOnly {
				if cut := doc.Cut(); cut != "" {
					ev.StopPropagation()
					clip.Copy(cut)
					revealCaret()
					bump(true)
				}
			}
			return
		case ev.Matches("ctrl+v"):
			if !p.ReadOnly {
				if txt, ok := clip.Read(); ok && txt != "" {
					ev.StopPropagation()
					doc.Paste(txt)
					revealCaret()
					bump(true)
				}
			}
			return
		case ev.Matches("ctrl+z"):
			if !p.ReadOnly {
				ev.StopPropagation()
				if doc.Undo() {
					revealCaret()
					bump(true)
				}
			}
			return
		case ev.Matches("ctrl+y") || ev.Matches("ctrl+shift+z"):
			if !p.ReadOnly {
				ev.StopPropagation()
				if doc.Redo() {
					revealCaret()
					bump(true)
				}
			}
			return
		case ev.Key == term.KeyEscape:
			if len(doc.Cursors) > 1 || !doc.PrimaryCursor().Empty() {
				ev.StopPropagation()
				doc.CollapseCursors()
				bump(false)
			}
			return
		}

		// Multi-cursor vertical spawn: Ctrl+Alt+Up / Ctrl+Alt+Down.
		if ev.Mod.Has(term.ModCtrl) && ev.Mod.Has(term.ModAlt) {
			if ev.Key == term.KeyUp {
				ev.StopPropagation()
				if doc.AddCursorAbove() {
					revealCaret()
					bump(false)
				}
				return
			}
			if ev.Key == term.KeyDown {
				ev.StopPropagation()
				if doc.AddCursorBelow() {
					revealCaret()
					bump(false)
				}
				return
			}
		}

		extend := ev.Mod.Has(term.ModShift)
		byWord := ev.Mod.Has(term.ModCtrl) || ev.Mod.Has(term.ModAlt)
		pageRows := max(1, st.viewH)

		moveVert := func(rows int, dir MoveDir) {
			if st.softWrap {
				doc.moveRows(rows, extend, softRows())
			} else {
				doc.Move(dir, extend, false, pageRows)
			}
		}

		switch ev.Key {
		case term.KeyLeft:
			ev.StopPropagation()
			doc.Move(MoveLeft, extend, byWord, pageRows)
			revealCaret()
			bump(false)
		case term.KeyRight:
			ev.StopPropagation()
			doc.Move(MoveRight, extend, byWord, pageRows)
			revealCaret()
			bump(false)
		case term.KeyUp:
			ev.StopPropagation()
			moveVert(-1, MoveUp)
			revealCaret()
			bump(false)
		case term.KeyDown:
			ev.StopPropagation()
			moveVert(1, MoveDown)
			revealCaret()
			bump(false)
		case term.KeyHome:
			ev.StopPropagation()
			if ev.Mod.Has(term.ModCtrl) {
				doc.Move(MoveDocStart, extend, false, pageRows)
			} else {
				doc.Move(MoveHome, extend, false, pageRows)
			}
			revealCaret()
			bump(false)
		case term.KeyEnd:
			ev.StopPropagation()
			if ev.Mod.Has(term.ModCtrl) {
				doc.Move(MoveDocEnd, extend, false, pageRows)
			} else {
				doc.Move(MoveEnd, extend, false, pageRows)
			}
			revealCaret()
			bump(false)
		case term.KeyPageUp:
			ev.StopPropagation()
			moveVert(-pageRows, MovePageUp)
			scrollRowsBy(-pageRows)
			revealCaret()
			bump(false)
		case term.KeyPageDown:
			ev.StopPropagation()
			moveVert(pageRows, MovePageDown)
			scrollRowsBy(pageRows)
			revealCaret()
			bump(false)
		case term.KeyTab, term.KeyBackTab:
			// Tab with Ctrl, Alt or Super is not an indent (Ctrl+Tab switches panes or tabs):
			// it is left for the application's key bindings.
			if p.TabIndents && !p.ReadOnly && ev.Mod&^term.ModShift == 0 {
				ev.StopPropagation()
				if ev.Key == term.KeyBackTab || ev.Mod.Has(term.ModShift) {
					doc.Outdent()
				} else {
					doc.Indent()
				}
				revealCaret()
				bump(true)
			}
		case term.KeyEnter:
			if !p.ReadOnly {
				ev.StopPropagation()
				doc.InsertNewline()
				revealCaret()
				bump(true)
			}
		case term.KeyBackspace:
			if !p.ReadOnly {
				ev.StopPropagation()
				doc.Backspace(byWord)
				revealCaret()
				bump(true)
			}
		case term.KeyDelete:
			if !p.ReadOnly {
				ev.StopPropagation()
				doc.DeleteForward(byWord)
				revealCaret()
				bump(true)
			}
		case term.KeySpace:
			if !p.ReadOnly && ev.Mod == term.ModNone {
				ev.StopPropagation()
				doc.Insert(" ")
				revealCaret()
				bump(true)
			}
		case term.KeyRune:
			if !p.ReadOnly && !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt) {
				ev.StopPropagation()
				doc.Insert(string(ev.Rune))
				revealCaret()
				bump(true)
			}
		}
	}

	handlePaste := func(ev term.PasteEvent) {
		if ev.Text == "" {
			return
		}
		if st.find.mode != findClosed {
			pasteIntoFind(ev.Text) // searching is allowed in a read-only document
			return
		}
		if p.ReadOnly {
			return
		}
		doc.Paste(ev.Text)
		revealCaret()
		bump(true)
	}

	// Primary hardware cursor placement inside the outer container's ContentRect.
	var cursorReq matrix.CursorRequest
	if focus.Focused && !p.ReadOnly && fs.mode == findClosed {
		_, primByte := doc.pt.PositionAt(doc.PrimaryCursor().Active)
		for vi, vr := range visRows {
			if vr.line != primLine {
				continue
			}
			if p.SoftWrap {
				if primByte < vr.startByte {
					break // the caret's row is scrolled above the viewport
				}
				if primByte < vr.endByte || vr.lastRow {
					vCol := visualColAtByte(vr.text[vr.startByte:vr.endByte], primByte-vr.startByte, tabSize)
					if vCol < textW {
						cursorReq = matrix.CursorRequest{Active: true, X: gutterW + vCol, Y: findBarH + vi, Shape: term.CursorBar}
					}
					break
				}
			} else {
				vCol := visualColAtByte(vr.text, primByte, tabSize)
				if vCol >= scrollX && vCol < scrollX+textW {
					cursorReq = matrix.CursorRequest{Active: true, X: gutterW + (vCol - scrollX), Y: findBarH + vi, Shape: term.CursorBar}
				}
				break
			}
		}
	}

	activeMatchIdx := fs.active
	var matchesByLine map[int][]int
	if len(matches) > 0 {
		matchesByLine = st.matchesByLine(doc)
	}

	// Canvas draws the gutter, syntax tokens, selections, search highlights, diagnostics, cursors, and scrollbars.
	editorCanvas := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		if r.Empty() {
			return
		}
		codeRows := r.H
		if hasHScrollbar && codeRows > 1 {
			codeRows--
		}
		surfaceBG := th.Surface
		if p.Style.BG.IsSet() {
			surfaceBG = p.Style.BG
		}

		var numBuf [20]byte
		cursors := doc.Cursors
		if dh, ok := p.Highlighter.(DocumentHighlighter); ok && doc != nil {
			dh.PrepareDocument(doc)
		}
		lastHLLine := -1
		var lastHLSpans []TokenSpan
		lastBoundsLine := -1
		lastLineStartOff := 0

		for vi, vr := range visRows {
			if vi >= codeRows {
				break
			}
			y := r.Y + vi
			isPrimLine := focus.Focused && vr.line == primLine
			baseBG := surfaceBG
			if isPrimLine {
				baseBG = th.SurfaceHover
			}
			buf.FillRect(term.Rect{X: r.X, Y: y, W: r.W, H: 1}, baseBG, ' ')

			// 1. Gutter (sign icon + line number + git diff marker) on first segment of each logical line.
			gx := r.X
			if signW > 0 {
				if vr.segIdx == 0 {
					sign := rune(' ')
					signFG := th.TextMuted
					if gm, ok := p.GutterMarks[vr.line]; ok && gm.Sign != 0 {
						sign = gm.Sign
						if gm.SignColor.IsSet() {
							signFG = gm.SignColor
						} else {
							signFG = th.Danger
						}
					} else if lds := diagsByLine[vr.line]; len(lds) > 0 {
						sign = '●'
						signFG = diagnosticColor(lds[0].Severity, th)
					}
					if sign != ' ' {
						buf.SetCell(gx, y, term.Cell{Rune: sign, Width: 1, FG: signFG, BG: baseBG})
					}
				}
				gx += signW
			}
			if numW > 0 {
				if vr.segIdx == 0 {
					numFG := th.TextMuted
					if isPrimLine {
						numFG = th.Accent
					}
					digits := strconv.AppendInt(numBuf[:0], int64(vr.line+1), 10)
					pad := max(0, (numW-1)-len(digits))
					for i, ch := range digits {
						if px := gx + pad + i; px < gx+numW {
							buf.SetCell(px, y, term.Cell{Rune: rune(ch), Width: 1, FG: numFG, BG: baseBG})
						}
					}
				}
				gx += numW
			}
			if diffW > 0 {
				if gm, ok := p.GutterMarks[vr.line]; ok && gm.Diff != DiffNone {
					ch := '▎'
					col := th.Success
					switch gm.Diff {
					case DiffModified:
						col = th.Warning
					case DiffDeleted:
						ch = '▁'
						col = th.Danger
					}
					buf.SetCell(gx, y, term.Cell{Rune: ch, Width: 1, FG: col, BG: baseBG})
				}
				gx += diffW
			}

			// 2. Syntax highlight spans for this logical line (reused across wrapped segments).
			var tokenSpans []TokenSpan
			if p.Highlighter != nil && vr.text != "" {
				if vr.line == lastHLLine {
					tokenSpans = lastHLSpans
				} else {
					tokenSpans = p.Highlighter.HighlightLine(vr.line, vr.text)
					lastHLLine = vr.line
					lastHLSpans = tokenSpans
				}
			}

			var lineStartOff int
			if vr.line == lastBoundsLine {
				lineStartOff = lastLineStartOff
			} else {
				lineStartOff, _ = doc.pt.LineBounds(vr.line)
				lastBoundsLine = vr.line
				lastLineStartOff = lineStartOff
			}

			segText := vr.text[vr.startByte:vr.endByte]
			var lineDiags []Diagnostic
			if diagsByLine != nil {
				lineDiags = diagsByLine[vr.line]
			}
			var lineMatches []int
			if matchesByLine != nil {
				lineMatches = matchesByLine[vr.line]
			}
			rowEndRune := vr.endRune

			// Draw the visible grapheme clusters of the row. Token spans, the line's matches and the
			// cursors are all sorted and non-overlapping, and clusters are visited in ascending byte
			// order, so each layer advances a forward-only index: a row costs O(cells + its spans),
			// independent of how many matches precede it on the line or how many cursors exist.
			rowStart := lineStartOff + vr.startByte
			mIdx := firstMatchAt(matches, lineMatches, rowStart)
			cIdx := firstCursorAt(cursors, rowStart)
			it := newGraphemeIter(segText, tabSize)
			tokIdx := firstTokenAt(tokenSpans, vr.startByte)
			visCol := 0
			for it.next() {
				visCol = it.col
				if !p.SoftWrap && it.col-scrollX >= textW {
					break
				}
				w := it.width
				if !p.SoftWrap && it.col+w <= scrollX {
					visCol = it.nextCol
					continue
				}
				bytePosInLine := vr.startByte + it.start
				runeIdx := vr.startRune + it.runeIdx
				absByte := lineStartOff + bytePosInLine
				fg := th.TextPrimary
				bg := baseBG
				attrs := style.AttrNone
				var ulColor style.Color

				// Layer 1: Syntax token styling (monotonic cursor -> O(N+T)).
				for tokIdx < len(tokenSpans) && tokenSpans[tokIdx].End <= bytePosInLine {
					tokIdx++
				}
				if tokIdx < len(tokenSpans) {
					sp := tokenSpans[tokIdx]
					if bytePosInLine >= sp.Start && bytePosInLine < sp.End {
						if sp.FG.IsSet() {
							fg = sp.FG
						}
						if sp.BG.IsSet() {
							bg = sp.BG
						}
						attrs |= sp.Attrs
					}
				}

				// Layer 2: Search match highlight (monotonic match cursor).
				for mIdx < len(lineMatches) && matches[lineMatches[mIdx]].End <= absByte {
					mIdx++
				}
				if mIdx < len(lineMatches) {
					if mi := lineMatches[mIdx]; matches[mi].Start <= absByte {
						if mi == activeMatchIdx {
							bg = th.Warning
							fg = th.TextInverse
						} else {
							bg = th.WarningSubtle
						}
					}
				}

				// Layer 3: Multi-cursor selections & secondary carets (monotonic cursor index).
				for cIdx < len(cursors) && (cursors[cIdx].End() < absByte ||
					(cursors[cIdx].End() == absByte && !cursors[cIdx].Empty())) {
					cIdx++
				}
				if cIdx < len(cursors) {
					if sel := cursors[cIdx]; !sel.Empty() {
						if sel.Start() <= absByte {
							bg = th.SelectionBG
							fg = th.SelectionFG
						}
					} else if focus.Focused && cIdx > 0 && sel.Active == absByte {
						attrs |= style.AttrReverse
					}
				}

				// Layer 4: Inline diagnostic native curly colored underline (SGR 4:3 + 58:2).
				for _, dg := range lineDiags {
					endC := dg.EndCol
					if endC <= dg.StartCol {
						endC = rowEndRune
						if endC < 0 {
							endC = 1 << 30
						}
					}
					if runeIdx >= dg.StartCol && runeIdx < endC {
						attrs |= style.AttrCurlyUnderline
						ulColor = diagnosticColor(dg.Severity, th)
						break
					}
				}

				// Paint the cluster (tabs expand to spaces; controls become visible placeholders).
				screenCol := it.col
				if !p.SoftWrap {
					screenCol -= scrollX
				}
				cl := it.text()
				if cl == "\t" {
					for k := 0; k < w; k++ {
						if sc := screenCol + k; sc >= 0 && sc < textW {
							buf.SetCell(r.X+gutterW+sc, y, term.Cell{Rune: ' ', Width: 1, FG: fg, BG: bg, Attrs: attrs, UnderlineColor: ulColor})
						}
					}
				} else if screenCol >= 0 && screenCol+w <= textW {
					// The whole cluster has to fit: a double-width glyph starting in the last
					// text column would put its right half on the scrollbar or the border. It
					// is left out, and the column stays blank.
					rn, g := clusterGlyph(cl)
					buf.SetCell(r.X+gutterW+screenCol, y, term.Cell{Rune: rn, Grapheme: g, Width: uint8(w), FG: fg, BG: bg, Attrs: attrs, UnderlineColor: ulColor})
				}
				visCol = it.nextCol
			}

			// Draw secondary carets positioned at end-of-line. Only the last visual row of a line
			// has an end: a caret on a soft-wrap boundary is the first cell of the next row.
			if focus.Focused && len(cursors) > 1 && vr.lastRow {
				eolByte := lineStartOff + vr.endByte
				for ci := firstCursorAt(cursors, eolByte); ci < len(cursors) && cursors[ci].Start() <= eolByte; ci++ {
					if sel := cursors[ci]; ci == 0 || !sel.Empty() || sel.Active != eolByte {
						continue
					}
					screenCol := visCol - scrollX
					if p.SoftWrap {
						screenCol = visCol
					}
					if screenCol >= 0 && screenCol < textW {
						buf.SetCell(r.X+gutterW+screenCol, y, term.Cell{
							Rune:  ' ',
							Width: 1,
							FG:    th.TextInverse,
							BG:    th.Accent,
						})
					}
				}
			}
		}

		thumbColor := th.Border
		if focus.Focused {
			thumbColor = th.Accent
		}

		// 3. Built-in 1-column vertical scrollbar on the right edge.
		if hasScrollbar && r.W > 1 {
			bx := r.X + r.W - 1
			trackH := codeRows
			thumbH := min(trackH, max(1, (trackH*viewH)/max(1, barTotal)))
			thumbY := 0
			if barMaxTop > 0 && trackH > thumbH {
				thumbY = (min(barTop, barMaxTop) * (trackH - thumbH)) / barMaxTop
			}
			for y := 0; y < trackH; y++ {
				ch := '│'
				fg := th.BorderSubtle
				if y >= thumbY && y < thumbY+thumbH {
					ch = '┃'
					fg = thumbColor
				}
				buf.SetCell(bx, r.Y+y, term.Cell{Rune: ch, Width: 1, FG: fg, BG: surfaceBG})
			}
		}

		// 4. Built-in 1-row horizontal scrollbar along the bottom edge when SoftWrap is off.
		if hasHScrollbar && r.H > 1 {
			hy := r.Y + r.H - 1
			buf.FillRect(term.Rect{X: r.X, Y: hy, W: r.W, H: 1}, surfaceBG, ' ')
			tx := r.X + gutterW
			trackW := min(textW, r.W-gutterW)
			if hasScrollbar && tx+trackW >= r.X+r.W {
				trackW = r.X + r.W - 1 - tx
			}
			if trackW > 0 {
				totalW := max(textW+maxScrollX, maxLineW)
				thumbW := min(trackW, max(2, (trackW*textW)/max(1, totalW)))
				thumbX := 0
				if maxScrollX > 0 && trackW > thumbW {
					thumbX = (scrollX * (trackW - thumbW)) / maxScrollX
				}
				for x := 0; x < trackW; x++ {
					ch := '─'
					fg := th.BorderSubtle
					if x >= thumbX && x < thumbX+thumbW {
						ch = '━'
						fg = thumbColor
					}
					buf.SetCell(tx+x, hy, term.Cell{Rune: ch, Width: 1, FG: fg, BG: surfaceBG})
				}
			}
		}
	}, matrix.HostProps{
		Style: style.Style{FlexGrow: 1, Width: style.Pct(100)},
		Handlers: matrix.EventHandlers{
			OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Button != term.MouseLeft {
					// Placing the caret, selecting and dragging the scrollbars are the left
					// button's. Any other press is not the editor's to act on (nor to keep
					// from whatever is around it - a context menu, say).
					return
				}
				ev.StopPropagation()
				focus.Focus()
				if st.hasScrollbar && ev.LocalX >= st.barX && (!st.hasHScrollbar || ev.LocalY < st.hBarY) {
					st.scrollDrag = true
					scrollToBar(ev.LocalY)
					return
				}
				if st.hasHScrollbar && ev.LocalY >= st.hBarY {
					if ev.LocalX >= st.textStartX && ev.LocalX < st.textStartX+st.textW {
						st.hScrollDrag = true
						if st.textW > 1 && st.maxScrollX > 0 {
							rel := clampInt(ev.LocalX-st.textStartX, 0, st.textW-1)
							st.scrollX = clampInt((rel*st.maxScrollX)/(st.textW-1), 0, st.maxScrollX)
							refresh()
						}
					}
					return
				}
				off, ln := offsetFromCanvasXY(ev.LocalX, ev.LocalY)
				now := clockNow()
				if now.Sub(st.lastClickTime) < 400*time.Millisecond &&
					st.lastClickX == ev.LocalX && st.lastClickY == ev.LocalY {
					st.clickCount++
				} else {
					st.clickCount = 1
				}
				st.lastClickTime = now
				st.lastClickX = ev.LocalX
				st.lastClickY = ev.LocalY

				switch st.clickCount {
				case 2:
					doc.SelectWordAt(off)
					st.dragActive = false
				case 3:
					doc.SelectLineAt(ln)
					st.dragActive = false
				default:
					if ev.Mod.Has(term.ModAlt) {
						doc.AddCursor(off)
						st.dragActive = false
					} else if ev.Mod.Has(term.ModShift) {
						doc.SetSelection(doc.PrimaryCursor().Anchor, off)
						st.dragActive = true
						st.dragAnchor = doc.PrimaryCursor().Anchor
					} else {
						doc.SetCursor(off)
						st.dragActive = true
						st.dragAnchor = off
					}
				}
				bump(false)
			},
			OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
				if st.scrollDrag && ev.Action == term.MouseDrag {
					ev.StopPropagation()
					scrollToBar(ev.LocalY)
					return
				}
				if st.hScrollDrag && ev.Action == term.MouseDrag {
					ev.StopPropagation()
					if st.textW > 1 && st.maxScrollX > 0 {
						rel := clampInt(ev.LocalX-st.textStartX, 0, st.textW-1)
						st.scrollX = clampInt((rel*st.maxScrollX)/(st.textW-1), 0, st.maxScrollX)
						refresh()
					}
					return
				}
				if st.dragActive && ev.Action == term.MouseDrag {
					ev.StopPropagation()
					off, _ := offsetFromCanvasXY(ev.LocalX, ev.LocalY)
					doc.SetSelection(st.dragAnchor, off)
					bump(false)
				}
			},
			OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
				st.dragActive = false
				st.scrollDrag = false
				st.hScrollDrag = false
			},
			OnWheel: func(ev *matrix.SyntheticMouseEvent) {
				ev.StopPropagation()
				switch ev.Action {
				case term.MouseWheelUp:
					if !st.softWrap && ev.Mod.Has(term.ModShift) {
						st.scrollX = max(0, st.scrollX-6)
					} else {
						scrollRowsBy(-3)
					}
				case term.MouseWheelDown:
					if !st.softWrap && ev.Mod.Has(term.ModShift) {
						st.scrollX = min(st.maxScrollX, st.scrollX+6)
					} else {
						scrollRowsBy(3)
					}
				case term.MouseWheelLeft:
					if !st.softWrap {
						st.scrollX = max(0, st.scrollX-4)
					}
				case term.MouseWheelRight:
					if !st.softWrap {
						st.scrollX = min(st.maxScrollX, st.scrollX+4)
					}
				}
				refresh()
			},
		},
	})

	// Assemble optional Find/Replace header bar and inline Diagnostic footer.
	children := make([]matrix.Node, 0, 4)
	if fs.mode != findClosed {
		status := ""
		statusFG := th.TextMuted
		if searchErr != nil {
			status = "invalid regex"
			statusFG = th.Danger
		} else if fs.query != "" {
			if len(matches) == 0 {
				status = "0 matches"
				statusFG = th.Warning
			} else {
				cur := max(1, activeMatchIdx+1)
				status = fmt.Sprintf("%d/%d", cur, len(matches))
				statusFG = th.Accent
			}
		}
		flags := ""
		if fs.caseSensitive {
			flags += "[Aa]"
		}
		if fs.regex {
			flags += "[.*]"
		}
		if fs.wholeWord {
			flags += "[W]"
		}
		findPrefix := "Find: "
		if fs.mode == findReplace && !fs.focusReplace {
			findPrefix = "> Find: "
		}
		children = append(children, matrix.Row(
			matrix.HostProps{Style: style.Style{BG: th.SurfaceElevated, Height: style.Cells(1), NoShrink: true, Gap: 1, Padding: style.PadXY(1, 0)}},
			matrix.Text(findPrefix+fs.query, style.Style{FG: th.TextPrimary, FlexGrow: 1, TextWrap: style.WrapTruncate}),
			matrix.Text(flags, style.Style{FG: th.Secondary, NoShrink: true}),
			matrix.Text(status, style.Style{FG: statusFG, NoShrink: true}),
		))
		if fs.mode == findReplace {
			replPrefix := "Repl: "
			if fs.focusReplace {
				replPrefix = "> Repl: "
			}
			children = append(children, matrix.Row(
				matrix.HostProps{Style: style.Style{BG: th.SurfaceElevated, Height: style.Cells(1), NoShrink: true, Gap: 1, Padding: style.PadXY(1, 0)}},
				matrix.Text(replPrefix+fs.repl, style.Style{FG: th.TextPrimary, FlexGrow: 1, TextWrap: style.WrapTruncate}),
				matrix.Text("Enter:replace  Ctrl+Enter:all", style.Style{FG: th.TextMuted, NoShrink: true}),
			))
		}
	}

	children = append(children, editorCanvas)

	if activeDiag != nil {
		dCol := diagnosticColor(activeDiag.Severity, th)
		children = append(children, matrix.Row(
			matrix.HostProps{Style: style.Style{BG: th.SurfaceElevated, Height: style.Cells(1), NoShrink: true, Padding: style.PadXY(1, 0)}},
			matrix.Text("● "+activeDiag.Message, style.Style{FG: dCol, FlexGrow: 1, TextWrap: style.WrapTruncate}),
		))
	}

	return matrix.Box(
		matrix.HostProps{
			Style:     outer,
			FocusID:   focus.ID,
			Focusable: true,
			Cursor:    cursorReq,
			OnLayout:  onMeasure,
			TestID:    p.TestID,
			Handlers: matrix.EventHandlers{
				OnKeyDown: handleKey,
				OnPaste:   handlePaste,
			},
		},
		children...,
	)
}

func diagnosticColor(sev DiagnosticSeverity, th *style.Theme) style.Color {
	switch sev {
	case SeverityError:
		return th.Danger
	case SeverityWarning:
		return th.Warning
	case SeverityInfo:
		return th.Info
	default:
		return th.TextMuted
	}
}

// cursorsNormalized reports whether cs is non-empty, sorted and free of overlaps and duplicate
// carets, as every Document method leaves it.
func cursorsNormalized(cs []Selection) bool {
	if len(cs) == 0 {
		return false
	}
	for i := 1; i < len(cs); i++ {
		prev, cur := cs[i-1], cs[i]
		if cur.Start() < prev.End() || (cur.Start() == prev.End() && (cur.Empty() || prev.Empty())) {
			return false
		}
	}
	return true
}

// firstTokenAt returns the index in spans of the first token ending after byteOff,
// or len(spans) if none does.
func firstTokenAt(spans []TokenSpan, byteOff int) int {
	lo, hi := 0, len(spans)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if spans[mid].End > byteOff {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

// firstMatchAt returns the index in lineMatches of the first match ending after byteOff,
// or len(lineMatches) if none does.
func firstMatchAt(matches []Match, lineMatches []int, byteOff int) int {
	lo, hi := 0, len(lineMatches)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if matches[lineMatches[mid]].End > byteOff {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

// firstCursorAt returns the index in cursors of the first selection/caret whose End >= byteOff,
// or len(cursors) if none does.
func firstCursorAt(cursors []Selection, byteOff int) int {
	lo, hi := 0, len(cursors)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if cursors[mid].End() >= byteOff {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

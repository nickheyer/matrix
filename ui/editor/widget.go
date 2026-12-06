package editor

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/fiber"
	"github.com/nickheyer/matrix/layout"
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
	text      string // full logical line text
}

type editorViewState struct {
	lastDoc         *Document
	lastSyncedValue string
	dragActive      bool
	dragAnchor      int
	scrollDrag      bool
	hScrollDrag     bool
	lastClickTime   time.Time
	lastClickX      int
	lastClickY      int
	clickCount      int
	visibleRows     []visualRow
	gutterW         int
	textStartX      int
	textW           int
	hasScrollbar    bool
	barX            int
	viewH           int
	hasHScrollbar   bool
	hBarY           int
	maxScrollX      int
}

// CodeEditor renders a high-performance, Piece-Table-backed IDE code/text editor supporting
// multi-cursor, selections, grouped undo/redo, soft-wrap, inline regex Find & Replace,
// gutter slots (line numbers, signs, git diff bars), pluggable syntax highlighting, and
// native curly colored diagnostic underlines (SGR 4:3 + 58:2).
func CodeEditor(props Props) *matrix.Element {
	return matrix.FC(codeEditorComponent, props)
}

func codeEditorComponent(c *fiber.Ctx, p Props) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})
	clip := matrix.UseClipboard(c)
	onMeasure, rect := matrix.UseMeasure(c)

	// Maintain internal Document when caller uses controlled Value mode.
	docRef := matrix.UseRef[*Document](c, nil)
	vs := matrix.UseRef(c, &editorViewState{lastSyncedValue: p.Value})

	doc := p.Document
	if doc == nil {
		if docRef.Current == nil {
			docRef.Current = NewDocument(p.Value)
			vs.Current.lastSyncedValue = p.Value
		} else if p.Value != vs.Current.lastSyncedValue {
			docRef.Current.SetText(p.Value)
			vs.Current.lastSyncedValue = p.Value
		}
		doc = docRef.Current
	}
	doc.ReadOnly = p.ReadOnly
	if p.TabSize > 0 {
		doc.TabSize = p.TabSize
	} else if doc.TabSize <= 0 {
		doc.TabSize = 4
	}
	tabSize := doc.TabSize

	// Revision tick triggers synchronous repaint whenever the mutable Document changes.
	_, setRev := matrix.UseState(c, uint64(0))
	scrollY, setScrollY := matrix.UseState(c, 0)
	scrollX, setScrollX := matrix.UseState(c, 0)

	// Inline Find & Replace bar state.
	fMode, setFMode := matrix.UseState(c, findClosed)
	fFocusReplace, setFFocusReplace := matrix.UseState(c, false)
	fQuery, setFQuery := matrix.UseState(c, "")
	fRepl, setFRepl := matrix.UseState(c, "")
	fRegex, setFRegex := matrix.UseState(c, false)
	fCase, setFCase := matrix.UseState(c, false)
	fWhole, setFWhole := matrix.UseState(c, false)
	activeMatchIdx, setActiveMatchIdx := matrix.UseState(c, -1)

	// Automatically reset viewport scroll & drag state whenever the caller swaps Documents
	// (e.g. switching files in an explorer/IDE without requiring an explicit .WithKey).
	if vs.Current.lastDoc != nil && vs.Current.lastDoc != doc {
		scrollY = 0
		scrollX = 0
		activeMatchIdx = -1
		vs.Current.dragActive = false
		vs.Current.scrollDrag = false
		vs.Current.hScrollDrag = false
	}
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		prev := vs.Current.lastDoc
		vs.Current.lastDoc = doc
		if prev != nil && prev != doc {
			setScrollY(0)
			setScrollX(0)
			setActiveMatchIdx(-1)
		}
		return nil
	}, doc)

	bump := func(emitChange bool) {
		setRev(doc.Version() + 1)
		if emitChange && p.OnChange != nil {
			txt := doc.Text()
			vs.Current.lastSyncedValue = txt
			p.OnChange(txt)
		}
		if p.OnCursor != nil {
			ln, col := doc.PrimaryLineCol()
			p.OnCursor(ln, col)
		}
	}

	// Compute matches lazily when Find bar is active and pattern is non-empty.
	var matches []Match
	var searchErr error
	searchQuery := SearchQuery{
		Pattern:       fQuery,
		Regex:         fRegex,
		CaseSensitive: fCase,
		WholeWord:     fWhole,
	}
	if fMode != findClosed && fQuery != "" {
		matches, searchErr = FindAll(doc, searchQuery)
		if activeMatchIdx >= len(matches) {
			activeMatchIdx = len(matches) - 1
		}
	}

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
	st := p.Style
	if !st.BG.IsSet() {
		st.BG = th.Surface
	}
	if st.Border == style.BorderNone {
		st.Border = th.BorderPreset
	}
	if focus.Focused {
		st.BorderColor = th.BorderFocused
	} else if !st.BorderColor.IsSet() {
		st.BorderColor = th.Border
	}
	st.FlexDirection = style.Column
	st.Overflow = style.OverflowHidden

	// Calculate viewport dimensions inside border/padding and optional Find/Diagnostic bars.
	insetH := st.BorderInsets().Vertical() + st.Padding.Vertical()
	insetW := st.BorderInsets().Horizontal() + st.Padding.Horizontal()
	findBarH := 0
	if fMode == findOnly {
		findBarH = 1
	} else if fMode == findReplace {
		findBarH = 2
	}
	diagBarH := 0
	if activeDiag != nil {
		diagBarH = 1
	}

	innerW := max(8, rect.W-insetW)
	canvasH := max(1, rect.H-insetH-findBarH-diagBarH)
	lineCount := doc.LineCount()
	if p.SoftWrap {
		scrollX = 0
	} else if scrollX < 0 {
		scrollX = 0
	}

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

	// Determine whether vertical & horizontal scrollbars are needed in O(visible lines).
	rawScrollY := clampInt(scrollY, 0, max(0, lineCount-1))
	hasScrollbar := lineCount > canvasH
	scrollBarW := 0
	if hasScrollbar {
		scrollBarW = 1
	}
	textW := max(4, innerW-gutterW-scrollBarW)

	maxLineW := 0
	hasHScrollbar := false
	var preLines []string
	if !p.SoftWrap {
		endLn := min(lineCount, rawScrollY+canvasH)
		if endLn > rawScrollY {
			preLines = make([]string, endLn-rawScrollY)
			for i := range preLines {
				txt := doc.Line(rawScrollY + i)
				preLines[i] = txt
				if w := lineVisualWidth(txt, tabSize); w > maxLineW {
					maxLineW = w
				}
			}
		}
		if canvasH > 1 && (maxLineW > textW || scrollX > 0) {
			hasHScrollbar = true
		}
	}

	viewH := canvasH
	if hasHScrollbar && viewH > 1 {
		viewH--
	}
	hasScrollbar = lineCount > viewH
	if hasScrollbar {
		scrollBarW = 1
	} else {
		scrollBarW = 0
	}
	textW = max(4, innerW-gutterW-scrollBarW)
	if !p.SoftWrap && !hasHScrollbar && canvasH > 1 && maxLineW > textW {
		hasHScrollbar = true
		viewH = canvasH - 1
		hasScrollbar = lineCount > viewH
		if hasScrollbar {
			scrollBarW = 1
		} else {
			scrollBarW = 0
		}
		textW = max(4, innerW-gutterW-scrollBarW)
	}

	maxScrollY := max(0, lineCount-viewH)
	if scrollY > maxScrollY {
		scrollY = maxScrollY
	}
	if scrollY < 0 {
		scrollY = 0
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

	ensureCursorVisible := func() {
		ln, col := doc.PrimaryLineCol()
		if ln < scrollY {
			setScrollY(ln)
		} else if ln >= scrollY+viewH {
			setScrollY(min(maxScrollY, ln-viewH+1))
		}
		if !p.SoftWrap {
			vCol := VisualColOfRune(doc.Line(ln), col, tabSize)
			if vCol < scrollX {
				setScrollX(vCol)
			} else if vCol >= scrollX+textW {
				setScrollX(vCol - textW + 1)
			}
		}
	}

	jumpToMatch := func(next bool) {
		if len(matches) == 0 {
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
			m, idx, ok = FindNext(matches, from)
		} else {
			m, idx, ok = FindPrev(matches, cur.Start())
		}
		if !ok {
			return
		}
		doc.SetSelection(m.Start, m.End)
		setActiveMatchIdx(idx)
		ensureCursorVisible()
		bump(false)
	}

	// Build lazily wrapped visible rows for O(viewH) rendering and click hit-testing.
	visRows := make([]visualRow, 0, viewH)
	for ln := scrollY; ln < lineCount && len(visRows) < viewH; ln++ {
		var txt string
		if !p.SoftWrap && ln >= rawScrollY && ln-rawScrollY < len(preLines) {
			txt = preLines[ln-rawScrollY]
		} else {
			txt = doc.Line(ln)
			if !p.SoftWrap {
				if w := lineVisualWidth(txt, tabSize); w > maxLineW {
					maxLineW = w
					if maxLineW > textW && maxLineW-textW+1 > maxScrollX {
						maxScrollX = maxLineW - textW + 1
					}
				}
			}
		}
		if p.SoftWrap {
			segs := WrapLine(ln, txt, textW, tabSize)
			for _, seg := range segs {
				if len(visRows) >= viewH {
					break
				}
				visRows = append(visRows, visualRow{
					line:      ln,
					segIdx:    seg.SegIdx,
					startRune: seg.StartRune,
					endRune:   seg.EndRune,
					startByte: seg.StartByte,
					endByte:   seg.EndByte,
					text:      txt,
				})
			}
		} else {
			visRows = append(visRows, visualRow{
				line:      ln,
				segIdx:    0,
				startRune: 0,
				endRune:   utf8.RuneCountInString(txt),
				startByte: 0,
				endByte:   len(txt),
				text:      txt,
			})
		}
	}

	vs.Current.visibleRows = visRows
	vs.Current.gutterW = gutterW
	vs.Current.textStartX = gutterW
	vs.Current.textW = textW
	vs.Current.hasScrollbar = hasScrollbar
	vs.Current.barX = innerW - 1
	vs.Current.viewH = viewH
	vs.Current.hasHScrollbar = hasHScrollbar
	vs.Current.hBarY = viewH
	vs.Current.maxScrollX = maxScrollX

	// Helper converting Canvas local (x, y) -> document byte offset.
	offsetFromCanvasXY := func(localX, localY int) (int, int) {
		rows := vs.Current.visibleRows
		if len(rows) == 0 {
			return 0, 0
		}
		ri := clampInt(localY, 0, len(rows)-1)
		vr := rows[ri]
		relX := max(0, localX-vs.Current.textStartX)
		var runeCol int
		if p.SoftWrap {
			segText := vr.text[vr.startByte:vr.endByte]
			runeCol = vr.startRune + RuneColAtVisualCol(segText, relX, tabSize)
		} else {
			runeCol = RuneColAtVisualCol(vr.text, scrollX+relX, tabSize)
		}
		return doc.pt.OffsetAt(vr.line, runeCol), vr.line
	}

	// Keyboard handler for Find/Replace bar when open.
	handleFindKey := func(ev *layout.SyntheticKeyEvent) bool {
		if fMode == findClosed {
			return false
		}
		if ev.Key == term.KeyEscape {
			ev.StopPropagation()
			setFMode(findClosed)
			setActiveMatchIdx(-1)
			return true
		}
		if ev.Matches("alt+r") {
			ev.StopPropagation()
			setFRegex(!fRegex)
			return true
		}
		if ev.Matches("alt+c") {
			ev.StopPropagation()
			setFCase(!fCase)
			return true
		}
		if ev.Matches("alt+w") {
			ev.StopPropagation()
			setFWhole(!fWhole)
			return true
		}
		if ev.Key == term.KeyTab && fMode == findReplace {
			ev.StopPropagation()
			setFFocusReplace(!fFocusReplace)
			return true
		}
		if ev.Matches("ctrl+f") {
			ev.StopPropagation()
			setFMode(findOnly)
			setFFocusReplace(false)
			return true
		}
		if ev.Matches("ctrl+h") {
			ev.StopPropagation()
			setFMode(findReplace)
			setFFocusReplace(true)
			return true
		}
		if ev.Key == term.KeyEnter {
			ev.StopPropagation()
			if fMode == findReplace && fFocusReplace {
				if ev.Mod.Has(term.ModCtrl) || ev.Mod.Has(term.ModAlt) {
					if cnt, err := ReplaceAll(doc, searchQuery, fRepl); err == nil && cnt > 0 {
						ensureCursorVisible()
						bump(true)
					}
				} else if len(matches) > 0 {
					idx := activeMatchIdx
					if idx < 0 || idx >= len(matches) {
						_, idx, _ = FindNext(matches, doc.PrimaryCursor().Start())
					}
					if idx >= 0 && idx < len(matches) {
						_ = ReplaceMatch(doc, searchQuery, matches[idx], fRepl)
						ensureCursorVisible()
						bump(true)
					}
				}
			} else {
				jumpToMatch(!ev.Mod.Has(term.ModShift))
			}
			return true
		}
		// Route printable edits to active Find or Replace text field.
		curVal := fQuery
		setCurVal := setFQuery
		if fMode == findReplace && fFocusReplace {
			curVal = fRepl
			setCurVal = setFRepl
		}
		switch ev.Key {
		case term.KeyBackspace:
			ev.StopPropagation()
			rs := []rune(curVal)
			if len(rs) > 0 {
				setCurVal(string(rs[:len(rs)-1]))
			}
			return true
		case term.KeySpace:
			if ev.Mod == term.ModNone {
				ev.StopPropagation()
				setCurVal(curVal + " ")
				return true
			}
		case term.KeyRune:
			if !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt) {
				ev.StopPropagation()
				setCurVal(curVal + string(ev.Rune))
				return true
			}
		}
		return false
	}

	handleKey := func(ev *layout.SyntheticKeyEvent) {
		if handleFindKey(ev) {
			return
		}
		switch {
		case ev.Matches("ctrl+f"):
			ev.StopPropagation()
			if sel := doc.SelectedText(); sel != "" && !strings.ContainsRune(sel, '\n') {
				setFQuery(sel)
			}
			setFMode(findOnly)
			setFFocusReplace(false)
			return
		case ev.Matches("ctrl+h"):
			ev.StopPropagation()
			if sel := doc.SelectedText(); sel != "" && !strings.ContainsRune(sel, '\n') {
				setFQuery(sel)
			}
			setFMode(findReplace)
			setFFocusReplace(false)
			return
		case ev.Matches("ctrl+a"):
			ev.StopPropagation()
			doc.SelectAll()
			bump(false)
			return
		case ev.Matches("ctrl+d"):
			ev.StopPropagation()
			if doc.SelectNextOccurrence() {
				ensureCursorVisible()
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
					ensureCursorVisible()
					bump(true)
				}
			}
			return
		case ev.Matches("ctrl+v"):
			if !p.ReadOnly {
				if txt, ok := clip.Read(); ok && txt != "" {
					ev.StopPropagation()
					doc.Paste(txt)
					ensureCursorVisible()
					bump(true)
				}
			}
			return
		case ev.Matches("ctrl+z"):
			if !p.ReadOnly {
				ev.StopPropagation()
				if doc.Undo() {
					ensureCursorVisible()
					bump(true)
				}
			}
			return
		case ev.Matches("ctrl+y") || ev.Matches("ctrl+shift+z"):
			if !p.ReadOnly {
				ev.StopPropagation()
				if doc.Redo() {
					ensureCursorVisible()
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
					ensureCursorVisible()
					bump(false)
				}
				return
			}
			if ev.Key == term.KeyDown {
				ev.StopPropagation()
				if doc.AddCursorBelow() {
					ensureCursorVisible()
					bump(false)
				}
				return
			}
		}

		extend := ev.Mod.Has(term.ModShift)
		byWord := ev.Mod.Has(term.ModCtrl) || ev.Mod.Has(term.ModAlt)

		switch ev.Key {
		case term.KeyLeft:
			ev.StopPropagation()
			doc.Move(MoveLeft, extend, byWord, viewH)
			ensureCursorVisible()
			bump(false)
		case term.KeyRight:
			ev.StopPropagation()
			doc.Move(MoveRight, extend, byWord, viewH)
			ensureCursorVisible()
			bump(false)
		case term.KeyUp:
			ev.StopPropagation()
			doc.Move(MoveUp, extend, false, viewH)
			ensureCursorVisible()
			bump(false)
		case term.KeyDown:
			ev.StopPropagation()
			doc.Move(MoveDown, extend, false, viewH)
			ensureCursorVisible()
			bump(false)
		case term.KeyHome:
			ev.StopPropagation()
			if ev.Mod.Has(term.ModCtrl) {
				doc.Move(MoveDocStart, extend, false, viewH)
			} else {
				doc.Move(MoveHome, extend, false, viewH)
			}
			ensureCursorVisible()
			bump(false)
		case term.KeyEnd:
			ev.StopPropagation()
			if ev.Mod.Has(term.ModCtrl) {
				doc.Move(MoveDocEnd, extend, false, viewH)
			} else {
				doc.Move(MoveEnd, extend, false, viewH)
			}
			ensureCursorVisible()
			bump(false)
		case term.KeyPageUp:
			ev.StopPropagation()
			doc.Move(MovePageUp, extend, false, viewH)
			setScrollY(max(0, scrollY-viewH))
			bump(false)
		case term.KeyPageDown:
			ev.StopPropagation()
			doc.Move(MovePageDown, extend, false, viewH)
			setScrollY(min(maxScrollY, scrollY+viewH))
			bump(false)
		case term.KeyTab:
			if p.TabIndents && !p.ReadOnly {
				ev.StopPropagation()
				if ev.Mod.Has(term.ModShift) {
					doc.Outdent()
				} else {
					doc.Indent()
				}
				ensureCursorVisible()
				bump(true)
			}
		case term.KeyBackTab:
			if p.TabIndents && !p.ReadOnly {
				ev.StopPropagation()
				doc.Outdent()
				ensureCursorVisible()
				bump(true)
			}
		case term.KeyEnter:
			if !p.ReadOnly {
				ev.StopPropagation()
				doc.InsertNewline()
				ensureCursorVisible()
				bump(true)
			}
		case term.KeyBackspace:
			if !p.ReadOnly {
				ev.StopPropagation()
				doc.Backspace(byWord)
				ensureCursorVisible()
				bump(true)
			}
		case term.KeyDelete:
			if !p.ReadOnly {
				ev.StopPropagation()
				doc.DeleteForward(byWord)
				ensureCursorVisible()
				bump(true)
			}
		case term.KeySpace:
			if !p.ReadOnly && ev.Mod == term.ModNone {
				ev.StopPropagation()
				doc.Insert(" ")
				ensureCursorVisible()
				bump(true)
			}
		case term.KeyRune:
			if !p.ReadOnly && !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt) {
				ev.StopPropagation()
				doc.Insert(string(ev.Rune))
				ensureCursorVisible()
				bump(true)
			}
		}
	}

	handlePaste := func(ev term.PasteEvent) {
		if p.ReadOnly || ev.Text == "" {
			return
		}
		if fMode != findClosed {
			clean := strings.ReplaceAll(strings.ReplaceAll(ev.Text, "\r\n", ""), "\n", "")
			if fMode == findReplace && fFocusReplace {
				setFRepl(fRepl + clean)
			} else {
				setFQuery(fQuery + clean)
			}
			return
		}
		doc.Paste(ev.Text)
		ensureCursorVisible()
		bump(true)
	}

	// Primary hardware cursor placement inside the outer container's ContentRect.
	var cursorReq matrix.CursorRequest
	if focus.Focused && !p.ReadOnly && fMode == findClosed {
		for vi, vr := range visRows {
			if vr.line != primLine {
				continue
			}
			if p.SoftWrap {
				isLastSeg := vi+1 >= len(visRows) || visRows[vi+1].line != vr.line
				if primCol >= vr.startRune && (primCol < vr.endRune || (isLastSeg && primCol <= vr.endRune)) {
					vCol := VisualColOfRune(vr.text[vr.startByte:vr.endByte], primCol-vr.startRune, tabSize)
					if vCol < textW {
						cursorReq = matrix.CursorRequest{
							Active: true,
							X:      gutterW + vCol,
							Y:      findBarH + vi,
							Shape:  term.CursorBar,
						}
					}
					break
				}
			} else {
				vCol := VisualColOfRune(vr.text, primCol, tabSize)
				if vCol >= scrollX && vCol < scrollX+textW {
					cursorReq = matrix.CursorRequest{
						Active: true,
						X:      gutterW + (vCol - scrollX),
						Y:      findBarH + vi,
						Shape:  term.CursorBar,
					}
				}
				break
			}
		}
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

		// Index matches by line only when Find bar produced active matches.
		var matchesByLine map[int][]int
		if len(matches) > 0 {
			matchesByLine = make(map[int][]int)
			for mi, m := range matches {
				matchesByLine[m.Line] = append(matchesByLine[m.Line], mi)
			}
		}

		var numBuf [20]byte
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
					pad := (numW - 1) - len(digits)
					if pad < 0 {
						pad = 0
					}
					for i, ch := range digits {
						px := gx + pad + i
						if px < gx+numW {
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

			// Draw only visible runes in the segment with O(N+T) monotonic token cursor.
			visCol := 0
			runeIdx := vr.startRune
			bytePosInLine := vr.startByte
			tokIdx := 0
			for bOff := 0; bOff < len(segText); {
				if !p.SoftWrap && visCol-scrollX >= textW {
					break
				}
				rn, sz := utf8.DecodeRuneInString(segText[bOff:])
				w := RuneVisualWidth(rn, visCol, tabSize)

				if !p.SoftWrap && visCol+w <= scrollX {
					visCol += w
					bOff += sz
					bytePosInLine += sz
					runeIdx++
					continue
				}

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

				// Layer 2: Search match highlight.
				for _, mi := range lineMatches {
					m := matches[mi]
					if absByte >= m.Start && absByte < m.End {
						if mi == activeMatchIdx {
							bg = th.Warning
							fg = th.TextInverse
						} else {
							bg = th.WarningSubtle
						}
						break
					}
				}

				// Layer 3: Multi-cursor selections & secondary carets.
				for ci, sel := range doc.Cursors {
					if !sel.Empty() && absByte >= sel.Start() && absByte < sel.End() {
						bg = th.SelectionBG
						fg = th.SelectionFG
						break
					}
					if focus.Focused && ci > 0 && sel.Empty() && absByte == sel.Active {
						attrs |= style.AttrReverse
					}
				}

				// Layer 4: Inline diagnostic native curly colored underline (SGR 4:3 + 58:2).
				for _, dg := range lineDiags {
					endC := dg.EndCol
					if endC <= dg.StartCol {
						endC = vr.endRune
					}
					if runeIdx >= dg.StartCol && runeIdx < endC {
						attrs |= style.AttrCurlyUnderline
						ulColor = diagnosticColor(dg.Severity, th)
						break
					}
				}

				// Paint visible cells (handling tab expansion & horizontal scrollX).
				for k := 0; k < w; k++ {
					screenCol := visCol + k - scrollX
					if p.SoftWrap {
						screenCol = visCol + k
					}
					if screenCol < 0 || screenCol >= textW {
						continue
					}
					px := r.X + gutterW + screenCol
					if rn == '\t' {
						buf.SetCell(px, y, term.Cell{Rune: ' ', Width: 1, FG: fg, BG: bg, Attrs: attrs, UnderlineColor: ulColor})
					} else if k == 0 {
						buf.SetCell(px, y, term.Cell{Rune: rn, Width: uint8(w), FG: fg, BG: bg, Attrs: attrs, UnderlineColor: ulColor})
					}
				}

				visCol += w
				bOff += sz
				bytePosInLine += sz
				runeIdx++
			}

			// Draw secondary carets positioned at end-of-line.
			if focus.Focused && len(doc.Cursors) > 1 {
				eolByte := lineStartOff + vr.endByte
				for ci, sel := range doc.Cursors {
					if ci == 0 || !sel.Empty() || sel.Active != eolByte {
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
			thumbH := max(1, (trackH*viewH)/max(1, lineCount))
			if thumbH > trackH {
				thumbH = trackH
			}
			thumbY := 0
			if maxScrollY > 0 && trackH > thumbH {
				thumbY = (scrollY * (trackH - thumbH)) / maxScrollY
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
				thumbW := max(2, (trackW*textW)/max(1, totalW))
				if thumbW > trackW {
					thumbW = trackW
				}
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
			OnMouseDown: func(ev *layout.SyntheticMouseEvent) {
				ev.StopPropagation()
				focus.Focus()
				if vs.Current.hasScrollbar && ev.LocalX >= vs.Current.barX && (!vs.Current.hasHScrollbar || ev.LocalY < vs.Current.hBarY) {
					vs.Current.scrollDrag = true
					if vs.Current.viewH > 1 {
						setScrollY(clampInt((ev.LocalY*maxScrollY)/(vs.Current.viewH-1), 0, maxScrollY))
					}
					return
				}
				if vs.Current.hasHScrollbar && ev.LocalY >= vs.Current.hBarY {
					if ev.LocalX >= vs.Current.textStartX && ev.LocalX < vs.Current.textStartX+vs.Current.textW {
						vs.Current.hScrollDrag = true
						if vs.Current.textW > 1 && vs.Current.maxScrollX > 0 {
							rel := clampInt(ev.LocalX-vs.Current.textStartX, 0, vs.Current.textW-1)
							setScrollX(clampInt((rel*vs.Current.maxScrollX)/(vs.Current.textW-1), 0, vs.Current.maxScrollX))
						}
					}
					return
				}
				off, ln := offsetFromCanvasXY(ev.LocalX, ev.LocalY)
				now := time.Now()
				if now.Sub(vs.Current.lastClickTime) < 400*time.Millisecond &&
					vs.Current.lastClickX == ev.LocalX && vs.Current.lastClickY == ev.LocalY {
					vs.Current.clickCount++
				} else {
					vs.Current.clickCount = 1
				}
				vs.Current.lastClickTime = now
				vs.Current.lastClickX = ev.LocalX
				vs.Current.lastClickY = ev.LocalY

				switch vs.Current.clickCount {
				case 2:
					doc.SelectWordAt(off)
					vs.Current.dragActive = false
				case 3:
					doc.SelectLineAt(ln)
					vs.Current.dragActive = false
				default:
					if ev.Mod.Has(term.ModAlt) {
						doc.AddCursor(off)
						vs.Current.dragActive = false
					} else if ev.Mod.Has(term.ModShift) {
						doc.SetSelection(doc.PrimaryCursor().Anchor, off)
						vs.Current.dragActive = true
						vs.Current.dragAnchor = doc.PrimaryCursor().Anchor
					} else {
						doc.SetCursor(off)
						vs.Current.dragActive = true
						vs.Current.dragAnchor = off
					}
				}
				bump(false)
			},
			OnMouseMove: func(ev *layout.SyntheticMouseEvent) {
				if vs.Current.scrollDrag && ev.Action == term.MouseDrag {
					ev.StopPropagation()
					if vs.Current.viewH > 1 {
						setScrollY(clampInt((ev.LocalY*maxScrollY)/(vs.Current.viewH-1), 0, maxScrollY))
					}
					return
				}
				if vs.Current.hScrollDrag && ev.Action == term.MouseDrag {
					ev.StopPropagation()
					if vs.Current.textW > 1 && vs.Current.maxScrollX > 0 {
						rel := clampInt(ev.LocalX-vs.Current.textStartX, 0, vs.Current.textW-1)
						setScrollX(clampInt((rel*vs.Current.maxScrollX)/(vs.Current.textW-1), 0, vs.Current.maxScrollX))
					}
					return
				}
				if vs.Current.dragActive && ev.Action == term.MouseDrag {
					ev.StopPropagation()
					off, _ := offsetFromCanvasXY(ev.LocalX, ev.LocalY)
					doc.SetSelection(vs.Current.dragAnchor, off)
					bump(false)
				}
			},
			OnMouseUp: func(ev *layout.SyntheticMouseEvent) {
				vs.Current.dragActive = false
				vs.Current.scrollDrag = false
				vs.Current.hScrollDrag = false
			},
			OnWheel: func(ev *layout.SyntheticMouseEvent) {
				ev.StopPropagation()
				switch ev.Action {
				case term.MouseWheelUp:
					if !p.SoftWrap && ev.Mod.Has(term.ModShift) {
						setScrollX(max(0, scrollX-6))
					} else {
						setScrollY(max(0, scrollY-3))
					}
				case term.MouseWheelDown:
					if !p.SoftWrap && ev.Mod.Has(term.ModShift) {
						setScrollX(min(vs.Current.maxScrollX, scrollX+6))
					} else {
						setScrollY(min(maxScrollY, scrollY+3))
					}
				case term.MouseWheelLeft:
					if !p.SoftWrap {
						setScrollX(max(0, scrollX-4))
					}
				case term.MouseWheelRight:
					if !p.SoftWrap {
						setScrollX(min(vs.Current.maxScrollX, scrollX+4))
					}
				}
			},
		},
	})

	// Assemble optional Find/Replace header bar and inline Diagnostic footer.
	children := make([]matrix.Node, 0, 4)
	if fMode != findClosed {
		status := ""
		statusFG := th.TextMuted
		if searchErr != nil {
			status = "invalid regex"
			statusFG = th.Danger
		} else if fQuery != "" {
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
		if fCase {
			flags += "[Aa]"
		}
		if fRegex {
			flags += "[.*]"
		}
		if fWhole {
			flags += "[W]"
		}
		findPrefix := "Find: "
		if fMode == findReplace && !fFocusReplace {
			findPrefix = "> Find: "
		}
		children = append(children, matrix.Row(
			matrix.HostProps{Style: style.Style{BG: th.SurfaceElevated, Height: style.Cells(1), NoShrink: true, Gap: 1, Padding: style.PadXY(1, 0)}},
			matrix.Text(findPrefix+fQuery, style.Style{FG: th.TextPrimary, FlexGrow: 1, TextWrap: style.WrapTruncate}),
			matrix.Text(flags, style.Style{FG: th.Secondary, NoShrink: true}),
			matrix.Text(status, style.Style{FG: statusFG, NoShrink: true}),
		))
		if fMode == findReplace {
			replPrefix := "Repl: "
			if fFocusReplace {
				replPrefix = "> Repl: "
			}
			children = append(children, matrix.Row(
				matrix.HostProps{Style: style.Style{BG: th.SurfaceElevated, Height: style.Cells(1), NoShrink: true, Gap: 1, Padding: style.PadXY(1, 0)}},
				matrix.Text(replPrefix+fRepl, style.Style{FG: th.TextPrimary, FlexGrow: 1, TextWrap: style.WrapTruncate}),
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
			Style:     st,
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

func lineVisualWidth(s string, tabSize int) int {
	col := 0
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			if s[i] == '\t' {
				col += RuneVisualWidth('\t', col, tabSize)
			} else {
				col++
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		col += RuneVisualWidth(r, col, tabSize)
		i += sz
	}
	return col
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

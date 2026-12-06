package editor

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Selection represents a cursor caret (Anchor == Active) or selection range in byte offsets.
type Selection struct {
	Anchor int
	Active int
}

// Start returns the lower byte offset of the selection.
func (s Selection) Start() int {
	if s.Anchor < s.Active {
		return s.Anchor
	}
	return s.Active
}

// End returns the higher byte offset of the selection.
func (s Selection) End() int {
	if s.Anchor > s.Active {
		return s.Anchor
	}
	return s.Active
}

// Empty reports whether this selection is a collapsed caret.
func (s Selection) Empty() bool { return s.Anchor == s.Active }

// Len returns the selected byte count.
func (s Selection) Len() int { return s.End() - s.Start() }

// MoveDir identifies a cursor movement direction.
type MoveDir uint8

const (
	MoveLeft MoveDir = iota
	MoveRight
	MoveUp
	MoveDown
	MoveHome
	MoveEnd
	MoveDocStart
	MoveDocEnd
	MovePageUp
	MovePageDown
)

type editKind uint8

const (
	editKindOther editKind = iota
	editKindInsert
	editKindDelete
)

// rawOp records one atomic PieceTable mutation in exact execution order so Undo/Redo are
// algebraically exact for single-cursor, multi-cursor, and ReplaceAll transactions.
type rawOp struct {
	offset   int
	deleted  string
	inserted string
}

type undoGroup struct {
	ops           []rawOp
	beforeCursors []Selection
	afterCursors  []Selection
}

const (
	maxUndoGroups      = 256
	undoCoalesceWindow = 500 * time.Millisecond
)

// Document is a full-featured, Piece-Table-backed text editing model supporting multi-cursor
// editing, text selections, grouped delta undo/redo, auto-indent, and clipboard operations.
type Document struct {
	pt            *PieceTable
	Cursors       []Selection
	preferredCols []int // sticky rune column per cursor for vertical movement
	undoStack     []undoGroup
	redoStack     []undoGroup
	version       uint64

	TabSize    int
	AutoIndent bool
	ReadOnly   bool

	lastEditTime time.Time
	lastEditKind editKind
	groupBroken  bool
	nowFn        func() time.Time
}

// NewDocument creates a Document initialized with initial text and a single caret at offset 0.
func NewDocument(initial string) *Document {
	return &Document{
		pt:            NewPieceTable(initial),
		Cursors:       []Selection{{Anchor: 0, Active: 0}},
		preferredCols: []int{-1},
		TabSize:       4,
		AutoIndent:    true,
		nowFn:         time.Now,
	}
}

// PieceTable exposes the underlying balanced Piece-Table for low-level inspection or rendering.
func (d *Document) PieceTable() *PieceTable { return d.pt }

// Version returns a monotonically increasing revision counter bumped on every text change.
func (d *Document) Version() uint64 { return d.version }

// Len returns the document byte length in O(1).
func (d *Document) Len() int { return d.pt.Len() }

// LineCount returns the total number of lines (>= 1) in O(1).
func (d *Document) LineCount() int { return d.pt.LineCount() }

// Line returns 0-based line text without trailing '\n' in O(log P + len(line)).
func (d *Document) Line(line int) string { return d.pt.Line(line) }

// LineBounds returns the byte range [start, end) of 0-based line.
func (d *Document) LineBounds(line int) (int, int) { return d.pt.LineBounds(line) }

// Slice returns the substring in [start, end).
func (d *Document) Slice(start, end int) string { return d.pt.Slice(start, end) }

// Text returns the full document text. Avoid calling per-keystroke on multi-megabyte files.
func (d *Document) Text() string { return d.pt.String() }

// SetText replaces the entire document content cleanly (used to sync controlled Value props).
func (d *Document) SetText(text string) {
	d.pt = NewPieceTable(text)
	d.undoStack = nil
	d.redoStack = nil
	d.version++
	d.groupBroken = true
	for i := range d.Cursors {
		d.Cursors[i].Anchor = d.pt.ClampUTF8Boundary(d.Cursors[i].Anchor)
		d.Cursors[i].Active = d.pt.ClampUTF8Boundary(d.Cursors[i].Active)
	}
	d.normalizeCursors()
	d.resetPreferredCols()
}

// PrimaryCursor returns the primary cursor/selection.
func (d *Document) PrimaryCursor() Selection {
	if len(d.Cursors) == 0 {
		return Selection{}
	}
	return d.Cursors[0]
}

// PrimaryLineCol returns the primary caret's 0-based (line, runeCol).
func (d *Document) PrimaryLineCol() (int, int) {
	return d.pt.RunePositionAt(d.PrimaryCursor().Active)
}

// SetCursor collapses all cursors to a single caret at byteOffset.
func (d *Document) SetCursor(byteOffset int) {
	off := d.pt.ClampUTF8Boundary(byteOffset)
	d.Cursors = []Selection{{Anchor: off, Active: off}}
	d.resetPreferredCols()
	d.groupBroken = true
}

// SetCursorLineCol collapses all cursors to a single caret at (line, runeCol).
func (d *Document) SetCursorLineCol(line, runeCol int) {
	d.SetCursor(d.pt.OffsetAt(line, runeCol))
}

// SetSelection sets a single selection from anchor to active byte offsets.
func (d *Document) SetSelection(anchor, active int) {
	a := d.pt.ClampUTF8Boundary(anchor)
	b := d.pt.ClampUTF8Boundary(active)
	d.Cursors = []Selection{{Anchor: a, Active: b}}
	d.resetPreferredCols()
	d.groupBroken = true
}

// AddCursor adds an additional collapsed caret at byteOffset (merging duplicates).
func (d *Document) AddCursor(byteOffset int) {
	off := d.pt.ClampUTF8Boundary(byteOffset)
	d.Cursors = append(d.Cursors, Selection{Anchor: off, Active: off})
	d.normalizeCursors()
	d.resetPreferredCols()
	d.groupBroken = true
}

// AddCursorAbove adds a new cursor one line above the highest existing cursor at the same rune column.
func (d *Document) AddCursorAbove() bool {
	if len(d.Cursors) == 0 {
		return false
	}
	topLine, topCol := d.pt.RunePositionAt(d.Cursors[0].Active)
	if topLine <= 0 {
		return false
	}
	off := d.pt.OffsetAt(topLine-1, topCol)
	before := len(d.Cursors)
	d.AddCursor(off)
	return len(d.Cursors) > before
}

// AddCursorBelow adds a new cursor one line below the lowest existing cursor at the same rune column.
func (d *Document) AddCursorBelow() bool {
	if len(d.Cursors) == 0 {
		return false
	}
	last := d.Cursors[len(d.Cursors)-1]
	botLine, botCol := d.pt.RunePositionAt(last.Active)
	if botLine >= d.LineCount()-1 {
		return false
	}
	off := d.pt.OffsetAt(botLine+1, botCol)
	before := len(d.Cursors)
	d.AddCursor(off)
	return len(d.Cursors) > before
}

// CollapseCursors drops secondary cursors, keeping only the primary cursor (collapsing its selection if desired).
func (d *Document) CollapseCursors() {
	if len(d.Cursors) == 0 {
		d.Cursors = []Selection{{}}
	} else if len(d.Cursors) > 1 {
		d.Cursors = []Selection{d.Cursors[0]}
	} else {
		p := d.Cursors[0].Active
		d.Cursors[0] = Selection{Anchor: p, Active: p}
	}
	d.resetPreferredCols()
	d.groupBroken = true
}

// SelectAll selects the entire document.
func (d *Document) SelectAll() {
	d.Cursors = []Selection{{Anchor: 0, Active: d.pt.Len()}}
	d.resetPreferredCols()
	d.groupBroken = true
}

// SelectWordAt selects the word (or punctuation/whitespace run) containing byteOffset (double-click).
func (d *Document) SelectWordAt(byteOffset int) {
	off := d.pt.ClampUTF8Boundary(byteOffset)
	s, e := d.wordBoundsAt(off)
	d.SetSelection(s, e)
}

// SelectLineAt selects the entire 0-based line including its trailing newline if present (triple-click).
func (d *Document) SelectLineAt(line int) {
	if line < 0 {
		line = 0
	}
	if line >= d.LineCount() {
		line = d.LineCount() - 1
	}
	start, end := d.pt.LineBounds(line)
	if end < d.pt.Len() {
		end++ // include '\n'
	}
	d.SetSelection(start, end)
}

// SelectNextOccurrence implements VS Code's Ctrl+D workflow:
// if the primary cursor is collapsed, selects the word under it; otherwise searches forward
// (wrapping around) for the next matching occurrence and adds it as a new cursor!
func (d *Document) SelectNextOccurrence() bool {
	if len(d.Cursors) == 0 {
		return false
	}
	primary := d.Cursors[0]
	if primary.Empty() {
		s, e := d.wordBoundsAt(primary.Active)
		if s == e {
			return false
		}
		d.Cursors[0] = Selection{Anchor: s, Active: e}
		d.resetPreferredCols()
		d.groupBroken = true
		return true
	}

	needle := d.pt.Slice(primary.Start(), primary.End())
	if needle == "" {
		return false
	}

	lastEnd := d.Cursors[len(d.Cursors)-1].End()
	full := d.pt.String()
	findFrom := func(from, limit int) int {
		if from >= limit || from < 0 {
			return -1
		}
		idx := strings.Index(full[from:limit], needle)
		if idx < 0 {
			return -1
		}
		return from + idx
	}

	pos := findFrom(lastEnd, len(full))
	if pos < 0 {
		pos = findFrom(0, d.Cursors[0].Start())
	}
	if pos < 0 {
		return false
	}
	for _, c := range d.Cursors {
		if c.Start() == pos && c.End() == pos+len(needle) {
			return false
		}
	}
	d.Cursors = append(d.Cursors, Selection{Anchor: pos, Active: pos + len(needle)})
	d.normalizeCursors()
	d.resetPreferredCols()
	d.groupBroken = true
	return true
}

// Move advances every cursor according to dir, optionally extending selections or jumping by word.
func (d *Document) Move(dir MoveDir, extend, byWord bool, pageLines int) {
	if pageLines <= 0 {
		pageLines = 10
	}
	if len(d.preferredCols) != len(d.Cursors) {
		d.resetPreferredCols()
	}
	d.groupBroken = true

	isVert := dir == MoveUp || dir == MoveDown || dir == MovePageUp || dir == MovePageDown

	for i := range d.Cursors {
		cur := d.Cursors[i]
		nextActive := cur.Active

		// Collapsing a non-empty selection with plain Left/Right jumps to the selection edge (standard UX).
		if !extend && !cur.Empty() && !byWord && (dir == MoveLeft || dir == MoveRight) {
			if dir == MoveLeft {
				nextActive = cur.Start()
			} else {
				nextActive = cur.End()
			}
			d.Cursors[i] = Selection{Anchor: nextActive, Active: nextActive}
			d.preferredCols[i] = -1
			continue
		}

		switch dir {
		case MoveLeft:
			if byWord {
				nextActive = d.prevWordBoundary(cur.Active)
			} else {
				nextActive = d.pt.PrevRuneOffset(cur.Active)
			}
		case MoveRight:
			if byWord {
				nextActive = d.nextWordBoundary(cur.Active)
			} else {
				nextActive = d.pt.NextRuneOffset(cur.Active)
			}
		case MoveHome:
			line, _ := d.pt.PositionAt(cur.Active)
			lineStart, lineEnd := d.pt.LineBounds(line)
			// Smart Home: toggle between first non-whitespace char and column 0.
			lineText := d.pt.Slice(lineStart, lineEnd)
			indentOff := lineStart
			for idx, r := range lineText {
				if r != ' ' && r != '\t' {
					indentOff = lineStart + idx
					break
				}
			}
			if cur.Active == indentOff || indentOff == lineStart {
				nextActive = lineStart
			} else {
				nextActive = indentOff
			}
		case MoveEnd:
			line, _ := d.pt.PositionAt(cur.Active)
			_, lineEnd := d.pt.LineBounds(line)
			nextActive = lineEnd
		case MoveDocStart:
			nextActive = 0
		case MoveDocEnd:
			nextActive = d.pt.Len()
		case MoveUp, MoveDown, MovePageUp, MovePageDown:
			line, runeCol := d.pt.RunePositionAt(cur.Active)
			pref := d.preferredCols[i]
			if pref < 0 {
				pref = runeCol
				d.preferredCols[i] = pref
			}
			delta := -1
			switch dir {
			case MoveDown:
				delta = 1
			case MovePageUp:
				delta = -pageLines
			case MovePageDown:
				delta = pageLines
			}
			targetLine := line + delta
			if targetLine < 0 {
				targetLine = 0
				nextActive = 0
			} else if targetLine >= d.LineCount() {
				targetLine = d.LineCount() - 1
				nextActive = d.pt.Len()
			} else {
				nextActive = d.pt.OffsetAt(targetLine, pref)
			}
		}

		if extend {
			d.Cursors[i].Active = nextActive
		} else {
			d.Cursors[i] = Selection{Anchor: nextActive, Active: nextActive}
		}
		if !isVert {
			d.preferredCols[i] = -1
		}
	}

	d.normalizeCursors()
}

// BreakUndoGroup ends any active typing-coalesce window so the next edit starts a new Undo step.
func (d *Document) BreakUndoGroup() {
	d.groupBroken = true
}

// CanUndo reports whether there is at least one transaction on the undo stack.
func (d *Document) CanUndo() bool { return len(d.undoStack) > 0 }

// CanRedo reports whether there is at least one transaction on the redo stack.
func (d *Document) CanRedo() bool { return len(d.redoStack) > 0 }

// Insert inserts text at every cursor (replacing any active selections).
func (d *Document) Insert(text string) {
	if d.ReadOnly {
		return
	}
	text = normalizeLineEndings(text)
	if text == "" {
		return
	}
	repls := make([]string, len(d.Cursors))
	for i := range repls {
		repls[i] = text
	}
	// Coalesce rapid single-character non-whitespace typing with single cursor into one undo step.
	canCoalesce := len(d.Cursors) == 1 && d.Cursors[0].Empty() &&
		utf8.RuneCountInString(text) == 1 && text != "\n" && text != " " && text != "\t"
	d.replaceSelections(repls, editKindInsert, canCoalesce)
}

// InsertNewline inserts '\n' at every cursor, preserving current line indentation when AutoIndent is true.
func (d *Document) InsertNewline() {
	if d.ReadOnly {
		return
	}
	repls := make([]string, len(d.Cursors))
	for i, c := range d.Cursors {
		if !d.AutoIndent {
			repls[i] = "\n"
			continue
		}
		line, _ := d.pt.PositionAt(c.Start())
		ls, _ := d.pt.LineBounds(line)
		prefix := d.pt.Slice(ls, c.Start())
		var indent strings.Builder
		indent.WriteByte('\n')
		for _, r := range prefix {
			if r == ' ' || r == '\t' {
				indent.WriteRune(r)
			} else {
				break
			}
		}
		repls[i] = indent.String()
	}
	d.replaceSelections(repls, editKindOther, false)
}

// Backspace deletes each active selection, or the rune/word immediately before each collapsed caret.
func (d *Document) Backspace(byWord bool) {
	if d.ReadOnly {
		return
	}
	before := cloneSelections(d.Cursors)
	targets := make([]Selection, len(d.Cursors))
	anyChange := false
	for i, c := range d.Cursors {
		if !c.Empty() {
			targets[i] = Selection{Anchor: c.Start(), Active: c.End()}
			anyChange = true
		} else if c.Active > 0 {
			prev := d.pt.PrevRuneOffset(c.Active)
			if byWord {
				prev = d.prevWordBoundary(c.Active)
			}
			targets[i] = Selection{Anchor: prev, Active: c.Active}
			anyChange = true
		} else {
			targets[i] = c
		}
	}
	if !anyChange {
		return
	}
	canCoalesce := len(d.Cursors) == 1 && d.Cursors[0].Empty() && !byWord
	d.Cursors = targets
	d.normalizeCursors()
	repls := make([]string, len(d.Cursors))
	d.replaceSelectionsWithBefore(before, repls, editKindDelete, canCoalesce)
}

// DeleteForward deletes each active selection, or the rune/word immediately after each collapsed caret.
func (d *Document) DeleteForward(byWord bool) {
	if d.ReadOnly {
		return
	}
	before := cloneSelections(d.Cursors)
	targets := make([]Selection, len(d.Cursors))
	anyChange := false
	docLen := d.pt.Len()
	for i, c := range d.Cursors {
		if !c.Empty() {
			targets[i] = Selection{Anchor: c.Start(), Active: c.End()}
			anyChange = true
		} else if c.Active < docLen {
			next := d.pt.NextRuneOffset(c.Active)
			if byWord {
				next = d.nextWordBoundary(c.Active)
			}
			targets[i] = Selection{Anchor: c.Active, Active: next}
			anyChange = true
		} else {
			targets[i] = c
		}
	}
	if !anyChange {
		return
	}
	canCoalesce := len(d.Cursors) == 1 && d.Cursors[0].Empty() && !byWord
	d.Cursors = targets
	d.normalizeCursors()
	repls := make([]string, len(d.Cursors))
	d.replaceSelectionsWithBefore(before, repls, editKindDelete, canCoalesce)
}

// Indent inserts spaces (TabSize) at collapsed carets, or indents every line touched by a selection.
func (d *Document) Indent() {
	if d.ReadOnly {
		return
	}
	tabStr := strings.Repeat(" ", max(1, d.TabSize))
	hasSelection := false
	for _, c := range d.Cursors {
		if !c.Empty() {
			hasSelection = true
			break
		}
	}
	if !hasSelection {
		d.Insert(tabStr)
		return
	}

	// Indent all unique lines spanned by selections in descending line order.
	lines := d.selectedLines()
	before := cloneSelections(d.Cursors)
	var ops []rawOp
	for i := len(lines) - 1; i >= 0; i-- {
		ls := d.pt.LineOffset(lines[i])
		d.pt.Insert(ls, tabStr)
		ops = append(ops, rawOp{offset: ls, inserted: tabStr})
	}
	// Adjust selections to reflect inserted indentation.
	for i := range d.Cursors {
		c := &d.Cursors[i]
		addAnchor := 0
		addActive := 0
		for _, ln := range lines {
			ls := d.pt.LineOffset(ln) - addLineShift(lines, ln, len(tabStr))
			if ls <= c.Anchor {
				addAnchor += len(tabStr)
			}
			if ls <= c.Active {
				addActive += len(tabStr)
			}
		}
		c.Anchor += addAnchor
		c.Active += addActive
	}
	d.commitUndoGroup(ops, before, cloneSelections(d.Cursors), editKindOther, false)
}

func addLineShift(sortedLines []int, targetLine, shift int) int {
	cnt := 0
	for _, ln := range sortedLines {
		if ln < targetLine {
			cnt++
		}
	}
	return cnt * shift
}

// Outdent removes up to TabSize leading spaces (or 1 leading tab) from every line touched by cursors.
func (d *Document) Outdent() {
	if d.ReadOnly {
		return
	}
	lines := d.selectedLines()
	if len(lines) == 0 {
		return
	}
	tabW := max(1, d.TabSize)
	before := cloneSelections(d.Cursors)

	type removal struct {
		origOff int
		count   int
	}
	var removals []removal
	var ops []rawOp
	for i := len(lines) - 1; i >= 0; i-- {
		ls, le := d.pt.LineBounds(lines[i])
		lineTxt := d.pt.Slice(ls, le)
		delCount := 0
		if strings.HasPrefix(lineTxt, "\t") {
			delCount = 1
		} else {
			for delCount < tabW && delCount < len(lineTxt) && lineTxt[delCount] == ' ' {
				delCount++
			}
		}
		if delCount == 0 {
			continue
		}
		deleted := d.pt.Slice(ls, ls+delCount)
		d.pt.Delete(ls, delCount)
		ops = append(ops, rawOp{offset: ls, deleted: deleted})
		removals = append(removals, removal{origOff: ls, count: delCount})
	}
	if len(ops) == 0 {
		return
	}
	// Adjust cursors for removed leading indentation (removals are descending by origOff).
	for i := range d.Cursors {
		c := &d.Cursors[i]
		for _, r := range removals {
			c.Anchor = adjustOffsetAfterDelete(c.Anchor, r.origOff, r.count)
			c.Active = adjustOffsetAfterDelete(c.Active, r.origOff, r.count)
		}
	}
	d.normalizeCursors()
	d.commitUndoGroup(ops, before, cloneSelections(d.Cursors), editKindOther, false)
}

func adjustOffsetAfterDelete(off, delStart, delLen int) int {
	if off <= delStart {
		return off
	}
	if off <= delStart+delLen {
		return delStart
	}
	return off - delLen
}

// SelectedText returns all non-empty selections joined with '\n'.
func (d *Document) SelectedText() string {
	var parts []string
	for _, c := range d.Cursors {
		if !c.Empty() {
			parts = append(parts, d.pt.Slice(c.Start(), c.End()))
		}
	}
	return strings.Join(parts, "\n")
}

// Copy returns the selected text (or current line if all cursors are collapsed).
func (d *Document) Copy() string {
	if sel := d.SelectedText(); sel != "" {
		return sel
	}
	line, _ := d.PrimaryLineCol()
	return d.pt.Line(line)
}

// Cut removes and returns the selected text. Returns "" if ReadOnly or nothing is selected.
func (d *Document) Cut() string {
	if d.ReadOnly {
		return ""
	}
	sel := d.SelectedText()
	if sel == "" {
		return ""
	}
	repls := make([]string, len(d.Cursors))
	d.replaceSelections(repls, editKindOther, false)
	return sel
}

// Paste inserts text at every cursor. When multiple cursors are active and the pasted text has
// the exact same number of lines as cursors, each cursor receives its corresponding line!
func (d *Document) Paste(text string) {
	if d.ReadOnly || text == "" {
		return
	}
	text = normalizeLineEndings(text)
	if len(d.Cursors) > 1 {
		parts := strings.Split(text, "\n")
		if len(parts) == len(d.Cursors) {
			d.replaceSelections(parts, editKindOther, false)
			return
		}
	}
	repls := make([]string, len(d.Cursors))
	for i := range repls {
		repls[i] = text
	}
	d.replaceSelections(repls, editKindOther, false)
}

// Undo reverts the most recent edit transaction and restores pre-edit cursors.
func (d *Document) Undo() bool {
	if d.ReadOnly || len(d.undoStack) == 0 {
		return false
	}
	grp := d.undoStack[len(d.undoStack)-1]
	d.undoStack = d.undoStack[:len(d.undoStack)-1]

	for i := len(grp.ops) - 1; i >= 0; i-- {
		op := grp.ops[i]
		if len(op.inserted) > 0 {
			d.pt.Delete(op.offset, len(op.inserted))
		}
		if len(op.deleted) > 0 {
			d.pt.Insert(op.offset, op.deleted)
		}
	}
	d.Cursors = cloneSelections(grp.beforeCursors)
	d.redoStack = append(d.redoStack, grp)
	d.version++
	d.groupBroken = true
	d.resetPreferredCols()
	return true
}

// Redo re-applies the most recently undone edit transaction and restores post-edit cursors.
func (d *Document) Redo() bool {
	if d.ReadOnly || len(d.redoStack) == 0 {
		return false
	}
	grp := d.redoStack[len(d.redoStack)-1]
	d.redoStack = d.redoStack[:len(d.redoStack)-1]

	for _, op := range grp.ops {
		if len(op.deleted) > 0 {
			d.pt.Delete(op.offset, len(op.deleted))
		}
		if len(op.inserted) > 0 {
			d.pt.Insert(op.offset, op.inserted)
		}
	}
	d.Cursors = cloneSelections(grp.afterCursors)
	d.undoStack = append(d.undoStack, grp)
	d.version++
	d.groupBroken = true
	d.resetPreferredCols()
	return true
}

func (d *Document) replaceSelections(repls []string, kind editKind, canCoalesce bool) {
	d.replaceSelectionsWithBefore(cloneSelections(d.Cursors), repls, kind, canCoalesce)
}

func (d *Document) replaceSelectionsWithBefore(before []Selection, repls []string, kind editKind, canCoalesce bool) {
	if len(d.Cursors) == 0 {
		return
	}
	d.normalizeCursors()
	n := len(d.Cursors)
	if len(repls) != n {
		// Re-pad if normalizeCursors merged overlapping selections.
		base := ""
		if len(repls) > 0 {
			base = repls[0]
		}
		repls = make([]string, n)
		for i := range repls {
			repls[i] = base
		}
	}

	orig := cloneSelections(d.Cursors)
	ops := make([]rawOp, 0, n)

	// Apply edits in descending byte offset order so earlier offsets stay valid.
	for i := n - 1; i >= 0; i-- {
		s := orig[i].Start()
		e := orig[i].End()
		ins := repls[i]
		del := ""
		if e > s {
			del = d.pt.Slice(s, e)
			d.pt.Delete(s, e-s)
		}
		if ins != "" {
			d.pt.Insert(s, ins)
		}
		if del != "" || ins != "" {
			ops = append(ops, rawOp{offset: s, deleted: del, inserted: ins})
		}
	}
	if len(ops) == 0 {
		return
	}

	// Compute resulting collapsed caret positions in a single forward cumulative-delta pass.
	nextCursors := make([]Selection, n)
	cumDelta := 0
	for i := 0; i < n; i++ {
		s := orig[i].Start()
		e := orig[i].End()
		pos := s + cumDelta + len(repls[i])
		nextCursors[i] = Selection{Anchor: pos, Active: pos}
		cumDelta += len(repls[i]) - (e - s)
	}
	d.Cursors = nextCursors
	d.normalizeCursors()
	d.commitUndoGroup(ops, before, cloneSelections(d.Cursors), kind, canCoalesce)
}

func (d *Document) commitUndoGroup(ops []rawOp, before, after []Selection, kind editKind, canCoalesce bool) {
	now := d.nowFn()
	if canCoalesce && !d.groupBroken && len(d.undoStack) > 0 &&
		d.lastEditKind == kind && now.Sub(d.lastEditTime) <= undoCoalesceWindow {
		top := &d.undoStack[len(d.undoStack)-1]
		top.ops = append(top.ops, ops...)
		top.afterCursors = after
	} else {
		d.undoStack = append(d.undoStack, undoGroup{
			ops:           ops,
			beforeCursors: before,
			afterCursors:  after,
		})
		if len(d.undoStack) > maxUndoGroups {
			d.undoStack = d.undoStack[len(d.undoStack)-maxUndoGroups:]
		}
	}
	d.redoStack = nil
	d.version++
	d.lastEditTime = now
	d.lastEditKind = kind
	d.groupBroken = !canCoalesce
	d.resetPreferredCols()
}

func (d *Document) normalizeCursors() {
	if len(d.Cursors) == 0 {
		d.Cursors = []Selection{{}}
		return
	}
	docLen := d.pt.Len()
	for i := range d.Cursors {
		d.Cursors[i].Anchor = clampOff(d.Cursors[i].Anchor, docLen)
		d.Cursors[i].Active = clampOff(d.Cursors[i].Active, docLen)
	}
	if len(d.Cursors) == 1 {
		return
	}
	slices.SortStableFunc(d.Cursors, func(a, b Selection) int {
		if a.Start() != b.Start() {
			return a.Start() - b.Start()
		}
		return a.End() - b.End()
	})
	merged := d.Cursors[:1]
	for _, cur := range d.Cursors[1:] {
		prev := &merged[len(merged)-1]
		if cur.Start() < prev.End() || (cur.Start() == prev.End() && (cur.Empty() || prev.Empty())) {
			// Merge overlapping selections or identical carets.
			s := min(prev.Start(), cur.Start())
			e := max(prev.End(), cur.End())
			if prev.Active >= prev.Anchor {
				*prev = Selection{Anchor: s, Active: e}
			} else {
				*prev = Selection{Anchor: e, Active: s}
			}
		} else {
			merged = append(merged, cur)
		}
	}
	d.Cursors = merged
}

func (d *Document) resetPreferredCols() {
	if cap(d.preferredCols) >= len(d.Cursors) {
		d.preferredCols = d.preferredCols[:len(d.Cursors)]
	} else {
		d.preferredCols = make([]int, len(d.Cursors))
	}
	for i := range d.preferredCols {
		d.preferredCols[i] = -1
	}
}

func (d *Document) selectedLines() []int {
	seen := make(map[int]struct{}, len(d.Cursors))
	var lines []int
	for _, c := range d.Cursors {
		startLine, _ := d.pt.PositionAt(c.Start())
		endOff := c.End()
		endLine, endCol := d.pt.PositionAt(endOff)
		// If selection ends cleanly at column 0 of the next line, don't include that trailing line.
		if !c.Empty() && endCol == 0 && endLine > startLine {
			endLine--
		}
		for ln := startLine; ln <= endLine; ln++ {
			if _, ok := seen[ln]; !ok {
				seen[ln] = struct{}{}
				lines = append(lines, ln)
			}
		}
	}
	slices.Sort(lines)
	return lines
}

func (d *Document) wordBoundsAt(byteOffset int) (int, int) {
	line, _ := d.pt.PositionAt(byteOffset)
	ls, le := d.pt.LineBounds(line)
	if ls == le {
		return ls, ls
	}
	txt := d.pt.Slice(ls, le)
	rel := byteOffset - ls
	if rel >= len(txt) {
		_, sz := utf8.DecodeLastRuneInString(txt)
		rel = max(0, len(txt)-sz)
	}
	r, _ := utf8.DecodeRuneInString(txt[rel:])
	kind := runeClass(r)

	start := rel
	for start > 0 {
		pr, sz := utf8.DecodeLastRuneInString(txt[:start])
		if runeClass(pr) != kind {
			break
		}
		start -= sz
	}
	end := rel
	for end < len(txt) {
		nr, sz := utf8.DecodeRuneInString(txt[end:])
		if runeClass(nr) != kind {
			break
		}
		end += sz
	}
	return ls + start, ls + end
}

func (d *Document) prevWordBoundary(byteOffset int) int {
	if byteOffset <= 0 {
		return 0
	}
	off := d.pt.PrevRuneOffset(byteOffset)
	line, _ := d.pt.PositionAt(off)
	ls, _ := d.pt.LineBounds(line)
	if off < ls {
		return ls
	}
	txt := d.pt.Slice(ls, byteOffset)
	pos := len(txt)
	// Skip trailing whitespace first.
	for pos > 0 {
		r, sz := utf8.DecodeLastRuneInString(txt[:pos])
		if !unicode.IsSpace(r) {
			break
		}
		pos -= sz
	}
	if pos == 0 {
		return ls
	}
	r, sz := utf8.DecodeLastRuneInString(txt[:pos])
	cls := runeClass(r)
	pos -= sz
	for pos > 0 {
		pr, psz := utf8.DecodeLastRuneInString(txt[:pos])
		if runeClass(pr) != cls {
			break
		}
		pos -= psz
	}
	return ls + pos
}

func (d *Document) nextWordBoundary(byteOffset int) int {
	docLen := d.pt.Len()
	if byteOffset >= docLen {
		return docLen
	}
	line, _ := d.pt.PositionAt(byteOffset)
	_, le := d.pt.LineBounds(line)
	if byteOffset >= le {
		return min(docLen, le+1)
	}
	txt := d.pt.Slice(byteOffset, le)
	pos := 0
	r, sz := utf8.DecodeRuneInString(txt[pos:])
	cls := runeClass(r)
	pos += sz
	for pos < len(txt) {
		nr, nsz := utf8.DecodeRuneInString(txt[pos:])
		if runeClass(nr) != cls {
			break
		}
		pos += nsz
	}
	for pos < len(txt) {
		nr, nsz := utf8.DecodeRuneInString(txt[pos:])
		if !unicode.IsSpace(nr) {
			break
		}
		pos += nsz
	}
	return byteOffset + pos
}

func runeClass(r rune) uint8 {
	switch {
	case unicode.IsSpace(r):
		return 0
	case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
		return 1
	default:
		return 2
	}
}

func cloneSelections(in []Selection) []Selection {
	out := make([]Selection, len(in))
	copy(out, in)
	return out
}

func clampOff(off, maxOff int) int {
	if off < 0 {
		return 0
	}
	if off > maxOff {
		return maxOff
	}
	return off
}

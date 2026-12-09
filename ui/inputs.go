package ui

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui/editor"
)

// TextInputProps configures a single-line editable text field with hardware cursor & scroll.
type TextInputProps struct {
	Value       string
	Placeholder string
	Prefix      string
	Password    bool
	FocusID     string
	AutoFocus   bool
	TestID      string
	Style       style.Style
	OnChange    func(string)
	OnSubmit    func(string)
}

// TextInput renders a crisp single-line input supporting cursor movement, word jumps,
// paste, placeholder text, focus ring, and horizontal scrolling.
func TextInput(props TextInputProps) matrix.Node {
	return matrix.FC(textInputComponent, props)
}

type editSnapshot struct {
	text   string
	cursor int // byte offset of the caret in text
}

func textInputComponent(c *matrix.Ctx, p TextInputProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})
	value := p.Value
	segs := segmentClusters(value)
	n := segs.count()
	// The caret is kept as a byte offset and snapped to the enclosing grapheme-cluster
	// boundary, so an externally replaced Value can never leave it inside a cluster.
	cursorByte, setCursorByte := matrix.UseState(c, len(value))
	cursor := segs.boundaryAtOrAfter(cursorByte)
	scrollRef := matrix.UseRef(c, 0) // first visible cluster index (persists across renders)
	undoStack := matrix.UseRef(c, []editSnapshot{})
	redoStack := matrix.UseRef(c, []editSnapshot{})
	onMeasure, rect := matrix.UseMeasure(c)

	setCursor := func(idx int) {
		setCursorByte(segs.off[max(0, min(n, idx))])
	}

	// replace substitutes clusters [from, to) with ins and moves the caret after ins.
	replace := func(from, to int, ins string) {
		a, b := segs.off[from], segs.off[to]
		if a == b && ins == "" {
			return
		}
		undoStack.Current = append(undoStack.Current, editSnapshot{text: value, cursor: segs.off[cursor]})
		if len(undoStack.Current) > 64 {
			undoStack.Current = undoStack.Current[len(undoStack.Current)-64:]
		}
		redoStack.Current = nil
		setCursorByte(a + len(ins))
		if p.OnChange != nil {
			p.OnChange(value[:a] + ins + value[b:])
		}
	}

	restore := func(from, to *[]editSnapshot) {
		k := len(*from)
		if k == 0 {
			return
		}
		snap := (*from)[k-1]
		*from = (*from)[:k-1]
		*to = append(*to, editSnapshot{text: value, cursor: segs.off[cursor]})
		setCursorByte(snap.cursor)
		if p.OnChange != nil {
			p.OnChange(snap.text)
		}
	}

	// A masked value is a single word: word moves and deletions must not reveal its spaces.
	prevWord := func() int {
		if p.Password {
			return 0
		}
		return segs.prevWord(value, cursor)
	}
	nextWord := func() int {
		if p.Password {
			return n
		}
		return segs.nextWord(value, cursor)
	}

	handleKey := func(ev *matrix.SyntheticKeyEvent) {
		switch {
		case ev.Matches("ctrl+z"):
			ev.StopPropagation()
			restore(&undoStack.Current, &redoStack.Current)
		case ev.Matches("ctrl+y"):
			ev.StopPropagation()
			restore(&redoStack.Current, &undoStack.Current)
		case ev.Key == term.KeyEnter:
			ev.StopPropagation()
			if p.OnSubmit != nil {
				p.OnSubmit(value)
			}
		case ev.Key == term.KeyLeft:
			ev.StopPropagation()
			if cursor > 0 {
				if ev.Mod.Has(term.ModCtrl) || ev.Mod.Has(term.ModAlt) {
					setCursor(prevWord())
				} else {
					setCursor(cursor - 1)
				}
			}
		case ev.Key == term.KeyRight:
			ev.StopPropagation()
			if cursor < n {
				if ev.Mod.Has(term.ModCtrl) || ev.Mod.Has(term.ModAlt) {
					setCursor(nextWord())
				} else {
					setCursor(cursor + 1)
				}
			}
		case ev.Key == term.KeyHome || ev.Matches("ctrl+a"):
			ev.StopPropagation()
			setCursor(0)
		case ev.Key == term.KeyEnd || ev.Matches("ctrl+e"):
			ev.StopPropagation()
			setCursor(n)
		case ev.Matches("ctrl+u"):
			ev.StopPropagation()
			replace(0, cursor, "")
		case ev.Matches("ctrl+w"):
			ev.StopPropagation()
			replace(prevWord(), cursor, "")
		case ev.Key == term.KeyBackspace:
			ev.StopPropagation()
			if cursor > 0 {
				replace(cursor-1, cursor, "")
			}
		case ev.Key == term.KeyDelete:
			ev.StopPropagation()
			if cursor < n {
				replace(cursor, cursor+1, "")
			}
		case ev.Key == term.KeySpace && ev.Mod == term.ModNone:
			ev.StopPropagation()
			replace(cursor, cursor, " ")
		case ev.Key == term.KeyRune && !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt):
			ev.StopPropagation()
			replace(cursor, cursor, sanitizeSingleLine(string(ev.Rune)))
		}
	}

	handlePaste := func(ev term.PasteEvent) {
		replace(cursor, cursor, sanitizeSingleLine(ev.Text))
	}

	st := p.Style
	if !st.BG.IsSet() {
		st.BG = th.SurfaceElevated
	}
	if st.Border == style.BorderNone {
		st.Border = th.BorderPreset
	}
	if focus.Focused {
		st.BorderColor = th.BorderFocused
	} else if !st.BorderColor.IsSet() {
		st.BorderColor = th.Border
	}
	if st.Height.IsAuto() {
		st.Height = style.Cells(3)
	}
	st.FlexDirection = style.Row
	st.Padding = style.PadXY(1, 0)
	if st.MouseShape == style.MouseShapeAuto {
		st.MouseShape = style.MouseShapeText
	}
	st.Gap = 1
	st.NoShrink = true

	// Visible window, measured in display cells over grapheme clusters.
	prefixW := term.StringWidth(p.Prefix)
	if prefixW > 0 {
		prefixW++ // gap
	}
	availW := 32 // unmeasured first layout pass only
	if rect.W > 0 {
		availW = max(1, rect.W-st.BorderInsets().Horizontal()-st.Padding.Horizontal()-prefixW)
	}
	var disp string
	var dsegs lineClusters
	if p.Password {
		disp = strings.Repeat("•", n)
		dsegs = segmentClusters(disp)
	} else {
		disp, dsegs = displayClusters(value, segs)
	}
	start := max(0, min(n, scrollRef.Current))
	if cursor < start {
		start = cursor
	}
	for start < cursor && dsegs.col[cursor]-dsegs.col[start] > availW-1 {
		start++ // keep the caret cell inside the window
	}
	for start > 0 && dsegs.col[n]-dsegs.col[start-1] <= availW-1 {
		start-- // use free space on the right to reveal hidden text on the left
	}
	scrollRef.Current = start
	end := start
	for end < n && dsegs.col[end+1]-dsegs.col[start] <= availW {
		end++
	}

	visibleText := ""
	textColor := th.TextPrimary
	if n == 0 {
		visibleText = p.Placeholder
		textColor = th.TextMuted
	} else {
		visibleText = disp[dsegs.off[start]:dsegs.off[end]]
	}

	var cursorReq matrix.CursorRequest
	if focus.Focused {
		cursorReq = matrix.CursorRequest{
			Active: true,
			X:      prefixW + dsegs.col[cursor] - dsegs.col[start],
			Y:      0,
			Shape:  term.CursorBar,
		}
	}

	var prefixNode matrix.Node
	if p.Prefix != "" {
		prefixNode = matrix.Text(p.Prefix, style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true})
	}

	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style:     st,
			Cursor:    cursorReq,
			OnLayout:  onMeasure,
			Handlers: matrix.EventHandlers{
				OnKeyDown: handleKey,
				OnPaste:   handlePaste,
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					setCursor(dsegs.indexAtCol(dsegs.col[start]+ev.LocalX-prefixW, start))
				},
			},
		},
		prefixNode,
		matrix.Text(visibleText, style.Style{
			FG:       textColor,
			FlexGrow: 1,
			TextWrap: style.WrapTruncate,
		}),
	)
}

// TextAreaProps configures a multi-line editable code/text view backed by the Piece-Table editor engine.
type TextAreaProps struct {
	Value         string
	Document      *editor.Document // Optional direct Piece-Table Document for zero-copy large-file editing
	LineNumbers   bool
	SoftWrap      bool
	ReadOnly      bool
	TabSize       int  // Width of a tab stop in cells (the editor's default when 0)
	TabIndents    bool // Tab inserts indentation instead of moving focus to the next widget
	FocusID       string
	AutoFocus     bool
	TestID        string
	Style         style.Style
	HighlightLine func(lineIdx int, text string) style.Color
	Highlighter   editor.Highlighter
	Diagnostics   []editor.Diagnostic
	GutterMarks   map[int]editor.GutterMark
	OnChange      func(string)
	OnCursor      func(line, runeCol int) // Called when the primary caret moves
}

// TextArea renders a multi-line scrollable text/code editor powered by the O(log N) Piece-Table
// engine, supporting selections, multi-cursor, grouped undo/redo, soft-wrap, inline regex
// Find & Replace, diagnostics, and mouse drag/double/triple-click selection.
func TextArea(props TextAreaProps) matrix.Node {
	hl := props.Highlighter
	if hl == nil && props.HighlightLine != nil {
		fn := props.HighlightLine
		hl = editor.HighlighterFunc(func(lineIdx int, text string) []editor.TokenSpan {
			if col := fn(lineIdx, text); col.IsSet() {
				return []editor.TokenSpan{{Start: 0, End: len(text), FG: col}}
			}
			return nil
		})
	}
	return editor.CodeEditor(editor.Props{
		Document:    props.Document,
		Value:       props.Value,
		OnChange:    props.OnChange,
		OnCursor:    props.OnCursor,
		ReadOnly:    props.ReadOnly,
		LineNumbers: props.LineNumbers,
		SoftWrap:    props.SoftWrap,
		TabSize:     props.TabSize,
		TabIndents:  props.TabIndents,
		Highlighter: hl,
		Diagnostics: props.Diagnostics,
		GutterMarks: props.GutterMarks,
		FocusID:     props.FocusID,
		AutoFocus:   props.AutoFocus,
		Style:       props.Style,
		TestID:      props.TestID,
	})
}

// lineClusters is the grapheme-cluster segmentation of a single line of text: cluster i spans
// bytes [off[i], off[i+1]) and display columns [col[i], col[i+1]).
type lineClusters struct {
	off []int
	col []int
}

func segmentClusters(s string) lineClusters {
	if isPrintableASCII(s) {
		idx := make([]int, len(s)+1)
		for i := range idx {
			idx[i] = i
		}
		return lineClusters{off: idx, col: idx}
	}
	lc := lineClusters{off: make([]int, 1, len(s)+1), col: make([]int, 1, len(s)+1)}
	gr := uniseg.NewGraphemes(s)
	w := 0
	for gr.Next() {
		_, to := gr.Positions()
		w += gr.Width()
		lc.off = append(lc.off, to)
		lc.col = append(lc.col, w)
	}
	return lc
}

// displayClusters returns the text a single-line field draws for s, with its segmentation (the
// same clusters as segs): a cluster that is a control character (a tab, a line break, ESC) is
// drawn as one blank cell, so the caret and click positions match the screen.
func displayClusters(s string, segs lineClusters) (string, lineClusters) {
	if isPrintableASCII(s) || !strings.ContainsFunc(s, unicode.IsControl) {
		return s, segs
	}
	var sb strings.Builder
	sb.Grow(len(s))
	d := lineClusters{off: make([]int, 1, len(segs.off)), col: make([]int, 1, len(segs.col))}
	for i := range segs.count() {
		cl, w := s[segs.off[i]:segs.off[i+1]], segs.col[i+1]-segs.col[i]
		if r, _ := utf8.DecodeRuneInString(cl); unicode.IsControl(r) {
			cl, w = " ", 1
		}
		sb.WriteString(cl)
		d.off = append(d.off, sb.Len())
		d.col = append(d.col, d.col[i]+w)
	}
	return sb.String(), d
}

func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func (lc lineClusters) count() int { return len(lc.off) - 1 }

// boundaryAtOrAfter returns the index of the first cluster boundary at or after byte b.
func (lc lineClusters) boundaryAtOrAfter(b int) int {
	return min(lc.count(), sort.SearchInts(lc.off, b))
}

// indexAtCol maps a display column to the nearest caret position (clusters split at their
// midpoint), never left of minIdx.
func (lc lineClusters) indexAtCol(col, minIdx int) int {
	n := lc.count()
	if col <= lc.col[minIdx] {
		return minIdx
	}
	if col >= lc.col[n] {
		return n
	}
	i := sort.SearchInts(lc.col, col+1) - 1
	if w := lc.col[i+1] - lc.col[i]; col-lc.col[i] >= (w+1)/2 {
		return i + 1
	}
	return i
}

func (lc lineClusters) isSpace(s string, i int) bool {
	r, _ := utf8.DecodeRuneInString(s[lc.off[i]:])
	return unicode.IsSpace(r)
}

func (lc lineClusters) prevWord(s string, pos int) int {
	for pos > 0 && lc.isSpace(s, pos-1) {
		pos--
	}
	for pos > 0 && !lc.isSpace(s, pos-1) {
		pos--
	}
	return pos
}

func (lc lineClusters) nextWord(s string, pos int) int {
	n := lc.count()
	for pos < n && !lc.isSpace(s, pos) {
		pos++
	}
	for pos < n && lc.isSpace(s, pos) {
		pos++
	}
	return pos
}

// sanitizeSingleLine prepares text for a single-line field: line breaks and tabs become
// spaces and all other C0/C1 control characters (ESC, NUL, ...) are dropped.
func sanitizeSingleLine(s string) string {
	clean := true
	for _, r := range s {
		if unicode.IsControl(r) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			sb.WriteByte(' ')
		case unicode.IsControl(r):
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

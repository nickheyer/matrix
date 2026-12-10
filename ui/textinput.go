package ui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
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

package ui

import (
	"strings"
	"unicode"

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
	cursor int
	row    int
	col    int
}

func textInputComponent(c *matrix.Ctx, p TextInputProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})
	runes := []rune(p.Value)
	cursor, setCursor := matrix.UseState(c, len(runes))
	undoStack := matrix.UseRef(c, []editSnapshot{})
	redoStack := matrix.UseRef(c, []editSnapshot{})
	if cursor > len(runes) {
		cursor = len(runes)
	}
	if cursor < 0 {
		cursor = 0
	}
	onMeasure, rect := matrix.UseMeasure(c)

	setValue := func(nextRunes []rune, nextCur int) {
		undoStack.Current = append(undoStack.Current, editSnapshot{text: p.Value, cursor: cursor})
		if len(undoStack.Current) > 64 {
			undoStack.Current = undoStack.Current[len(undoStack.Current)-64:]
		}
		redoStack.Current = nil
		setCursor(nextCur)
		if p.OnChange != nil {
			p.OnChange(string(nextRunes))
		}
	}

	handleKey := func(ev *matrix.SyntheticKeyEvent) {
		switch {
		case ev.Matches("ctrl+z"):
			ev.StopPropagation()
			if n := len(undoStack.Current); n > 0 {
				snap := undoStack.Current[n-1]
				undoStack.Current = undoStack.Current[:n-1]
				redoStack.Current = append(redoStack.Current, editSnapshot{text: p.Value, cursor: cursor})
				setCursor(snap.cursor)
				if p.OnChange != nil {
					p.OnChange(snap.text)
				}
			}
		case ev.Matches("ctrl+y"):
			ev.StopPropagation()
			if n := len(redoStack.Current); n > 0 {
				snap := redoStack.Current[n-1]
				redoStack.Current = redoStack.Current[:n-1]
				undoStack.Current = append(undoStack.Current, editSnapshot{text: p.Value, cursor: cursor})
				setCursor(snap.cursor)
				if p.OnChange != nil {
					p.OnChange(snap.text)
				}
			}
		case ev.Key == term.KeyEnter:
			ev.StopPropagation()
			if p.OnSubmit != nil {
				p.OnSubmit(p.Value)
			}
		case ev.Key == term.KeyLeft:
			ev.StopPropagation()
			if cursor > 0 {
				if ev.Mod.Has(term.ModCtrl) || ev.Mod.Has(term.ModAlt) {
					setCursor(prevWordBoundary(runes, cursor))
				} else {
					setCursor(cursor - 1)
				}
			}
		case ev.Key == term.KeyRight:
			ev.StopPropagation()
			if cursor < len(runes) {
				if ev.Mod.Has(term.ModCtrl) || ev.Mod.Has(term.ModAlt) {
					setCursor(nextWordBoundary(runes, cursor))
				} else {
					setCursor(cursor + 1)
				}
			}
		case ev.Key == term.KeyHome || ev.Matches("ctrl+a"):
			ev.StopPropagation()
			setCursor(0)
		case ev.Key == term.KeyEnd || ev.Matches("ctrl+e"):
			ev.StopPropagation()
			setCursor(len(runes))
		case ev.Matches("ctrl+u"):
			ev.StopPropagation()
			setValue(runes[cursor:], 0)
		case ev.Matches("ctrl+w"):
			ev.StopPropagation()
			b := prevWordBoundary(runes, cursor)
			next := append(append([]rune{}, runes[:b]...), runes[cursor:]...)
			setValue(next, b)
		case ev.Key == term.KeyBackspace:
			ev.StopPropagation()
			if cursor > 0 {
				next := append(append([]rune{}, runes[:cursor-1]...), runes[cursor:]...)
				setValue(next, cursor-1)
			}
		case ev.Key == term.KeyDelete:
			ev.StopPropagation()
			if cursor < len(runes) {
				next := append(append([]rune{}, runes[:cursor]...), runes[cursor+1:]...)
				setValue(next, cursor)
			}
		case ev.Key == term.KeySpace && ev.Mod == term.ModNone:
			ev.StopPropagation()
			next := insertRunes(runes, cursor, []rune{' '})
			setValue(next, cursor+1)
		case ev.Key == term.KeyRune && !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt):
			ev.StopPropagation()
			next := insertRunes(runes, cursor, []rune{ev.Rune})
			setValue(next, cursor+1)
		}
	}

	handlePaste := func(ev term.PasteEvent) {
		clean := strings.ReplaceAll(strings.ReplaceAll(ev.Text, "\r", ""), "\n", " ")
		ins := []rune(clean)
		next := insertRunes(runes, cursor, ins)
		setValue(next, cursor+len(ins))
	}

	// Compute visible slice based on measured inner width.
	prefixW := term.StringWidth(p.Prefix)
	if prefixW > 0 {
		prefixW++ // gap
	}
	availW := rect.W - 4 - prefixW
	if availW < 8 {
		availW = 32
	}
	scrollOffset := 0
	if cursor >= availW {
		scrollOffset = cursor - availW + 1
	}

	displayRunes := runes
	if p.Password {
		displayRunes = make([]rune, len(runes))
		for i := range displayRunes {
			displayRunes[i] = '•'
		}
	}
	visibleText := ""
	textColor := th.TextPrimary
	if len(displayRunes) == 0 {
		visibleText = p.Placeholder
		textColor = th.TextMuted
	} else {
		end := scrollOffset + availW
		if end > len(displayRunes) {
			end = len(displayRunes)
		}
		if scrollOffset < len(displayRunes) {
			visibleText = string(displayRunes[scrollOffset:end])
		}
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
	st.Gap = 1
	st.NoShrink = true

	var cursorReq matrix.CursorRequest
	if focus.Focused {
		cursorReq = matrix.CursorRequest{
			Active: true,
			X:      prefixW + (cursor - scrollOffset),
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
					clickedPos := scrollOffset + (ev.LocalX - prefixW)
					clickedPos = max(0, min(len(runes), clickedPos))
					setCursor(clickedPos)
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
	FocusID       string
	Style         style.Style
	HighlightLine func(lineIdx int, text string) style.Color
	Highlighter   editor.Highlighter
	Diagnostics   []editor.Diagnostic
	GutterMarks   map[int]editor.GutterMark
	OnChange      func(string)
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
		ReadOnly:    props.ReadOnly,
		LineNumbers: props.LineNumbers,
		SoftWrap:    props.SoftWrap,
		Highlighter: hl,
		Diagnostics: props.Diagnostics,
		GutterMarks: props.GutterMarks,
		FocusID:     props.FocusID,
		Style:       props.Style,
	})
}

func insertRunes(src []rune, idx int, ins []rune) []rune {
	if idx < 0 {
		idx = 0
	}
	if idx > len(src) {
		idx = len(src)
	}
	out := make([]rune, 0, len(src)+len(ins))
	out = append(out, src[:idx]...)
	out = append(out, ins...)
	out = append(out, src[idx:]...)
	return out
}

func prevWordBoundary(r []rune, pos int) int {
	i := pos
	for i > 0 && unicode.IsSpace(r[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(r[i-1]) {
		i--
	}
	return i
}

func nextWordBoundary(r []rune, pos int) int {
	i := pos
	for i < len(r) && !unicode.IsSpace(r[i]) {
		i++
	}
	for i < len(r) && unicode.IsSpace(r[i]) {
		i++
	}
	return i
}

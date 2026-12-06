package ui

import (
	"fmt"
	"strings"
	"unicode"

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

// TextAreaProps configures a multi-line editable code/text view with line numbers & scrolling.
type TextAreaProps struct {
	Value           string
	LineNumbers     bool
	ReadOnly        bool
	FocusID         string
	Style           style.Style
	HighlightLine   func(lineIdx int, text string) style.Color
	OnChange        func(string)
}

// TextArea renders a multi-line scrollable text/code editor with line numbers and cursor navigation.
func TextArea(props TextAreaProps) matrix.Node {
	return matrix.FC(textAreaComponent, props)
}

func textAreaComponent(c *matrix.Ctx, p TextAreaProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	lines := strings.Split(p.Value, "\n")
	if len(lines) == 0 {
		lines = []string{""}
	}

	curRow, setCurRow := matrix.UseState(c, 0)
	curCol, setCurCol := matrix.UseState(c, 0)
	scrollY, setScrollY := matrix.UseState(c, 0)
	scrollX, setScrollX := matrix.UseState(c, 0)
	undoStack := matrix.UseRef(c, []editSnapshot{})
	redoStack := matrix.UseRef(c, []editSnapshot{})
	onMeasure, rect := matrix.UseMeasure(c)

	if curRow >= len(lines) {
		curRow = len(lines) - 1
	}
	if curRow < 0 {
		curRow = 0
	}
	lineRunes := []rune(lines[curRow])
	if curCol > len(lineRunes) {
		curCol = len(lineRunes)
	}

	gutterW := 0
	if p.LineNumbers {
		gutterW = len(fmt.Sprintf("%d", len(lines))) + 2
	}

	insetH := p.Style.BorderInsets().Vertical() + p.Style.Padding.Vertical()
	insetW := p.Style.BorderInsets().Horizontal() + p.Style.Padding.Horizontal()
	viewH := max(1, rect.H-insetH)
	viewW := max(8, rect.W-insetW-gutterW-1) // reserve 1 col for optional scrollbar
	maxScroll := max(0, len(lines)-viewH)
	if scrollY > maxScroll {
		scrollY = maxScroll
	}
	if scrollY < 0 {
		scrollY = 0
	}
	if scrollX < 0 {
		scrollX = 0
	}

	ensureVisible := func(row, col int) {
		if row < scrollY {
			setScrollY(row)
		} else if row >= scrollY+viewH {
			setScrollY(min(maxScroll, row-viewH+1))
		}
		if col < scrollX {
			setScrollX(col)
		} else if col >= scrollX+viewW {
			setScrollX(col - viewW + 1)
		}
	}

	emit := func(nextLines []string, nr, nc int) {
		undoStack.Current = append(undoStack.Current, editSnapshot{text: p.Value, row: curRow, col: curCol})
		if len(undoStack.Current) > 64 {
			undoStack.Current = undoStack.Current[len(undoStack.Current)-64:]
		}
		redoStack.Current = nil
		setCurRow(nr)
		setCurCol(nc)
		ensureVisible(nr, nc)
		if p.OnChange != nil {
			p.OnChange(strings.Join(nextLines, "\n"))
		}
	}

	handleKey := func(ev *matrix.SyntheticKeyEvent) {
		if !p.ReadOnly && ev.Matches("ctrl+z") {
			ev.StopPropagation()
			if n := len(undoStack.Current); n > 0 {
				snap := undoStack.Current[n-1]
				undoStack.Current = undoStack.Current[:n-1]
				redoStack.Current = append(redoStack.Current, editSnapshot{text: p.Value, row: curRow, col: curCol})
				setCurRow(snap.row)
				setCurCol(snap.col)
				ensureVisible(snap.row, snap.col)
				if p.OnChange != nil {
					p.OnChange(snap.text)
				}
			}
			return
		}
		if !p.ReadOnly && ev.Matches("ctrl+y") {
			ev.StopPropagation()
			if n := len(redoStack.Current); n > 0 {
				snap := redoStack.Current[n-1]
				redoStack.Current = redoStack.Current[:n-1]
				undoStack.Current = append(undoStack.Current, editSnapshot{text: p.Value, row: curRow, col: curCol})
				setCurRow(snap.row)
				setCurCol(snap.col)
				ensureVisible(snap.row, snap.col)
				if p.OnChange != nil {
					p.OnChange(snap.text)
				}
			}
			return
		}
		switch ev.Key {
		case term.KeyUp:
			ev.StopPropagation()
			if curRow > 0 {
				nr := curRow - 1
				nc := min(curCol, len([]rune(lines[nr])))
				setCurRow(nr)
				setCurCol(nc)
				ensureVisible(nr, nc)
			}
		case term.KeyDown:
			ev.StopPropagation()
			if curRow < len(lines)-1 {
				nr := curRow + 1
				nc := min(curCol, len([]rune(lines[nr])))
				setCurRow(nr)
				setCurCol(nc)
				ensureVisible(nr, nc)
			}
		case term.KeyLeft:
			ev.StopPropagation()
			if curCol > 0 {
				nc := curCol - 1
				setCurCol(nc)
				ensureVisible(curRow, nc)
			} else if curRow > 0 {
				nr := curRow - 1
				nc := len([]rune(lines[nr]))
				setCurRow(nr)
				setCurCol(nc)
				ensureVisible(nr, nc)
			}
		case term.KeyRight:
			ev.StopPropagation()
			if curCol < len(lineRunes) {
				nc := curCol + 1
				setCurCol(nc)
				ensureVisible(curRow, nc)
			} else if curRow < len(lines)-1 {
				nr := curRow + 1
				setCurRow(nr)
				setCurCol(0)
				ensureVisible(nr, 0)
			}
		case term.KeyPageUp:
			ev.StopPropagation()
			nr := max(0, curRow-viewH)
			setCurRow(nr)
			setScrollY(max(0, scrollY-viewH))
		case term.KeyPageDown:
			ev.StopPropagation()
			nr := min(len(lines)-1, curRow+viewH)
			setCurRow(nr)
			setScrollY(min(maxScroll, scrollY+viewH))
		case term.KeyHome:
			ev.StopPropagation()
			setCurCol(0)
			setScrollX(0)
		case term.KeyEnd:
			ev.StopPropagation()
			nc := len(lineRunes)
			setCurCol(nc)
			ensureVisible(curRow, nc)
		case term.KeyEnter:
			if p.ReadOnly {
				return
			}
			ev.StopPropagation()
			before := string(lineRunes[:curCol])
			after := string(lineRunes[curCol:])
			next := make([]string, 0, len(lines)+1)
			next = append(next, lines[:curRow]...)
			next = append(next, before, after)
			next = append(next, lines[curRow+1:]...)
			emit(next, curRow+1, 0)
		case term.KeyBackspace:
			if p.ReadOnly {
				return
			}
			ev.StopPropagation()
			if curCol > 0 {
				nextLine := string(append(append([]rune{}, lineRunes[:curCol-1]...), lineRunes[curCol:]...))
				next := append([]string{}, lines...)
				next[curRow] = nextLine
				emit(next, curRow, curCol-1)
			} else if curRow > 0 {
				prevRunes := []rune(lines[curRow-1])
				merged := string(prevRunes) + lines[curRow]
				next := make([]string, 0, len(lines)-1)
				next = append(next, lines[:curRow-1]...)
				next = append(next, merged)
				next = append(next, lines[curRow+1:]...)
				emit(next, curRow-1, len(prevRunes))
			}
		case term.KeySpace:
			if p.ReadOnly || ev.Mod != term.ModNone {
				return
			}
			ev.StopPropagation()
			next := append([]string{}, lines...)
			next[curRow] = string(insertRunes(lineRunes, curCol, []rune{' '}))
			emit(next, curRow, curCol+1)
		case term.KeyRune:
			if p.ReadOnly || ev.Mod.Has(term.ModCtrl) || ev.Mod.Has(term.ModAlt) {
				return
			}
			ev.StopPropagation()
			next := append([]string{}, lines...)
			next[curRow] = string(insertRunes(lineRunes, curCol, []rune{ev.Rune}))
			emit(next, curRow, curCol+1)
		}
	}

	handlePaste := func(ev term.PasteEvent) {
		if p.ReadOnly || ev.Text == "" {
			return
		}
		clean := strings.ReplaceAll(ev.Text, "\r\n", "\n")
		clean = strings.ReplaceAll(clean, "\r", "\n")
		parts := strings.Split(clean, "\n")
		before := string(lineRunes[:curCol])
		after := string(lineRunes[curCol:])
		if len(parts) == 1 {
			next := append([]string{}, lines...)
			next[curRow] = before + parts[0] + after
			emit(next, curRow, curCol+len([]rune(parts[0])))
			return
		}
		next := make([]string, 0, len(lines)+len(parts)-1)
		next = append(next, lines[:curRow]...)
		next = append(next, before+parts[0])
		next = append(next, parts[1:len(parts)-1]...)
		lastPart := parts[len(parts)-1]
		next = append(next, lastPart+after)
		next = append(next, lines[curRow+1:]...)
		emit(next, curRow+len(parts)-1, len([]rune(lastPart)))
	}

	visibleRows := make([]matrix.Node, 0, viewH)
	endRow := min(len(lines), scrollY+viewH)
	for i := scrollY; i < endRow; i++ {
		rowIdx := i
		isActive := focus.Focused && rowIdx == curRow
		rowBG := style.NoColor
		if isActive {
			rowBG = th.SurfaceHover
		}
		fg := th.TextPrimary
		if p.HighlightLine != nil {
			if col := p.HighlightLine(rowIdx, lines[rowIdx]); col.IsSet() {
				fg = col
			}
		}
		var gutter matrix.Node
		if p.LineNumbers {
			numFG := th.TextMuted
			if isActive {
				numFG = th.Accent
			}
			gutter = matrix.Text(
				fmt.Sprintf("%*d ", gutterW-1, rowIdx+1),
				style.Style{FG: numFG, Width: style.Cells(gutterW), NoShrink: true},
			)
		}
		// Slice horizontally according to scrollX so long lines pan smoothly.
		rLine := []rune(lines[rowIdx])
		visLine := ""
		if scrollX < len(rLine) {
			visLine = string(rLine[scrollX:])
		}
		visibleRows = append(visibleRows, matrix.Row(
			matrix.HostProps{
				Style: style.Style{BG: rowBG, Height: style.Cells(1), NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						col := scrollX + max(0, ev.LocalX-gutterW)
						col = min(len(rLine), col)
						setCurRow(rowIdx)
						setCurCol(col)
					},
				},
			},
			gutter,
			matrix.Text(visLine, style.Style{FG: fg, FlexGrow: 1, TextWrap: style.WrapTruncate}),
		).WithKey(fmt.Sprintf("ta-%d", rowIdx)))
	}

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
	st.FlexDirection = style.Row
	st.Overflow = style.OverflowHidden

	var cursorReq matrix.CursorRequest
	if focus.Focused && !p.ReadOnly && curRow >= scrollY && curRow < scrollY+viewH && curCol >= scrollX {
		cursorReq = matrix.CursorRequest{
			Active: true,
			X:      gutterW + (curCol - scrollX),
			Y:      curRow - scrollY,
			Shape:  term.CursorBar,
		}
	}

	var scrollbar matrix.Node
	if len(lines) > viewH {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:   scrollY,
			Visible:  viewH,
			Total:    len(lines),
			Focused:  focus.Focused,
			OnScroll: setScrollY,
		})
	}

	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			Style:     st,
			Cursor:    cursorReq,
			OnLayout:  onMeasure,
			Handlers: matrix.EventHandlers{
				OnKeyDown: handleKey,
				OnPaste:   handlePaste,
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					if ev.Action == term.MouseWheelUp {
						setScrollY(max(0, scrollY-3))
					} else if ev.Action == term.MouseWheelDown {
						setScrollY(min(max(0, len(lines)-viewH), scrollY+3))
					}
				},
			},
		},
		matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, visibleRows...),
		scrollbar,
	)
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

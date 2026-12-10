package neo

import (
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/rivo/uniseg"
)

// LabelPlacement controls where a field label is placed relative to the input well.
type LabelPlacement uint8

// LabelPlacement constants position field labels relative to the input control.
const (
	LabelTop LabelPlacement = iota
	LabelInside
	LabelLeft
	LabelRight
)

// InputProps configures a morphonic single-line [Input] field.
type InputProps struct {
	Value          string
	DefaultValue   string
	Controlled     bool // Controlled forces Value to act as the authoritative controlled value even when Value is ""
	Placeholder    string
	Label          string
	LabelPlacement LabelPlacement
	Prefix         string
	Suffix         string
	Before         matrix.Node
	After          matrix.Node

	Clearable bool
	Loading   bool
	Disabled  bool
	ReadOnly  bool
	Skeleton  bool
	Required  bool
	Password  bool

	Validation ValidationState
	Error      string
	Message    string
	Validate   func(string) string

	Name         string
	FormRegister bool

	Elevation  int
	Flat       bool
	Glass      bool
	Tinted     bool
	Borderless bool
	Rounded    Radius
	Color      ColorRole

	Width     style.Dimension
	FocusID   string
	AutoFocus bool
	TestID    string
	Style     style.Style

	OnChange func(string)
	OnSubmit func(string)
	OnClear  func()
}

type editSnap struct {
	text   string
	cursor int
}

// Input renders a morphonic single-line text input with directional inset relief,
// affixes, clear button, validation messaging, hardware cursor, and form integration.
func Input(props InputProps) matrix.Node {
	return matrix.FC(inputComponent, props)
}

func inputComponent(c *matrix.Ctx, p InputProps) matrix.Node {
	th := UseTheme(c)
	form := UseForm(c)
	autoID := matrix.UseId(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus && !p.Disabled})

	initVal := p.Value
	if initVal == "" && p.DefaultValue != "" {
		initVal = p.DefaultValue
	}
	initialRef := matrix.UseRef(c, initVal)
	isControlled := p.Controlled || p.Value != "" || (p.OnChange != nil && p.DefaultValue == "")

	valState, setValState := matrix.UseState(c, initVal)
	prevPropVal := matrix.UseRef(c, p.Value)
	if p.Value != prevPropVal.Current {
		prevPropVal.Current = p.Value
		valState = p.Value
		setValState(p.Value)
	}
	curVal := valState
	if isControlled {
		curVal = p.Value
	}
	valRef := matrix.UseRef(c, curVal)
	valRef.Current = curVal
	onChangeRef := matrix.UseRef(c, p.OnChange)
	onChangeRef.Current = p.OnChange

	runes := []rune(curVal)
	cursor, setCursorState := matrix.UseState(c, len(runes))
	// The caret is a rune index that always sits on a grapheme-cluster boundary.
	clusters := segmentInputClusters(runes, p.Password)
	cursor = clusters.off[clusters.index(max(0, min(len(runes), cursor)))]
	// liveText/liveCursor carry the text and caret as of the last handled event. Several key
	// events can be dispatched before the next render (fast typing, key repeat, bursts), so
	// handlers read these synchronous refs instead of the render-time closure values;
	// otherwise every event in a burst edits the same stale text and keystrokes are lost.
	liveText := matrix.UseRef(c, runes)
	liveText.Current = runes
	liveCursor := matrix.UseRef(c, cursor)
	liveCursor.Current = cursor
	setCursor := func(n int) {
		liveCursor.Current = n
		setCursorState(n)
	}
	touched, setTouched := matrix.UseState(c, false)
	dirty, setDirty := matrix.UseState(c, false)
	internalErr, setInternalErr := matrix.UseState(c, "")
	hovered, setHovered := matrix.UseState(c, false)
	onTextMeasure, textRect := matrix.UseMeasure(c)
	undoStack := matrix.UseRef(c, []editSnap{})

	tick, setTick := matrix.UseState(c, 0)
	spinInterval := time.Duration(0)
	if p.Loading {
		spinInterval = 80 * time.Millisecond
	}
	matrix.UseInterval(c, spinInterval, func() { setTick(tick + 1) })

	runValidate := func(val string) (bool, string) {
		if p.Error != "" {
			return false, p.Error
		}
		if p.Required && strings.TrimSpace(val) == "" {
			return false, "Required"
		}
		if p.Validate != nil {
			if msg := p.Validate(val); msg != "" {
				return false, msg
			}
		}
		return p.Validation != ValidationInvalid, ""
	}
	runValidateRef := matrix.UseRef(c, runValidate)
	runValidateRef.Current = runValidate

	effDirty := dirty
	effInternalErr := internalErr
	if isControlled {
		effDirty = curVal != initialRef.Current
		if touched && (p.Validate != nil || p.Required) {
			_, effInternalErr = runValidate(curVal)
		}
	}

	// Register with FormContext when Name or FormRegister is configured.
	fieldID := p.FocusID
	if fieldID == "" {
		fieldID = autoID
	}
	shouldRegister := form != nil && (p.FormRegister || p.Name != "")
	matrix.UseEffect(c, func() matrix.Cleanup {
		if !shouldRegister {
			return nil
		}
		return func() {
			form.Unregister(fieldID)
		}
	}, form, shouldRegister, fieldID)

	if shouldRegister {
		_, errMsg := runValidate(curVal)
		isValid := errMsg == "" && p.Validation != ValidationInvalid
		form.Register(FieldState{
			ID:      fieldID,
			Name:    p.Name,
			Value:   curVal,
			Initial: initialRef.Current,
			Touched: touched,
			Dirty:   effDirty,
			Valid:   isValid,
			Error:   errMsg,
			Message: p.Message,
			Validate: func() bool {
				setTouched(true)
				ok, msg := runValidateRef.Current(valRef.Current)
				setInternalErr(msg)
				return ok
			},
			Reset: func() {
				target := initialRef.Current
				valRef.Current = target
				liveText.Current = []rune(target)
				undoStack.Current = nil
				setValState(target)
				setCursor(len([]rune(target)))
				setTouched(false)
				setDirty(false)
				setInternalErr("")
				if onChangeRef.Current != nil {
					onChangeRef.Current(target)
				}
			},
		})
	}

	commitText := func(nextRunes []rune, nextCur int) {
		if p.Disabled || p.ReadOnly || p.Skeleton {
			return
		}
		undoStack.Current = append(undoStack.Current, editSnap{text: string(liveText.Current), cursor: liveCursor.Current})
		if len(undoStack.Current) > 32 {
			undoStack.Current = undoStack.Current[len(undoStack.Current)-32:]
		}
		nextStr := string(nextRunes)
		liveText.Current = append([]rune(nil), nextRunes...)
		if !isControlled {
			valRef.Current = nextStr
			setValState(nextStr)
			setDirty(nextStr != initialRef.Current)
			if p.Validate != nil || p.Required {
				_, msg := runValidate(nextStr)
				setInternalErr(msg)
			}
		}
		setCursor(nextCur)
		setTouched(true)
		if p.OnChange != nil {
			p.OnChange(nextStr)
		}
	}

	clearValue := func() {
		if p.Disabled || p.ReadOnly || p.Skeleton {
			return
		}
		commitText(nil, 0)
		if p.OnClear != nil {
			p.OnClear()
		}
	}

	handleKey := func(ev *matrix.SyntheticKeyEvent) {
		if p.Disabled || p.Skeleton {
			return
		}
		runes := liveText.Current
		// Caret moves and deletions step over whole grapheme clusters (combining marks, ZWJ
		// emoji, flags), so an edit never leaves half a character behind.
		lc := segmentInputClusters(runes, false)
		ci := lc.index(max(0, min(len(runes), liveCursor.Current)))
		cursor := lc.off[ci]
		switch {
		case ev.Matches("ctrl+z"):
			ev.StopPropagation()
			if !p.ReadOnly && len(undoStack.Current) > 0 {
				s := undoStack.Current[len(undoStack.Current)-1]
				undoStack.Current = undoStack.Current[:len(undoStack.Current)-1]
				liveText.Current = []rune(s.text)
				if !isControlled {
					valRef.Current = s.text
					setValState(s.text)
					setDirty(s.text != initialRef.Current)
					if p.Validate != nil || p.Required {
						_, msg := runValidate(s.text)
						setInternalErr(msg)
					}
				}
				setCursor(s.cursor)
				setTouched(true)
				if p.OnChange != nil {
					p.OnChange(s.text)
				}
			}
		case ev.Key == term.KeyEnter:
			ev.StopPropagation()
			setTouched(true)
			cur := string(runes)
			_, msg := runValidate(cur)
			setInternalErr(msg)
			if p.OnSubmit != nil {
				p.OnSubmit(cur)
			}
		case ev.Key == term.KeyLeft:
			ev.StopPropagation()
			if cursor > 0 {
				if ev.Mod.Has(term.ModCtrl) || ev.Mod.Has(term.ModAlt) {
					setCursor(prevWordIdx(runes, cursor))
				} else {
					setCursor(lc.off[ci-1])
				}
			}
		case ev.Key == term.KeyRight:
			ev.StopPropagation()
			if cursor < len(runes) {
				if ev.Mod.Has(term.ModCtrl) || ev.Mod.Has(term.ModAlt) {
					setCursor(nextWordIdx(runes, cursor))
				} else {
					setCursor(lc.off[ci+1])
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
			commitText(runes[cursor:], 0)
		case ev.Matches("ctrl+w"):
			ev.StopPropagation()
			b := prevWordIdx(runes, cursor)
			next := append(append([]rune{}, runes[:b]...), runes[cursor:]...)
			commitText(next, b)
		case ev.Key == term.KeyBackspace:
			ev.StopPropagation()
			if cursor > 0 {
				prev := lc.off[ci-1]
				next := append(append([]rune{}, runes[:prev]...), runes[cursor:]...)
				commitText(next, prev)
			}
		case ev.Key == term.KeyDelete:
			ev.StopPropagation()
			if cursor < len(runes) {
				next := append(append([]rune{}, runes[:cursor]...), runes[lc.off[ci+1]:]...)
				commitText(next, cursor)
			}
		case ev.Key == term.KeySpace && ev.Mod == term.ModNone:
			ev.StopPropagation()
			next := insertSliceRunes(runes, cursor, []rune{' '})
			commitText(next, cursor+1)
		case ev.Key == term.KeyRune && !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt):
			ev.StopPropagation()
			if unicode.IsControl(ev.Rune) {
				return
			}
			next := insertSliceRunes(runes, cursor, []rune{ev.Rune})
			commitText(next, cursor+1)
		}
	}

	handlePaste := func(ev term.PasteEvent) {
		if p.Disabled || p.ReadOnly || p.Skeleton {
			return
		}
		ins := []rune(sanitizeSingleLine(ev.Text))
		cur := max(0, min(len(liveText.Current), liveCursor.Current))
		next := insertSliceRunes(liveText.Current, cur, ins)
		commitText(next, cur+len(ins))
	}

	// The visible window is measured in terminal columns: wide characters take two, and a
	// masked field shows one bullet per character. Until the first layout the width is a guess.
	availW := textRect.W
	if availW <= 0 {
		availW = 24
	}
	caretCol := clusters.col[clusters.index(cursor)]
	startCol := 0
	if caretCol >= availW {
		startCol = caretCol - availW + 1
	}
	first := min(clusters.count(), sort.SearchInts(clusters.col, startCol))
	last := first
	for last < clusters.count() && clusters.col[last+1]-clusters.col[first] <= availW {
		last++
	}
	scrollCol := clusters.col[first]

	placeholder := p.Placeholder
	if p.Label != "" && p.LabelPlacement == LabelInside && placeholder == "" {
		placeholder = p.Label
	}

	effErr := p.Error
	if effErr == "" {
		effErr = effInternalErr
	}
	effVal := p.Validation
	if effErr != "" {
		effVal = ValidationInvalid
	}

	roleCol := p.Color
	switch effVal {
	case ValidationInvalid:
		roleCol = ColorError
	case ValidationValid:
		roleCol = ColorSuccess
	case ValidationWarning:
		roleCol = ColorWarning
	}

	elev := p.Elevation
	if elev == 0 && !p.Flat {
		elev = -2 // Default morphonic recessed input well
	}
	if p.Disabled {
		elev = 0 // reference .neo-disabled: flat shadow with the disabled border colour
	}

	visibleText := ""
	textColor := th.Palette.FG.ToStyleColor()
	if p.Disabled {
		textColor = th.Palette.FGDisabled.BlendOver(th.Palette.BG).ToStyleColor()
	}
	switch {
	case len(runes) == 0:
		visibleText = placeholder
		// reference ::placeholder colour: --neo-text-color-disabled (text at 60% / 40%)
		textColor = th.Palette.FGDisabled.BlendOver(th.Palette.BG).ToStyleColor()
	case p.Password:
		visibleText = strings.Repeat("•", last-first)
	default:
		visibleText = string(runes[clusters.off[first]:clusters.off[last]])
	}

	var cursorReq matrix.CursorRequest
	if focus.Focused && !p.Disabled && !p.Skeleton {
		cursorReq = matrix.CursorRequest{
			Active: true,
			X:      caretCol - scrollCol,
			Y:      0,
			Shape:  term.CursorBar,
		}
	}

	var rowItems []matrix.Node
	if p.Before != nil {
		rowItems = append(rowItems, p.Before)
	}
	if p.Prefix != "" {
		rowItems = append(rowItems, matrix.Text(p.Prefix, style.Style{
			FG:       th.Palette.Primary.ToStyleColor(),
			Attrs:    style.AttrBold,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}))
	}

	textBox := matrix.Box(
		matrix.HostProps{
			Cursor:   cursorReq,
			OnLayout: onTextMeasure,
			Style: style.Style{
				FlexGrow: 1,
				Height:   style.Cells(1),
				Overflow: style.OverflowHidden,
			},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					if p.Disabled || p.Skeleton {
						return
					}
					setCursor(clusters.off[clusters.indexAtCol(scrollCol+max(0, ev.LocalX), first)])
				},
			},
		},
		matrix.Text(visibleText, style.Style{
			FG:       textColor,
			TextWrap: style.WrapTruncate,
		}),
	)
	rowItems = append(rowItems, textBox)

	if p.Loading {
		rowItems = append(rowItems, matrix.Text(SpinnerGlyph(tick), style.Style{
			FG:       th.Palette.Primary.ToStyleColor(),
			TextWrap: style.WrapNone,
			NoShrink: true,
		}))
	} else if p.Clearable && curVal != "" && !p.Disabled && !p.ReadOnly && (hovered || focus.Focused) {
		rowItems = append(rowItems, matrix.TextProps(IconGlyph(IconClear), matrix.HostProps{
			TestID: testIDWithSuffix(p.TestID, "clear"),
			Style:  style.Style{FG: th.Palette.FGSecondary.ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					clearValue()
				},
			},
		}))
	}

	if p.Suffix != "" {
		rowItems = append(rowItems, matrix.Text(p.Suffix, style.Style{
			FG:       th.Palette.FGSecondary.ToStyleColor(),
			TextWrap: style.WrapNone,
			NoShrink: true,
		}))
	}
	if p.After != nil {
		rowItems = append(rowItems, p.After)
	}

	wDim := p.Width
	if wDim.IsAuto() {
		wDim = style.Pct(100)
	}

	well := Surface(
		SurfaceProps{
			Elevation:  elev,
			Glass:      p.Glass,
			Tinted:     p.Tinted,
			Borderless: p.Borderless,
			Rounded:    p.Rounded,
			Color:      roleCol,
			Skeleton:   p.Skeleton,
			// Reference: hover and focus-within deepen the well by the hover elevation (-1);
			// the field itself draws no focus ring (the caret marks focus).
			Hover:         -1,
			Hovered:       (hovered || focus.Focused) && !p.Disabled,
			Width:         wDim,
			Padding:       style.PadXY(1, 0),
			Gap:           1,
			FlexDirection: style.Row,
			AlignItems:    style.AlignCenter,
			NoShrink:      true,
			FocusID:       focus.ID,
			Focusable:     !p.Disabled && !p.Skeleton,
			TestID:        p.TestID,
			Style:         p.Style,
			Handlers: matrix.EventHandlers{
				OnKeyDown:    handleKey,
				OnPaste:      handlePaste,
				OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) { setHovered(true) },
				OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) { setHovered(false) },
			},
		},
		rowItems...,
	)

	var labelNode matrix.Node
	if p.Label != "" && p.LabelPlacement != LabelInside {
		labelNode = fieldLabel(th, p.Label, p.Required, p.Disabled, effVal, p.LabelPlacement == LabelTop)
	}

	// Reference NeoValidation: the message row is always reserved (min-height), plain text
	// padded like the label; errors in the error colour, descriptions in the text colour.
	var feedbackNode matrix.Node
	feedbackText, feedbackFG := "", th.Palette.FG.ToStyleColor()
	if effErr != "" {
		feedbackText, feedbackFG = effErr, th.Palette.Error.ToStyleColor()
	} else if p.Message != "" {
		feedbackText = p.Message
		switch effVal {
		case ValidationValid:
			feedbackFG = th.Palette.Success.ToStyleColor()
		case ValidationWarning:
			feedbackFG = th.Palette.Warning.ToStyleColor()
		}
	}
	if feedbackText != "" || p.Required || p.Validate != nil || p.Message != "" {
		feedbackNode = matrix.Text(feedbackText, style.Style{
			FG:       feedbackFG,
			Padding:  style.Edges{Left: 2},
			Height:   style.Cells(1),
			TextWrap: style.WrapTruncate,
			NoShrink: true,
		})
	}

	switch p.LabelPlacement {
	case LabelLeft:
		return matrix.Col(
			matrix.HostProps{Style: style.Style{NoShrink: true}},
			matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter}}, labelNode, well),
			feedbackNode,
		)
	case LabelRight:
		return matrix.Col(
			matrix.HostProps{Style: style.Style{NoShrink: true}},
			matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter}}, well, labelNode),
			feedbackNode,
		)
	default:
		return matrix.Col(
			matrix.HostProps{Style: style.Style{NoShrink: true}},
			labelNode,
			well,
			feedbackNode,
		)
	}
}

// PasswordInputProps configures a morphonic masked [PasswordInput] with reveal toggle.
type PasswordInputProps struct {
	Value       string
	Placeholder string
	Label       string
	Clearable   bool
	Disabled    bool
	ReadOnly    bool
	Required    bool
	ShowToggle  *bool
	Error       string
	Message     string
	Name        string
	Elevation   int
	Glass       bool
	Rounded     Radius
	Width       style.Dimension
	FocusID     string
	TestID      string
	OnChange    func(string)
	OnSubmit    func(string)
}

// PasswordInput renders an inset [Input] with masked bullet glyphs and an interactive
// visibility reveal toggle button.
func PasswordInput(props PasswordInputProps) matrix.Node {
	return matrix.FC(passwordInputComponent, props)
}

func passwordInputComponent(c *matrix.Ctx, p PasswordInputProps) matrix.Node {
	th := UseTheme(c)
	revealed, setRevealed := matrix.UseState(c, false)
	showToggle := p.ShowToggle == nil || *p.ShowToggle

	var afterNode matrix.Node
	if showToggle && !p.Disabled {
		// Reference NeoPassword: the open eye while masked, the crossed eye while shown, in
		// the text colour (text-template button).
		glyph := IconGlyph(IconWatch)
		if revealed {
			glyph = IconGlyph(IconWatchOff)
		}
		afterNode = matrix.TextProps(glyph, matrix.HostProps{
			TestID: testIDWithSuffix(p.TestID, "reveal"),
			Style: style.Style{
				FG:       th.Palette.FG.ToStyleColor(),
				TextWrap: style.WrapNone,
				NoShrink: true,
			},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					setRevealed(!revealed)
				},
			},
		})
	}

	placeholder := p.Placeholder
	if placeholder == "" {
		placeholder = "Enter your password" // reference NeoPassword default
	}
	return Input(InputProps{
		Value:       p.Value,
		Placeholder: placeholder,
		Label:       p.Label,
		Password:    !revealed,
		Clearable:   p.Clearable,
		Disabled:    p.Disabled,
		ReadOnly:    p.ReadOnly,
		Required:    p.Required,
		Error:       p.Error,
		Message:     p.Message,
		Name:        p.Name,
		Elevation:   p.Elevation,
		Glass:       p.Glass,
		Rounded:     p.Rounded,
		Width:       p.Width,
		FocusID:     p.FocusID,
		TestID:      p.TestID,
		After:       afterNode,
		OnChange:    p.OnChange,
		OnSubmit:    p.OnSubmit,
	})
}

func insertSliceRunes(src []rune, idx int, ins []rune) []rune {
	idx = max(0, min(len(src), idx))
	out := make([]rune, 0, len(src)+len(ins))
	out = append(out, src[:idx]...)
	out = append(out, ins...)
	out = append(out, src[idx:]...)
	return out
}

// inputClusters is the grapheme-cluster segmentation of an input's text: cluster i spans
// runes [off[i], off[i+1]) and display columns [col[i], col[i+1]).
type inputClusters struct {
	off []int
	col []int
}

// segmentInputClusters segments r into grapheme clusters. masked gives every cluster one
// column, the width of the bullet a masked field shows in its place.
func segmentInputClusters(r []rune, masked bool) inputClusters {
	n := len(r)
	lc := inputClusters{off: make([]int, 1, n+1), col: make([]int, 1, n+1)}
	ascii := true
	for _, x := range r {
		if x < 0x20 || x > 0x7e {
			ascii = false
			break
		}
	}
	if ascii {
		for i := 1; i <= n; i++ {
			lc.off = append(lc.off, i)
			lc.col = append(lc.col, i)
		}
		return lc
	}
	gr := uniseg.NewGraphemes(string(r))
	runes, w := 0, 0
	for gr.Next() {
		runes += utf8.RuneCountInString(gr.Str())
		if masked {
			w++
		} else {
			w += gr.Width()
		}
		lc.off = append(lc.off, runes)
		lc.col = append(lc.col, w)
	}
	return lc
}

func (lc inputClusters) count() int { return len(lc.off) - 1 }

// index returns the first cluster boundary at or after rune position pos.
func (lc inputClusters) index(pos int) int {
	return min(lc.count(), sort.SearchInts(lc.off, pos))
}

// indexAtCol maps a display column to the nearest cluster boundary (a cluster is split at
// its midpoint), never left of minIdx.
func (lc inputClusters) indexAtCol(col, minIdx int) int {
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

// sanitizeSingleLine prepares pasted text for a single-line field: line breaks and tabs
// become spaces and every other control character (ESC, BEL, NUL, ...) is dropped.
func sanitizeSingleLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

func prevWordIdx(r []rune, pos int) int {
	i := pos
	for i > 0 && unicode.IsSpace(r[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(r[i-1]) {
		i--
	}
	return i
}

func nextWordIdx(r []rune, pos int) int {
	i := pos
	for i < len(r) && !unicode.IsSpace(r[i]) {
		i++
	}
	for i < len(r) && unicode.IsSpace(r[i]) {
		i++
	}
	return i
}

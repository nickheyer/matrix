package neo

import (
	"fmt"
	"math"
	"sort"
	"strconv"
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

// ValidationState communicates input validation feedback.
type ValidationState uint8

// ValidationState constants identify neutral, valid, invalid, and warning input states.
const (
	ValidationNone ValidationState = iota
	ValidationValid
	ValidationInvalid
	ValidationWarning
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

// PinInputProps configures a segmented morphonic [PinInput] (e.g. OTP/2FA code entry).
//
// Like [Input], a PinInput is controlled - it shows Value, and typing only reports the new
// code through OnChange - when Controlled is set, when Value is not empty, or when OnChange
// is set without a DefaultValue. A controlled PinInput shows an empty Value as empty cells,
// whatever was typed. Otherwise it keeps the code itself, starting from DefaultValue.
type PinInputProps struct {
	Value string
	// DefaultValue is the starting code of an uncontrolled PinInput.
	DefaultValue string
	// Controlled makes Value authoritative even when it is "" and OnChange is not set.
	Controlled bool
	Count      int
	Groups     int
	Separator  string
	Label      string
	Mask       bool
	Disabled   bool
	ReadOnly   bool
	Elevation  int
	Color      ColorRole
	Error      string
	Message    string
	FocusID    string
	AutoFocus  bool
	TestID     string
	OnChange   func(string)
	OnComplete func(string)
}

// PinInput renders N individual morphonic inset cells with auto-advance, backspace
// retreat, left/right navigation, and paste distribution.
func PinInput(props PinInputProps) matrix.Node {
	return matrix.FC(pinInputComponent, props)
}

func pinInputComponent(c *matrix.Ctx, p PinInputProps) matrix.Node {
	th := UseTheme(c)
	count := p.Count
	if count <= 0 {
		count = 4
	}
	groups := p.Groups
	if groups <= 0 {
		groups = 1
	}
	total := count * groups

	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus && !p.Disabled})
	initVal := p.Value
	if initVal == "" {
		initVal = p.DefaultValue
	}
	// The same rule as Input: an empty Value is still the value of a controlled field.
	isControlled := p.Controlled || p.Value != "" || (p.OnChange != nil && p.DefaultValue == "")
	valState, setValState := matrix.UseState(c, initVal)
	prevProp := matrix.UseRef(c, p.Value)
	if p.Value != prevProp.Current {
		prevProp.Current = p.Value
		valState = p.Value
		setValState(p.Value)
	}
	curVal := valState
	if isControlled {
		curVal = p.Value
	}

	cells := make([]rune, total)
	rawRunes := []rune(curVal)
	for i := 0; i < total && i < len(rawRunes); i++ {
		cells[i] = rawRunes[i]
	}

	activeIdx, setActiveIdxState := matrix.UseState(c, min(len(rawRunes), total-1))
	if activeIdx < 0 {
		activeIdx = 0
	}
	if activeIdx >= total {
		activeIdx = total - 1
	}
	// Synchronous mirrors of the cells and active index so that several key events
	// delivered before the next render (typing bursts) each build on the previous one.
	liveCells := matrix.UseRef(c, cells)
	liveCells.Current = cells
	liveIdx := matrix.UseRef(c, activeIdx)
	liveIdx.Current = activeIdx
	setActiveIdx := func(n int) {
		liveIdx.Current = n
		setActiveIdxState(n)
	}

	emit := func(next []rune, nextIdx int) {
		var sb strings.Builder
		for _, r := range next {
			if r != 0 {
				sb.WriteRune(r)
			}
		}
		out := sb.String()
		liveCells.Current = next
		setValState(out)
		setActiveIdx(max(0, min(total-1, nextIdx)))
		if p.OnChange != nil {
			p.OnChange(out)
		}
		if len([]rune(out)) == total && p.OnComplete != nil {
			p.OnComplete(out)
		}
	}

	handleKey := func(ev *matrix.SyntheticKeyEvent) {
		if p.Disabled || p.ReadOnly {
			return
		}
		cells := liveCells.Current
		activeIdx := max(0, min(total-1, liveIdx.Current))
		switch {
		case ev.Key == term.KeyLeft:
			ev.StopPropagation()
			if activeIdx > 0 {
				setActiveIdx(activeIdx - 1)
			}
		case ev.Key == term.KeyRight:
			ev.StopPropagation()
			if activeIdx < total-1 {
				setActiveIdx(activeIdx + 1)
			}
		case ev.Key == term.KeyUp || ev.Key == term.KeyDown:
			// Reference NeoPin: ArrowUp/ArrowDown step a digit within 0..9 (an empty cell
			// counts as 0) or change the case of a letter, without moving.
			ev.StopPropagation()
			next := make([]rune, total)
			copy(next, cells)
			next[activeIdx] = pinStepRune(next[activeIdx], ev.Key == term.KeyUp)
			emit(next, activeIdx)
		case ev.Key == term.KeyBackspace:
			ev.StopPropagation()
			next := make([]rune, total)
			copy(next, cells)
			if next[activeIdx] != 0 {
				next[activeIdx] = 0
				emit(next, activeIdx)
			} else if activeIdx > 0 {
				next[activeIdx-1] = 0
				emit(next, activeIdx-1)
			}
		case ev.Key == term.KeyDelete:
			ev.StopPropagation()
			next := make([]rune, total)
			copy(next, cells)
			next[activeIdx] = 0
			emit(next, activeIdx)
		case ev.Key == term.KeyRune && !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt):
			ev.StopPropagation()
			// A control character or white space would sit invisibly in a cell and still
			// count toward completing the code (pasted text skips them too).
			if unicode.IsControl(ev.Rune) || unicode.IsSpace(ev.Rune) {
				return
			}
			next := make([]rune, total)
			copy(next, cells)
			next[activeIdx] = ev.Rune
			nextIdx := activeIdx
			if nextIdx < total-1 {
				nextIdx++
			}
			emit(next, nextIdx)
		}
	}

	handlePaste := func(ev term.PasteEvent) {
		if p.Disabled || p.ReadOnly {
			return
		}
		next := make([]rune, total)
		copy(next, liveCells.Current)
		idx := max(0, min(total-1, liveIdx.Current))
		// A code is often displayed (and copied) as "123 456" or "123-456": the spaces and the
		// group separator do not fill cells.
		pasteSep := p.Separator
		if pasteSep == "" && groups > 1 {
			pasteSep = "-"
		}
		for _, r := range ev.Text {
			if unicode.IsControl(r) || unicode.IsSpace(r) || (pasteSep != "" && strings.ContainsRune(pasteSep, r)) {
				continue
			}
			if idx >= total {
				break
			}
			next[idx] = r
			idx++
		}
		emit(next, min(total-1, idx))
	}

	elev := p.Elevation
	if elev == 0 {
		elev = -2
	}
	sep := p.Separator
	if sep == "" && groups > 1 {
		sep = "-"
	}

	var cellNodes []matrix.Node
	for g := 0; g < groups; g++ {
		if g > 0 && sep != "" {
			cellNodes = append(cellNodes, matrix.Text(sep, style.Style{
				FG:       th.Palette.FGSecondary.ToStyleColor(),
				Attrs:    style.AttrBold,
				TextWrap: style.WrapNone,
				NoShrink: true,
			}))
		}
		for i := 0; i < count; i++ {
			idx := g*count + i
			ch := " "
			if cells[idx] != 0 {
				if p.Mask {
					ch = "•"
				} else {
					ch = string(cells[idx])
				}
			}
			isCellFocused := focus.Focused && activeIdx == idx
			col := p.Color
			if p.Error != "" {
				col = ColorError
			} else if isCellFocused && col == ColorDefault {
				col = ColorPrimary
			}
			cellNodes = append(cellNodes, Surface(
				SurfaceProps{
					Elevation:      elev,
					Focused:        isCellFocused,
					Color:          col,
					Width:          style.Cells(5),
					Height:         style.Cells(3),
					JustifyContent: style.JustifyCenter,
					AlignItems:     style.AlignCenter,
					NoShrink:       true,
					TestID:         testIDWithSuffix(p.TestID, fmt.Sprintf("cell-%d", idx)),
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							if !p.Disabled {
								focus.Focus()
								setActiveIdx(idx)
							}
						},
					},
				},
				matrix.Text(ch, style.Style{
					FG:       th.Palette.FG.ToStyleColor(),
					Attrs:    style.AttrBold,
					TextWrap: style.WrapNone,
					NoShrink: true,
				}),
			).(*matrix.Element).WithKey(fmt.Sprintf("pin-%d", idx)))
		}
	}

	var labelNode matrix.Node
	if p.Label != "" {
		labelNode = fieldLabel(th, p.Label, false, p.Disabled, ValidationNone, false)
	}
	var feedback matrix.Node
	if p.Error != "" {
		feedback = matrix.Text(p.Error, style.Style{FG: th.Palette.Error.ToStyleColor(), Padding: style.Edges{Left: 1}, NoShrink: true})
	} else if p.Message != "" {
		feedback = matrix.Text(p.Message, style.Style{FG: th.Palette.FG.ToStyleColor(), Padding: style.Edges{Left: 1}, NoShrink: true})
	}

	return matrix.Col(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !p.Disabled,
			TestID:    p.TestID,
			Style:     style.Style{NoShrink: true, AlignSelf: style.AlignStart, HasAlignSelf: true},
			Handlers: matrix.EventHandlers{
				OnKeyDown: handleKey,
				OnPaste:   handlePaste,
			},
		},
		labelNode,
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter, NoShrink: true}}, cellNodes...), // reference cells sit 2x0.625rem apart
		feedback,
	)
}

// NumberStepProps configures a numeric stepper [NumberStep] (`− val +`).
type NumberStepProps struct {
	Value     float64
	Min       *float64
	Max       *float64
	Step      float64
	Precision int
	Label     string
	Center    bool
	Disabled  bool
	ReadOnly  bool
	Elevation int
	Color     ColorRole
	Rounded   Radius
	FocusID   string
	TestID    string
	OnChange  func(float64)
}

// NumberStep renders a morphonic numeric stepper with minus/plus buttons and
// keyboard Up/Down/Left/Right/`+`/`-` adjustments.
func NumberStep(props NumberStepProps) matrix.Node {
	return matrix.FC(numberStepComponent, props)
}

func numberStepComponent(c *matrix.Ctx, p NumberStepProps) matrix.Node {
	th := UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	step := p.Step
	if step <= 0 {
		step = 1
	}

	valState, setValState := matrix.UseState(c, p.Value)
	prevProp := matrix.UseRef(c, p.Value)
	if p.Value != prevProp.Current {
		prevProp.Current = p.Value
		valState = p.Value
		setValState(p.Value)
	}

	clampVal := func(v float64) float64 {
		if p.Min != nil && v < *p.Min {
			v = *p.Min
		}
		if p.Max != nil && v > *p.Max {
			v = *p.Max
		}
		return v
	}

	applyDelta := func(delta float64) {
		if p.Disabled || p.ReadOnly {
			return
		}
		// Round away binary floating-point drift (0.1 + 0.2 = 0.30000000000000004) so decimal
		// steps land on the decimal values they display and reach Min / Max exactly.
		scale := math.Pow10(max(decimalPlaces(step), decimalPlaces(valState)))
		next := clampVal(math.Round((valState+delta)*scale) / scale)
		setValState(next)
		if p.OnChange != nil {
			p.OnChange(next)
		}
	}

	elev := p.Elevation
	if elev == 0 {
		elev = -2
	}
	prec := p.Precision
	if prec < 0 {
		prec = 0
	}
	valText := strconv.FormatFloat(valState, 'f', prec, 64)

	atMin := p.Min != nil && valState <= *p.Min
	atMax := p.Max != nil && valState >= *p.Max

	var labelNode matrix.Node
	if p.Label != "" {
		labelNode = fieldLabel(th, p.Label, false, p.Disabled, ValidationNone, true)
	}

	control := Surface(
		SurfaceProps{
			Elevation:     elev,
			Rounded:       p.Rounded,
			Color:         p.Color,
			Focused:       focus.Focused,
			FlexDirection: style.Row,
			AlignItems:    style.AlignCenter,
			AlignSelf:     style.AlignStart,
			HasAlignSelf:  true,
			NoShrink:      true,
			FocusID:       focus.ID,
			Focusable:     !p.Disabled,
			TestID:        p.TestID,
			Handlers: matrix.EventHandlers{
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					// - + and = step on their own (Shift apart, which + needs on most layouts):
					// with Ctrl, Alt or Super they are other keys, left to the application.
					sign := rune(0)
					if ev.Key == term.KeyRune && ev.Mod&^term.ModShift == 0 {
						sign = ev.Rune
					}
					switch {
					case ev.Key == term.KeyLeft || ev.Key == term.KeyDown || sign == '-':
						ev.StopPropagation()
						applyDelta(-step)
					case ev.Key == term.KeyRight || ev.Key == term.KeyUp || sign == '+' || sign == '=':
						ev.StopPropagation()
						applyDelta(step)
					}
				},
			},
		},
		Button(ButtonProps{
			Icon:     IconGlyph(IconMinus),
			Text:     true,
			Disabled: p.Disabled || p.ReadOnly || atMin,
			TestID:   testIDWithSuffix(p.TestID, "minus"),
			OnClick:  func() { applyDelta(-step) },
		}),
		matrix.Text(valText, style.Style{
			FG:        th.Palette.FG.ToStyleColor(),
			MinWidth:  5,
			TextAlign: stepAlign(p.Center || p.Label == ""), // reference center = !label
			TextWrap:  style.WrapNone,
			NoShrink:  true,
		}),
		Button(ButtonProps{
			Icon:     IconGlyph(IconAdd),
			Text:     true,
			Disabled: p.Disabled || p.ReadOnly || atMax,
			TestID:   testIDWithSuffix(p.TestID, "plus"),
			OnClick:  func() { applyDelta(step) },
		}),
	)

	if labelNode == nil {
		return control
	}
	return matrix.Col(matrix.HostProps{Style: style.Style{NoShrink: true}}, labelNode, control)
}

// SwitchProps configures a morphonic pill toggle [Switch].
type SwitchProps struct {
	Checked  bool
	Label    string
	Disabled bool
	ReadOnly bool
	Loading  bool
	Color    ColorRole
	// Tinted lays the rail on the tinted material, the page colour mixed 2% toward the
	// switch's colour (Color, else the text colour), as a Tinted [Surface] is.
	Tinted bool
	// Elevation sets how deep the rail is carved, 1 to 3 (clamped to the shallow range). The
	// rail is always carved: a negative elevation is the same depth as its positive (the
	// reference draws the rail at -|elevation|). 0 is the default depth, 2.
	Elevation int
	FocusID   string
	TestID    string
	OnChange  func(bool)
}

// Switch renders a tactile morphonic toggle pill with optional label and loading indicator.
func Switch(props SwitchProps) matrix.Node {
	return matrix.FC(switchComponent, props)
}

func switchComponent(c *matrix.Ctx, p SwitchProps) matrix.Node {
	th := UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	checkedState, setCheckedState := matrix.UseState(c, p.Checked)
	prevProp := matrix.UseRef(c, p.Checked)
	if p.Checked != prevProp.Current {
		prevProp.Current = p.Checked
		checkedState = p.Checked
		setCheckedState(p.Checked)
	}

	tick, setTick := matrix.UseState(c, 0)
	spinInt := time.Duration(0)
	if p.Loading {
		spinInt = 80 * time.Millisecond
	}
	matrix.UseInterval(c, spinInt, func() { setTick(tick + 1) })

	toggle := func() {
		if p.Disabled || p.ReadOnly || p.Loading {
			return
		}
		next := !checkedState
		setCheckedState(next)
		if p.OnChange != nil {
			p.OnChange(next)
		}
	}

	// Reference NeoSwitchButton: 1.8x the line height wide; four cells hold the 37.2:18 rail at
	// every common cell aspect and still give the text fallback two knob positions.
	depth := controlDepth(p.Elevation, switchDefaultDepth)
	track := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintMorphSwitch(buf, rect, checkedState, focus.Focused, p.Disabled, p.Color, depth, p.Tinted, &th.Palette, th.Source, th.RenderMode)
		},
		matrix.HostProps{
			Style: style.Style{Width: style.Cells(4), Height: style.Cells(1), NoShrink: true},
		},
	)

	var labelNode matrix.Node
	if p.Label != "" {
		lfg := th.Palette.FG.ToStyleColor()
		if focus.Focused {
			lfg = th.Palette.Primary.ToStyleColor()
		}
		if p.Disabled {
			lfg = th.Palette.FGDisabled.BlendOver(th.Palette.BG).ToStyleColor()
		}
		labelNode = matrix.Text(p.Label, style.Style{FG: lfg, TextWrap: style.WrapNone, NoShrink: true})
	}
	// Reference NeoSwitch: the loading indicator is a suffix after the label; the switch itself
	// keeps its toggle.
	var loadingNode matrix.Node
	if p.Loading {
		loadingNode = matrix.Text(SpinnerGlyph(tick), style.Style{FG: th.Palette.FG.ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true})
	}

	return matrix.Row(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !p.Disabled,
			TestID:    p.TestID,
			Style: style.Style{
				Gap:        1,
				Height:     style.Cells(1),
				AlignItems: style.AlignCenter,
				NoShrink:   true,
			},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					toggle()
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeySpace || ev.Key == term.KeyEnter {
						ev.StopPropagation()
						toggle()
					}
				},
			},
		},
		track,
		labelNode,
		loadingNode,
	)
}

// CheckboxProps configures a morphonic [Checkbox] supporting checked and indeterminate states.
type CheckboxProps struct {
	Checked       bool
	Indeterminate bool
	Label         string
	Disabled      bool
	ReadOnly      bool
	Color         ColorRole
	Error         string
	Message       string
	Name          string
	FocusID       string
	TestID        string
	OnChange      func(bool)
}

// Checkbox renders a focusable morphonic checkbox with indeterminate support and validation messages.
func Checkbox(props CheckboxProps) matrix.Node {
	return matrix.FC(checkboxComponent, props)
}

func checkboxComponent(c *matrix.Ctx, p CheckboxProps) matrix.Node {
	th := UseTheme(c)
	form := UseForm(c)
	autoID := matrix.UseId(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	checkedState, setCheckedState := matrix.UseState(c, p.Checked)
	initialCheckedRef := matrix.UseRef(c, p.Checked)
	prevProp := matrix.UseRef(c, p.Checked)
	if p.Checked != prevProp.Current {
		prevProp.Current = p.Checked
		checkedState = p.Checked
		setCheckedState(p.Checked)
	}
	checkedRef := matrix.UseRef(c, checkedState)
	checkedRef.Current = checkedState
	onChangeRef := matrix.UseRef(c, p.OnChange)
	onChangeRef.Current = p.OnChange

	fieldID := p.FocusID
	if fieldID == "" {
		fieldID = autoID
	}
	shouldRegister := form != nil && p.Name != ""
	matrix.UseEffect(c, func() matrix.Cleanup {
		if !shouldRegister {
			return nil
		}
		return func() {
			form.Unregister(fieldID)
		}
	}, form, shouldRegister, fieldID)

	if shouldRegister {
		form.Register(FieldState{
			ID:      fieldID,
			Name:    p.Name,
			Value:   checkedState,
			Initial: initialCheckedRef.Current,
			Dirty:   checkedState != initialCheckedRef.Current,
			Valid:   p.Error == "",
			Error:   p.Error,
			Message: p.Message,
			Reset: func() {
				initChecked := initialCheckedRef.Current
				checkedRef.Current = initChecked
				setCheckedState(initChecked)
				if onChangeRef.Current != nil {
					onChangeRef.Current(initChecked)
				}
			},
		})
	}

	toggle := func() {
		if p.Disabled || p.ReadOnly {
			return
		}
		next := !checkedRef.Current
		checkedRef.Current = next
		setCheckedState(next)
		if onChangeRef.Current != nil {
			onChangeRef.Current(next)
		}
	}

	// Reference NeoCheckboxButton draws the tick in currentcolor: the role colour when set,
	// otherwise the text colour.
	col := p.Color
	if p.Error != "" {
		col = ColorError
	}

	boxNode := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintMorphCheckbox(buf, rect, checkedState, p.Indeterminate, focus.Focused, p.Disabled, col, &th.Palette, th.Source, th.RenderMode)
		},
		matrix.HostProps{
			Style: style.Style{Width: style.Cells(3), Height: style.Cells(1), NoShrink: true},
		},
	)

	lfg := th.Palette.FG.ToStyleColor()
	if focus.Focused {
		lfg = th.Palette.Primary.ToStyleColor()
	}
	if p.Disabled {
		lfg = th.Palette.FGDisabled.BlendOver(th.Palette.BG).ToStyleColor()
	}

	row := matrix.Row(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !p.Disabled,
			TestID:    p.TestID,
			Style:     style.Style{Gap: 1, Height: style.Cells(1), AlignItems: style.AlignCenter, NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					toggle()
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeySpace || ev.Key == term.KeyEnter {
						ev.StopPropagation()
						toggle()
					}
				},
			},
		},
		boxNode,
		matrix.Text(p.Label, style.Style{FG: lfg, TextWrap: style.WrapNone, NoShrink: true}),
	)

	if p.Error == "" && p.Message == "" {
		return row
	}
	var msgNode matrix.Node
	if p.Error != "" {
		msgNode = matrix.Text(p.Error, style.Style{FG: th.Palette.Error.ToStyleColor(), NoShrink: true})
	} else {
		msgNode = matrix.Text(p.Message, style.Style{FG: th.Palette.FG.ToStyleColor(), NoShrink: true})
	}
	return matrix.Col(matrix.HostProps{Style: style.Style{NoShrink: true}}, row, msgNode)
}

// RadioOption defines one selectable choice inside a [RadioGroup].
type RadioOption struct {
	Value    string
	Label    string
	Disabled bool
}

// RadioProps configures a single morphonic [Radio] choice.
type RadioProps struct {
	Checked  bool
	Label    string
	Disabled bool
	Color    ColorRole
	FocusID  string
	TestID   string
	OnSelect func()
}

// Radio renders a focusable morphonic radio choice button.
func Radio(props RadioProps) matrix.Node {
	return matrix.FC(radioComponent, props)
}

func radioComponent(c *matrix.Ctx, p RadioProps) matrix.Node {
	th := UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	col := p.Color // reference NeoRadioButton dot: currentcolor (text colour unless a role is set)
	lfg := th.Palette.FG.ToStyleColor()
	if focus.Focused {
		lfg = th.Palette.Primary.ToStyleColor()
	}
	if p.Disabled {
		lfg = th.Palette.FGDisabled.BlendOver(th.Palette.BG).ToStyleColor()
	}
	selectFn := func() {
		if !p.Disabled && p.OnSelect != nil {
			p.OnSelect()
		}
	}
	indicator := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintMorphRadio(buf, rect, p.Checked, focus.Focused, p.Disabled, col, &th.Palette, th.Source, th.RenderMode)
		},
		matrix.HostProps{
			Style: style.Style{Width: style.Cells(3), Height: style.Cells(1), NoShrink: true},
		},
	)
	return matrix.Row(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !p.Disabled,
			TestID:    p.TestID,
			Style:     style.Style{Gap: 1, Height: style.Cells(1), AlignItems: style.AlignCenter, NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					selectFn()
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeySpace || ev.Key == term.KeyEnter {
						ev.StopPropagation()
						selectFn()
					}
				},
			},
		},
		indicator,
		matrix.Text(p.Label, style.Style{FG: lfg, TextWrap: style.WrapNone, NoShrink: true}),
	)
}

// RadioGroupProps configures a group of mutually exclusive [Radio] options.
type RadioGroupProps struct {
	Options    []RadioOption
	Value      string
	Label      string
	Horizontal bool
	Disabled   bool
	Color      ColorRole
	TestID     string
	OnChange   func(string)
}

// RadioGroup renders mutually exclusive [Radio] options with arrow-key & click selection.
func RadioGroup(props RadioGroupProps) matrix.Node {
	return matrix.FC(radioGroupComponent, props)
}

func radioGroupComponent(c *matrix.Ctx, p RadioGroupProps) matrix.Node {
	th := UseTheme(c)
	groupFocusPrefix := matrix.UseId(c)
	valState, setValState := matrix.UseState(c, p.Value)
	prevProp := matrix.UseRef(c, p.Value)
	if p.Value != prevProp.Current {
		prevProp.Current = p.Value
		valState = p.Value
		setValState(p.Value)
	}

	pick := func(v string) {
		if p.Disabled {
			return
		}
		setValState(v)
		if p.OnChange != nil {
			p.OnChange(v)
		}
	}

	curIdx := -1
	nodes := make([]matrix.Node, 0, len(p.Options))
	for i, opt := range p.Options {
		o := opt
		if valState == o.Value {
			curIdx = i
		}
		optFocusID := fmt.Sprintf("%s-opt-%d", groupFocusPrefix, i)
		nodes = append(nodes, Radio(RadioProps{
			Label:    o.Label,
			Checked:  valState == o.Value,
			Disabled: p.Disabled || o.Disabled,
			Color:    p.Color,
			FocusID:  optFocusID,
			TestID:   testIDWithSuffix(p.TestID, o.Value),
			OnSelect: func() { pick(o.Value) },
		}).(*matrix.Element).WithKey("rad-"+o.Value))
	}

	move := func(delta int) {
		if p.Disabled || len(p.Options) == 0 {
			return
		}
		n := len(p.Options)
		start := curIdx
		if start < 0 {
			if delta > 0 {
				start = -1
			} else {
				start = 0
			}
		}
		for step := 1; step <= n; step++ {
			idx := (start + delta*step + n*n) % n
			opt := p.Options[idx]
			if !opt.Disabled {
				pick(opt.Value)
				if svc := c.Services(); svc != nil {
					svc.SetFocus(fmt.Sprintf("%s-opt-%d", groupFocusPrefix, idx))
				}
				return
			}
		}
	}

	var list matrix.Node
	if p.Horizontal {
		list = matrix.Row(matrix.HostProps{Style: style.Style{Gap: 2, NoShrink: true}}, nodes...)
	} else {
		list = matrix.Col(matrix.HostProps{Style: style.Style{Gap: 0, NoShrink: true}}, nodes...)
	}

	var labelNode matrix.Node
	if p.Label != "" {
		labelNode = matrix.Text(p.Label, style.Style{FG: th.Palette.FG.ToStyleColor(), NoShrink: true})
	}
	return matrix.Col(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  style.Style{NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					switch ev.Key {
					case term.KeyLeft, term.KeyUp:
						ev.StopPropagation()
						move(-1)
					case term.KeyRight, term.KeyDown:
						ev.StopPropagation()
						move(+1)
					}
				},
			},
		},
		labelNode,
		list,
	)
}

// RangeProps configures a mouse-draggable and keyboard-adjustable morphonic [Range] slider.
type RangeProps struct {
	Value     float64
	Min       float64
	Max       float64
	Step      float64
	Label     string
	ShowValue *bool
	// Ticks marks every step along the track, where the handle stands at that step: faint
	// dots beyond the value, dots in the range's colour up to it (reference NeoRange ticks).
	// There are (Max-Min)/Step steps; one step or none draws no marks. In text mode a mark
	// takes a cell (┝ ┿ ┥), and the marks are drawn only when each has a cell to itself with
	// a plain one between.
	Ticks    bool
	Disabled bool
	ReadOnly bool
	Color    ColorRole
	// Elevation sets how deep the track is carved, 1 to 3 (clamped to the shallow range). The
	// track is always carved: a negative elevation is the same depth as its positive (the
	// reference draws the track at -|elevation|). 0 is the default depth, 2.
	Elevation int
	Width     style.Dimension
	FocusID   string
	TestID    string
	OnChange  func(float64)
}

// Range renders an inset morphonic track slider supporting mouse clicks, dragging,
// and keyboard Left/Right/Up/Down/Home/End/PageUp/PageDown increments.
func Range(props RangeProps) matrix.Node {
	return matrix.FC(rangeComponent, props)
}

func rangeComponent(c *matrix.Ctx, p RangeProps) matrix.Node {
	th := UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	minV := p.Min
	maxV := p.Max
	if maxV <= minV {
		maxV = minV + 100
	}
	step := p.Step
	if step <= 0 {
		step = 1
	}

	valState, setValState := matrix.UseState(c, clampFloat(p.Value, minV, maxV))
	prevProp := matrix.UseRef(c, p.Value)
	if p.Value != prevProp.Current {
		prevProp.Current = p.Value
		v := clampFloat(p.Value, minV, maxV)
		valState = v
		setValState(v)
	}
	dragging := matrix.UseRef(c, false)
	onMeasure, trackRect := matrix.UseMeasure(c)

	setValue := func(next float64) {
		if p.Disabled || p.ReadOnly {
			return
		}
		snapped := math.Round((next-minV)/step)*step + minV
		snapped = clampFloat(snapped, minV, maxV)
		setValState(snapped)
		if p.OnChange != nil {
			p.OnChange(snapped)
		}
	}

	updateFromX := func(localX int) {
		w := trackRect.W
		if w <= 1 {
			return
		}
		ratio := clamp01(float64(localX) / float64(w-1))
		setValue(minV + ratio*(maxV-minV))
	}

	// Reference NeoRange fill: 30% of currentcolor (the role colour, else the text colour).
	accentOK := th.Palette.RoleColor(p.Color)

	ratio := (valState - minV) / (maxV - minV)
	wDim := p.Width
	if wDim.IsAuto() {
		wDim = style.Cells(24)
	}
	depth := controlDepth(p.Elevation, rangeDefaultDepth)
	steps := 0
	if p.Ticks {
		// Reference: Math.round((max - min) / step) steps. Beyond a few thousand the marks
		// are a solid band at any width, so the count stops there.
		steps = int(min(math.Round((maxV-minV)/step), 4096))
	}

	trackCanvas := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintMorphRange(buf, rect, ratio, focus.Focused, accentOK, depth, steps, &th.Palette, th.Source, th.RenderMode)
		},
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !p.Disabled,
			TestID:    p.TestID,
			OnLayout:  onMeasure,
			Style:     style.Style{Width: wDim, Height: style.Cells(1), NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Button != term.MouseLeft {
						return // the slider acts on the left mouse button only
					}
					ev.StopPropagation()
					if p.Disabled || p.ReadOnly {
						return
					}
					dragging.Current = true
					updateFromX(ev.LocalX)
				},
				OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
					if dragging.Current && (ev.Action == term.MouseDrag || ev.Button == term.MouseLeft) {
						updateFromX(ev.LocalX)
					}
				},
				OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
					if dragging.Current {
						dragging.Current = false
						updateFromX(ev.LocalX)
					}
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					switch ev.Key {
					case term.KeyLeft, term.KeyDown:
						ev.StopPropagation()
						setValue(valState - step)
					case term.KeyRight, term.KeyUp:
						ev.StopPropagation()
						setValue(valState + step)
					case term.KeyPageDown:
						ev.StopPropagation()
						setValue(valState - step*10)
					case term.KeyPageUp:
						ev.StopPropagation()
						setValue(valState + step*10)
					case term.KeyHome:
						ev.StopPropagation()
						setValue(minV)
					case term.KeyEnd:
						ev.StopPropagation()
						setValue(maxV)
					}
				},
			},
		},
	)

	showVal := p.ShowValue == nil || *p.ShowValue
	var valNode matrix.Node
	if showVal {
		valNode = matrix.Text(fmt.Sprintf("%g", valState), style.Style{
			FG:       th.Palette.FGSecondary.ToStyleColor(),
			Attrs:    style.AttrBold,
			TextWrap: style.WrapNone,
			NoShrink: true,
		})
	}
	var labelNode matrix.Node
	if p.Label != "" {
		// reference NeoRange label: --neo-label-padding: 0
		labelNode = matrix.Text(p.Label, style.Style{FG: th.Palette.FG.ToStyleColor(), NoShrink: true})
	}

	return matrix.Col(
		matrix.HostProps{Style: style.Style{NoShrink: true, AlignSelf: style.AlignStart, HasAlignSelf: true}},
		labelNode,
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, Height: style.Cells(3), AlignItems: style.AlignCenter, NoShrink: true}}, trackCanvas, valNode),
	)
}

// SelectOption represents one selectable entry in a [Select] dropdown.
type SelectOption struct {
	Value    string
	Label    string
	Meta     string
	Disabled bool
}

// SelectProps configures a morphonic dropdown [Select] control.
type SelectProps struct {
	Options     []SelectOption
	Value       string
	Placeholder string
	Label       string
	Searchable  bool
	Clearable   bool
	Disabled    bool
	Elevation   int
	Glass       bool
	Color       ColorRole
	Rounded     Radius
	Width       style.Dimension
	FocusID     string
	TestID      string
	OnChange    func(string)
}

// Select renders a morphonic selector trigger that opens a Portal-backed option menu
// supporting keyboard Up/Down/Enter/Escape navigation, optional filtering, and mouse clicks.
func Select(props SelectProps) matrix.Node {
	return matrix.FC(selectComponent, props)
}

func selectComponent(c *matrix.Ctx, p SelectProps) matrix.Node {
	th := UseTheme(c)
	win := matrix.UseWindowSize(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	open, setOpen := matrix.UseState(c, false)
	query, setQuery := matrix.UseState(c, "")
	hiIdx, setHiIdx := matrix.UseState(c, 0)
	listTop := matrix.UseRef(c, 0) // first option row the open list shows
	onTriggerMeasure, triggerRect := matrix.UseMeasure(c)
	prevFocusRef := matrix.UseRef(c, "")
	wasOpenRef := matrix.UseRef(c, false)
	svc := c.Services()
	if open && !wasOpenRef.Current {
		if svc != nil {
			prevFocusRef.Current = svc.ActiveFocusID()
		}
		wasOpenRef.Current = true
	}
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if !open && wasOpenRef.Current {
			wasOpenRef.Current = false
			prevID := prevFocusRef.Current
			prevFocusRef.Current = ""
			if prevID != "" && svc != nil {
				svc.SetFocus(prevID)
			}
		}
		return nil
	}, open)

	valState, setValState := matrix.UseState(c, p.Value)
	prevProp := matrix.UseRef(c, p.Value)
	if p.Value != prevProp.Current {
		prevProp.Current = p.Value
		valState = p.Value
		setValState(p.Value)
	}

	filtered := make([]SelectOption, 0, len(p.Options))
	q := strings.ToLower(strings.TrimSpace(query))
	for _, opt := range p.Options {
		if q == "" || strings.Contains(strings.ToLower(opt.Label+" "+opt.Value), q) {
			filtered = append(filtered, opt)
		}
	}
	if hiIdx >= len(filtered) {
		hiIdx = max(0, len(filtered)-1)
	}
	// The highlight rests on an option that can be chosen: a disabled one hands it to the
	// nearest enabled option after it, else before it; a list with none has no highlight.
	if hiIdx < len(filtered) && filtered[hiIdx].Disabled {
		if i := selectEnabledFrom(filtered, hiIdx, 1); i >= 0 {
			hiIdx = i
		} else {
			hiIdx = selectEnabledFrom(filtered, hiIdx, -1)
		}
	}
	// moveHi steps the highlight to the next enabled option in direction dir, staying put
	// when there is none.
	moveHi := func(dir int) {
		if i := selectEnabledFrom(filtered, hiIdx+dir, dir); i >= 0 {
			setHiIdx(i)
		}
	}

	// closeMenu closes the list without choosing. The filter goes with it, so the list opens
	// unfiltered the next time.
	closeMenu := func() {
		setOpen(false)
		setQuery("")
	}

	choose := func(opt SelectOption) {
		if opt.Disabled {
			return
		}
		setValState(opt.Value)
		closeMenu()
		if p.OnChange != nil {
			p.OnChange(opt.Value)
		}
	}

	clearSel := func() {
		if p.Disabled {
			return
		}
		setValState("")
		closeMenu()
		if p.OnChange != nil {
			p.OnChange("")
		}
	}

	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if !open {
			return
		}
		switch ev.Key {
		case term.KeyEscape:
			ev.StopPropagation()
			closeMenu()
		case term.KeyUp:
			ev.StopPropagation()
			moveHi(-1)
		case term.KeyDown:
			ev.StopPropagation()
			moveHi(1)
		case term.KeyEnter:
			ev.StopPropagation()
			if hiIdx >= 0 && hiIdx < len(filtered) {
				choose(filtered[hiIdx])
			}
		}
	})

	disp := p.Placeholder
	if disp == "" {
		disp = "Select..."
	}
	dispFG := th.Palette.FGSecondary.ToStyleColor()
	for _, opt := range p.Options {
		if opt.Value == valState {
			disp = opt.Label
			if disp == "" {
				disp = opt.Value
			}
			dispFG = th.Palette.FG.ToStyleColor()
			break
		}
	}

	elev := p.Elevation
	if elev == 0 {
		elev = -2
	}
	wDim := p.Width
	if wDim.IsAuto() {
		wDim = style.Cells(24)
	}

	chevron := "↕" // reference NeoIconDoubleChevron (up/down), text colour

	var clearBtn matrix.Node
	if p.Clearable && valState != "" && !p.Disabled {
		clearBtn = matrix.TextProps(IconGlyph(IconClear), matrix.HostProps{
			TestID: testIDWithSuffix(p.TestID, "clear"),
			Style:  style.Style{FG: th.Palette.FGSecondary.ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					clearSel()
				},
			},
		})
	}

	trigger := Surface(
		SurfaceProps{
			Elevation: elev,
			Glass:     p.Glass,
			Rounded:   p.Rounded,
			Color:     p.Color,
			// Reference select = NeoInput: focus and the open list deepen the well (hover -1)
			// instead of drawing a ring.
			Hover:          -1,
			Hovered:        focus.Focused || open,
			Width:          wDim,
			Padding:        style.PadXY(1, 0),
			Gap:            1,
			FlexDirection:  style.Row,
			JustifyContent: style.JustifySpaceBetween,
			AlignItems:     style.AlignCenter,
			NoShrink:       true,
			FocusID:        focus.ID,
			Focusable:      !p.Disabled,
			TestID:         p.TestID,
			OnLayout:       onTriggerMeasure,
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch {
					case p.Disabled:
					case open:
						closeMenu()
					default:
						setOpen(true)
					}
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if !p.Disabled && p.Clearable && valState != "" && (ev.Key == term.KeyBackspace || ev.Key == term.KeyDelete) {
						ev.StopPropagation()
						clearSel()
						return
					}
					if !p.Disabled && (ev.Key == term.KeyEnter || ev.Key == term.KeySpace || ev.Key == term.KeyDown) {
						ev.StopPropagation()
						setOpen(true)
					}
				},
			},
		},
		matrix.Text(disp, style.Style{FG: dispFG, TextWrap: style.WrapTruncate, FlexGrow: 1}),
		clearBtn,
		matrix.Text(chevron, style.Style{FG: th.Palette.FG.ToStyleColor(), NoShrink: true}),
	)

	var labelNode matrix.Node
	if p.Label != "" {
		labelNode = fieldLabel(th, p.Label, false, p.Disabled, ValidationNone, true)
	}

	base := matrix.Col(matrix.HostProps{Style: style.Style{NoShrink: true}}, labelNode, trigger)
	if !open || triggerRect.Empty() {
		return base
	}

	popW := max(20, triggerRect.W)
	if wDim.Unit == style.UnitCells {
		popW = max(popW, int(wDim.Value))
	}
	for _, opt := range filtered {
		lbl := opt.Label
		if lbl == "" {
			lbl = opt.Value
		}
		rowW := 2 + term.StringWidth(lbl) + 4 // prefix + label + row pad + border
		if opt.Meta != "" {
			rowW += 2 + term.StringWidth(opt.Meta)
		}
		if rowW > popW {
			popW = rowW
		}
	}
	if win.W > 2 {
		popW = min(popW, win.W-2)
	}
	// The list shows at most ten options, never more than the window holds, scrolled so the
	// highlighted one stays in view.
	frameH := 2
	if p.Searchable {
		frameH += 3
	}
	rows := min(10, len(filtered))
	if win.H > 0 && rows > 0 {
		rows = max(1, min(rows, win.H-frameH))
	}
	top := listTop.Current
	switch {
	case hiIdx < top:
		top = hiIdx
	case hiIdx >= top+rows:
		top = hiIdx - rows + 1
	}
	top = max(0, min(top, len(filtered)-rows))
	listTop.Current = top
	popH := rows + frameH
	px := triggerRect.X
	py := triggerRect.Y + triggerRect.H
	if py+popH > win.H && triggerRect.Y-popH >= 0 {
		py = triggerRect.Y - popH
	}
	if px+popW > win.W {
		px = max(0, win.W-popW)
	}

	var menuNodes []matrix.Node
	if p.Searchable {
		menuNodes = append(menuNodes, Input(InputProps{
			Value:       query,
			Placeholder: "Filter...",
			AutoFocus:   true,
			TestID:      testIDWithSuffix(p.TestID, "search"),
			OnChange:    func(s string) { setQuery(s); setHiIdx(0) },
			OnSubmit: func(_ string) {
				if hiIdx >= 0 && hiIdx < len(filtered) {
					choose(filtered[hiIdx])
				}
			},
		}))
	}
	for i, opt := range filtered[top : top+rows] {
		idx := top + i
		o := opt
		isSel := o.Value == valState
		isHi := idx == hiIdx
		rowBG := style.NoColor
		rowFG := th.Palette.FG.ToStyleColor()
		if isHi {
			// Reference list items: flat buttons pressed to inset-1 with highlight text.
			rowBG = th.Palette.BGInset.ToStyleColor()
			rowFG = th.Palette.FGHighlight.ToStyleColor()
		}
		if o.Disabled {
			rowFG = th.Palette.FGDisabled.BlendOver(th.Palette.BG).ToStyleColor()
		}
		// Reference select checkmark is an affix after the label.
		check := " "
		if isSel {
			check = IconGlyph(IconConfirm)
		}
		lbl := o.Label
		if lbl == "" {
			lbl = o.Value
		}
		menuNodes = append(menuNodes, matrix.Row(
			matrix.HostProps{
				TestID: testIDWithSuffix(p.TestID, "opt-"+o.Value),
				Style:  style.Style{BG: rowBG, Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 2, JustifyContent: style.JustifySpaceBetween, NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
						if !o.Disabled {
							setHiIdx(idx)
						}
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						choose(o)
					},
				},
			},
			matrix.Text(lbl, style.Style{FG: rowFG, TextWrap: style.WrapTruncate}),
			matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
				func() matrix.Node {
					if o.Meta == "" {
						return nil
					}
					return matrix.Text(o.Meta, style.Style{FG: th.Palette.FGSecondary.ToStyleColor(), NoShrink: true})
				}(),
				matrix.Text(check, style.Style{FG: rowFG, NoShrink: true}),
			),
		).WithKey("opt-"+o.Value))
	}

	portal := matrix.Portal(
		matrix.PortalProps{ZIndex: 620, FocusTrap: true},
		matrix.FC(selectOverlayComponent, selectOverlayProps{
			props:     p,
			th:        th,
			px:        px,
			py:        py,
			popW:      popW,
			menuNodes: menuNodes,
			filtered:  filtered,
			hiIdx:     hiIdx,
			close:     closeMenu,
			move:      moveHi,
			choose:    choose,
		}),
	)

	return matrix.Fragment(base, portal)
}

// selectEnabledFrom returns the index of the first enabled option at or after i stepping by
// dir (+1 or -1), or -1 when there is none.
func selectEnabledFrom(opts []SelectOption, i, dir int) int {
	for ; i >= 0 && i < len(opts); i += dir {
		if !opts[i].Disabled {
			return i
		}
	}
	return -1
}

type selectOverlayProps struct {
	props     SelectProps
	th        ThemeHandle
	px, py    int
	popW      int
	menuNodes []matrix.Node
	filtered  []SelectOption
	hiIdx     int
	close     func()    // closes the list without choosing
	move      func(int) // steps the highlight to the next enabled option (+1) or the previous one (-1)
	choose    func(SelectOption)
}

func selectOverlayComponent(c *matrix.Ctx, sp selectOverlayProps) matrix.Node {
	p := sp.props
	focus := matrix.UseFocus(c, matrix.FocusOpts{AutoFocus: !p.Searchable})
	return matrix.Box(
		matrix.HostProps{
			Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(_ *matrix.SyntheticMouseEvent) { sp.close() },
			},
		},
		Surface(
			SurfaceProps{
				Elevation: 2, // reference popover: select elevation + hover (3 - 1)
				Shadow:    false,
				Glass:     p.Glass,
				Rounded:   p.Rounded,
				Position:  style.PositionAbsolute,
				Left:      style.IntPtr(sp.px),
				Top:       style.IntPtr(sp.py),
				Width:     style.Cells(sp.popW),
				Padding:   style.PadXY(0, 0),
				Gap:       0,
				FocusID:   focus.ID,
				Focusable: !p.Searchable,
				TestID:    testIDWithSuffix(p.TestID, "menu"),
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					OnClick:     func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					// The wheel walks the highlight, which scrolls a long list.
					OnWheel: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						switch ev.Action {
						case term.MouseWheelUp:
							sp.move(-1)
						case term.MouseWheelDown:
							sp.move(1)
						}
					},
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						switch ev.Key {
						case term.KeyEscape:
							ev.StopPropagation()
							sp.close()
						case term.KeyUp:
							ev.StopPropagation()
							sp.move(-1)
						case term.KeyDown:
							ev.StopPropagation()
							sp.move(1)
						case term.KeyEnter:
							ev.StopPropagation()
							if sp.hiIdx >= 0 && sp.hiIdx < len(sp.filtered) {
								sp.choose(sp.filtered[sp.hiIdx])
							}
						}
					},
				},
			},
			sp.menuNodes...,
		),
	)
}

// pinStepRune applies the reference NeoPin ArrowUp/ArrowDown rule to one cell.
func pinStepRune(r rune, up bool) rune {
	switch {
	case r == 0 || (r >= '0' && r <= '9'):
		d := 0
		if r != 0 {
			d = int(r - '0')
		}
		if up {
			d = min(9, d+1)
		} else {
			d = max(0, d-1)
		}
		return rune('0' + d)
	case up:
		return unicode.ToUpper(r)
	default:
		return unicode.ToLower(r)
	}
}

func insertSliceRunes(src []rune, idx int, ins []rune) []rune {
	idx = max(0, min(len(src), idx))
	out := make([]rune, 0, len(src)+len(ins))
	out = append(out, src[:idx]...)
	out = append(out, ins...)
	out = append(out, src[idx:]...)
	return out
}

// decimalPlaces returns how many decimal places the shortest representation of v uses,
// capped at 9 (beyond that a value is float noise, not a decimal the user entered).
func decimalPlaces(v float64) int {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return min(9, len(s)-i-1)
	}
	return 0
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

func clampFloat(v, minV, maxV float64) float64 {
	if v < minV || math.IsNaN(v) {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// fieldLabel renders a reference NeoLabel: text colour, normal weight, padded to line up with
// the field text (label padding 0 1rem), the required asterisk in the error colour at 75%
// with no gap, and the error or success colour when validation marks the field.
func fieldLabel(th ThemeHandle, text string, required, disabled bool, val ValidationState, aligned bool) matrix.Node {
	fg := th.Palette.FG
	switch val {
	case ValidationInvalid:
		fg = th.Palette.Error
	case ValidationValid:
		fg = th.Palette.Success
	}
	if disabled {
		fg = fg.WithAlpha(0.8).BlendOver(th.Palette.BG) // --neo-opacity-disabled
	}
	pad := 1
	if aligned {
		pad = 2
	}
	lbl := matrix.Text(text, style.Style{FG: fg.ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true})
	if !required {
		return matrix.Row(matrix.HostProps{Style: style.Style{Padding: style.Edges{Left: pad}, NoShrink: true}}, lbl)
	}
	star := matrix.Text("*", style.Style{FG: th.Palette.Error.WithAlpha(0.75).BlendOver(th.Palette.BG).ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true})
	return matrix.Row(matrix.HostProps{Style: style.Style{Padding: style.Edges{Left: pad}, NoShrink: true}}, lbl, star)
}

func stepAlign(center bool) style.TextAlign {
	if center {
		return style.TextCenter
	}
	return style.TextLeft
}

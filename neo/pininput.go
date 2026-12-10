package neo

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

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

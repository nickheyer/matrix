package ui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// PinInputProps configures a segmented [PinInput] (e.g. OTP/2FA code entry).
type PinInputProps struct {
	Value        string
	DefaultValue string
	Controlled   bool
	Count        int
	Groups       int
	Separator    string
	Label        string
	Mask         bool
	Disabled     bool
	ReadOnly     bool
	Variant      Variant
	Error        string
	Message      string
	FocusID      string
	AutoFocus    bool
	TestID       string
	Style        style.Style
	OnChange     func(string)
	OnComplete   func(string)
}

// PinInput renders segmented PIN/OTP input cells with auto-advance, backspace
// retreat, left/right navigation, and paste distribution.
func PinInput(props PinInputProps) matrix.Node {
	return matrix.FC(pinInputComponent, props)
}

func pinInputComponent(c *matrix.Ctx, p PinInputProps) matrix.Node {
	th := matrix.UseTheme(c)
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
		cur := liveCells.Current
		idx := max(0, min(total-1, liveIdx.Current))
		switch {
		case ev.Key == term.KeyLeft:
			ev.StopPropagation()
			if idx > 0 {
				setActiveIdx(idx - 1)
			}
		case ev.Key == term.KeyRight:
			ev.StopPropagation()
			if idx < total-1 {
				setActiveIdx(idx + 1)
			}
		case ev.Key == term.KeyUp || ev.Key == term.KeyDown:
			ev.StopPropagation()
			next := make([]rune, total)
			copy(next, cur)
			next[idx] = pinStepRune(next[idx], ev.Key == term.KeyUp)
			emit(next, idx)
		case ev.Key == term.KeyBackspace:
			ev.StopPropagation()
			next := make([]rune, total)
			copy(next, cur)
			if next[idx] != 0 {
				next[idx] = 0
				emit(next, idx)
			} else if idx > 0 {
				next[idx-1] = 0
				emit(next, idx-1)
			}
		case ev.Key == term.KeyDelete:
			ev.StopPropagation()
			next := make([]rune, total)
			copy(next, cur)
			next[idx] = 0
			emit(next, idx)
		case ev.Key == term.KeyRune && !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt):
			ev.StopPropagation()
			if unicode.IsControl(ev.Rune) || unicode.IsSpace(ev.Rune) {
				return
			}
			next := make([]rune, total)
			copy(next, cur)
			next[idx] = ev.Rune
			nextIdx := idx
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

	sep := p.Separator
	if sep == "" && groups > 1 {
		sep = "-"
	}

	var cellNodes []matrix.Node
	for g := 0; g < groups; g++ {
		if g > 0 && sep != "" {
			cellNodes = append(cellNodes, matrix.Text(sep, style.Style{
				FG:       th.TextSecondary,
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
			cellFocused := focus.Focused && activeIdx == idx
			borderCol := th.Border
			if p.Error != "" {
				borderCol = th.Danger
			} else if cellFocused {
				borderCol = th.BorderFocused
				if p.Variant != VariantDefault {
					borderCol = th.VariantColor(p.Variant)
				}
			}
			fg := th.TextPrimary
			if p.Disabled {
				fg = th.TextMuted
			}

			cellNodes = append(cellNodes, matrix.Box(
				matrix.HostProps{
					TestID: subTestID(p.TestID, fmt.Sprintf("cell-%d", idx)),
					Style: style.Style{
						Width:          style.Cells(5),
						Height:         style.Cells(3),
						BG:             th.Surface,
						Border:         th.BorderPreset,
						BorderColor:    borderCol,
						JustifyContent: style.JustifyCenter,
						AlignItems:     style.AlignCenter,
						NoShrink:       true,
					},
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
				matrix.Text(ch, style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
			).WithKey(fmt.Sprintf("pin-%d", idx)))
		}
	}

	row := matrix.Row(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !p.Disabled,
			TestID:    p.TestID,
			Style:     style.Style{Gap: 1, AlignItems: style.AlignCenter, NoShrink: true}.Merge(p.Style),
			Handlers: matrix.EventHandlers{
				OnKeyDown: handleKey,
				OnPaste:   handlePaste,
			},
		},
		cellNodes...,
	)

	vState := ValidationNone
	if p.Error != "" {
		vState = ValidationInvalid
	}
	if p.Label == "" && p.Error == "" && p.Message == "" {
		return row
	}
	return Field(FieldProps{
		Label:      p.Label,
		Helper:     p.Message,
		Error:      p.Error,
		Validation: vState,
		Disabled:   p.Disabled,
	}, row)
}

func pinStepRune(r rune, up bool) rune {
	if r == 0 || (r >= '0' && r <= '9') {
		d := 0
		if r != 0 {
			d = int(r - '0')
		}
		if up {
			d = (d + 1) % 10
		} else {
			d = (d + 9) % 10
		}
		return rune('0' + d)
	}
	if r >= 'a' && r <= 'z' && up {
		return unicode.ToUpper(r)
	}
	if r >= 'A' && r <= 'Z' && !up {
		return unicode.ToLower(r)
	}
	return r
}

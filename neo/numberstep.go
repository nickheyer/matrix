package neo

import (
	"math"
	"strconv"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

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

// decimalPlaces returns how many decimal places the shortest representation of v uses,
// capped at 9 (beyond that a value is float noise, not a decimal the user entered).
func decimalPlaces(v float64) int {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return min(9, len(s)-i-1)
	}
	return 0
}

func stepAlign(center bool) style.TextAlign {
	if center {
		return style.TextCenter
	}
	return style.TextLeft
}

package ui

import (
	"math"
	"strconv"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// NumberStepProps configures a numeric stepper ([NumberStep]: `− val +`).
type NumberStepProps struct {
	Value     float64
	Min       *float64
	Max       *float64
	Step      float64
	Precision int
	Label     string
	Disabled  bool
	ReadOnly  bool
	Variant   Variant
	FocusID   string
	TestID    string
	Style     style.Style
	OnChange  func(float64)
}

// NumberStep renders a focusable numeric stepper with minus/plus buttons and
// keyboard Up/Down/Left/Right/`+`/`-` adjustments.
func NumberStep(props NumberStepProps) matrix.Node {
	return matrix.FC(numberStepComponent, props)
}

func numberStepComponent(c *matrix.Ctx, p NumberStepProps) matrix.Node {
	th := matrix.UseTheme(c)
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
		scale := math.Pow10(max(decimalPlaces(step), decimalPlaces(valState)))
		next := clampVal(math.Round((valState+delta)*scale) / scale)
		setValState(next)
		if p.OnChange != nil {
			p.OnChange(next)
		}
	}

	prec := p.Precision
	if prec < 0 {
		prec = 0
	}
	valText := strconv.FormatFloat(valState, 'f', prec, 64)

	atMin := p.Min != nil && valState <= *p.Min
	atMax := p.Max != nil && valState >= *p.Max

	decFG := th.Accent
	if p.Variant != VariantDefault {
		decFG = th.VariantColor(p.Variant)
	}
	incFG := decFG
	if p.Disabled || atMin {
		decFG = th.TextMuted
	}
	if p.Disabled || atMax {
		incFG = th.TextMuted
	}

	borderCol := th.Border
	if focus.Focused {
		borderCol = th.BorderFocused
	}
	valFG := th.TextPrimary
	if p.Disabled {
		valFG = th.TextMuted
	}

	btnStyle := func() style.Style {
		return style.Style{
			Padding:  style.PadXY(1, 0),
			BG:       th.SurfaceElevated,
			NoShrink: true,
		}
	}

	control := matrix.Row(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !p.Disabled,
			TestID:    p.TestID,
			Style: style.Style{
				Height:      style.Cells(3),
				BG:          th.Surface,
				Border:      th.BorderPreset,
				BorderColor: borderCol,
				AlignItems:  style.AlignCenter,
				NoShrink:    true,
			}.Merge(p.Style),
			Handlers: matrix.EventHandlers{
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if p.Disabled || p.ReadOnly {
						return
					}
					switch {
					case ev.Key == term.KeyLeft || ev.Key == term.KeyDown || (ev.Key == term.KeyRune && ev.Rune == '-'):
						ev.StopPropagation()
						applyDelta(-step)
					case ev.Key == term.KeyRight || ev.Key == term.KeyUp || (ev.Key == term.KeyRune && (ev.Rune == '+' || ev.Rune == '=')):
						ev.StopPropagation()
						applyDelta(step)
					}
				},
			},
		},
		matrix.Box(
			matrix.HostProps{
				TestID: subTestID(p.TestID, "dec"),
				Style:  btnStyle(),
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						applyDelta(-step)
					},
				},
			},
			matrix.Text("−", style.Style{FG: decFG, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		),
		matrix.Text(valText, style.Style{
			FG:        valFG,
			Attrs:     style.AttrBold,
			MinWidth:  6,
			TextAlign: style.TextCenter,
			Padding:   style.PadXY(1, 0),
			TextWrap:  style.WrapNone,
			NoShrink:  true,
		}),
		matrix.Box(
			matrix.HostProps{
				TestID: subTestID(p.TestID, "inc"),
				Style:  btnStyle(),
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						applyDelta(step)
					},
				},
			},
			matrix.Text("+", style.Style{FG: incFG, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		),
	)

	if p.Label == "" {
		return control
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{Gap: 0, NoShrink: true}},
		matrix.Text(p.Label, style.Style{FG: th.TextPrimary, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		control,
	)
}

func decimalPlaces(v float64) int {
	s := strconv.FormatFloat(math.Abs(v), 'f', -1, 64)
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		return len(s) - dot - 1
	}
	return 0
}

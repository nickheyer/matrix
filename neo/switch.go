package neo

import (
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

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

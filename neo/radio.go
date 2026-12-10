package neo

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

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

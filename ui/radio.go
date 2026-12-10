package ui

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

// RadioProps configures a single focusable [Radio] choice button.
type RadioProps struct {
	Checked  bool
	Label    string
	Disabled bool
	Variant  Variant
	FocusID  string
	TestID   string
	OnSelect func()
}

// Radio renders a single themed radio option with keyboard and click activation.
func Radio(props RadioProps) matrix.Node {
	return matrix.FC(radioComponent, props)
}

func radioComponent(c *matrix.Ctx, p RadioProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})

	glyph := "( )"
	glyphFG := th.TextMuted
	labelFG := th.TextPrimary
	if p.Checked {
		glyph = "(●)"
		glyphFG = th.Accent
		if p.Variant != VariantDefault {
			glyphFG = th.VariantColor(p.Variant)
		}
	}
	if focus.Focused {
		labelFG = th.Accent
		if !p.Checked {
			glyphFG = th.Accent
		}
	}
	if p.Disabled {
		glyphFG = th.TextMuted
		labelFG = th.TextMuted
	}

	selectFn := func() {
		if !p.Disabled && p.OnSelect != nil {
			p.OnSelect()
		}
	}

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
		matrix.Text(glyph, style.Style{FG: glyphFG, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		matrix.Text(p.Label, style.Style{FG: labelFG, TextWrap: style.WrapNone, NoShrink: true}),
	)
}

// RadioGroupProps configures a group of mutually exclusive [Radio] options.
type RadioGroupProps struct {
	Options    []RadioOption
	Value      string
	Label      string
	Horizontal bool
	Disabled   bool
	Variant    Variant
	TestID     string
	Style      style.Style
	OnChange   func(string)
}

// RadioGroup renders mutually exclusive [Radio] choices with arrow-key and click navigation.
func RadioGroup(props RadioGroupProps) matrix.Node {
	return matrix.FC(radioGroupComponent, props)
}

func radioGroupComponent(c *matrix.Ctx, p RadioGroupProps) matrix.Node {
	th := matrix.UseTheme(c)
	prefix := "radio-" + matrix.UseID(c)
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
		optFocusID := fmt.Sprintf("%s-opt-%d", prefix, i)
		nodes = append(nodes, Radio(RadioProps{
			Label:    o.Label,
			Checked:  valState == o.Value,
			Disabled: p.Disabled || o.Disabled,
			Variant:  p.Variant,
			FocusID:  optFocusID,
			TestID:   subTestID(p.TestID, o.Value),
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
					svc.SetFocus(fmt.Sprintf("%s-opt-%d", prefix, idx))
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

	group := matrix.Col(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  style.Style{Gap: 0, NoShrink: true}.Merge(p.Style),
			Handlers: matrix.EventHandlers{
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					switch ev.Key {
					case term.KeyDown, term.KeyRight:
						ev.StopPropagation()
						move(1)
					case term.KeyUp, term.KeyLeft:
						ev.StopPropagation()
						move(-1)
					}
				},
			},
		},
		list,
	)
	if p.Label == "" {
		return group
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{Gap: 0, NoShrink: true}},
		matrix.Text(p.Label, style.Style{FG: th.TextPrimary, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		group,
	)
}

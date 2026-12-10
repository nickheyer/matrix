package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// CheckboxProps configures an interactive checkbox.
type CheckboxProps struct {
	Label    string
	Checked  bool
	OnChange func(bool)
	FocusID  string
	TestID   string
	Style    style.Style // laid over the checkbox's own style
}

// Checkbox renders a focusable, clickable checkbox control whose hit target hugs the
// indicator and label (DOM inline-flex behavior rather than stretching across empty row space).
func Checkbox(props CheckboxProps) matrix.Node {
	return matrix.FC(checkboxComponent, props)
}

func checkboxComponent(c *matrix.Ctx, p CheckboxProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	toggle := func() {
		if p.OnChange != nil {
			p.OnChange(!p.Checked)
		}
	}
	boxText := "[ ]"
	boxFG := th.TextMuted
	boxBG := th.SurfaceElevated
	if p.Checked {
		boxText = "[✓]"
		boxFG = th.TextInverse
		boxBG = th.Accent
	}
	if focus.Focused && !p.Checked {
		boxFG = th.Accent
		boxBG = th.SurfaceHover
	}
	labelColor := th.TextPrimary
	if focus.Focused {
		labelColor = th.Accent
	}
	return matrix.Row(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style: style.Style{
				Gap:          1,
				Height:       style.Cells(1),
				NoShrink:     true,
				AlignSelf:    style.AlignStart,
				HasAlignSelf: true,
				MouseShape:   style.MouseShapePointer,
			}.Merge(p.Style),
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
		matrix.Box(
			matrix.HostProps{Style: style.Style{BG: boxBG, Height: style.Cells(1), NoShrink: true}},
			matrix.Text(boxText, style.Style{FG: boxFG, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		),
		matrix.Text(p.Label, style.Style{FG: labelColor, TextWrap: style.WrapNone, NoShrink: true}),
	)
}

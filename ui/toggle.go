package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ToggleProps configures a modern pill switch.
type ToggleProps struct {
	Label    string
	Value    bool
	OnChange func(bool)
	FocusID  string
	TestID   string
	Style    style.Style // laid over the toggle's own style
}

// Toggle renders a modern switch control whose hit target hugs the pill and label.
func Toggle(props ToggleProps) matrix.Node {
	return matrix.FC(toggleComponent, props)
}

func toggleComponent(c *matrix.Ctx, p ToggleProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	flip := func() {
		if p.OnChange != nil {
			p.OnChange(!p.Value)
		}
	}
	track := "○─"
	trackFG := th.TextMuted
	trackBG := th.SurfaceElevated
	if p.Value {
		track = "─●"
		trackFG = th.TextInverse
		trackBG = th.Accent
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
					flip()
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeySpace || ev.Key == term.KeyEnter {
						ev.StopPropagation()
						flip()
					}
				},
			},
		},
		matrix.Box(
			matrix.HostProps{Style: style.Style{BG: trackBG, Padding: style.PadXY(1, 0), Height: style.Cells(1), NoShrink: true}},
			matrix.Text(track, style.Style{FG: trackFG, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		),
		matrix.Text(p.Label, style.Style{FG: func() style.Color {
			if focus.Focused {
				return th.Accent
			}
			return th.TextPrimary
		}(), TextWrap: style.WrapNone, NoShrink: true}),
	)
}

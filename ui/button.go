package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ButtonProps configures an interactive Button widget.
type ButtonProps struct {
	Label    string
	Icon     string
	Variant  Variant
	Disabled bool
	FocusID  string
	TestID   string
	// Style is laid over the button's own style (see style.Style.Merge): a Width, a Margin,
	// another AlignSelf.
	Style   style.Style
	OnClick func()
}

// Button renders a modern focusable/clickable button with hover and active states.
func Button(props ButtonProps) matrix.Node {
	return matrix.FC(buttonComponent, props)
}

func buttonComponent(c *matrix.Ctx, props ButtonProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: props.FocusID})
	hovered, setHovered := matrix.UseState(c, false)

	bg := th.SurfaceElevated
	fg := th.TextPrimary
	borderColor := th.Border

	switch props.Variant {
	case VariantPrimary:
		bg = th.Accent
		fg = th.TextInverse
		borderColor = th.Accent
		if hovered {
			bg = th.AccentHover
		}
	case VariantSecondary:
		bg = th.AccentSubtle
		fg = th.Accent
		borderColor = th.Accent
	case VariantGhost:
		bg = style.NoColor
		fg = th.TextSecondary
		borderColor = style.NoColor
		if hovered {
			bg = th.SurfaceHover
			fg = th.TextPrimary
		}
	case VariantSuccess:
		bg = th.SuccessSubtle
		fg = th.Success
		borderColor = th.Success
	case VariantWarning:
		bg = th.WarningSubtle
		fg = th.Warning
		borderColor = th.Warning
	case VariantDanger:
		bg = th.DangerSubtle
		fg = th.Danger
		borderColor = th.Danger
	default:
		if hovered {
			bg = th.SurfaceHover
		}
	}

	if focus.Focused {
		borderColor = th.BorderFocused
	}
	if props.Disabled {
		fg = th.TextMuted
		bg = th.Surface
		borderColor = th.BorderSubtle
	}

	label := props.Label
	if props.Icon != "" {
		label = props.Icon + " " + label
	}

	attrs := style.AttrBold
	if props.Disabled {
		attrs = style.AttrDim
	}

	// The focused button says so: markers in the two cells either side of the label (the
	// button has no border whose color could), in the label's own color so that they show on
	// every variant's background, and an underlined label. The button keeps its size.
	edgeL, edgeR := "  ", "  "
	if focus.Focused && !props.Disabled {
		edgeL, edgeR = "▸ ", " ◂"
		attrs |= style.AttrUnderline
	}
	edgeStyle := style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}

	trigger := func() {
		if !props.Disabled && props.OnClick != nil {
			props.OnClick()
		}
	}

	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !props.Disabled,
			TestID:    props.TestID,
			Style: style.Style{
				BG:             bg,
				FG:             fg,
				Height:         style.Cells(1),
				BorderColor:    borderColor,
				NoShrink:       true,
				FlexDirection:  style.Row,
				JustifyContent: style.JustifyCenter,
				AlignItems:     style.AlignCenter,
				AlignSelf:      style.AlignStart,
				HasAlignSelf:   true,
				MouseShape:     buttonMouseShape(props.Disabled),
			}.Merge(props.Style),
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					trigger()
				},
				OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) { setHovered(true) },
				OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) { setHovered(false) },
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeyEnter || ev.Key == term.KeySpace {
						ev.StopPropagation()
						trigger()
					}
				},
			},
		},
		matrix.Text(edgeL, edgeStyle),
		matrix.Text(label, style.Style{
			FG:       fg,
			Attrs:    attrs,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}),
		matrix.Text(edgeR, edgeStyle),
	)
}

// buttonMouseShape is the pointer over a button: a hand, or "not allowed" while it is disabled.
func buttonMouseShape(disabled bool) style.MouseShape {
	if disabled {
		return style.MouseShapeNotAllowed
	}
	return style.MouseShapePointer
}

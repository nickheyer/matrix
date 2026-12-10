package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// ChipProps configures a compact, clickable inline action label without a focus stop.
type ChipProps struct {
	Label            string
	Keys             string
	Active           bool
	Compact          bool
	Disabled         string // non-empty disables OnClick and shows reason in a tooltip
	Tooltip          string
	TooltipPlacement Placement
	TestID           string
	Style            style.Style
	OnClick          func()
}

// Chip renders a hoverable inline label/keycap action chip suitable for headers and toolbars.
func Chip(props ChipProps) matrix.Node {
	return matrix.FC(chipComponent, props)
}

func chipComponent(c *matrix.Ctx, p ChipProps) matrix.Node {
	th := matrix.UseTheme(c)
	hover, setHover := matrix.UseState(c, false)

	st := style.Style{
		Height:     style.Cells(1),
		Padding:    style.PadXY(1, 0),
		Gap:        1,
		NoShrink:   true,
		MouseShape: style.MouseShapePointer,
	}
	if p.Compact {
		st.Padding = style.PadXY(0, 0)
	}

	fg := th.TextSecondary
	attrs := style.AttrNone
	switch {
	case p.Disabled != "":
		fg = th.TextMuted
		attrs = style.AttrStrikethrough
		st.MouseShape = style.MouseShapeNotAllowed
	case p.Active:
		fg = th.Accent
		attrs = style.AttrBold
		st.BG = th.AccentSubtle
	case hover:
		st.BG = th.SurfaceHover
	}
	st = st.Merge(p.Style)

	var keysNode matrix.Node
	if p.Keys != "" {
		keysNode = matrix.Text(p.Keys, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true})
	}

	node := matrix.Row(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  st,
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					if p.Disabled == "" && p.OnClick != nil {
						p.OnClick()
					}
				},
				OnMouseEnter: func(*matrix.SyntheticMouseEvent) { setHover(true) },
				OnMouseLeave: func(*matrix.SyntheticMouseEvent) { setHover(false) },
			},
		},
		matrix.Text(p.Label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone, NoShrink: true}),
		keysNode,
	)

	tipText := p.Tooltip
	placement := p.TooltipPlacement
	if p.Disabled != "" {
		tipText = p.Disabled
		if placement == PlacementAuto {
			placement = PlacementTopCenter
		}
	} else if placement == PlacementAuto {
		placement = PlacementBottomStart
	}

	if tipText == "" {
		return node
	}
	return Tooltip(TooltipProps{Text: tipText, Placement: placement}, node)
}

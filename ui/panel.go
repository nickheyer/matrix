package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// PanelProps configures an elevated, bordered surface panel.
type PanelProps struct {
	Title       string
	Subtitle    string
	Focused     bool
	Style       style.Style
	TestID      string
	HeaderRight matrix.Node
}

type panelComponentProps struct {
	props    PanelProps
	children []matrix.Node
}

// Panel renders a crisp themed card/panel with optional title and right-aligned header slot.
func Panel(props PanelProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(panelComponent, panelComponentProps{props: props, children: children})
}

func panelComponent(c *matrix.Ctx, cp panelComponentProps) matrix.Node {
	p := cp.props
	th := matrix.UseTheme(c)
	st := p.Style
	if !st.BG.IsSet() {
		st.BG = th.Surface
	}
	if st.Border == style.BorderNone {
		st.Border = th.BorderPreset
	}
	if !st.BorderColor.IsSet() {
		if p.Focused {
			st.BorderColor = th.BorderFocused
		} else {
			st.BorderColor = th.Border
		}
	}
	if p.Title != "" && p.HeaderRight == nil && p.Subtitle == "" {
		st.BorderTitle = p.Title
		if p.Focused {
			st.FG = th.Accent
		} else {
			st.FG = th.TextPrimary
		}
	}

	var body []matrix.Node
	if p.Title != "" && (p.HeaderRight != nil || p.Subtitle != "") {
		body = append(body, panelHeader(th, p))
	}
	body = append(body, cp.children...)
	return matrix.Box(matrix.HostProps{Style: st, TestID: p.TestID}, body...)
}

// panelHeader is the one-row header of a Panel with a subtitle or a header slot. What does
// not fit is cut, the subtitle before the title; the slot keeps its width.
func panelHeader(th *style.Theme, p PanelProps) matrix.Node {
	var subtitle, right matrix.Node
	if p.Subtitle != "" {
		// gives way before the title does
		subtitle = matrix.Text(p.Subtitle, style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate, FlexShrink: 1 << 20})
	}
	if p.HeaderRight != nil {
		right = matrix.Box(matrix.HostProps{Style: style.Style{NoShrink: true}}, p.HeaderRight)
	}
	return matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:         style.Cells(1),
				Padding:        style.PadXY(1, 0),
				Gap:            1,
				BG:             th.SurfaceElevated,
				JustifyContent: style.JustifySpaceBetween,
				NoShrink:       true,
			},
		},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, Overflow: style.OverflowHidden}},
			matrix.Text(p.Title, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
			subtitle,
		),
		right,
	)
}

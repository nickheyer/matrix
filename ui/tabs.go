package ui

import (
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// TabItem defines one tab in a Tabs strip.
type TabItem struct {
	ID    string
	Label string
	Badge string
}

// TabsProps configures an interactive horizontal tab bar.
type TabsProps struct {
	Items    []TabItem
	ActiveID string
	OnChange func(id string)
	TestID   string      // names the strip; the tab of item X is "<TestID>-tab-X" ("tab-X" without a TestID)
	Style    style.Style // laid over the strip's own style
}

// Tabs renders a sleek modern tab strip with active accent underline and click support.
func Tabs(props TabsProps) matrix.Node {
	return matrix.FC(tabsComponent, props)
}

func tabsComponent(c *matrix.Ctx, p TabsProps) matrix.Node {
	th := matrix.UseTheme(c)
	nodes := make([]matrix.Node, 0, len(p.Items))
	for _, item := range p.Items {
		it := item
		active := it.ID == p.ActiveID
		fg := th.TextSecondary
		bg := style.NoColor
		attrs := style.AttrNone
		indicator := " "
		indColor := th.BorderSubtle
		if active {
			fg = th.Accent
			bg = th.SurfaceElevated
			attrs = style.AttrBold
			indicator = "━"
			indColor = th.Accent
		}
		label := it.Label
		if it.Badge != "" {
			label += " (" + it.Badge + ")"
		}
		indLine := strings.Repeat(indicator, max(1, term.StringWidth(label)+2))

		nodes = append(nodes, matrix.Col(
			matrix.HostProps{
				TestID: subTestID(p.TestID, "tab-"+it.ID),
				Style:  style.Style{BG: bg, NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if p.OnChange != nil {
							p.OnChange(it.ID)
						}
					},
				},
			},
			matrix.Box(
				matrix.HostProps{Style: style.Style{Padding: style.PadXY(1, 0), Height: style.Cells(1)}},
				matrix.Text(label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone, NoShrink: true}),
			),
			matrix.Text(indLine, style.Style{FG: indColor, Height: style.Cells(1), TextWrap: style.WrapNone, NoShrink: true}),
		).WithKey("tab-"+it.ID))
	}
	return matrix.Row(
		matrix.HostProps{
			TestID: p.TestID,
			Style: style.Style{
				Height:   style.Cells(2),
				Gap:      1,
				BG:       th.Surface,
				NoShrink: true,
			}.Merge(p.Style),
		},
		nodes...,
	)
}

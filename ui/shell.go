package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// ToolbarProps configures a single-row pane or application toolbar with left and right slots.
type ToolbarProps struct {
	Active bool // highlights the bar with SurfaceActive instead of SurfaceElevated
	Left   []matrix.Node
	Right  []matrix.Node
	TestID string
	Style  style.Style
}

// Toolbar renders a compact 1-row horizontal toolbar with overflowing left items and pinned right items.
func Toolbar(props ToolbarProps) matrix.Node {
	return matrix.FC(toolbarComponent, props)
}

func toolbarComponent(c *matrix.Ctx, p ToolbarProps) matrix.Node {
	th := matrix.UseTheme(c)
	bg := th.SurfaceElevated
	if p.Active {
		bg = th.SurfaceActive
	}
	return matrix.Row(
		matrix.HostProps{
			TestID: p.TestID,
			Style: style.Style{
				Height:   style.Cells(1),
				BG:       bg,
				Padding:  style.PadXY(1, 0),
				Gap:      2,
				NoShrink: true,
				Overflow: style.OverflowHidden,
			}.Merge(p.Style),
		},
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, FlexGrow: 1, AlignItems: style.AlignCenter, Overflow: style.OverflowHidden}}, p.Left...),
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter, NoShrink: true}}, p.Right...),
	)
}

// AppShellProps configures a full-screen application shell with header, body, footer, overlays,
// and floating toast notifications.
type AppShellProps struct {
	Header   matrix.Node
	Body     matrix.Node
	Footer   matrix.Node
	Overlays []matrix.Node
	Toasts   []Toast
	TestID   string
	Style    style.Style
}

// AppShell renders a full-viewport column shell on [style.Theme].Canvas hosting a header,
// growing body, footer, optional overlay nodes, and a [ToastStack].
func AppShell(props AppShellProps) matrix.Node {
	return matrix.FC(appShellComponent, props)
}

func appShellComponent(c *matrix.Ctx, p AppShellProps) matrix.Node {
	th := matrix.UseTheme(c)
	children := make([]matrix.Node, 0, 4+len(p.Overlays))
	if p.Header != nil {
		children = append(children, p.Header)
	}
	if p.Body != nil {
		children = append(children, matrix.Box(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Overflow: style.OverflowHidden}},
			p.Body,
		))
	}
	if p.Footer != nil {
		children = append(children, p.Footer)
	}
	children = append(children, p.Overlays...)
	if len(p.Toasts) > 0 {
		children = append(children, ToastStack(p.Toasts))
	}
	return matrix.Col(
		matrix.HostProps{
			TestID: p.TestID,
			Style: style.Style{
				Width:  style.Pct(100),
				Height: style.Pct(100),
				BG:     th.Canvas,
			}.Merge(p.Style),
		},
		children...,
	)
}

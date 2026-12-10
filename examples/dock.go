package main

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/dock"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func initialDockLayout() dock.Layout {
	l := dock.NewLayout(dock.PaneSpec{ID: "explorer", Title: "Project", Icon: "📁", Closable: false, Floatable: true})
	l = l.SplitPane("explorer", dock.SplitHorizontal, dock.PaneSpec{ID: "main", Title: "Canvas", Icon: "📝", Closable: true, Floatable: true}, false, 0.28)
	l = l.SplitPane("main", dock.SplitVertical, dock.PaneSpec{ID: "console", Title: "Output", Icon: "💻", Closable: true, Floatable: true}, false, 0.65)
	l = l.AddTab("group-2", dock.PaneSpec{ID: "metrics", Title: "Metrics", Icon: "📊", Closable: true, Floatable: true}, false)
	l = l.UndockToFloat("metrics", term.Rect{X: 46, Y: 5, W: 32, H: 10})
	return l
}

func dockView(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	initLayout := matrix.UseMemo(c, initialDockLayout, matrix.OnMount)
	layout, setLayout := matrix.UseState(c, initLayout)

	renderPane := func(_ *matrix.Ctx, pane dock.PaneMeta, active bool) matrix.Node {
		accent := th.TextSecondary
		if active {
			accent = th.Accent
		}
		var body matrix.Node
		switch pane.ID {
		case "explorer":
			body = ui.TreeView(ui.TreeViewProps{
				Items: []ui.TreeItem{
					{
						ID: "src", Label: "matrix/",
						Children: []ui.TreeItem{
							{ID: "dock", Label: "dock/workspace.go"},
							{ID: "ui", Label: "ui/virtuallist.go"},
							{ID: "render3d", Label: "graphics/render3d/"},
						},
					},
				},
			})
		case "main":
			body = matrix.Col(
				matrix.HostProps{Style: style.Style{Padding: style.Pad(1), Gap: 1}},
				matrix.Text("Drag pane tabs to dock Left/Right/Top/Bottom/Center or float windows.", style.Style{FG: accent, Attrs: style.AttrBold}),
				matrix.Text("Split dividers resize interactively via pointer drag.", style.Style{FG: th.TextMuted}),
			)
		case "metrics":
			body = matrix.Col(
				matrix.HostProps{Style: style.Style{Padding: style.Pad(1), Gap: 1}},
				matrix.Text("Floating Window", style.Style{FG: th.Accent, Attrs: style.AttrBold}),
				ui.Sparkline(ui.SparklineProps{Data: []float64{2, 5, 3, 8, 7, 9, 6, 8}}),
			)
		default:
			body = ui.KeyValueList(ui.KeyValueListProps{
				Items: []ui.KeyValueItem{
					{Key: "Pane", Value: pane.ID},
					{Key: "Title", Value: pane.Title},
					{Key: "Active", Value: fmt.Sprintf("%v", active)},
				},
			})
		}
		return matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1, BG: th.Surface}}, body)
	}

	return matrix.Box(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.Pad(1)}},
		dock.Workspace(dock.WorkspaceProps{
			Layout:       layout,
			OnChange:     setLayout,
			RenderPane:   renderPane,
			ShowMinBar:   true,
			EnableKeymap: true,
			Style:        style.Style{FlexGrow: 1},
		}),
	)
}

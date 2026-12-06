package devtools

import (
	"fmt"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/fiber"
	"github.com/nickheyer/matrix/runtime"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
	"github.com/nickheyer/matrix/vdom"
)

// Attach enables the live F12 / Ctrl+Shift+D DevTools overlay on runtime.Options.
func Attach(opts runtime.Options) runtime.Options {
	opts.EnableDevTools = true
	opts.DevToolsFactory = Overlay
	return opts
}

// Option returns a functional matrix.Option that enables live F12 DevTools.
func Option() matrix.Option {
	return matrix.WithDevTools(Overlay)
}

// Overlay builds the live Matrix DevTools Portal element for the given Engine.
func Overlay(eng *runtime.Engine) vdom.Node {
	return matrix.FC(devToolsComponent, eng)
}

type flatFiber struct {
	snap  *fiber.FiberSnapshot
	depth int
}

type dragPos struct {
	x, y int
}

type dragState struct {
	active bool
	grabX  int
	grabY  int
}

func devToolsComponent(c *matrix.Ctx, eng *runtime.Engine) matrix.Node {
	th := matrix.UseTheme(c)
	winSize := matrix.UseWindowSize(c)
	tab, setTab := matrix.UseState(c, "perf")
	selectedIdx, setSelectedIdx := matrix.UseState(c, 0)
	pos, setPos := matrix.UseState(c, dragPos{x: -1, y: -1})
	drag, setDrag := matrix.UseState(c, dragState{})
	_, setTick := matrix.UseStateFunc(c, 0)

	// Refresh telemetry smoothly at 20Hz while DevTools is open (early bailout isolates this to DevTools only).
	matrix.UseInterval(c, 50*time.Millisecond, func() {
		setTick(func(prev int) int { return prev + 1 })
	})

	metrics := eng.MetricsSnapshot()
	treeRoot := eng.FiberTreeSnapshot()

	var flat []flatFiber
	var flatten func(n *fiber.FiberSnapshot, d int)
	flatten = func(n *fiber.FiberSnapshot, d int) {
		if n == nil {
			return
		}
		// Skip the DevTools portal subtree itself to keep inspection crisp!
		if n.Name == "Portal" && d > 0 && len(n.Children) > 0 && strings.Contains(n.Children[0].Name, "devToolsComponent") {
			return
		}
		flat = append(flat, flatFiber{snap: n, depth: d})
		for _, ch := range n.Children {
			flatten(ch, d+1)
		}
	}
	flatten(treeRoot, 0)

	if selectedIdx >= len(flat) {
		selectedIdx = max(0, len(flat)-1)
	}

	// Highlight the selected Fiber's host bounding box directly on the live app!
	matrix.UseEffect(c, func() matrix.Cleanup {
		if tab == "tree" && selectedIdx >= 0 && selectedIdx < len(flat) {
			if hn := flat[selectedIdx].snap.Rect; hn != nil {
				r := hn.Rect
				eng.SetHighlightRect(&r)
				return func() { eng.SetHighlightRect(nil) }
			}
		}
		eng.SetHighlightRect(nil)
		return func() { eng.SetHighlightRect(nil) }
	}, tab, selectedIdx)

	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		switch ev.Key {
		case term.KeyEscape:
			ev.StopPropagation()
			eng.ToggleDevTools()
		case term.KeyRune:
			switch ev.Rune {
			case '1':
				ev.StopPropagation()
				setTab("perf")
			case '2':
				ev.StopPropagation()
				setTab("tree")
			case '3':
				ev.StopPropagation()
				setTab("profiler")
			}
		}
	})

	// Build frame time sparkline series (in microseconds).
	ftData := make([]float64, len(metrics.History))
	for i, s := range metrics.History {
		ftData[i] = float64(s.Total.Microseconds())
	}

	lf := metrics.LastFrame
	diffPct := 0.0
	if lf.TotalCells > 0 {
		diffPct = float64(lf.CellsChanged) * 100.0 / float64(lf.TotalCells)
	}
	cachePct := 0.0
	if lf.LayoutVisited+lf.LayoutSkipped > 0 {
		cachePct = float64(lf.LayoutSkipped) * 100.0 / float64(lf.LayoutVisited+lf.LayoutSkipped)
	}

	maxFPS := 0.0
	if metrics.P50FrameTime > 0 {
		maxFPS = float64(time.Second) / float64(metrics.P50FrameTime)
	}

	var body matrix.Node
	switch tab {
	case "perf":
		body = matrix.Col(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Overflow: style.OverflowHidden}},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true, Overflow: style.OverflowHidden}},
				metricPill(th, "DRAW", fmt.Sprintf("%3.0f/s", metrics.FPS), th.Success),
				metricPill(th, "P50", fmtDur(metrics.P50FrameTime), th.Accent),
				metricPill(th, "P95", fmtDur(metrics.P95FrameTime), th.Warning),
				metricPill(th, "P99", fmtDur(metrics.P99FrameTime), th.Danger),
				metricPill(th, "DIFF", fmt.Sprintf("%4.1f%% %s", diffPct, fmtBytes(lf.BytesWritten)), th.Info),
				metricPill(th, "CACHE", fmt.Sprintf("%3.0f%%", cachePct), th.Secondary),
			),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2, NoShrink: true, Overflow: style.OverflowHidden}},
				matrix.Text(fmt.Sprintf("Rec %s", fmtDur(lf.Reconcile)), style.Style{FG: th.Accent, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Com %s", fmtDur(lf.Commit)), style.Style{FG: th.Secondary, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Lay %s", fmtDur(lf.Layout)), style.Style{FG: th.Info, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Pnt %s", fmtDur(lf.Paint)), style.Style{FG: th.Success, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Dif %s", fmtDur(lf.Diff)), style.Style{FG: th.Warning, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Cap ~%4.0ffps", maxFPS), style.Style{FG: th.Success, Attrs: style.AttrBold, NoShrink: true}),
			),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2, NoShrink: true, Overflow: style.OverflowHidden}},
				matrix.Text(fmt.Sprintf("Frames %6d", metrics.FrameCount), style.Style{FG: th.TextSecondary, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Goroutines %2d", metrics.Goroutines), style.Style{FG: th.TextSecondary, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Heap %5.1fMB", float64(metrics.HeapAllocBytes)/(1024*1024)), style.Style{FG: th.TextSecondary, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Yields %3d", metrics.InterruptCount), style.Style{FG: th.TextSecondary, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Bailed %3d", lf.FibersBailed), style.Style{FG: th.Success, NoShrink: true}),
			),
			matrix.Text("Frame Time History (µs):", style.Style{FG: th.TextMuted, Attrs: style.AttrDim}),
			ui.Sparkline(ui.SparklineProps{
				Data:         ftData,
				Height:       3,
				GradientFrom: th.Success,
				GradientTo:   th.Accent,
			}),
		)

	case "tree":
		var inspector matrix.Node
		if selectedIdx >= 0 && selectedIdx < len(flat) {
			sel := flat[selectedIdx].snap
			rectStr := "none"
			if sel.Rect != nil {
				r := sel.Rect.Rect
				rectStr = fmt.Sprintf("x=%d y=%d w=%d h=%d", r.X, r.Y, r.W, r.H)
			}
			inspector = matrix.Box(
				matrix.HostProps{
					Style: style.Style{
						Width:       style.Cells(32),
						BG:          th.SurfaceElevated,
						Padding:     style.PadXY(1, 0),
						Border:      style.BorderSingle,
						BorderSides: style.BorderLeft,
						BorderColor: th.Border,
						NoShrink:    true,
					},
				},
				matrix.Text(sel.Name, style.Style{FG: th.Accent, Attrs: style.AttrBold}),
				matrix.Text(fmt.Sprintf("Fiber ID:  #%d", sel.ID), style.Style{FG: th.TextSecondary}),
				matrix.Text(fmt.Sprintf("Key:       %q", sel.Key), style.Style{FG: th.TextSecondary}),
				matrix.Text(fmt.Sprintf("Hooks:     %d", sel.HookCount), style.Style{FG: th.TextSecondary}),
				matrix.Text(fmt.Sprintf("Renders:   %d", sel.RenderCount), style.Style{FG: th.TextSecondary}),
				matrix.Text(fmt.Sprintf("Self Time: %s", fmtDur(sel.ActualDuration)), style.Style{FG: th.Success}),
				matrix.Text(fmt.Sprintf("Tree Time: %s", fmtDur(sel.TreeBaseDuration)), style.Style{FG: th.Info}),
				matrix.Text(fmt.Sprintf("Rect:      %s", rectStr), style.Style{FG: th.Warning}),
			)
		}

		body = matrix.Row(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Overflow: style.OverflowHidden}},
			ui.VirtualList(ui.VirtualListProps{
				ItemCount:  len(flat),
				Selected:   selectedIdx,
				FocusID:    "devtools-fiber-tree",
				AutoFocus:  true,
				ShowScroll: true,
				Style:      style.Style{FlexGrow: 1},
				OnSelect:   setSelectedIdx,
				RenderRow: func(i int, sel bool) matrix.Node {
					row := flat[i]
					indent := strings.Repeat("  ", min(10, row.depth))
					bg := style.NoColor
					fg := th.TextPrimary
					if sel {
						bg = th.SelectionBG
						fg = th.SelectionFG
					}
					meta := ""
					if row.snap.ActualDuration > 0 {
						meta = fmtDur(row.snap.ActualDuration)
					}
					return matrix.Row(
						matrix.HostProps{Style: style.Style{BG: bg, Height: style.Cells(1), JustifyContent: style.JustifySpaceBetween}},
						matrix.Text(fmt.Sprintf("%s<%s>", indent, row.snap.Name), style.Style{FG: fg, TextWrap: style.WrapTruncate}),
						matrix.Text(meta, style.Style{FG: th.TextMuted, NoShrink: true}),
					)
				},
			}),
			inspector,
		)

	case "profiler":
		var rows []matrix.Node
		if len(metrics.SlowRenders) == 0 {
			rows = append(rows, matrix.Text("✓ Zero slow renders detected (all components under 8ms frame budget!)", style.Style{FG: th.Success, Attrs: style.AttrBold}))
		} else {
			for i, sr := range metrics.SlowRenders {
				rows = append(rows, matrix.Row(
					matrix.HostProps{Style: style.Style{JustifyContent: style.JustifySpaceBetween, Height: style.Cells(1)}},
					matrix.Text("▲ "+sr.Name, style.Style{FG: th.Warning, Attrs: style.AttrBold}),
					matrix.Text(fmtDur(sr.Duration), style.Style{FG: th.Danger}),
				).WithKey(fmt.Sprintf("sr-%d", i)))
			}
		}
		body = matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 0}}, rows...)
	}

	panelW := 92
	if winSize.W > 4 && winSize.W-2 < panelW {
		panelW = winSize.W - 2
	}
	panelH := 17
	if winSize.H > 6 && winSize.H-2 < panelH {
		panelH = winSize.H - 2
	}

	curX, curY := pos.x, pos.y
	if curX < 0 || curY < 0 {
		curX = max(0, winSize.W-panelW-1)
		curY = max(0, winSize.H-panelH-1)
	}
	maxX := max(0, winSize.W-panelW)
	maxY := max(0, winSize.H-panelH)
	curX = max(0, min(maxX, curX))
	curY = max(0, min(maxY, curY))

	startDrag := func(ev *matrix.SyntheticMouseEvent) {
		if ev.Button != term.MouseLeft {
			return
		}
		ev.StopPropagation()
		setDrag(dragState{
			active: true,
			grabX:  ev.X - curX,
			grabY:  ev.Y - curY,
		})
	}
	moveDrag := func(ev *matrix.SyntheticMouseEvent) {
		if !drag.active {
			return
		}
		ev.StopPropagation()
		nx := max(0, min(maxX, ev.X-drag.grabX))
		ny := max(0, min(maxY, ev.Y-drag.grabY))
		if nx != curX || ny != curY {
			setPos(dragPos{x: nx, y: ny})
		}
	}
	endDrag := func(ev *matrix.SyntheticMouseEvent) {
		if drag.active {
			ev.StopPropagation()
			setDrag(dragState{})
		}
	}

	borderCol := th.Accent
	titleBG := th.SurfaceElevated
	if drag.active {
		borderCol = th.AccentHover
		titleBG = th.AccentSubtle
	}

	dragBar := matrix.Row(
		matrix.HostProps{
			TestID: "devtools-dragbar",
			Style: style.Style{
				Height:         style.Cells(1),
				BG:             titleBG,
				Padding:        style.PadXY(1, 0),
				JustifyContent: style.JustifySpaceBetween,
				NoShrink:       true,
			},
			Handlers: matrix.EventHandlers{
				OnMouseDown: startDrag,
				OnMouseMove: moveDrag,
				OnMouseUp:   endDrag,
			},
		},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
			matrix.Text("⠿", style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
			matrix.Text("Matrix DevTools", style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
			matrix.Text("[1] Perf  [2] Tree  [3] Profiler  (drag to move)", style.Style{FG: th.TextMuted, NoShrink: true}),
		),
		matrix.Box(
			matrix.HostProps{
				TestID: "devtools-close",
				Style:  style.Style{Padding: style.PadXY(1, 0), NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						eng.ToggleDevTools()
					},
				},
			},
			matrix.Text("×", style.Style{FG: th.TextSecondary, Attrs: style.AttrBold}),
		),
	)

	return matrix.Box(
		matrix.HostProps{
			TestID: "devtools-panel",
			Style: style.Style{
				Position:    style.PositionAbsolute,
				Left:        style.IntPtr(curX),
				Top:         style.IntPtr(curY),
				Width:       style.Cells(panelW),
				Height:      style.Cells(panelH),
				Overflow:    style.OverflowHidden,
				BG:          th.SurfaceOverlay,
				Border:      style.BorderRounded,
				BorderColor: borderCol,
				Shadow:      true,
				ShadowColor: th.Shadow,
				Gap:         0,
			},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
					// Also allow grabbing directly on the top border line!
					if ev.Y == curY {
						startDrag(ev)
					}
				},
				OnMouseMove: moveDrag,
				OnMouseUp:   endDrag,
			},
		},
		dragBar,
		matrix.Col(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
			ui.Tabs(ui.TabsProps{
				ActiveID: tab,
				OnChange: setTab,
				Items: []ui.TabItem{
					{ID: "perf", Label: "Performance"},
					{ID: "tree", Label: "Fiber Tree", Badge: fmt.Sprintf("%d", len(flat))},
					{ID: "profiler", Label: "Slow Renders", Badge: fmt.Sprintf("%d", len(metrics.SlowRenders))},
				},
			}),
			body,
		),
	)
}

func metricPill(th *style.Theme, label, val string, col style.Color) matrix.Node {
	return matrix.Row(
		matrix.HostProps{Style: style.Style{BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), Gap: 1, Height: style.Cells(1), NoShrink: true}},
		matrix.Text(label, style.Style{FG: th.TextMuted, NoShrink: true}),
		matrix.Text(val, style.Style{FG: col, Attrs: style.AttrBold, NoShrink: true}),
	)
}

func fmtDur(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return fmt.Sprintf("%4dµs", d.Microseconds())
	default:
		return fmt.Sprintf("%4.1fms", float64(d.Microseconds())/1000.0)
	}
}

func fmtBytes(b int) string {
	if b >= 1024 {
		return fmt.Sprintf("%4.1fKB", float64(b)/1024.0)
	}
	return fmt.Sprintf("%5dB", b)
}

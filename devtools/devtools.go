package devtools

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/bridge"
	ifiber "github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

// Attach enables the live F12 / Ctrl+Shift+D DevTools Pro overlay and optional remote Unix socket
// server (when opts.DevToolsSock / $MATRIX_DEVTOOLS_SOCK is set) on [matrix.Options].
func Attach(opts matrix.Options) matrix.Options {
	opts.EnableDevTools = true
	opts.DevToolsFactory = Overlay
	opts.DevToolsServerFactory = serveUnixCloser
	return opts
}

// Option returns a functional matrix.Option that enables live F12 DevTools Pro (and auto-enables
// remote Unix-socket attach whenever $MATRIX_DEVTOOLS_SOCK is set).
func Option() matrix.Option {
	return func(o *matrix.Options) {
		o.EnableDevTools = true
		o.DevToolsFactory = Overlay
		o.DevToolsServerFactory = serveUnixCloser
	}
}

// WithUnixSocket enables DevTools Pro and binds a remote Unix domain socket at sockPath.
func WithUnixSocket(sockPath string) matrix.Option {
	return func(o *matrix.Options) {
		o.EnableDevTools = true
		o.DevToolsFactory = Overlay
		o.DevToolsSock = sockPath
		o.DevToolsServerFactory = serveUnixCloser
	}
}

func serveUnixCloser(eng *matrix.Engine, addr string) (io.Closer, error) {
	return ServeUnix(eng, addr)
}

// Overlay builds the live Matrix DevTools Pro Portal element for the given Engine.
func Overlay(eng *matrix.Engine) matrix.Node {
	return matrix.FC(devToolsComponent, eng)
}

type inspectNode struct {
	ID               uint64
	Name             string
	Key              string
	Hidden           bool
	Strict           bool
	DevTools         bool // a Portal marked as developer tooling: never listed
	HookCount        int
	Hooks            []HookSnapshot
	RenderCount      uint64
	ActualDuration   time.Duration
	TreeBaseDuration time.Duration
	Rect             *term.Rect
	Children         []*inspectNode
}

type flatFiber struct {
	node  *inspectNode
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

type devToolsData struct {
	metrics       matrix.MetricsSnapshot
	tree          *inspectNode
	paintFlashing bool
	title         string
	setFlash      func(bool)
	setHighlight  func(*term.Rect)
	onClose       func()
}

// flameDepth returns the depth of the deepest node of the flamegraph under n, which is at depth d.
func flameDepth(n *matrix.FlameNode, d int) int {
	if n == nil {
		return 0
	}
	deepest := d
	for _, ch := range n.Children {
		deepest = max(deepest, flameDepth(ch, d+1))
	}
	return deepest
}

func inspectFromFiber(s *ifiber.FiberSnapshot) *inspectNode {
	if s == nil {
		return nil
	}
	var rect *term.Rect
	if s.HasBounds {
		r := s.Bounds
		rect = &r
	}
	var hooks []HookSnapshot
	if len(s.Hooks) > 0 {
		hooks = make([]HookSnapshot, len(s.Hooks))
		for i, h := range s.Hooks {
			hooks[i] = HookSnapshot{Index: h.Index, Kind: h.Kind, Value: h.Value}
		}
	}
	n := &inspectNode{
		ID:               s.ID,
		Name:             s.Name,
		Key:              s.Key,
		Hidden:           s.Hidden,
		Strict:           s.Strict,
		DevTools:         s.DevTools,
		HookCount:        s.HookCount,
		Hooks:            hooks,
		RenderCount:      s.RenderCount,
		ActualDuration:   s.ActualDuration,
		TreeBaseDuration: s.TreeBaseDuration,
		Rect:             rect,
	}
	for _, ch := range s.Children {
		if cn := inspectFromFiber(ch); cn != nil {
			n.Children = append(n.Children, cn)
		}
	}
	return n
}

func devToolsComponent(c *matrix.Ctx, eng *matrix.Engine) matrix.Node {
	winSize := matrix.UseWindowSize(c)
	pos, setPos := matrix.UseState(c, dragPos{x: -1, y: -1})
	drag, setDrag := matrix.UseState(c, dragState{})
	_, setTick := matrix.UseStateFunc(c, 0)

	// Refresh telemetry smoothly at 20Hz while DevTools is open (early bailout isolates this to DevTools only).
	matrix.UseInterval(c, 50*time.Millisecond, func() {
		setTick(func(prev int) int { return prev + 1 })
	})

	data := devToolsData{
		metrics:       eng.MetricsSnapshot(),
		tree:          inspectFromFiber(bridge.FiberTreeSnapshot(eng)),
		paintFlashing: eng.PaintFlashing(),
		title:         "Matrix DevTools Pro",
		setFlash:      eng.SetPaintFlashing,
		setHighlight:  eng.SetHighlightRect,
		onClose:       eng.ToggleDevTools,
	}

	panelW := 96
	if winSize.W > 4 && winSize.W-2 < panelW {
		panelW = winSize.W - 2
	}
	panelH := 20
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
		setDrag(dragState{active: true, grabX: ev.X - curX, grabY: ev.Y - curY})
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

	th := matrix.UseTheme(c)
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
			matrix.Text(data.title, style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
			matrix.Text("[1] Perf  [2] Tree  [3] Flame  [4] Slow  [f] Flash", style.Style{FG: th.TextMuted, NoShrink: true}),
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
				Layer:       true,
				Gap:         0,
			},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Y == curY {
						startDrag(ev)
					}
				},
				OnMouseMove: moveDrag,
				OnMouseUp:   endDrag,
			},
		},
		dragBar,
		matrix.FC(devToolsBodyComponent, data),
	)
}

type flameBar struct {
	node  *matrix.FlameNode
	depth int
	x0    int
	x1    int
}

func devToolsBodyComponent(c *matrix.Ctx, data devToolsData) matrix.Node {
	th := matrix.UseTheme(c)
	tab, setTab := matrix.UseState(c, "perf")
	selectedIdx, setSelectedIdx := matrix.UseState(c, 0)
	commitOffset, setCommitOffset := matrix.UseState(c, 0) // 0 = latest commit
	flameScrollY, setFlameScrollY := matrix.UseState(c, 0)
	selectedFlame, setSelectedFlame := matrix.UseState(c, (*matrix.FlameNode)(nil))
	barsRef := matrix.UseRef(c, []flameBar(nil))

	var flat []flatFiber
	var flatten func(n *inspectNode, d int)
	flatten = func(n *inspectNode, d int) {
		if n == nil {
			return
		}
		if n.DevTools {
			return
		}
		flat = append(flat, flatFiber{node: n, depth: d})
		for _, ch := range n.Children {
			flatten(ch, d+1)
		}
	}
	flatten(data.tree, 0)

	if selectedIdx >= len(flat) {
		selectedIdx = max(0, len(flat)-1)
	}

	// Highlight selected Fiber bounding box on the inspected app. The highlight follows the
	// node: the tree is refreshed all the time, and the row that stays selected can come to
	// hold another node (one mounted or unmounted above it) or the same node somewhere else
	// (it moved or was resized), so the effect depends on which node it is and where.
	var selID uint64
	var selRect term.Rect
	selHasRect := false
	if tab == "tree" && selectedIdx >= 0 && selectedIdx < len(flat) {
		selID = flat[selectedIdx].node.ID
		if r := flat[selectedIdx].node.Rect; r != nil {
			selRect, selHasRect = *r, true
		}
	}
	matrix.UseEffect(c, func() matrix.Cleanup {
		if data.setHighlight == nil {
			return nil
		}
		if selHasRect {
			r := selRect
			data.setHighlight(&r)
			return func() { data.setHighlight(nil) }
		}
		data.setHighlight(nil)
		return func() { data.setHighlight(nil) }
	}, tab, selectedIdx, selID, selHasRect, selRect)

	commits := data.metrics.Commits
	if commitOffset >= len(commits) {
		commitOffset = max(0, len(commits)-1)
	}
	// How deep the flamegraph of the commit on show is: as far as it scrolls.
	flameMaxDepth := 0
	if len(commits) > 0 {
		flameMaxDepth = flameDepth(commits[max(0, len(commits)-1-commitOffset)].Root, 0)
	}
	if flameScrollY > flameMaxDepth {
		flameScrollY = flameMaxDepth
	}

	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		switch ev.Key {
		case term.KeyEscape:
			if data.onClose != nil {
				ev.StopPropagation()
				data.onClose()
			}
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
				setTab("flame")
			case '4':
				ev.StopPropagation()
				setTab("profiler")
			case 'f', 'F':
				if data.setFlash != nil {
					ev.StopPropagation()
					data.setFlash(!data.paintFlashing)
				}
			case '[':
				if tab == "flame" && len(commits) > 0 {
					ev.StopPropagation()
					setCommitOffset(min(len(commits)-1, commitOffset+1))
					setSelectedFlame(nil)
					setFlameScrollY(0)
				}
			case ']':
				if tab == "flame" && commitOffset > 0 {
					ev.StopPropagation()
					setCommitOffset(commitOffset - 1)
					setSelectedFlame(nil)
					setFlameScrollY(0)
				}
			}
		case term.KeyUp:
			if tab == "flame" && flameScrollY > 0 {
				ev.StopPropagation()
				setFlameScrollY(flameScrollY - 1)
			}
		case term.KeyDown:
			if tab == "flame" {
				ev.StopPropagation()
				// Not past the deepest row: a scroll position beyond it would show nothing
				// more and take as many presses of Up to come back from.
				setFlameScrollY(min(flameMaxDepth, flameScrollY+1))
			}
		}
	})

	metrics := data.metrics
	ftData := make([]float64, len(metrics.History))
	for i, s := range metrics.History {
		ftData[i] = float64(s.Total.Microseconds())
	}

	lf := metrics.LastFrame
	diffPct := 0.0
	if lf.TotalCells > 0 {
		diffPct = float64(lf.CellsChanged) * 100.0 / float64(lf.TotalCells)
	}
	paintPct := 0.0
	if lf.TotalCells > 0 {
		paintPct = float64(lf.CellsPainted) * 100.0 / float64(lf.TotalCells)
	}
	cachePct := 0.0
	if lf.LayoutVisited+lf.LayoutSkipped > 0 {
		cachePct = float64(lf.LayoutSkipped) * 100.0 / float64(lf.LayoutVisited+lf.LayoutSkipped)
	}

	var body matrix.Node
	switch tab {
	case "perf":
		body = matrix.Col(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Overflow: style.OverflowHidden}},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true, JustifyContent: style.JustifySpaceBetween, Overflow: style.OverflowHidden}},
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
					metricPill(th, "P50", fmtDur(metrics.P50FrameTime), th.Accent),
					metricPill(th, "P95", fmtDur(metrics.P95FrameTime), th.Warning),
					metricPill(th, "P99", fmtDur(metrics.P99FrameTime), th.Danger),
					metricPill(th, "DIFF", fmt.Sprintf("%4.1f%% %s", diffPct, fmtBytes(lf.BytesWritten)), th.Info),
					metricPill(th, "CACHE", fmt.Sprintf("%3.0f%%", cachePct), th.Secondary),
				),
				ui.Toggle(ui.ToggleProps{
					Label:  "Paint Flash",
					Value:  data.paintFlashing,
					TestID: "devtools-paint-flash",
					OnChange: func(v bool) {
						if data.setFlash != nil {
							data.setFlash(v)
						}
					},
				}),
			),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2, NoShrink: true, Overflow: style.OverflowHidden}},
				matrix.Text(fmt.Sprintf("Rec %s", fmtDur(lf.Reconcile)), style.Style{FG: th.Accent, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Com %s", fmtDur(lf.Commit)), style.Style{FG: th.Secondary, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Lay %s", fmtDur(lf.Layout)), style.Style{FG: th.Info, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Pnt %s", fmtDur(lf.Paint)), style.Style{FG: th.Success, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Dif %s", fmtDur(lf.Diff)), style.Style{FG: th.Warning, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Tot %s", fmtDur(lf.Total)), style.Style{FG: th.TextPrimary, Attrs: style.AttrBold, NoShrink: true}),
			),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2, NoShrink: true, Overflow: style.OverflowHidden}},
				matrix.Text(fmt.Sprintf("Frames %6d", metrics.FrameCount), style.Style{FG: th.TextSecondary, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Goroutines %2d", metrics.Goroutines), style.Style{FG: th.TextSecondary, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Heap %5.1fMB", float64(metrics.HeapAllocBytes)/(1024*1024)), style.Style{FG: th.TextSecondary, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Yields %3d", metrics.InterruptCount), style.Style{FG: th.TextSecondary, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Bailed %3d", lf.FibersBailed), style.Style{FG: th.Success, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Painted %3.0f%%", paintPct), style.Style{FG: th.Success, NoShrink: true}),
			),
			matrix.Text("Frame Time History (µs):", style.Style{FG: th.TextMuted, Attrs: style.AttrDim}),
			ui.Sparkline(ui.SparklineProps{
				Data:         ftData,
				Height:       4,
				GradientFrom: th.Success,
				GradientTo:   th.Accent,
			}),
		)

	case "tree":
		var inspector matrix.Node
		if selectedIdx >= 0 && selectedIdx < len(flat) {
			sel := flat[selectedIdx].node
			rectStr := "none"
			if sel.Rect != nil {
				r := *sel.Rect
				rectStr = fmt.Sprintf("x=%d y=%d w=%d h=%d", r.X, r.Y, r.W, r.H)
			}
			var badges []matrix.Node
			if sel.Hidden {
				badges = append(badges, ui.Badge(ui.BadgeProps{Label: "HIDDEN", Variant: ui.VariantWarning}))
			}
			if sel.Strict {
				badges = append(badges, ui.Badge(ui.BadgeProps{Label: "STRICT", Variant: ui.VariantInfo}))
			}

			hookRows := make([]matrix.Node, 0, len(sel.Hooks)+1)
			hookRows = append(hookRows, matrix.Text(fmt.Sprintf("Hooks (%d):", sel.HookCount), style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}))
			for _, hk := range sel.Hooks {
				kindCol := th.Accent
				switch hk.Kind {
				case "Ref":
					kindCol = th.Info
				case "Memo":
					kindCol = th.Secondary
				case "Effect":
					kindCol = th.Success
				case "LayoutEffect":
					kindCol = th.Warning
				}
				hookRows = append(hookRows, matrix.Row(
					matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 1, NoShrink: true}},
					matrix.Text(fmt.Sprintf("#%d", hk.Index), style.Style{FG: th.TextMuted, NoShrink: true}),
					matrix.Text(hk.Kind, style.Style{FG: kindCol, Attrs: style.AttrBold, NoShrink: true}),
					matrix.Text(hk.Value, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
				).WithKey(fmt.Sprintf("hk-%d-%d", sel.ID, hk.Index)))
			}
			if len(sel.Hooks) == 0 {
				hookRows = append(hookRows, matrix.Text("  (no hooks)", style.Style{FG: th.TextMuted, Attrs: style.AttrDim}))
			}

			inspector = matrix.Box(
				matrix.HostProps{
					TestID: "devtools-inspector",
					Style: style.Style{
						Width:       style.Cells(38),
						BG:          th.SurfaceElevated,
						Padding:     style.PadXY(1, 0),
						Border:      style.BorderSingle,
						BorderSides: style.BorderLeft,
						BorderColor: th.Border,
						Overflow:    style.OverflowHidden,
						NoShrink:    true,
					},
				},
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1, Height: style.Cells(1), NoShrink: true}},
					matrix.Text(sel.Name, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
				),
				func() matrix.Node {
					if len(badges) == 0 {
						return nil
					}
					return matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, Height: style.Cells(1), NoShrink: true}}, badges...)
				}(),
				matrix.Text(fmt.Sprintf("ID: #%d  Key: %q  Renders: %d", sel.ID, sel.Key, sel.RenderCount), style.Style{FG: th.TextSecondary, TextWrap: style.WrapTruncate, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Self: %s  Tree: %s", fmtDur(sel.ActualDuration), fmtDur(sel.TreeBaseDuration)), style.Style{FG: th.Success, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Rect: %s", rectStr), style.Style{FG: th.Warning, NoShrink: true}),
				ui.Divider(""),
				ui.ScrollView(ui.ScrollViewProps{Style: style.Style{FlexGrow: 1}}, hookRows...),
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
					if row.node.Hidden {
						fg = th.TextMuted
					}
					if sel {
						bg = th.SelectionBG
						fg = th.SelectionFG
					}
					meta := ""
					if row.node.HookCount > 0 {
						meta = fmt.Sprintf("[%dh] ", row.node.HookCount)
					}
					if row.node.ActualDuration > 0 {
						meta += fmtDur(row.node.ActualDuration)
					}
					return matrix.Row(
						matrix.HostProps{Style: style.Style{BG: bg, Height: style.Cells(1), JustifyContent: style.JustifySpaceBetween}},
						matrix.Text(fmt.Sprintf("%s<%s>", indent, row.node.Name), style.Style{FG: fg, TextWrap: style.WrapTruncate}),
						matrix.Text(meta, style.Style{FG: th.TextMuted, NoShrink: true}),
					)
				},
			}),
			inspector,
		)

	case "flame":
		if len(commits) == 0 {
			body = matrix.Box(
				matrix.HostProps{Style: style.Style{FlexGrow: 1, JustifyContent: style.JustifyCenter, AlignItems: style.AlignCenter}},
				matrix.Text("No app commits recorded yet — interact with the app to capture a Commit Flamegraph.", style.Style{FG: th.TextMuted}),
			)
		} else {
			curIdx := len(commits) - 1 - commitOffset
			if curIdx < 0 {
				curIdx = 0
			}
			rec := commits[curIdx]

			maxDepth := flameMaxDepth

			flameCanvas := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
				if r.Empty() || rec.Root == nil {
					return
				}
				bars := layoutFlameBars(rec.Root, r.W)
				barsRef.Current = bars
				for i, bar := range bars {
					row := bar.depth - flameScrollY
					if row < 0 || row >= r.H {
						continue
					}
					y := r.Y + row
					w := bar.x1 - bar.x0
					if w <= 0 {
						continue
					}
					bg, fg := flameColors(th, bar.node, time.Duration(rec.Reconcile), bar.depth, i)
					if selectedFlame != nil && selectedFlame.ID == bar.node.ID {
						bg = th.AccentHover
						fg = th.TextInverse
					}
					// Leave a 1-cell dark divider between adjacent sibling bars when wide enough.
					drawW := w
					hasSep := false
					if bar.x1 < r.W && w >= 4 {
						drawW = w - 1
						hasSep = true
					}
					buf.FillRect(term.Rect{X: r.X + bar.x0, Y: y, W: drawW, H: 1}, bg, ' ')
					if hasSep {
						buf.SetCell(r.X+bar.x0+drawW, y, term.Cell{Rune: '│', Width: 1, FG: th.Canvas, BG: th.Canvas})
					}
					if drawW >= 3 {
						shortName := bar.node.Name
						if dot := strings.LastIndex(shortName, "."); dot >= 0 && dot+1 < len(shortName) {
							shortName = shortName[dot+1:]
						}
						var lbl string
						switch {
						case bar.node.Hidden:
							lbl = fmt.Sprintf(" %s [hidden]", shortName)
						case !bar.node.DidRender:
							lbl = fmt.Sprintf(" %s (bailed)", shortName)
						default:
							lbl = fmt.Sprintf(" %s (%s)", shortName, fmtDurCompact(time.Duration(bar.node.TreeTime)))
						}
						attrs := style.AttrNone
						if bar.node.DidRender && !bar.node.Hidden {
							attrs = style.AttrBold
						}
						buf.DrawText(r.X+bar.x0, y, drawW, term.Truncate(lbl, drawW, "…"), fg, bg, style.NoColor, attrs, "")
					}
				}
			}, matrix.HostProps{
				TestID: "devtools-flamegraph",
				Style:  style.Style{FlexGrow: 1},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						targetDepth := ev.LocalY + flameScrollY
						for _, b := range barsRef.Current {
							if b.depth == targetDepth && ev.LocalX >= b.x0 && ev.LocalX < b.x1 {
								setSelectedFlame(b.node)
								return
							}
						}
					},
					OnWheel: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						switch ev.Action {
						case term.MouseWheelUp:
							setFlameScrollY(max(0, flameScrollY-1))
						case term.MouseWheelDown:
							setFlameScrollY(min(maxDepth, flameScrollY+1))
						}
					},
				},
			})

			selInfo := "Click bar to inspect · [ / ] commits · ↑↓ scroll"
			if selectedFlame != nil {
				stateLbl := "rendered"
				if selectedFlame.Hidden {
					stateLbl = "hidden (Activity)"
				} else if !selectedFlame.DidRender {
					stateLbl = "bailed out"
				}
				selInfo = fmt.Sprintf("<%s> [%s]  self=%s  tree=%s  renders=%d",
					selectedFlame.Name,
					stateLbl,
					fmtDurCompact(time.Duration(selectedFlame.SelfTime)),
					fmtDurCompact(time.Duration(selectedFlame.TreeTime)),
					selectedFlame.RenderCount,
				)
			}

			canPrev := commitOffset < len(commits)-1
			canNext := commitOffset > 0
			stepBtn := func(lbl string, enabled bool, onClick func()) matrix.Node {
				fg := th.TextMuted
				bg := th.Surface
				if enabled {
					fg = th.Accent
					bg = th.SurfaceHover
				}
				return matrix.Box(
					matrix.HostProps{
						Style: style.Style{BG: bg, Padding: style.PadXY(1, 0), Height: style.Cells(1), NoShrink: true},
						Handlers: matrix.EventHandlers{
							OnClick: func(ev *matrix.SyntheticMouseEvent) {
								ev.StopPropagation()
								if enabled {
									onClick()
								}
							},
						},
					},
					matrix.Text(lbl, style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
				)
			}

			body = matrix.Col(
				matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 0, Overflow: style.OverflowHidden}},
				matrix.Row(
					matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 1, JustifyContent: style.JustifySpaceBetween, BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), NoShrink: true}},
					matrix.Row(
						matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
						stepBtn("◀", canPrev, func() {
							setCommitOffset(commitOffset + 1)
							setSelectedFlame(nil)
							setFlameScrollY(0)
						}),
						matrix.Text(fmt.Sprintf("Commit #%d (%d/%d)", rec.Seq, curIdx+1, len(commits)), style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
						stepBtn("▶", canNext, func() {
							setCommitOffset(commitOffset - 1)
							setSelectedFlame(nil)
							setFlameScrollY(0)
						}),
					),
					matrix.Text(fmt.Sprintf("App=%s  Commit=%s  Units=%d  Bailed=%d",
						fmtDurCompact(time.Duration(rec.Reconcile)),
						fmtDurCompact(time.Duration(rec.Commit)),
						rec.UnitsWorked, rec.FibersBailed,
					), style.Style{FG: th.TextSecondary, TextWrap: style.WrapTruncate}),
				),
				flameCanvas,
				matrix.Row(
					matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 2, BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), JustifyContent: style.JustifySpaceBetween, NoShrink: true}},
					matrix.Text(selInfo, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
					matrix.Row(
						matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
						matrix.Text("■ Fast", style.Style{FG: style.RGB(56, 168, 157), NoShrink: true}),
						matrix.Text("■ Warm", style.Style{FG: th.Warning, NoShrink: true}),
						matrix.Text("■ Hot", style.Style{FG: th.Danger, NoShrink: true}),
						matrix.Text("■ Bailed", style.Style{FG: th.TextMuted, NoShrink: true}),
					),
				),
			)
		}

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

	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
		ui.Tabs(ui.TabsProps{
			ActiveID: tab,
			OnChange: setTab,
			Items: []ui.TabItem{
				{ID: "perf", Label: "Performance"},
				{ID: "tree", Label: "Fiber Tree", Badge: fmt.Sprintf("%d", len(flat))},
				{ID: "flame", Label: "Flamegraph", Badge: fmt.Sprintf("%d", len(commits))},
				{ID: "profiler", Label: "Slow Renders", Badge: fmt.Sprintf("%d", len(metrics.SlowRenders))},
			},
		}),
		body,
	)
}

func layoutFlameBars(root *matrix.FlameNode, totalW int) []flameBar {
	if root == nil || totalW <= 0 {
		return nil
	}
	var out []flameBar
	var walk func(n *matrix.FlameNode, depth, x0, w int)
	walk = func(n *matrix.FlameNode, depth, x0, w int) {
		if n == nil || w <= 0 {
			return
		}
		out = append(out, flameBar{node: n, depth: depth, x0: x0, x1: x0 + w})
		if len(n.Children) == 0 || n.Hidden {
			return
		}

		// Compute effective weights: rendered children scale by TreeTime; bailed/hidden siblings
		// get a small readable floor so they appear beside active bars without swallowing them.
		childWeights := make([]int64, len(n.Children))
		sumRendered := int64(0)
		nonRenderedCount := 0
		for i, ch := range n.Children {
			if ch.DidRender && !ch.Hidden && ch.TreeTime > 0 {
				childWeights[i] = ch.TreeTime
				sumRendered += ch.TreeTime
			} else if ch.DidRender && !ch.Hidden {
				childWeights[i] = 1000 // 1µs floor for sub-microsecond rendered components
				sumRendered += 1000
			} else {
				nonRenderedCount++
			}
		}

		// Reserve proportional space for parent's own SelfTime so stepped flamegraph width
		// accurately reflects children time vs parent self time!
		parentTotal := sumRendered
		if n.DidRender && n.TreeTime > sumRendered {
			parentTotal = n.TreeTime
		}
		childrenBudgetW := w
		if parentTotal > 0 && sumRendered > 0 && n.SelfTime > 0 && nonRenderedCount == 0 {
			childrenBudgetW = max(1, int(int64(w)*sumRendered/parentTotal))
		}

		// Give non-rendered (bailed/hidden) siblings a modest share (up to 25% of row width).
		nonRenderedUnit := int64(1)
		if sumRendered > 0 && nonRenderedCount > 0 {
			nonRenderedUnit = max(int64(1), (sumRendered/4)/int64(nonRenderedCount))
		}
		totalWeight := sumRendered
		for i, ch := range n.Children {
			if childWeights[i] == 0 {
				if ch.Hidden || !ch.DidRender {
					childWeights[i] = nonRenderedUnit
					totalWeight += nonRenderedUnit
				}
			}
		}
		if totalWeight <= 0 {
			totalWeight = int64(len(n.Children))
			for i := range childWeights {
				childWeights[i] = 1
			}
		}

		curX := x0
		limitX := x0 + childrenBudgetW
		for i, ch := range n.Children {
			if curX >= limitX {
				break
			}
			cw := int(int64(childrenBudgetW) * childWeights[i] / totalWeight)
			if i == len(n.Children)-1 && nonRenderedCount == 0 && sumRendered == parentTotal && curX+cw < limitX {
				cw = limitX - curX
			}
			if cw < 1 {
				cw = 1
			}
			if curX+cw > limitX {
				cw = limitX - curX
			}
			if cw > 0 {
				walk(ch, depth+1, curX, cw)
				curX += cw
			}
		}
	}
	walk(root, 0, 0, totalW)
	return out
}

func flameColors(th *style.Theme, n *matrix.FlameNode, commitTotal time.Duration, depth, idx int) (bg, fg style.Color) {
	if n == nil {
		return th.SurfaceElevated, th.TextMuted
	}
	if n.Hidden {
		return th.Surface, th.TextMuted
	}
	if !n.DidRender {
		return th.SurfaceElevated, th.TextMuted
	}
	self := time.Duration(n.SelfTime)
	if self >= 4*time.Millisecond {
		return th.Danger, th.TextInverse
	}
	if self >= time.Millisecond || (commitTotal >= 500*time.Microsecond && float64(self)/float64(commitTotal) > 0.45) {
		return th.Warning, th.TextInverse
	}
	if self >= 150*time.Microsecond {
		if (depth+idx)%2 == 0 {
			return style.RGB(108, 152, 236), th.TextInverse
		}
		return style.RGB(90, 175, 224), th.TextInverse
	}
	// Fast rendered component: alternate subtle cool teal/sage bands by depth & sibling index so
	// every bar stands out sharply instead of merging into a solid flat wall.
	palette := [4]style.Color{
		style.RGB(56, 168, 157),
		style.RGB(84, 182, 134),
		style.RGB(66, 153, 178),
		style.RGB(102, 176, 118),
	}
	return palette[(depth+idx)%len(palette)], th.TextInverse
}

func fmtDurCompact(d time.Duration) string {
	switch {
	case d <= 0:
		return "0µs"
	case d < time.Microsecond:
		return "<1µs"
	case d < time.Millisecond:
		return fmt.Sprintf("%dµs", d.Microseconds())
	default:
		return fmt.Sprintf("%.1fms", float64(d.Microseconds())/1000.0)
	}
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

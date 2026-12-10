//go:build devtools

package matrix

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/nickheyer/matrix/interact"
	ifiber "github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// DevToolsBuiltIn reports whether the binary was compiled with `-tags devtools`.
func DevToolsBuiltIn() bool { return true }

func applyBuiltInDevTools(o *Options) {
	if !o.EnableDevTools {
		return
	}
	if o.DevToolsFactory == nil {
		o.DevToolsFactory = DevToolsOverlay
	}
	if o.DevToolsServerFactory == nil {
		o.DevToolsServerFactory = serveDevToolsUnixCloser
	}
	if o.DevToolsSock == "" {
		o.DevToolsSock = os.Getenv("MATRIX_DEVTOOLS_SOCK")
	}
}

func maybeAttachDevTools(ctx context.Context, o Options) (bool, error) {
	if o.Terminal != nil || o.Headless {
		return false, nil
	}
	sock := os.Getenv("MATRIX_DEVTOOLS_ATTACH")
	if sock == "" {
		return false, nil
	}
	return true, RunDevToolsRemoteContext(ctx, sock)
}

func serveDevToolsUnixCloser(eng *Engine, addr string) (io.Closer, error) {
	return ServeDevToolsUnix(eng, addr)
}

// DevToolsOverlay builds the live Matrix DevTools Pro Portal element for eng.
func DevToolsOverlay(eng *Engine) Node {
	return FC(devToolsComponent, eng)
}

type inspectNode struct {
	ID               uint64
	Name             string
	Key              string
	Hidden           bool
	Strict           bool
	DevTools         bool
	HookCount        int
	Hooks            []DevToolsHookSnapshot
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

type dtDragPos struct {
	x, y int
}

type dtDragState struct {
	active bool
	grabX  int
	grabY  int
}

type devToolsData struct {
	metrics       MetricsSnapshot
	tree          *inspectNode
	paintFlashing bool
	title         string
	setFlash      func(bool)
	setHighlight  func(*term.Rect)
	onClose       func()
	load          func() devToolsData
}

func flameDepth(n *FlameNode, d int) int {
	if n == nil {
		return 0
	}
	best := d
	for _, ch := range n.Children {
		if cd := flameDepth(ch, d+1); cd > best {
			best = cd
		}
	}
	return best
}

func inspectFromFiber(s *ifiber.Snapshot) *inspectNode {
	if s == nil {
		return nil
	}
	var rect *term.Rect
	if s.HasBounds {
		r := s.Bounds
		rect = &r
	}
	var hooks []DevToolsHookSnapshot
	if len(s.Hooks) > 0 {
		hooks = make([]DevToolsHookSnapshot, len(s.Hooks))
		for i, h := range s.Hooks {
			hooks[i] = DevToolsHookSnapshot{Index: h.Index, Kind: h.Kind, Value: h.Value}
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

func devToolsComponent(c *Ctx, eng *Engine) Node {
	winSize := UseWindowSize(c)
	pos, setPos := UseState(c, dtDragPos{x: -1, y: -1})
	drag, setDrag := UseState(c, dtDragState{})
	_, setTick := UseStateFunc(c, 0)

	UseInterval(c, 50*time.Millisecond, func() {
		setTick(func(prev int) int { return prev + 1 })
	})

	loadData := func() devToolsData {
		return devToolsData{
			metrics:       eng.MetricsSnapshot(),
			tree:          inspectFromFiber(eng.raw.FiberTreeSnapshot()),
			paintFlashing: eng.PaintFlashing(),
			title:         "Matrix DevTools Pro",
			setFlash:      eng.SetPaintFlashing,
			setHighlight:  eng.SetHighlightRect,
			onClose:       eng.ToggleDevTools,
		}
	}
	data := loadData()
	data.load = loadData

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

	startDrag := func(ev *SyntheticMouseEvent) {
		if ev.Button != term.MouseLeft {
			return
		}
		ev.StopPropagation()
		setDrag(dtDragState{active: true, grabX: ev.X - curX, grabY: ev.Y - curY})
	}
	moveDrag := func(ev *SyntheticMouseEvent) {
		if !drag.active {
			return
		}
		ev.StopPropagation()
		nx := max(0, min(maxX, ev.X-drag.grabX))
		ny := max(0, min(maxY, ev.Y-drag.grabY))
		if nx != curX || ny != curY {
			setPos(dtDragPos{x: nx, y: ny})
		}
	}
	endDrag := func(ev *SyntheticMouseEvent) {
		if drag.active {
			ev.StopPropagation()
			setDrag(dtDragState{})
		}
	}

	th := UseTheme(c)
	borderCol := th.Accent
	titleBG := th.SurfaceElevated
	if drag.active {
		borderCol = th.AccentHover
		titleBG = th.AccentSubtle
	}

	dragBar := Row(
		HostProps{
			TestID: "devtools-dragbar",
			Style: style.Style{
				Height:         style.Cells(1),
				BG:             titleBG,
				Padding:        style.PadXY(1, 0),
				JustifyContent: style.JustifySpaceBetween,
				NoShrink:       true,
			},
			Handlers: EventHandlers{
				OnMouseDown: startDrag,
				OnMouseMove: moveDrag,
				OnMouseUp:   endDrag,
			},
		},
		Row(
			HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
			Text("⠿", style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
			Text(data.title, style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
			Text("[1] Perf  [2] Tree  [3] Flame  [4] Slow  [f] Flash", style.Style{FG: th.TextMuted, NoShrink: true}),
		),
		Box(
			HostProps{
				TestID: "devtools-close",
				Style:  style.Style{Padding: style.PadXY(1, 0), NoShrink: true},
				Handlers: EventHandlers{
					OnMouseDown: func(ev *SyntheticMouseEvent) { ev.StopPropagation() },
					OnClick: func(ev *SyntheticMouseEvent) {
						ev.StopPropagation()
						eng.ToggleDevTools()
					},
				},
			},
			Text("×", style.Style{FG: th.TextSecondary, Attrs: style.AttrBold}),
		),
	)

	return Box(
		HostProps{
			TestID: "devtools-panel",
			Style: style.Style{
				Position:    style.PositionAbsolute,
				Left:        style.Int(curX),
				Top:         style.Int(curY),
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
			Handlers: EventHandlers{
				OnMouseDown: func(ev *SyntheticMouseEvent) {
					if ev.Y == curY {
						startDrag(ev)
					}
				},
				OnMouseMove: moveDrag,
				OnMouseUp:   endDrag,
			},
		},
		dragBar,
		FC(devToolsBodyComponent, data),
	)
}

type flameBar struct {
	node  *FlameNode
	depth int
	x0    int
	x1    int
}

type dtTabItem struct {
	id    string
	label string
	badge string
}

func dtTabs(th *Theme, active string, onChange func(string), items []dtTabItem) Node {
	nodes := make([]Node, 0, len(items))
	for _, it := range items {
		item := it
		isActive := item.id == active
		fg := th.TextMuted
		bg := th.Surface
		attrs := style.AttrNone
		if isActive {
			fg = th.Accent
			bg = th.SurfaceElevated
			attrs = style.AttrBold
		}
		lbl := item.label
		if item.badge != "" {
			lbl = fmt.Sprintf("%s (%s)", item.label, item.badge)
		}
		nodes = append(nodes, Box(
			HostProps{
				Style: style.Style{
					BG:       bg,
					Padding:  style.PadXY(1, 0),
					Height:   style.Cells(1),
					NoShrink: true,
				},
				Handlers: EventHandlers{
					OnClick: func(ev *SyntheticMouseEvent) {
						ev.StopPropagation()
						if onChange != nil {
							onChange(item.id)
						}
					},
				},
			},
			Text(lbl, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone}),
		).WithKey("tab-"+item.id))
	}
	return Row(
		HostProps{
			Style: style.Style{
				Height:   style.Cells(1),
				Gap:      1,
				BG:       th.Surface,
				NoShrink: true,
			},
		},
		nodes...,
	)
}

func dtToggle(th *Theme, testID, label string, value bool, onChange func(bool)) Node {
	box := "[ ]"
	col := th.TextSecondary
	if value {
		box = "[✓]"
		col = th.Success
	}
	return Row(
		HostProps{
			TestID: testID,
			Style:  style.Style{Gap: 1, Height: style.Cells(1), NoShrink: true},
			Handlers: EventHandlers{
				OnClick: func(ev *SyntheticMouseEvent) {
					ev.StopPropagation()
					if onChange != nil {
						onChange(!value)
					}
				},
			},
		},
		Text(box, style.Style{FG: col, Attrs: style.AttrBold, NoShrink: true}),
		Text(label, style.Style{FG: th.TextPrimary, NoShrink: true}),
	)
}

func dtBadge(label string, bg, fg style.Color) Node {
	return Box(
		HostProps{Style: style.Style{BG: bg, Padding: style.PadXY(1, 0), Height: style.Cells(1), NoShrink: true}},
		Text(label, style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
	)
}

func dtSparkline(data []float64, from, to, emptyCol style.Color) Node {
	blocks := [...]rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	return Canvas(func(buf *term.Buffer, r term.Rect) {
		if r.Empty() {
			return
		}
		if len(data) == 0 {
			buf.DrawText(r.X, r.Y, r.W, "(no frame samples)", emptyCol, style.NoColor, style.NoColor, style.AttrDim, "")
			return
		}
		start := 0
		if len(data) > r.W {
			start = len(data) - r.W
		}
		vis := data[start:]
		maxV := 1.0
		for _, v := range vis {
			if v > maxV {
				maxV = v
			}
		}
		baseY := r.Y + r.H - 1
		for i, v := range vis {
			ratio := max(0.0, min(1.0, v/maxV))
			col := from.Lerp(to, ratio)
			totalSub := int(ratio * float64(r.H*8))
			if v > 0 && totalSub == 0 {
				totalSub = 1
			}
			for row := 0; row < r.H; row++ {
				y := baseY - row
				sub := totalSub - row*8
				if sub <= 0 {
					continue
				}
				if sub > 8 {
					sub = 8
				}
				buf.SetCell(r.X+i, y, term.Cell{Rune: blocks[sub-1], Width: 1, FG: col})
			}
		}
	}, HostProps{Style: style.Style{Height: style.Cells(4), NoShrink: true}})
}

func devToolsBodyComponent(c *Ctx, data devToolsData) Node {
	if data.load != nil {
		data = data.load()
	}
	th := UseTheme(c)
	tab, setTab := UseState(c, "perf")
	treeWin, setTreeWin := UseStateFunc(c, interact.ListWindow{})
	hookScroll, setHookScroll := UseState(c, 0)
	commitOffset, setCommitOffset := UseState(c, 0)
	flameScrollY, setFlameScrollY := UseState(c, 0)
	selectedFlame, setSelectedFlame := UseState(c, (*FlameNode)(nil))
	barsRef := UseRef(c, []flameBar(nil))

	var flat []flatFiber
	var flatten func(n *inspectNode, d int)
	flatten = func(n *inspectNode, d int) {
		if n == nil || n.DevTools {
			return
		}
		flat = append(flat, flatFiber{node: n, depth: d})
		for _, ch := range n.Children {
			flatten(ch, d+1)
		}
	}
	flatten(data.tree, 0)

	const treeVisible = 12
	curTree := treeWin.Clamp(len(flat), treeVisible)
	selectedIdx := curTree.Sel

	var selID uint64
	var selRect term.Rect
	selHasRect := false
	if tab == "tree" && selectedIdx >= 0 && selectedIdx < len(flat) {
		selID = flat[selectedIdx].node.ID
		if r := flat[selectedIdx].node.Rect; r != nil {
			selRect, selHasRect = *r, true
		}
	}
	UseEffect(c, func() Cleanup {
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
	flameMaxDepth := 0
	if len(commits) > 0 {
		flameMaxDepth = flameDepth(commits[max(0, len(commits)-1-commitOffset)].Root, 0)
	}
	if flameScrollY > flameMaxDepth {
		flameScrollY = flameMaxDepth
	}

	UseKey(c, func(ev *SyntheticKeyEvent) {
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
			switch tab {
			case "flame":
				if flameScrollY > 0 {
					ev.StopPropagation()
					setFlameScrollY(flameScrollY - 1)
				}
			case "tree":
				ev.StopPropagation()
				setHookScroll(0)
				setTreeWin(func(w interact.ListWindow) interact.ListWindow {
					return w.MoveBy(-1, len(flat), treeVisible)
				})
			}
		case term.KeyDown:
			switch tab {
			case "flame":
				ev.StopPropagation()
				setFlameScrollY(min(flameMaxDepth, flameScrollY+1))
			case "tree":
				ev.StopPropagation()
				setHookScroll(0)
				setTreeWin(func(w interact.ListWindow) interact.ListWindow {
					return w.MoveBy(1, len(flat), treeVisible)
				})
			}
		case term.KeyPageUp:
			if tab == "tree" {
				ev.StopPropagation()
				setTreeWin(func(w interact.ListWindow) interact.ListWindow {
					return w.MoveBy(-treeVisible, len(flat), treeVisible)
				})
			}
		case term.KeyPageDown:
			if tab == "tree" {
				ev.StopPropagation()
				setTreeWin(func(w interact.ListWindow) interact.ListWindow {
					return w.MoveBy(treeVisible, len(flat), treeVisible)
				})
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

	var body Node
	switch tab {
	case "perf":
		body = Col(
			HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Overflow: style.OverflowHidden}},
			Row(
				HostProps{Style: style.Style{Gap: 1, NoShrink: true, JustifyContent: style.JustifySpaceBetween, Overflow: style.OverflowHidden}},
				Row(
					HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
					metricPill(th, "P50", fmtDur(metrics.P50FrameTime), th.Accent),
					metricPill(th, "P95", fmtDur(metrics.P95FrameTime), th.Warning),
					metricPill(th, "P99", fmtDur(metrics.P99FrameTime), th.Danger),
					metricPill(th, "DIFF", fmt.Sprintf("%4.1f%% %s", diffPct, fmtBytes(lf.BytesWritten)), th.Info),
					metricPill(th, "CACHE", fmt.Sprintf("%3.0f%%", cachePct), th.Secondary),
				),
				dtToggle(th, "devtools-paint-flash", "Paint Flash", data.paintFlashing, func(v bool) {
					if data.setFlash != nil {
						data.setFlash(v)
					}
				}),
			),
			Row(
				HostProps{Style: style.Style{Gap: 2, NoShrink: true, Overflow: style.OverflowHidden}},
				Text(fmt.Sprintf("Rec %s", fmtDur(lf.Reconcile)), style.Style{FG: th.Accent, NoShrink: true}),
				Text(fmt.Sprintf("Com %s", fmtDur(lf.Commit)), style.Style{FG: th.Secondary, NoShrink: true}),
				Text(fmt.Sprintf("Lay %s", fmtDur(lf.Layout)), style.Style{FG: th.Info, NoShrink: true}),
				Text(fmt.Sprintf("Pnt %s", fmtDur(lf.Paint)), style.Style{FG: th.Success, NoShrink: true}),
				Text(fmt.Sprintf("Dif %s", fmtDur(lf.Diff)), style.Style{FG: th.Warning, NoShrink: true}),
				Text(fmt.Sprintf("Tot %s", fmtDur(lf.Total)), style.Style{FG: th.TextPrimary, Attrs: style.AttrBold, NoShrink: true}),
			),
			Row(
				HostProps{Style: style.Style{Gap: 2, NoShrink: true, Overflow: style.OverflowHidden}},
				Text(fmt.Sprintf("Frames %6d", metrics.FrameCount), style.Style{FG: th.TextSecondary, NoShrink: true}),
				Text(fmt.Sprintf("Goroutines %2d", metrics.Goroutines), style.Style{FG: th.TextSecondary, NoShrink: true}),
				Text(fmt.Sprintf("Heap %5.1fMB", float64(metrics.HeapAllocBytes)/(1024*1024)), style.Style{FG: th.TextSecondary, NoShrink: true}),
				Text(fmt.Sprintf("Yields %3d", metrics.InterruptCount), style.Style{FG: th.TextSecondary, NoShrink: true}),
				Text(fmt.Sprintf("Bailed %3d", lf.FibersBailed), style.Style{FG: th.Success, NoShrink: true}),
				Text(fmt.Sprintf("Painted %3.0f%%", paintPct), style.Style{FG: th.Success, NoShrink: true}),
			),
			Text("Frame Time History (µs):", style.Style{FG: th.TextMuted, Attrs: style.AttrDim}),
			dtSparkline(ftData, th.Success, th.Accent, th.TextMuted),
		)

	case "tree":
		var inspector Node
		if selectedIdx >= 0 && selectedIdx < len(flat) {
			sel := flat[selectedIdx].node
			rectStr := "none"
			if sel.Rect != nil {
				r := *sel.Rect
				rectStr = fmt.Sprintf("x=%d y=%d w=%d h=%d", r.X, r.Y, r.W, r.H)
			}
			var badges []Node
			if sel.Hidden {
				badges = append(badges, dtBadge("HIDDEN", th.Warning, th.TextInverse))
			}
			if sel.Strict {
				badges = append(badges, dtBadge("STRICT", th.Info, th.TextInverse))
			}

			hookRows := make([]Node, 0, len(sel.Hooks)+1)
			hookRows = append(hookRows, Text(fmt.Sprintf("Hooks (%d):", sel.HookCount), style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}))
			maxHookOff := max(0, len(sel.Hooks)-6)
			clampedHookOff := max(0, min(maxHookOff, hookScroll))
			for idx := clampedHookOff; idx < len(sel.Hooks); idx++ {
				hk := sel.Hooks[idx]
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
				hookRows = append(hookRows, Row(
					HostProps{Style: style.Style{Height: style.Cells(1), Gap: 1, NoShrink: true}},
					Text(fmt.Sprintf("#%d", hk.Index), style.Style{FG: th.TextMuted, NoShrink: true}),
					Text(hk.Kind, style.Style{FG: kindCol, Attrs: style.AttrBold, NoShrink: true}),
					Text(hk.Value, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
				).WithKey(fmt.Sprintf("hk-%d-%d", sel.ID, hk.Index)))
			}
			if len(sel.Hooks) == 0 {
				hookRows = append(hookRows, Text("  (no hooks)", style.Style{FG: th.TextMuted, Attrs: style.AttrDim}))
			}

			inspector = Box(
				HostProps{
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
					Handlers: EventHandlers{
						OnWheel: func(ev *SyntheticMouseEvent) {
							ev.StopPropagation()
							switch ev.Action {
							case term.MouseWheelUp:
								setHookScroll(max(0, clampedHookOff-1))
							case term.MouseWheelDown:
								setHookScroll(min(maxHookOff, clampedHookOff+1))
							}
						},
					},
				},
				Row(
					HostProps{Style: style.Style{Gap: 1, Height: style.Cells(1), NoShrink: true}},
					Text(sel.Name, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
				),
				func() Node {
					if len(badges) == 0 {
						return nil
					}
					return Row(HostProps{Style: style.Style{Gap: 1, Height: style.Cells(1), NoShrink: true}}, badges...)
				}(),
				Text(fmt.Sprintf("ID: #%d  Key: %q  Renders: %d", sel.ID, sel.Key, sel.RenderCount), style.Style{FG: th.TextSecondary, TextWrap: style.WrapTruncate, NoShrink: true}),
				Text(fmt.Sprintf("Self: %s  Tree: %s", fmtDur(sel.ActualDuration), fmtDur(sel.TreeBaseDuration)), style.Style{FG: th.Success, NoShrink: true}),
				Text(fmt.Sprintf("Rect: %s", rectStr), style.Style{FG: th.Warning, NoShrink: true}),
				Box(HostProps{Style: style.Style{Height: style.Cells(1), Border: style.BorderSingle, BorderSides: style.BorderTop, BorderColor: th.Border, NoShrink: true}}),
				Col(HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, hookRows...),
			)
		}

		start, end := curTree.VisibleRange(len(flat), treeVisible)
		treeRows := make([]Node, 0, max(0, end-start))
		for i := start; i < end; i++ {
			idx := i
			row := flat[idx]
			indent := strings.Repeat("  ", min(10, row.depth))
			bg := style.NoColor
			fg := th.TextPrimary
			if row.node.Hidden {
				fg = th.TextMuted
			}
			if idx == selectedIdx {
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
			treeRows = append(treeRows, Row(
				HostProps{
					Style: style.Style{BG: bg, Height: style.Cells(1), JustifyContent: style.JustifySpaceBetween},
					Handlers: EventHandlers{
						OnClick: func(ev *SyntheticMouseEvent) {
							ev.StopPropagation()
							setHookScroll(0)
							setTreeWin(func(w interact.ListWindow) interact.ListWindow {
								return w.MoveTo(idx, len(flat), treeVisible)
							})
						},
					},
				},
				Text(fmt.Sprintf("%s<%s>", indent, row.node.Name), style.Style{FG: fg, TextWrap: style.WrapTruncate}),
				Text(meta, style.Style{FG: th.TextMuted, NoShrink: true}),
			).WithKey(fmt.Sprintf("ft-%d-%d", idx, row.node.ID)))
		}

		body = Row(
			HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Overflow: style.OverflowHidden}},
			Col(
				HostProps{
					TestID:    "devtools-fiber-tree",
					FocusID:   "devtools-fiber-tree",
					Focusable: true,
					Style:     style.Style{FlexGrow: 1, Overflow: style.OverflowHidden},
					Handlers: EventHandlers{
						OnWheel: func(ev *SyntheticMouseEvent) {
							ev.StopPropagation()
							delta := 0
							if ev.Action == term.MouseWheelUp {
								delta = -1
							} else if ev.Action == term.MouseWheelDown {
								delta = 1
							}
							if delta != 0 {
								setTreeWin(func(w interact.ListWindow) interact.ListWindow {
									return w.ScrollTo(w.Top+delta, len(flat), treeVisible)
								})
							}
						},
					},
				},
				treeRows...,
			),
			inspector,
		)

	case "flame":
		if len(commits) == 0 {
			body = Box(
				HostProps{Style: style.Style{FlexGrow: 1, JustifyContent: style.JustifyCenter, AlignItems: style.AlignCenter}},
				Text("No app commits recorded yet — interact with the app to capture a Commit Flamegraph.", style.Style{FG: th.TextMuted}),
			)
		} else {
			curIdx := len(commits) - 1 - commitOffset
			if curIdx < 0 {
				curIdx = 0
			}
			rec := commits[curIdx]
			maxDepth := flameMaxDepth

			flameCanvas := Canvas(func(buf *term.Buffer, r term.Rect) {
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
			}, HostProps{
				TestID: "devtools-flamegraph",
				Style:  style.Style{FlexGrow: 1},
				Handlers: EventHandlers{
					OnClick: func(ev *SyntheticMouseEvent) {
						ev.StopPropagation()
						targetDepth := ev.LocalY + flameScrollY
						for _, b := range barsRef.Current {
							if b.depth == targetDepth && ev.LocalX >= b.x0 && ev.LocalX < b.x1 {
								setSelectedFlame(b.node)
								return
							}
						}
					},
					OnWheel: func(ev *SyntheticMouseEvent) {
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
			stepBtn := func(lbl string, enabled bool, onClick func()) Node {
				fg := th.TextMuted
				bg := th.Surface
				if enabled {
					fg = th.Accent
					bg = th.SurfaceHover
				}
				return Box(
					HostProps{
						Style: style.Style{BG: bg, Padding: style.PadXY(1, 0), Height: style.Cells(1), NoShrink: true},
						Handlers: EventHandlers{
							OnClick: func(ev *SyntheticMouseEvent) {
								ev.StopPropagation()
								if enabled {
									onClick()
								}
							},
						},
					},
					Text(lbl, style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
				)
			}

			body = Col(
				HostProps{Style: style.Style{FlexGrow: 1, Gap: 0, Overflow: style.OverflowHidden}},
				Row(
					HostProps{Style: style.Style{Height: style.Cells(1), Gap: 1, JustifyContent: style.JustifySpaceBetween, BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), NoShrink: true}},
					Row(
						HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
						stepBtn("◀", canPrev, func() {
							setCommitOffset(commitOffset + 1)
							setSelectedFlame(nil)
							setFlameScrollY(0)
						}),
						Text(fmt.Sprintf("Commit #%d (%d/%d)", rec.Seq, curIdx+1, len(commits)), style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
						stepBtn("▶", canNext, func() {
							setCommitOffset(commitOffset - 1)
							setSelectedFlame(nil)
							setFlameScrollY(0)
						}),
					),
					Text(fmt.Sprintf("App=%s  Commit=%s  Units=%d  Bailed=%d",
						fmtDurCompact(time.Duration(rec.Reconcile)),
						fmtDurCompact(time.Duration(rec.Commit)),
						rec.UnitsWorked, rec.FibersBailed,
					), style.Style{FG: th.TextSecondary, TextWrap: style.WrapTruncate}),
				),
				flameCanvas,
				Row(
					HostProps{Style: style.Style{Height: style.Cells(1), Gap: 2, BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), JustifyContent: style.JustifySpaceBetween, NoShrink: true}},
					Text(selInfo, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
					Row(
						HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
						Text("■ Fast", style.Style{FG: style.RGB(56, 168, 157), NoShrink: true}),
						Text("■ Warm", style.Style{FG: th.Warning, NoShrink: true}),
						Text("■ Hot", style.Style{FG: th.Danger, NoShrink: true}),
						Text("■ Bailed", style.Style{FG: th.TextMuted, NoShrink: true}),
					),
				),
			)
		}

	case "profiler":
		var rows []Node
		if len(metrics.SlowRenders) == 0 {
			rows = append(rows, Text("✓ Zero slow renders detected (all components under 8ms frame budget!)", style.Style{FG: th.Success, Attrs: style.AttrBold}))
		} else {
			for i, sr := range metrics.SlowRenders {
				rows = append(rows, Row(
					HostProps{Style: style.Style{JustifyContent: style.JustifySpaceBetween, Height: style.Cells(1)}},
					Text("▲ "+sr.Name, style.Style{FG: th.Warning, Attrs: style.AttrBold}),
					Text(fmtDur(sr.Duration), style.Style{FG: th.Danger}),
				).WithKey(fmt.Sprintf("sr-%d", i)))
			}
		}
		body = Col(HostProps{Style: style.Style{FlexGrow: 1, Gap: 0}}, rows...)
	}

	return Col(
		HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
		dtTabs(th, tab, setTab, []dtTabItem{
			{id: "perf", label: "Performance"},
			{id: "tree", label: "Fiber Tree", badge: fmt.Sprintf("%d", len(flat))},
			{id: "flame", label: "Flamegraph", badge: fmt.Sprintf("%d", len(commits))},
			{id: "profiler", label: "Slow Renders", badge: fmt.Sprintf("%d", len(metrics.SlowRenders))},
		}),
		body,
	)
}

func layoutFlameBars(root *FlameNode, totalW int) []flameBar {
	if root == nil || totalW <= 0 {
		return nil
	}
	var out []flameBar
	var walk func(n *FlameNode, depth, x0, w int)
	walk = func(n *FlameNode, depth, x0, w int) {
		if n == nil || w <= 0 {
			return
		}
		out = append(out, flameBar{node: n, depth: depth, x0: x0, x1: x0 + w})
		if len(n.Children) == 0 || n.Hidden {
			return
		}

		childWeights := make([]int64, len(n.Children))
		sumRendered := int64(0)
		nonRenderedCount := 0
		for i, ch := range n.Children {
			if ch.DidRender && !ch.Hidden && ch.TreeTime > 0 {
				childWeights[i] = ch.TreeTime
				sumRendered += ch.TreeTime
			} else if ch.DidRender && !ch.Hidden {
				childWeights[i] = 1000
				sumRendered += 1000
			} else {
				nonRenderedCount++
			}
		}

		parentTotal := sumRendered
		if n.DidRender && n.TreeTime > sumRendered {
			parentTotal = n.TreeTime
		}
		childrenBudgetW := w
		if parentTotal > 0 && sumRendered > 0 && n.SelfTime > 0 && nonRenderedCount == 0 {
			childrenBudgetW = max(1, int(int64(w)*sumRendered/parentTotal))
		}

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

func flameColors(th *style.Theme, n *FlameNode, commitTotal time.Duration, depth, idx int) (bg, fg style.Color) {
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

func metricPill(th *style.Theme, label, val string, col style.Color) Node {
	return Row(
		HostProps{Style: style.Style{BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), Gap: 1, Height: style.Cells(1), NoShrink: true}},
		Text(label, style.Style{FG: th.TextMuted, NoShrink: true}),
		Text(val, style.Style{FG: col, Attrs: style.AttrBold, NoShrink: true}),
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

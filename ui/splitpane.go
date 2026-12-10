package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// SplitPaneProps configures a mouse-draggable horizontal or vertical split container.
type SplitPaneProps struct {
	Direction     style.FlexDirection // style.Row (left/right) or style.Column (top/bottom)
	InitialRatio  float64             // 0.1 .. 0.9 (default 0.35)
	Ratio         float64             // Optional controlled ratio (0 < Ratio < 1)
	OnRatioChange func(float64)       // Optional callback fired when divider moves
	MinRatio      float64
	MaxRatio      float64
	First         matrix.Node
	Second        matrix.Node
	Style         style.Style
	// TestID names the pane container for tests; the divider is "<TestID>-split-divider"
	// ("split-divider" when TestID is empty).
	TestID string
}

// SplitPane renders two panes separated by a mouse-draggable divider bar.
func SplitPane(props SplitPaneProps) matrix.Node {
	return matrix.FC(splitPaneComponent, props)
}

func splitPaneComponent(c *matrix.Ctx, p SplitPaneProps) matrix.Node {
	th := matrix.UseTheme(c)
	initR := p.InitialRatio
	if initR <= 0 || initR >= 1 {
		initR = 0.35
	}
	minR := p.MinRatio
	if minR <= 0 {
		minR = 0.15
	}
	maxR := p.MaxRatio
	if maxR <= 0 || maxR >= 1 {
		maxR = 0.85
	}

	ratio, setRatio := matrix.UseState(c, initR)
	dragging, setDragging := matrix.UseState(c, false)
	draggingRef := matrix.UseRef(c, false)
	type splitDragPos struct {
		extent int
		cell   int
	}
	lastPosRef := matrix.UseRef(c, splitDragPos{extent: -1, cell: -1})
	// The split axis is measured from the two panes themselves: it runs from the start of the
	// first to the end of the second, whatever border and padding the container has.
	firstRectRef := matrix.UseRef(c, term.Rect{})
	secondRectRef := matrix.UseRef(c, term.Rect{})
	onFirstLayout := matrix.UseCallback(c, func(r term.Rect) { firstRectRef.Current = r }, matrix.OnMount)
	onSecondLayout := matrix.UseCallback(c, func(r term.Rect) { secondRectRef.Current = r }, matrix.OnMount)

	isRow := p.Direction == style.Row || p.Direction == style.RowReverse
	if !isRow && p.Direction != style.Column && p.Direction != style.ColumnReverse {
		isRow = true
	}
	splitAxis := func() (origin, extent int) {
		f, sec := firstRectRef.Current, secondRectRef.Current
		if isRow {
			return f.X, sec.X + sec.W - f.X
		}
		return f.Y, sec.Y + sec.H - f.Y
	}

	curRatio := ratio
	if p.Ratio > 0 && p.Ratio < 1 {
		curRatio = max(minR, min(maxR, p.Ratio))
	}

	updateFromPos := func(mx, my int) {
		origin, extent := splitAxis()
		if extent <= 2 {
			return
		}
		rel := mx - origin
		if !isRow {
			rel = my - origin
		}
		// The first pane is floor(ratio * extent) cells, and the divider sits right after it.
		// Aiming at the middle of the pointer's cell puts the divider under the pointer however
		// the multiplication rounds.
		r := max(minR, min(maxR, (float64(rel)+0.5)/float64(extent)))
		cell := int(r * float64(extent))
		if lastPosRef.Current.extent == extent && lastPosRef.Current.cell == cell {
			return
		}
		lastPosRef.Current = splitDragPos{extent: extent, cell: cell}
		setRatio(r)
		if p.OnRatioChange != nil {
			p.OnRatioChange(r)
		}
	}

	firstPct := curRatio * 100.0
	var firstStyle, secondStyle, divStyle style.Style
	divChar := '│'
	if isRow {
		firstStyle = style.Style{Width: style.Pct(firstPct), NoShrink: true, Overflow: style.OverflowHidden}
		secondStyle = style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Overflow: style.OverflowHidden}
		divStyle = style.Style{Width: style.Cells(1), NoShrink: true, MouseShape: style.MouseShapeResizeEW}
	} else {
		divChar = '─'
		firstStyle = style.Style{Height: style.Pct(firstPct), NoShrink: true, Overflow: style.OverflowHidden}
		secondStyle = style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Overflow: style.OverflowHidden}
		divStyle = style.Style{Height: style.Cells(1), NoShrink: true, MouseShape: style.MouseShapeResizeNS}
	}

	divColor := th.Border
	if dragging {
		divColor = th.Accent
	}

	divider := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		for y := r.Y; y < r.Y+r.H; y++ {
			for x := r.X; x < r.X+r.W; x++ {
				buf.SetCell(x, y, term.Cell{Rune: divChar, Width: 1, FG: divColor})
			}
		}
	}, matrix.HostProps{
		Style:  divStyle,
		TestID: subTestID(p.TestID, "split-divider"),
		Handlers: matrix.EventHandlers{
			OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Button != term.MouseLeft {
					return // only the left button drags the divider
				}
				ev.StopPropagation()
				draggingRef.Current = true
				_, extent := splitAxis()
				lastPosRef.Current = splitDragPos{extent: extent, cell: int(curRatio * float64(extent))}
				setDragging(true)
			},
			OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
				if draggingRef.Current && ev.Action == term.MouseDrag {
					ev.StopPropagation()
					updateFromPos(ev.X, ev.Y)
				}
			},
			OnMouseUp: func(_ *matrix.SyntheticMouseEvent) {
				draggingRef.Current = false
				setDragging(false)
			},
		},
	})

	st := p.Style
	if isRow {
		st.FlexDirection = style.Row
	} else {
		st.FlexDirection = style.Column
	}
	st.Overflow = style.OverflowHidden

	return matrix.Box(
		matrix.HostProps{
			Style:  st,
			TestID: p.TestID,
			Handlers: matrix.EventHandlers{
				OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
					if draggingRef.Current && ev.Action == term.MouseDrag {
						updateFromPos(ev.X, ev.Y)
					}
				},
				OnMouseUp: func(_ *matrix.SyntheticMouseEvent) {
					if draggingRef.Current {
						draggingRef.Current = false
						setDragging(false)
					}
				},
			},
		},
		matrix.Box(matrix.HostProps{Style: firstStyle, OnLayout: onFirstLayout}, p.First),
		divider,
		matrix.Box(matrix.HostProps{Style: secondStyle, OnLayout: onSecondLayout}, p.Second),
	)
}

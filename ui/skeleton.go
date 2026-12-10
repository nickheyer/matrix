package ui

import (
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

const (
	skeletonInterval = 150 * time.Millisecond
	skeletonPhases   = 6
)

// SkeletonProps configures a pulsing [Skeleton] loading placeholder.
type SkeletonProps struct {
	Loading *bool
	Lines   int
	Width   int
	Title   bool
	TestID  string
	Style   style.Style
}

type skeletonComponentProps struct {
	props    SkeletonProps
	children []matrix.Node
}

// Skeleton renders animated shimmer placeholder bars while Loading is true (or nil),
// and renders children directly once loading finishes.
func Skeleton(props SkeletonProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(skeletonComponent, skeletonComponentProps{
		props:    props,
		children: children,
	})
}

func skeletonComponent(c *matrix.Ctx, sp skeletonComponentProps) matrix.Node {
	th := matrix.UseTheme(c)
	p := sp.props
	loading := p.Loading == nil || *p.Loading
	tick, setTick := matrix.UseStateFunc(c, 0)
	iv := time.Duration(0)
	if loading {
		iv = skeletonInterval
	}
	matrix.UseInterval(c, iv, func() { setTick(func(n int) int { return n + 1 }) })
	if !loading {
		return matrix.Fragment(sp.children...)
	}

	lines := p.Lines
	if lines <= 0 {
		lines = 3
	}
	baseW := p.Width
	if baseW <= 0 {
		baseW = 28
	}
	totalRows := lines
	if p.Title {
		totalRows++
	}
	phase := tick % skeletonPhases

	return matrix.Canvas(
		func(buf *term.Buffer, r term.Rect) {
			if r.Empty() {
				return
			}
			shimmerX := (phase * max(1, r.W)) / skeletonPhases
			rowIdx := 0
			if p.Title && r.H > 0 {
				drawSkeletonLine(buf, r.X, r.Y, max(4, (r.W*3)/4), shimmerX, th)
				rowIdx++
			}
			for ln := 0; ln < lines && rowIdx < r.H; ln++ {
				w := skeletonLineLen(ln, lines, r.W)
				drawSkeletonLine(buf, r.X, r.Y+rowIdx, w, shimmerX, th)
				rowIdx++
			}
		},
		matrix.HostProps{
			TestID: p.TestID,
			Style: style.Style{
				Width:    style.Cells(baseW),
				Height:   style.Cells(totalRows),
				NoShrink: true,
			}.Merge(p.Style),
		},
	)
}

func skeletonLineLen(idx, total, maxW int) int {
	if total <= 1 {
		return maxW
	}
	switch {
	case idx == total-1:
		return max(4, (maxW*3)/5)
	case idx%2 == 1:
		return max(4, (maxW*9)/10)
	default:
		return maxW
	}
}

func drawSkeletonLine(buf *term.Buffer, x, y, w, shimmerX int, th *style.Theme) {
	baseCol := th.SurfaceElevated
	hiCol := th.BorderFocused.WithAlpha(110).BlendOver(th.SurfaceElevated)
	for i := 0; i < w; i++ {
		ch := '▒'
		fg := baseCol
		if absInt(i-shimmerX) <= 2 {
			ch = '▓'
			fg = hiCol
		}
		buf.SetCell(x+i, y, term.Cell{Rune: ch, Width: 1, FG: fg})
	}
}

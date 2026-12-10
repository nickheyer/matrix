package ui

import (
	"math"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

var sparkBlocks = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// SparklineProps configures a compact 1-line Unicode vertical sparkline.
type SparklineProps struct {
	Data         []float64
	GradientFrom style.Color
	GradientTo   style.Color
	Height       int
	TestID       string
	Style        style.Style // laid over the sparkline's own style (a Height here wins over Height above)
}

// Sparkline renders a crisp gradient-colored Unicode block sparkline.
func Sparkline(props SparklineProps) matrix.Node {
	return matrix.FC(sparklineComponent, props)
}

func sparklineComponent(c *matrix.Ctx, p SparklineProps) matrix.Node {
	th := matrix.UseTheme(c)
	from := p.GradientFrom
	to := p.GradientTo
	if !from.IsSet() {
		from = th.GradientStart
	}
	if !to.IsSet() {
		to = th.GradientEnd
	}
	h := p.Height
	if h <= 0 {
		h = 1
	}
	return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		if r.Empty() || len(p.Data) == 0 {
			return
		}
		data := p.Data
		if len(data) > r.W {
			data = data[len(data)-r.W:]
		}
		// Scale over finite samples only: NaN/±Inf are gaps, never part of the range.
		minV, maxV, ok := finiteRange(data)
		if !ok {
			return
		}
		offsetX := r.W - len(data)
		for i, v := range data {
			if !isFinite(v) {
				continue
			}
			norm := normalize(v, minV, maxV)
			t := 0.0
			if len(data) > 1 {
				t = float64(i) / float64(len(data)-1)
			}
			fg := from.Lerp(to, t)
			levels := norm * float64(r.H*8)
			if v > 0 && levels < 1 {
				levels = 1
			}
			for row := 0; row < r.H; row++ {
				y := r.Y + r.H - 1 - row
				cellLevel := levels - float64(row*8)
				if cellLevel <= 0 {
					continue
				}
				idx := int(math.Ceil(cellLevel)) - 1
				if idx < 0 {
					idx = 0
				}
				if idx > 7 {
					idx = 7
				}
				buf.SetCell(r.X+offsetX+i, y, term.Cell{Rune: sparkBlocks[idx], Width: 1, FG: fg})
			}
		}
	}, matrix.HostProps{
		TestID: p.TestID,
		Style:  style.Style{Height: style.Cells(h), FlexGrow: 1}.Merge(p.Style),
	})
}

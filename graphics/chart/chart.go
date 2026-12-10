package chart

import (
	"fmt"
	"math"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

var sparkBlocks = [8]rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
var hBlocks = [8]rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉'}

var brailleBit = [4][2]rune{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

// Series defines one plotted numeric series rendered by [RenderBraille].
type Series struct {
	Label string
	Data  []float64
	Color style.Color
}

// SparklineOptions configures [RenderSparkline].
type SparklineOptions struct {
	Data         []float64
	GradientFrom style.Color
	GradientTo   style.Color
	MinY         *float64
	MaxY         *float64
}

// BrailleOptions configures [RenderBraille].
type BrailleOptions struct {
	Series     []Series
	Palette    []style.Color
	AxisColor  style.Color
	LabelColor style.Color
	MinY       *float64
	MaxY       *float64
	LabelWidth int
}

// IsFinite reports whether v is a finite floating-point number.
func IsFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// FiniteRange returns the minimum and maximum finite values in vals, ignoring NaN and Inf.
func FiniteRange(vals []float64) (minV, maxV float64, ok bool) {
	for _, v := range vals {
		if !IsFinite(v) {
			continue
		}
		if !ok {
			minV, maxV, ok = v, v, true
			continue
		}
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	return minV, maxV, ok
}

func normalizeSample(v, minV, maxV float64) float64 {
	if !IsFinite(v) || maxV <= minV {
		return 0
	}
	n := (v - minV) / (maxV - minV)
	return max(0.0, min(1.0, n))
}

// RenderSparkline draws a right-aligned multi-row gradient Unicode block sparkline into buf within r.
func RenderSparkline(buf *term.Buffer, r term.Rect, opts SparklineOptions) {
	if buf == nil || r.Empty() || len(opts.Data) == 0 {
		return
	}
	data := opts.Data
	if len(data) > r.W {
		data = data[len(data)-r.W:]
	}
	minV, maxV, ok := FiniteRange(data)
	if !ok {
		return
	}
	if opts.MinY != nil && IsFinite(*opts.MinY) {
		minV = *opts.MinY
	}
	if opts.MaxY != nil && IsFinite(*opts.MaxY) {
		maxV = *opts.MaxY
	}
	from := opts.GradientFrom
	to := opts.GradientTo
	if !from.IsSet() {
		from = style.RGB(80, 200, 150)
	}
	if !to.IsSet() {
		to = style.RGB(120, 160, 255)
	}

	offsetX := r.W - len(data)
	for i, v := range data {
		if !IsFinite(v) {
			continue
		}
		norm := normalizeSample(v, minV, maxV)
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
			} else if idx > 7 {
				idx = 7
			}
			buf.SetCell(r.X+offsetX+i, y, term.Cell{Rune: sparkBlocks[idx], Width: 1, FG: fg})
		}
	}
}

// RenderBraille draws multi-series 2x4 subpixel Unicode Braille line plots with Y-axis labels into buf within r.
func RenderBraille(buf *term.Buffer, r term.Rect, opts BrailleOptions) {
	if buf == nil || r.W < 4 || r.H < 2 || len(opts.Series) == 0 {
		return
	}
	minV, maxV, found := 0.0, 0.0, false
	for _, s := range opts.Series {
		if lo, hi, ok := FiniteRange(s.Data); ok {
			if !found || lo < minV {
				minV = lo
			}
			if !found || hi > maxV {
				maxV = hi
			}
			found = true
		}
	}
	if !found {
		minV, maxV = 0, 100
	}
	if opts.MinY != nil && IsFinite(*opts.MinY) {
		minV = *opts.MinY
	}
	if opts.MaxY != nil && IsFinite(*opts.MaxY) {
		maxV = *opts.MaxY
	}
	if maxV <= minV {
		maxV = minV + 1
	}

	labelW := opts.LabelWidth
	if labelW <= 0 {
		labelW = 6
	}
	plotX := r.X + labelW
	plotW := r.W - labelW
	if plotW < 2 {
		return
	}

	lblCol := opts.LabelColor
	if !lblCol.IsSet() {
		lblCol = style.RGB(140, 150, 175)
	}
	axisCol := opts.AxisColor
	if !axisCol.IsSet() {
		axisCol = style.RGB(90, 95, 115)
	}
	buf.DrawText(r.X, r.Y, labelW-1, fmt.Sprintf("%5.0f", maxV), lblCol, style.NoColor, style.NoColor, style.AttrDim, "")
	buf.DrawText(r.X, r.Y+r.H-1, labelW-1, fmt.Sprintf("%5.0f", minV), lblCol, style.NoColor, style.NoColor, style.AttrDim, "")
	for y := r.Y; y < r.Y+r.H; y++ {
		buf.SetCell(plotX-1, y, term.Cell{Rune: '│', Width: 1, FG: axisCol})
	}

	pixW := plotW * 2
	pixH := r.H * 4
	masks := make([]rune, plotW*r.H)
	colors := make([]style.Color, plotW*r.H)

	setPixel := func(px, py int, col style.Color) {
		if px < 0 || px >= pixW || py < 0 || py >= pixH {
			return
		}
		cx := px / 2
		cy := py / 4
		idx := cy*plotW + cx
		masks[idx] |= brailleBit[py%4][px%2]
		colors[idx] = col
	}

	absInt := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}

	drawLine := func(x0, y0, x1, y1 int, col style.Color) {
		dx := absInt(x1 - x0)
		dy := -absInt(y1 - y0)
		sx := -1
		if x0 < x1 {
			sx = 1
		}
		sy := -1
		if y0 < y1 {
			sy = 1
		}
		err := dx + dy
		for {
			setPixel(x0, y0, col)
			if x0 == x1 && y0 == y1 {
				break
			}
			e2 := 2 * err
			if e2 >= dy {
				err += dy
				x0 += sx
			}
			if e2 <= dx {
				err += dx
				y0 += sy
			}
		}
	}

	palette := opts.Palette
	if len(palette) == 0 {
		palette = []style.Color{
			style.RGB(122, 162, 247),
			style.RGB(187, 154, 247),
			style.RGB(158, 206, 106),
			style.RGB(224, 175, 104),
			style.RGB(247, 118, 142),
		}
	}

	for si, s := range opts.Series {
		n := len(s.Data)
		if n == 0 {
			continue
		}
		col := s.Color
		if !col.IsSet() {
			col = palette[si%len(palette)]
		}
		prevX, prevY := -1, -1
		for i, v := range s.Data {
			if !IsFinite(v) {
				prevX = -1
				continue
			}
			px := 0
			if n > 1 {
				px = int(math.Round(float64(i) * float64(pixW-1) / float64(n-1)))
			}
			norm := normalizeSample(v, minV, maxV)
			py := int(math.Round((1.0 - norm) * float64(pixH-1)))
			if prevX >= 0 {
				drawLine(prevX, prevY, px, py, col)
			} else {
				setPixel(px, py, col)
			}
			prevX, prevY = px, py
		}
	}

	for cy := 0; cy < r.H; cy++ {
		for cx := 0; cx < plotW; cx++ {
			m := masks[cy*plotW+cx]
			if m != 0 {
				buf.SetCell(plotX+cx, r.Y+cy, term.Cell{
					Rune:  0x2800 | m,
					Width: 1,
					FG:    colors[cy*plotW+cx],
				})
			}
		}
	}
}

// RenderGauge fills a horizontal sub-cell progress/bar indicator across r for
// ratio in [0, 1] using 1/8th-cell horizontal blocks.
func RenderGauge(buf *term.Buffer, r term.Rect, ratio float64, fillColor, trackColor style.Color) {
	if buf == nil || r.Empty() {
		return
	}
	if !IsFinite(ratio) || ratio < 0 {
		ratio = 0
	} else if ratio > 1 {
		ratio = 1
	}
	totalSub := int(math.Round(ratio * float64(r.W*8)))
	full := totalSub / 8
	rem := totalSub % 8

	for y := r.Y; y < r.Y+r.H; y++ {
		for x := 0; x < r.W; x++ {
			var ch rune
			fg := fillColor
			switch {
			case x < full:
				ch = '█'
			case x == full && rem > 0:
				ch = hBlocks[rem]
			default:
				ch = '─'
				fg = trackColor
			}
			buf.SetCell(r.X+x, y, term.Cell{Rune: ch, Width: 1, FG: fg})
		}
	}
}

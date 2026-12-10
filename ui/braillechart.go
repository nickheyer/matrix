package ui

import (
	"fmt"
	"math"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// BrailleSeries defines one plotted line series in a high-res BrailleChart.
type BrailleSeries struct {
	Label string
	Data  []float64
	Color style.Color
}

// BrailleChartProps configures a high-resolution 2x4 subpixel Unicode Braille line chart.
type BrailleChartProps struct {
	Title  string
	Series []BrailleSeries
	MinY   *float64
	MaxY   *float64
	Unit   string
	Style  style.Style
	TestID string
}

// Unicode Braille dot bit layout per 2x4 cell:
// (0,0)=0x01  (1,0)=0x08
// (0,1)=0x02  (1,1)=0x10
// (0,2)=0x04  (1,2)=0x20
// (0,3)=0x40  (1,3)=0x80
var brailleBit = [4][2]rune{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

// BrailleChart renders multi-series real-time telemetry with 2x4 subpixel Braille resolution!
func BrailleChart(props BrailleChartProps) matrix.Node {
	return matrix.FC(brailleChartComponent, props)
}

func brailleChartComponent(c *matrix.Ctx, p BrailleChartProps) matrix.Node {
	th := matrix.UseTheme(c)
	palette := []style.Color{th.Accent, th.Secondary, th.Success, th.Warning, th.Danger}

	var legend []matrix.Node
	if p.Title != "" {
		legend = append(legend, matrix.Text(p.Title, style.Style{FG: th.TextPrimary, Attrs: style.AttrBold}))
	}
	for i, s := range p.Series {
		col := s.Color
		if !col.IsSet() {
			col = palette[i%len(palette)]
		}
		latest := ""
		if len(s.Data) > 0 {
			latest = fmt.Sprintf(" %5.1f%s", s.Data[len(s.Data)-1], p.Unit)
		}
		legend = append(legend, matrix.Text("● "+s.Label+latest, style.Style{FG: col, Attrs: style.AttrBold}))
	}

	canvas := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		if r.W < 4 || r.H < 2 || len(p.Series) == 0 {
			return
		}
		// Auto-scale over finite samples only; NaN/±Inf samples are plotted as gaps and
		// non-finite explicit bounds are ignored.
		minV, maxV, found := 0.0, 0.0, false
		for _, s := range p.Series {
			if lo, hi, ok := finiteRange(s.Data); ok {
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
		if p.MinY != nil && isFinite(*p.MinY) {
			minV = *p.MinY
		}
		if p.MaxY != nil && isFinite(*p.MaxY) {
			maxV = *p.MaxY
		}
		if maxV <= minV {
			maxV = minV + 1
		}

		labelW := 6
		plotX := r.X + labelW
		plotW := r.W - labelW
		if plotW < 2 {
			return
		}
		buf.DrawText(r.X, r.Y, labelW-1, fmt.Sprintf("%5.0f", maxV), th.TextMuted, style.NoColor, style.NoColor, style.AttrDim, "")
		buf.DrawText(r.X, r.Y+r.H-1, labelW-1, fmt.Sprintf("%5.0f", minV), th.TextMuted, style.NoColor, style.NoColor, style.AttrDim, "")
		for y := r.Y; y < r.Y+r.H; y++ {
			buf.SetCell(plotX-1, y, term.Cell{Rune: '│', Width: 1, FG: th.BorderSubtle})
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

		for si, s := range p.Series {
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
				if !isFinite(v) {
					prevX = -1 // gap: the line resumes at the next finite sample
					continue
				}
				px := 0
				if n > 1 {
					px = int(math.Round(float64(i) * float64(pixW-1) / float64(n-1)))
				}
				norm := max(0, min(1, normalize(v, minV, maxV)))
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
	}, matrix.HostProps{Style: style.Style{FlexGrow: 1}})

	st := p.Style
	st.FlexDirection = style.Column
	st.Gap = 0
	return matrix.Box(
		matrix.HostProps{Style: st, TestID: p.TestID},
		matrix.Row(matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 2, NoShrink: true}}, legend...),
		canvas,
	)
}

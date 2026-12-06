package ui

import (
	"fmt"
	"math"
	"strings"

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
}

// Sparkline renders a crisp gradient-colored Unicode block sparkline.
func Sparkline(props SparklineProps) matrix.Node {
	return matrix.FC(func(c *matrix.Ctx, p SparklineProps) matrix.Node {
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
			// Take rightmost r.W samples.
			data := p.Data
			if len(data) > r.W {
				data = data[len(data)-r.W:]
			}
			minV, maxV := data[0], data[0]
			for _, v := range data {
				if v < minV {
					minV = v
				}
				if v > maxV {
					maxV = v
				}
			}
			span := maxV - minV
			if span == 0 {
				span = 1
			}
			offsetX := r.W - len(data)
			for i, v := range data {
				norm := (v - minV) / span
				t := 0.0
				if len(data) > 1 {
					t = float64(i) / float64(len(data)-1)
				}
				fg := from.Lerp(to, t)
				levels := norm * float64(r.H*8)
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
		}, matrix.HostProps{Style: style.Style{Height: style.Cells(h), FlexGrow: 1}})
	}, props)
}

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
	return matrix.FC(func(c *matrix.Ctx, p BrailleChartProps) matrix.Node {
		th := matrix.UseTheme(c)
		palette := []style.Color{th.Accent, th.Secondary, th.Success, th.Warning, th.Danger}

		// Legend row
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
			minV := math.Inf(1)
			maxV := math.Inf(-1)
			for _, s := range p.Series {
				for _, v := range s.Data {
					if v < minV {
						minV = v
					}
					if v > maxV {
						maxV = v
					}
				}
			}
			if math.IsInf(minV, 1) {
				minV, maxV = 0, 100
			}
			if p.MinY != nil {
				minV = *p.MinY
			}
			if p.MaxY != nil {
				maxV = *p.MaxY
			}
			if maxV <= minV {
				maxV = minV + 1
			}

			// Draw Y-axis labels & subtle gridlines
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
				if len(s.Data) < 2 {
					continue
				}
				col := s.Color
				if !col.IsSet() {
					col = palette[si%len(palette)]
				}
				n := len(s.Data)
				prevX, prevY := -1, -1
				for i, v := range s.Data {
					px := int(math.Round(float64(i) * float64(pixW-1) / float64(n-1)))
					norm := (v - minV) / (maxV - minV)
					norm = max(0, min(1, norm))
					py := int(math.Round((1.0 - norm) * float64(pixH-1)))
					if prevX >= 0 {
						drawLine(prevX, prevY, px, py, col)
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
			matrix.HostProps{Style: st},
			matrix.Row(matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 2, NoShrink: true}}, legend...),
			canvas,
		)
	}, props)
}

// BarItem defines one entry in a horizontal BarChart.
type BarItem struct {
	Label string
	Value float64
	Color style.Color
}

// BarChart renders a crisp horizontal labeled bar chart with sub-cell precision.
func BarChart(items []BarItem) matrix.Node {
	return matrix.FC(func(c *matrix.Ctx, list []BarItem) matrix.Node {
		th := matrix.UseTheme(c)
		maxV := 1.0
		maxLbl := 4
		for _, it := range list {
			if it.Value > maxV {
				maxV = it.Value
			}
			if w := term.StringWidth(it.Label); w > maxLbl {
				maxLbl = w
			}
		}
		rows := make([]matrix.Node, 0, len(list))
		for i, it := range list {
			col := it.Color
			if !col.IsSet() {
				col = th.Accent
			}
			rows = append(rows, matrix.Row(
				matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 1, NoShrink: true}},
				matrix.Text(it.Label, style.Style{Width: style.Cells(maxLbl), FG: th.TextSecondary, NoShrink: true}),
				matrix.Box(
					matrix.HostProps{Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Height: style.Cells(1)}},
					ProgressBar(ProgressBarProps{
						Value: it.Value / maxV,
						Color: col,
					}),
				),
				matrix.Text(fmt.Sprintf("%5.1f", it.Value), style.Style{FG: th.TextPrimary, Width: style.Cells(5), TextAlign: style.TextRight, NoShrink: true}),
			).WithKey(fmt.Sprintf("bar-%d", i)))
		}
		return matrix.Col(matrix.HostProps{Style: style.Style{Gap: 0}}, rows...)
	}, items)
}

// Markdown renders clean styled Markdown (headings, code blocks, quotes, lists, dividers).
func Markdown(source string) matrix.Node {
	return matrix.FC(func(c *matrix.Ctx, src string) matrix.Node {
		th := matrix.UseTheme(c)
		lines := strings.Split(src, "\n")
		var nodes []matrix.Node
		inCode := false
		codeLang := ""
		var codeLines []string

		flushCode := func(idx int) {
			if len(codeLines) == 0 {
				return
			}
			var inner []matrix.Node
			if codeLang != "" {
				inner = append(inner, matrix.Text(codeLang, style.Style{FG: th.Accent, Attrs: style.AttrDim}))
			}
			for li, cl := range codeLines {
				inner = append(inner, matrix.Text(cl, style.Style{FG: th.Success, TextWrap: style.WrapTruncate}).WithKey(fmt.Sprintf("cl-%d", li)))
			}
			nodes = append(nodes, matrix.Box(
				matrix.HostProps{
					Style: style.Style{
						BG:          th.SurfaceElevated,
						Border:      style.BorderSingle,
						BorderSides: style.BorderLeft,
						BorderColor: th.Accent,
						Padding:     style.PadXY(1, 0),
						Margin:      style.PadXY(0, 1),
					},
				},
				inner...,
			).WithKey(fmt.Sprintf("md-code-%d", idx)))
			codeLines = nil
			codeLang = ""
		}

		for i, raw := range lines {
			trim := strings.TrimSpace(raw)
			if strings.HasPrefix(trim, "```") {
				if !inCode {
					inCode = true
					codeLang = strings.TrimSpace(strings.TrimPrefix(trim, "```"))
				} else {
					inCode = false
					flushCode(i)
				}
				continue
			}
			if inCode {
				codeLines = append(codeLines, raw)
				continue
			}
			key := fmt.Sprintf("md-%d", i)
			switch {
			case trim == "":
				nodes = append(nodes, matrix.Box(matrix.HostProps{Style: style.Style{Height: style.Cells(1)}}).WithKey(key))
			case strings.HasPrefix(trim, "### "):
				nodes = append(nodes, matrix.Text(strings.TrimPrefix(trim, "### "), style.Style{FG: th.Secondary, Attrs: style.AttrBold}).WithKey(key))
			case strings.HasPrefix(trim, "## "):
				nodes = append(nodes, matrix.Text(strings.TrimPrefix(trim, "## "), style.Style{FG: th.Accent, Attrs: style.AttrBold}).WithKey(key))
			case strings.HasPrefix(trim, "# "):
				nodes = append(nodes, matrix.Text(strings.TrimPrefix(trim, "# "), style.Style{
					GradientFrom: th.GradientStart,
					GradientTo:   th.GradientEnd,
					Attrs:        style.AttrBold,
				}).WithKey(key))
			case strings.HasPrefix(trim, "> "):
				nodes = append(nodes, matrix.Box(
					matrix.HostProps{Style: style.Style{
						Border:      style.BorderHeavy,
						BorderSides: style.BorderLeft,
						BorderColor: th.Secondary,
						Padding:     style.PadXY(1, 0),
					}},
					matrix.Text(strings.TrimPrefix(trim, "> "), style.Style{FG: th.TextSecondary, Attrs: style.AttrItalic, TextWrap: style.WrapWord}),
				).WithKey(key))
			case strings.HasPrefix(trim, "- "), strings.HasPrefix(trim, "* "):
				nodes = append(nodes, matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1}},
					matrix.Text("•", style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
					renderInlineMarkdown(th, trim[2:]),
				).WithKey(key))
			case trim == "---" || trim == "***":
				nodes = append(nodes, Divider(""))
			default:
				nodes = append(nodes, renderInlineMarkdown(th, raw).WithKey(key))
			}
		}
		if inCode {
			flushCode(len(lines))
		}
		return matrix.Col(matrix.HostProps{}, nodes...)
	}, source)
}

func renderInlineMarkdown(th *style.Theme, line string) *matrix.Element {
	if !strings.Contains(line, "**") {
		return matrix.Text(line, style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord, FlexGrow: 1})
	}
	parts := strings.Split(line, "**")
	if len(parts) < 3 {
		return matrix.Text(line, style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord, FlexGrow: 1})
	}
	spans := make([]matrix.Node, 0, len(parts))
	for i, part := range parts {
		if part == "" {
			continue
		}
		if i%2 == 1 {
			spans = append(spans, matrix.Text(part, style.Style{FG: th.TextPrimary, Attrs: style.AttrBold, NoShrink: true}))
		} else {
			spans = append(spans, matrix.Text(part, style.Style{FG: th.TextSecondary, TextWrap: style.WrapWord, FlexGrow: 1}))
		}
	}
	return matrix.Row(matrix.HostProps{Style: style.Style{FlexGrow: 1}}, spans...)
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

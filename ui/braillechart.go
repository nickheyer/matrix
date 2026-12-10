package ui

import (
	"fmt"

	"github.com/nickheyer/matrix"
	gchart "github.com/nickheyer/matrix/graphics/chart"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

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

// BrailleChart renders multi-series real-time telemetry with 2x4 subpixel Braille resolution.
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
		gchart.RenderBraille(buf, r, gchart.BrailleOptions{
			Series:     p.Series,
			Palette:    palette,
			AxisColor:  th.BorderSubtle,
			LabelColor: th.TextMuted,
			MinY:       p.MinY,
			MaxY:       p.MaxY,
			LabelWidth: 6,
		})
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

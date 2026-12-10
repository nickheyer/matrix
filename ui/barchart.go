package ui

import (
	"fmt"

	"github.com/nickheyer/matrix"
	gchart "github.com/nickheyer/matrix/graphics/chart"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// BarItem defines one entry in a horizontal BarChart.
type BarItem struct {
	Label string
	Value float64
	Color style.Color
}

// BarChart renders a crisp horizontal labeled bar chart with sub-cell precision.
func BarChart(items []BarItem) matrix.Node {
	return matrix.FC(barChartComponent, items)
}

func barChartComponent(c *matrix.Ctx, list []BarItem) matrix.Node {
	th := matrix.UseTheme(c)
	maxV := 1.0
	maxLbl := 4
	for _, it := range list {
		if gchart.IsFinite(it.Value) && it.Value > maxV {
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
}

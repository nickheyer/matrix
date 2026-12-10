package ui

import (
	"github.com/nickheyer/matrix"
	gchart "github.com/nickheyer/matrix/graphics/chart"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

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
		gchart.RenderSparkline(buf, r, gchart.SparklineOptions{
			Data:         p.Data,
			GradientFrom: from,
			GradientTo:   to,
		})
	}, matrix.HostProps{
		TestID: p.TestID,
		Style:  style.Style{Height: style.Cells(h), FlexGrow: 1}.Merge(p.Style),
	})
}

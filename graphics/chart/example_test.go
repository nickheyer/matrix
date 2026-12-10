package chart_test

import (
	"fmt"
	"strings"

	"github.com/nickheyer/matrix/graphics/chart"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func ExampleRenderSparkline() {
	buf := term.NewBuffer(6, 1)
	chart.RenderSparkline(buf, term.Rect{X: 0, Y: 0, W: 6, H: 1}, chart.SparklineOptions{
		Data:         []float64{0, 2, 5, 8, 10},
		GradientFrom: style.RGB(0, 200, 120),
		GradientTo:   style.RGB(100, 160, 255),
	})
	fmt.Println(strings.Contains(buf.PlainText(), "█"))
	// Output:
	// true
}

package chart_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/graphics/chart"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestSparklineBrailleAndGaugeRendering(t *testing.T) {
	buf := term.NewBuffer(30, 8)
	chart.RenderSparkline(buf, term.Rect{X: 0, Y: 0, W: 10, H: 2}, chart.SparklineOptions{
		Data:         []float64{1, 3, math.NaN(), 6, 10},
		GradientFrom: style.RGB(50, 200, 100),
		GradientTo:   style.RGB(100, 150, 250),
	})
	txt := buf.PlainText()
	if !strings.ContainsAny(txt, "▁▂▃▄▅▆▇█") {
		t.Fatalf("expected sparkline blocks, got:\n%s", txt)
	}

	brailleBuf := term.NewBuffer(30, 6)
	chart.RenderBraille(brailleBuf, term.Rect{X: 0, Y: 0, W: 30, H: 5}, chart.BrailleOptions{
		Series: []chart.Series{
			{Label: "cpu", Data: []float64{10, 40, 25, 80, 95}},
		},
	})
	bTxt := brailleBuf.PlainText()
	if !strings.Contains(bTxt, "│") {
		t.Fatalf("expected axis separator in braille chart:\n%s", bTxt)
	}
	hasBraille := false
	for _, r := range bTxt {
		if r >= 0x2800 && r <= 0x28FF {
			hasBraille = true
			break
		}
	}
	if !hasBraille {
		t.Fatalf("expected Unicode Braille glyphs in chart output:\n%s", bTxt)
	}

	gaugeBuf := term.NewBuffer(20, 1)
	chart.RenderGauge(gaugeBuf, term.Rect{X: 0, Y: 0, W: 10, H: 1}, 0.5, style.RGB(0, 255, 0), style.RGB(80, 80, 80))
	if !strings.Contains(gaugeBuf.PlainText(), "█████") {
		t.Fatalf("expected half-filled gauge, got %q", gaugeBuf.PlainText())
	}
}

func TestChartEdgeCases(t *testing.T) {
	if _, _, ok := chart.FiniteRange([]float64{math.NaN(), math.Inf(1)}); ok {
		t.Fatal("expected FiniteRange of non-finite values to return false")
	}
	buf := term.NewBuffer(10, 4)
	chart.RenderSparkline(nil, term.Rect{X: 0, Y: 0, W: 5, H: 1}, chart.SparklineOptions{Data: []float64{1}})
	chart.RenderBraille(buf, term.Rect{X: 0, Y: 0, W: 3, H: 1}, chart.BrailleOptions{})
	chart.RenderGauge(buf, term.Rect{X: 0, Y: 0, W: 4, H: 1}, math.NaN(), style.NoColor, style.NoColor)
}

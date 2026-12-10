package ui_test

import (
	"math"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/ui"
)

// sparkRow returns the sparkline glyphs on row y of the screen.
func sparkRow(h *harness.Harness, y, w int) []rune {
	out := make([]rune, w)
	for x := 0; x < w; x++ {
		out[x] = h.CellAt(x, y).Rune
	}
	return out
}

// A NaN sample must not turn the whole sparkline into full-height bars, and ±Inf must not
// collapse the scale of every finite sample.
func TestSparklineNonFiniteSamples(t *testing.T) {
	render := func(data []float64) []rune {
		h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
			return ui.Sparkline(ui.SparklineProps{Data: data})
		}, len(data), 1)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		return sparkRow(h, 0, len(data))
	}
	want := render([]float64{1, 2, 3, 4, 5, 6, 7, 8})

	for name, data := range map[string][]float64{
		"leadingNaN": {math.NaN(), 1, 2, 3, 4, 5, 6, 7, 8},
		"middleNaN":  {1, 2, 3, 4, math.NaN(), 5, 6, 7, 8},
		"posInf":     {1, 2, 3, 4, math.Inf(1), 5, 6, 7, 8},
		"negInf":     {1, 2, 3, 4, math.Inf(-1), 5, 6, 7, 8},
	} {
		t.Run(name, func(t *testing.T) {
			got := render(data)
			var finite []rune
			for i, v := range data {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					if got[i] == '█' {
						t.Fatalf("non-finite sample at %d drawn as a full bar: %q", i, string(got))
					}
					continue
				}
				finite = append(finite, got[i])
			}
			if string(finite) != string(want) {
				t.Fatalf("finite samples mis-scaled: got %q want %q (full row %q)", string(finite), string(want), string(got))
			}
		})
	}
}

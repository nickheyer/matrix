package ui_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

// renderWithin mounts root in a w x h harness on a separate goroutine and fails the test if
// the initial render does not complete within d (an infinite loop on the UI goroutine).
func renderWithin(t *testing.T, d time.Duration, w, h int, root func(c *matrix.Ctx) matrix.Node) *harness.Harness {
	t.Helper()
	type result struct {
		h   *harness.Harness
		err error
	}
	done := make(chan result, 1)
	go func() {
		hh, err := harness.New(root, w, h)
		done <- result{hh, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r.h
	case <-time.After(d):
		t.Fatalf("render did not finish within %v (UI goroutine is stuck)", d)
		return nil
	}
}

// A single non-finite sample (NaN from 0/0, ±Inf from a division by zero) must not hang the
// render goroutine: plotted as a pixel row it converts to y=MinInt64, and the Bresenham walk
// towards it never returns.
func TestBrailleChartNonFiniteSamplesDoNotHang(t *testing.T) {
	cases := map[string][]float64{
		"nan":    {1, 2, math.NaN(), 4, 5},
		"posInf": {1, 2, math.Inf(1), 4, 5},
		"negInf": {1, 2, math.Inf(-1), 4, 5},
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			h := renderWithin(t, 3*time.Second, 40, 10, func(c *matrix.Ctx) matrix.Node {
				return ui.BrailleChart(ui.BrailleChartProps{
					Series: []ui.BrailleSeries{{Label: "cpu", Data: data}},
					Style:  style.Style{Width: style.Pct(100), Height: style.Pct(100)},
				})
			})
			defer h.Close()
			// The finite samples must still be plotted (braille dots present).
			if !strings.ContainsFunc(h.ScreenText(), func(r rune) bool { return r > 0x2800 && r <= 0x28FF }) {
				t.Fatalf("expected finite samples to be plotted:\n%s", h.ScreenText())
			}
		})
	}
}

// A series with exactly one sample is valid data and must be plotted as a dot.
func TestBrailleChartSinglePointSeriesIsPlotted(t *testing.T) {
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return ui.BrailleChart(ui.BrailleChartProps{
			Series: []ui.BrailleSeries{{Label: "x", Data: []float64{42}}},
			Style:  style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}, 40, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !strings.ContainsFunc(h.ScreenText(), func(r rune) bool { return r > 0x2800 && r <= 0x28FF }) {
		t.Fatalf("single-sample series rendered no dot:\n%s", h.ScreenText())
	}
}

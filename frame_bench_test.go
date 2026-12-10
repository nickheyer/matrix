package matrix_test

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// The frame benchmarks drive whole frames (reconcile, layout, paint, diff) through the headless
// harness at a large terminal size and report the paint and diff stages and the bytes written
// per frame next to the usual ns/op.

const (
	benchCols = 240
	benchRows = 67
)

// benchDashboard is a screen of the density a real application has: a header, a sidebar list, a
// table of text rows and a status bar, about 600 host nodes. tick drives the one label that
// changes in the small-update benchmarks.
func benchDashboard(c *matrix.Ctx, tick int, portal bool) matrix.Node {
	th := matrix.UseTheme(c)
	row := func(i int) matrix.Node {
		return matrix.Row(matrix.HostProps{Style: style.Style{Gap: 2}},
			matrix.Text(fmt.Sprintf("%04d", i), style.Style{FG: th.TextMuted, Width: style.Cells(6)}),
			matrix.Text(fmt.Sprintf("service-%d.internal.example", i), style.Style{FG: th.TextPrimary, Width: style.Cells(40)}),
			matrix.Text("running", style.Style{FG: th.Success, Width: style.Cells(10)}),
			matrix.Text(fmt.Sprintf("%d ms", 3+i%17), style.Style{FG: th.TextSecondary, Width: style.Cells(10)}),
			matrix.Text("us-west-2 · canary · 12 replicas", style.Style{FG: th.TextSecondary, FlexGrow: 1}),
		)
	}
	rows := make([]matrix.Node, 0, 60)
	for i := 0; i < 60; i++ {
		rows = append(rows, row(i))
	}
	side := make([]matrix.Node, 0, 40)
	for i := 0; i < 40; i++ {
		side = append(side, matrix.Text(fmt.Sprintf("  workspace %02d", i), style.Style{FG: th.TextSecondary}))
	}
	children := []matrix.Node{
		matrix.Row(matrix.HostProps{Style: style.Style{BG: th.SurfaceElevated, Padding: style.PadXY(1, 0)}},
			matrix.Text("Matrix Frame Benchmark", style.Style{FG: th.Accent, Attrs: style.AttrBold}),
			matrix.Spacer(),
			matrix.Text(fmt.Sprintf("tick %d", tick), style.Style{FG: th.TextPrimary}),
		),
		matrix.Row(matrix.HostProps{Style: style.Style{FlexGrow: 1}},
			matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Cells(28), BG: th.Surface, Overflow: style.OverflowHidden}}, side...),
			matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}}, rows...),
		),
		matrix.Row(matrix.HostProps{Style: style.Style{BG: th.SurfaceElevated, Padding: style.PadXY(1, 0)}},
			matrix.Text("NORMAL", style.Style{FG: th.Accent}),
			matrix.Spacer(),
			matrix.Text("utf-8 · LF · go", style.Style{FG: th.TextMuted}),
		),
	}
	if portal {
		children = append(children, matrix.Portal(matrix.PortalProps{},
			matrix.Box(matrix.HostProps{Style: style.Style{
				Position: style.PositionAbsolute, Left: style.IntPtr(90), Top: style.IntPtr(20),
				Width: style.Cells(50), Height: style.Cells(9),
				BG: th.SurfaceOverlay, Border: style.BorderRounded, Padding: style.PadXY(2, 1),
			}},
				matrix.Text("A dialog floats above the dashboard", style.Style{FG: th.TextPrimary}),
			),
		))
	}
	return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}}, children...)
}

// reportFrameStages adds the paint and diff stage times and the output size of the frames the
// benchmark produced to its result.
func reportFrameStages(b *testing.B, paint, diff time.Duration, bytes, frames int) {
	b.Helper()
	if frames == 0 {
		return
	}
	b.ReportMetric(float64(paint.Nanoseconds())/float64(frames), "paint-ns/frame")
	b.ReportMetric(float64(diff.Nanoseconds())/float64(frames), "diff-ns/frame")
	b.ReportMetric(float64(bytes)/float64(frames), "bytes/frame")
}

func runFrameBench(b *testing.B, app func(c *matrix.Ctx) matrix.Node, drive func(h *matrixtest.Harness, i int)) {
	b.Helper()
	h, err := matrixtest.NewWithOptions(app, benchCols, benchRows, matrix.WithTheme(&style.TokyoNight), matrix.WithoutDevTools())
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()
	for i := 0; i < 4; i++ {
		drive(h, i)
	}
	var paint, diff time.Duration
	var bytes, frames int
	before := h.Engine().MetricsSnapshot().FrameCount
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		drive(h, i+4)
		last := h.Engine().MetricsSnapshot().LastFrame
		paint += last.Paint
		diff += last.Diff
		bytes += last.BytesWritten
	}
	b.StopTimer()
	frames = int(h.Engine().MetricsSnapshot().FrameCount - before)
	reportFrameStages(b, paint, diff, bytes, frames)
}

// BenchmarkFrameSmallUpdate is the common frame of an interactive application: one label
// changes on an otherwise unchanged full screen.
func BenchmarkFrameSmallUpdate(b *testing.B) {
	var bump func()
	app := func(c *matrix.Ctx) matrix.Node {
		tick, setTick := matrix.UseStateFunc(c, 0)
		bump = func() { setTick(func(n int) int { return n + 1 }) }
		return benchDashboard(c, tick, false)
	}
	runFrameBench(b, app, func(h *matrixtest.Harness, _ int) {
		bump()
		h.Flush()
	})
}

// BenchmarkFrameSmallUpdateUnderOverlay is the same frame with a floating dialog open.
func BenchmarkFrameSmallUpdateUnderOverlay(b *testing.B) {
	var bump func()
	app := func(c *matrix.Ctx) matrix.Node {
		tick, setTick := matrix.UseStateFunc(c, 0)
		bump = func() { setTick(func(n int) int { return n + 1 }) }
		return benchDashboard(c, tick, true)
	}
	runFrameBench(b, app, func(h *matrixtest.Harness, _ int) {
		bump()
		h.Flush()
	})
}

// BenchmarkFrameBrailleCanvas animates a full-screen Braille canvas (a rotating wireframe, as
// ext/3d-renderer draws one): every frame changes a sparse set of cells all over the screen.
func BenchmarkFrameBrailleCanvas(b *testing.B) {
	var bump func()
	app := func(c *matrix.Ctx) matrix.Node {
		th := matrix.UseTheme(c)
		tick, setTick := matrix.UseStateFunc(c, 0)
		bump = func() { setTick(func(n int) int { return n + 1 }) }
		phase := float64(tick) * 0.03
		draw := func(buf *term.Buffer, r term.Rect) {
			fg := th.Accent
			cx, cy := float64(r.W)/2, float64(r.H)/2
			for ring := 0; ring < 14; ring++ {
				rad := 6 + float64(ring)*5
				for step := 0; step < 360; step += 2 {
					a := float64(step)*math.Pi/180 + phase*float64(1+ring%3)
					x := int(cx + rad*math.Cos(a)*1.9)
					y := int(cy + rad*math.Sin(a)*0.5)
					dot := rune(0x2800 + 1<<uint((step/2+ring)%8))
					buf.SetCell(r.X+x, r.Y+y, term.Cell{Rune: dot, Width: 1, FG: fg, BG: style.NoColor})
				}
			}
		}
		return matrix.Canvas(draw, matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}})
	}
	runFrameBench(b, app, func(h *matrixtest.Harness, _ int) {
		bump()
		h.Flush()
	})
}

// BenchmarkFrameScrollText scrolls a full screen of text by one line per frame: every row
// changes, most cells keep their style.
func BenchmarkFrameScrollText(b *testing.B) {
	var bump func()
	app := func(c *matrix.Ctx) matrix.Node {
		th := matrix.UseTheme(c)
		top, setTop := matrix.UseStateFunc(c, 0)
		bump = func() { setTop(func(n int) int { return n + 1 }) }
		lines := make([]matrix.Node, 0, benchRows)
		for i := 0; i < benchRows; i++ {
			n := top + i
			lines = append(lines, matrix.Text(
				fmt.Sprintf("%6d  func handler%d(w http.ResponseWriter, r *http.Request) { serve(w, r, %d) }", n, n%97, n%13),
				style.Style{FG: th.TextPrimary},
			))
		}
		return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}}, lines...)
	}
	runFrameBench(b, app, func(h *matrixtest.Harness, _ int) {
		bump()
		h.Flush()
	})
}

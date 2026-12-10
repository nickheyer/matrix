package matrix_test

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestEndToEndCounterKeyAndClick(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		count, setCount := matrix.UseState(c, 0)
		name, setName := matrix.UseState(c, "")

		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Gap: 1, Padding: style.Pad(1)}},
			matrix.Text(fmt.Sprintf("Count=%d Name=%s", count, name)),
			matrix.Box(
				matrix.HostProps{
					FocusID:   "name-input",
					Focusable: true,
					TestID:    "name-input",
					Style:     style.Style{Height: style.Cells(3), Border: style.BorderSingle},
					Handlers: matrix.EventHandlers{
						OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
							if ev.Key == term.KeyRune && ev.Rune != 0 {
								setName(name + string(ev.Rune))
								ev.StopPropagation()
							}
						},
					},
				},
				matrix.Text(name),
			),
			matrix.Box(
				matrix.HostProps{
					TestID: "inc-btn",
					Style:  style.Style{Width: style.Cells(14), Height: style.Cells(3)},
					Handlers: matrix.EventHandlers{
						OnClick: func(*matrix.SyntheticMouseEvent) { setCount(count + 1) },
					},
				},
				matrix.Text("Increment"),
			),
		)
	}

	h, err := matrix.NewTestApp(app, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.Engine().SetFocus("name-input")
	h.Flush()
	h.Type("Matrix")
	if !h.Contains("Count=0 Name=Matrix") {
		t.Fatalf("expected typed text on screen, got:\n%s", h.ScreenText())
	}

	if !h.ClickTestID("inc-btn") {
		t.Fatal("inc-btn not found")
	}
	if !h.Contains("Count=1 Name=Matrix") {
		t.Fatalf("expected Count=1 after button click, got:\n%s", h.ScreenText())
	}
}

func TestUseSpringConvergesCleanly(t *testing.T) {
	var setTarget func(float64)
	app := func(c *matrix.Ctx) matrix.Node {
		target, setT := matrix.UseState(c, 0.0)
		setTarget = setT
		val := matrix.UseSpring(c, target, matrix.SpringSnappy)
		return matrix.Text(fmt.Sprintf("spring=%.2f", val))
	}

	h, err := matrix.NewTestApp(app, 40, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	setTarget(100.0)
	h.Flush()
	for i := 0; i < 60; i++ {
		h.Step(16 * time.Millisecond)
	}
	if !strings.Contains(h.ScreenText(), "spring=100.00") {
		t.Fatalf("expected spring to converge to 100.00, got: %q", strings.TrimSpace(h.ScreenText()))
	}
}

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
				Position: style.PositionAbsolute, Left: style.Int(90), Top: style.Int(20),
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

func runFrameBench(b *testing.B, app func(c *matrix.Ctx) matrix.Node, drive func(h *matrix.TestApp, i int)) {
	b.Helper()
	h, err := matrix.NewTestApp(app, benchCols, benchRows, matrix.WithTheme(&style.TokyoNight), matrix.WithoutDevTools())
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
	runFrameBench(b, app, func(h *matrix.TestApp, _ int) {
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
	runFrameBench(b, app, func(h *matrix.TestApp, _ int) {
		bump()
		h.Flush()
	})
}

// BenchmarkFrameBrailleCanvas animates a full-screen Braille canvas (a rotating wireframe, as
// the 3D renderer example draws one): every frame changes a sparse set of cells all over the screen.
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
	runFrameBench(b, app, func(h *matrix.TestApp, _ int) {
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
	runFrameBench(b, app, func(h *matrix.TestApp, _ int) {
		bump()
		h.Flush()
	})
}

func TestWithoutScrollRegionsWritesScrolledRowsInFull(t *testing.T) {
	var scrollTo func(int)
	app := func(c *matrix.Ctx) matrix.Node {
		top, setTop := matrix.UseState(c, 0)
		scrollTo = setTop
		rows := make([]matrix.Node, 0, 20)
		for y := 0; y < 20; y++ {
			rows = append(rows, matrix.Text(strings.Repeat(string(rune('a'+(top+y)%26)), 80), style.Style{Height: style.Cells(1), NoShrink: true}))
		}
		return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}}, rows...)
	}
	for _, off := range []bool{false, true} {
		var opts []matrix.Option
		if off {
			opts = append(opts, matrix.WithoutScrollRegions())
		}
		h, err := matrix.NewTestApp(app, 80, 20, opts...)
		if err != nil {
			t.Fatal(err)
		}
		scrollTo(2)
		h.Flush()
		f := h.Engine().MetricsSnapshot().LastFrame
		if !h.Contains(strings.Repeat("c", 80)) || h.Contains(strings.Repeat("a", 80)) {
			t.Fatalf("off=%v: the rows did not scroll:\n%s", off, h.ScreenText())
		}
		if scrolled := f.RowsScrolled > 0; scrolled == off {
			t.Fatalf("off=%v: %d rows were scrolled by the terminal, %d cells written", off, f.RowsScrolled, f.CellsChanged)
		}
		h.Close()
	}
}

func TestMatrixOptionsClocksAndPixelBuffers(t *testing.T) {
	def := matrix.DefaultOptions()
	if def.TargetFPS != 60 || def.TimeSlice != 4*time.Millisecond || def.Theme == nil {
		t.Fatalf("unexpected DefaultOptions: %+v", def)
	}

	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	fc := matrix.NewFakeClock(start)
	if !fc.Now().Equal(start) {
		t.Fatalf("NewFakeClock start mismatch: %v", fc.Now())
	}
	rc := matrix.RealClock()
	if rc == nil || rc.Now().IsZero() {
		t.Fatalf("RealClock returned invalid clock")
	}

	mem := term.NewMemoryTerminal(60, 20)
	dtFactory := func(e *matrix.Engine) matrix.Node { return matrix.Text("dt") }

	// Nil dark/light themes fallback to TokyoNight and GitHubLight.
	autoNil := matrix.BuildOptions(matrix.WithAutoTheme(nil, nil))
	if !autoNil.AutoTheme || autoNil.DarkTheme != &style.TokyoNight || autoNil.LightTheme != &style.GitHubLight {
		t.Fatalf("WithAutoTheme(nil, nil) failed: %+v", autoNil)
	}

	opts := matrix.BuildOptions(
		nil,
		matrix.WithTheme(&style.Nord),
		matrix.WithAutoTheme(&style.RosePine, &style.CatppuccinMocha),
		matrix.WithTitle("My App"),
		matrix.WithFPS(120),
		matrix.WithTimeSlice(8*time.Millisecond),
		matrix.WithInlineMode(),
		matrix.WithTerminal(mem),
		matrix.WithClock(fc),
		matrix.WithoutSyncOutput(),
		matrix.WithoutProbe(),
		matrix.WithProbeTimeout(50*time.Millisecond),
		matrix.WithSpatialNavigation(),
		matrix.WithStrictMode(),
		matrix.WithoutDevTools(),
		matrix.WithoutOverflowTooltips(),
		matrix.WithDevTools(dtFactory),
		matrix.WithDevToolsSocket("/tmp/matrix-test.sock"),
	)

	if opts.Theme != &style.Nord ||
		!opts.AutoTheme ||
		opts.DarkTheme != &style.RosePine ||
		opts.LightTheme != &style.CatppuccinMocha ||
		opts.Title != "My App" ||
		opts.TargetFPS != 120 ||
		opts.TimeSlice != 8*time.Millisecond ||
		!opts.Inline ||
		opts.Terminal != mem ||
		opts.Clock != fc ||
		opts.SyncOutput ||
		!opts.DisableProbe ||
		opts.ProbeTimeout != 50*time.Millisecond ||
		!opts.SpatialNavigation ||
		!opts.StrictMode ||
		!opts.EnableDevTools ||
		opts.DevToolsFactory == nil ||
		opts.DevToolsSock != "/tmp/matrix-test.sock" ||
		!opts.DisableOverflowTooltips {
		t.Fatalf("BuildOptions did not apply all options properly: %+v", opts)
	}

	disabledDT := matrix.BuildOptions(matrix.WithoutDevTools())
	if disabledDT.EnableDevTools {
		t.Fatal("WithoutDevTools should disable EnableDevTools")
	}

	pb := matrix.NewPixelBuffer(4, 2)
	if pb == nil || pb.Width != 4 || pb.Height != 2 {
		t.Fatalf("NewPixelBuffer(4,2) failed: %+v", pb)
	}
	img := image.NewRGBA(image.Rect(0, 0, 3, 3))
	img.Set(1, 1, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	pb2 := matrix.PixelBufferFromImage(img)
	if pb2 == nil || pb2.Width != 3 || pb2.Height != 3 {
		t.Fatalf("PixelBufferFromImage failed: %+v", pb2)
	}
}

func TestMatrixEnginesAndRunEntryPoints(t *testing.T) {
	noop := func(c *matrix.Ctx) matrix.Node { return matrix.Text("ok") }

	mem1 := term.NewMemoryTerminal(40, 10)
	opts := matrix.DefaultOptions()
	opts.Terminal = mem1
	opts.Headless = true
	opts.DisableProbe = true
	eng1, err := matrix.NewEngine(noop, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	eng1.FlushSync()
	if !strings.Contains(eng1.ScreenBuffer().PlainText(), "ok") {
		t.Fatalf("expected 'ok' on NewEngine screen, got %q", eng1.ScreenBuffer().PlainText())
	}
	eng1.Quit()
	_ = mem1.Close()

	mem2 := term.NewMemoryTerminal(40, 10)
	eng2, err := matrix.NewEngineWith(noop,
		matrix.WithTerminal(mem2),
		matrix.WithoutProbe(),
		matrix.WithClock(matrix.NewFakeClock(time.Time{})),
	)
	if err != nil {
		t.Fatalf("NewEngineWith failed: %v", err)
	}
	eng2.Quit()
	_ = mem2.Close()

	// Run and RunWith exit cleanly after mount via UseLayoutEffect + UseApp(c).Quit().
	quitOnMount := func(c *matrix.Ctx) matrix.Node {
		app := matrix.UseApp(c)
		matrix.UseLayoutEffect(c, func() matrix.Cleanup {
			app.Quit()
			return nil
		}, matrix.OnMount)
		return matrix.Text("running")
	}

	memRun := term.NewMemoryTerminal(40, 10)
	runOpts := matrix.BuildOptions(matrix.WithTerminal(memRun), matrix.WithoutProbe(), matrix.WithTitle("RunTest"))
	if err := matrix.Run(quitOnMount, runOpts); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if memRun.Title() != "RunTest" {
		t.Fatalf("expected title RunTest, got %q", memRun.Title())
	}
	_ = memRun.Close()

	memRunWith := term.NewMemoryTerminal(40, 10)
	if err := matrix.RunWith(quitOnMount, matrix.WithTerminal(memRunWith), matrix.WithoutProbe()); err != nil {
		t.Fatalf("RunWith failed: %v", err)
	}
	_ = memRunWith.Close()

	// RunContext and RunWithContext with cancelled context.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	memRC := term.NewMemoryTerminal(40, 10)
	rcOpts := matrix.BuildOptions(matrix.WithTerminal(memRC), matrix.WithoutProbe())
	if err := matrix.RunContext(canceledCtx, noop, rcOpts); err != context.Canceled {
		t.Fatalf("RunContext expected context.Canceled, got %v", err)
	}

	memRWC := term.NewMemoryTerminal(40, 10)
	if err := matrix.RunWithContext(canceledCtx, noop, matrix.WithTerminal(memRWC), matrix.WithoutProbe()); err != context.Canceled {
		t.Fatalf("RunWithContext expected context.Canceled, got %v", err)
	}

	// RunWithContext cancelling dynamically after mount.
	dynCtx, dynCancel := context.WithCancel(context.Background())
	defer dynCancel()
	memDyn := term.NewMemoryTerminal(40, 10)
	cancelOnMount := func(c *matrix.Ctx) matrix.Node {
		matrix.UseLayoutEffect(c, func() matrix.Cleanup {
			dynCancel()
			return nil
		}, matrix.OnMount)
		return matrix.Text("dyn")
	}
	if err := matrix.RunWithContext(dynCtx, cancelOnMount, matrix.WithTerminal(memDyn), matrix.WithoutProbe()); err != context.Canceled {
		t.Fatalf("RunWithContext dynamic cancel expected context.Canceled, got %v", err)
	}
	_ = memDyn.Close()
}

// The Options-struct entry points take one Options value. Several used to be accepted with all
// but the first silently ignored.
func TestOptionsEntryPointsRejectSeveralOptionsValues(t *testing.T) {
	root := func(c *matrix.Ctx) matrix.Node { return matrix.Text("x") }
	a, b := matrix.DefaultOptions(), matrix.DefaultOptions()
	a.Headless, b.Headless = true, true
	a.Terminal, b.Terminal = term.NewMemoryTerminal(10, 2), term.NewMemoryTerminal(10, 2)

	if eng, err := matrix.NewEngine(root, a, b); err == nil || eng != nil || !strings.Contains(err.Error(), "at most one Options") {
		t.Fatalf("NewEngine with two Options values: engine=%v err=%v", eng, err)
	}
	if err := matrix.Run(root, a, b); err == nil || !strings.Contains(err.Error(), "at most one Options") {
		t.Fatalf("Run with two Options values: err=%v", err)
	}
	if err := matrix.RunContext(t.Context(), root, a, b); err == nil || !strings.Contains(err.Error(), "at most one Options") {
		t.Fatalf("RunContext with two Options values: err=%v", err)
	}
	eng, err := matrix.NewEngine(root, a)
	if err != nil {
		t.Fatalf("NewEngine with one Options value: %v", err)
	}
	eng.Quit()
}

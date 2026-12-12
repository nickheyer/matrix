package matrix_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestRenderReplacesThePreviousTree(t *testing.T) {
	h := utils.Render(t, ui.Text("first"), utils.WithSize(30, 3))
	h.ExpectText("first")

	h.ReRender(ui.Col(ui.Props{}, ui.Text("second")))
	if s := h.PlainText(); !strings.Contains(s, "second") || strings.Contains(s, "first") {
		t.Fatalf("the second Render did not replace the first tree:\n%s", s)
	}
}

func TestDispatchedKeyUpdatesStateAndScreen(t *testing.T) {
	counter := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, setN := ui.UseState(c, 0)
		ui.UseKey(c, func(ev *ui.KeyEvent) {
			if ev.Key == ui.KeyUp {
				setN(n + 1)
			}
		})
		return ui.Textf(ui.Style{}, "count %d", n)
	})
	h := utils.Render(t, counter())
	h.ExpectText("count 0")
	h.Press("up")
	h.ExpectText("count 1")
	h.Press("up")
	h.ExpectText("count 2")
	h.Root().Dispatch(nil)
	h.ExpectText("count 2")
}

func TestSetThemeRerendersThemeReaders(t *testing.T) {
	themed := ui.Component0(func(c *ui.Ctx) ui.Node {
		return ui.Text("theme=" + ui.UseTheme(c).Name)
	})
	h := utils.Render(t, themed())
	h.ExpectText("theme=" + ui.TokyoNight.Name)

	h.Root().SetTheme(&ui.Nord)
	h.Flush()
	h.ExpectText("theme=" + ui.Nord.Name)
	if got := h.Root().Theme(); got != &ui.Nord {
		t.Fatalf("Root.Theme() = %q, want Nord", got.Name)
	}

	h.Root().SetTheme(nil)
	h.Flush()
	h.ExpectText("theme=" + ui.Nord.Name)
}

func TestThemeOptionsSetTheInitialTheme(t *testing.T) {
	themed := ui.Component0(func(c *ui.Ctx) ui.Node {
		return ui.Text("theme=" + ui.UseTheme(c).Name)
	})
	onLight := ui.Capabilities{ColorProfile: ui.ProfileTrueColor, HasBackground: true}
	onDark := ui.Capabilities{ColorProfile: ui.ProfileTrueColor, HasBackground: true, BackgroundIsDark: true}
	unknown := ui.Capabilities{ColorProfile: ui.ProfileTrueColor}
	tests := []struct {
		name string
		caps ui.Capabilities
		opts []ui.Option
		want *ui.Theme
	}{
		{"no option", unknown, nil, &ui.TokyoNight},
		{"WithTheme", unknown, []ui.Option{ui.WithTheme(&ui.RosePine)}, &ui.RosePine},
		{"WithTheme(nil) keeps the default", unknown, []ui.Option{ui.WithTheme(nil)}, &ui.TokyoNight},
		{"WithAutoTheme on a light background", onLight, []ui.Option{ui.WithAutoTheme(&ui.Nord, &ui.RosePine)}, &ui.RosePine},
		{"WithAutoTheme on a dark background", onDark, []ui.Option{ui.WithAutoTheme(&ui.Nord, &ui.RosePine)}, &ui.Nord},
		{"WithAutoTheme without themes on a light background", onLight, []ui.Option{ui.WithAutoTheme(nil, nil)}, &ui.GitHubLight},
		{"WithAutoTheme without themes on a dark background", onDark, []ui.Option{ui.WithAutoTheme(nil, nil)}, &ui.TokyoNight},
		{"WithAutoTheme on an unknown background uses WithTheme", unknown,
			[]ui.Option{ui.WithTheme(&ui.MatrixNeon), ui.WithAutoTheme(&ui.Nord, &ui.RosePine)}, &ui.MatrixNeon},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := utils.Render(t, themed(), utils.WithCapabilities(tt.caps), utils.WithRootOptions(tt.opts...))
			h.ExpectText("theme=" + tt.want.Name)
			if got := h.Root().Theme(); got != tt.want {
				t.Fatalf("Root.Theme() = %q, want %q", got.Name, tt.want.Name)
			}
		})
	}
}

func TestSetThemeBeforeTheFirstRenderThemesIt(t *testing.T) {
	root, err := ui.CreateRoot(ui.WithTerminal(utils.NewTerminal(20, 1)), ui.WithoutProbe())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Unmount()
	root.SetTheme(&ui.Nord)
	root.FlushSync(func() {
		root.Render(ui.Component0(func(c *ui.Ctx) ui.Node { return ui.Text("theme=" + ui.UseTheme(c).Name) })())
	})
	if got, want := strings.TrimSpace(root.Screen().PlainText()), "theme="+ui.Nord.Name; got != want {
		t.Fatalf("the screen shows %q, want %q", got, want)
	}
}

func TestWindowSizeFollowsResize(t *testing.T) {
	sized := ui.Component0(func(c *ui.Ctx) ui.Node {
		ws := ui.UseWindowSize(c)
		return ui.Textf(ui.Style{}, "%dx%d", ws.W, ws.H)
	})
	h := utils.Render(t, sized(), utils.WithSize(40, 8))
	h.ExpectText("40x8")
	if got := h.Root().WindowSize(); got != (ui.Rect{W: 40, H: 8}) {
		t.Fatalf("WindowSize() = %+v", got)
	}

	h.Resize(20, 5)
	h.ExpectText("20x5")
	if got := h.Root().WindowSize(); got != (ui.Rect{W: 20, H: 5}) {
		t.Fatalf("WindowSize() after resize = %+v", got)
	}
	if w, hgt := h.Screen().Width, h.Screen().Height; w != 20 || hgt != 5 {
		t.Fatalf("screen is %dx%d after resizing to 20x5", w, hgt)
	}

	h.Dispatch(ui.ResizeEvent{Width: 0, Height: 9})
	h.ExpectText("20x5")
}

func TestStrictModeRendersComponentsTwice(t *testing.T) {
	var renders atomic.Int32
	app := ui.Component0(func(*ui.Ctx) ui.Node {
		renders.Add(1)
		return ui.Text("x")
	})
	utils.Render(t, app(), utils.WithRootOptions(ui.WithStrictMode()))
	if got := renders.Load(); got < 2 {
		t.Fatalf("strict mode rendered the component %d times, want at least 2", got)
	}
}

func TestUnmountRunsEffectCleanupsOnce(t *testing.T) {
	var cleaned atomic.Int32
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseEffect(c, func() ui.Cleanup {
			return func() { cleaned.Add(1) }
		}, ui.OnMount)
		return ui.Text("mounted")
	})
	h := utils.Render(t, app())
	h.Unmount()
	h.Unmount()
	if got := cleaned.Load(); got != 1 {
		t.Fatalf("Unmount ran the effect cleanup %d times, want 1", got)
	}
}

func TestRootExposesItsClockAndTerminalCapabilities(t *testing.T) {
	caps := ui.Capabilities{ColorProfile: ui.ProfileANSI256, Sixel: true, CellWidthPx: 9, CellHeightPx: 18}
	h := utils.Render(t, ui.Text("x"), utils.WithCapabilities(caps))
	if got := h.Root().Capabilities(); got != caps {
		t.Fatalf("Capabilities() = %+v, want %+v", got, caps)
	}
	if h.Root().Clock() != ui.Clock(h.Clock()) {
		t.Fatal("Clock() is not the clock passed to WithClock")
	}
	h.Root().SetTitle("from the root")
	if got := h.Terminal().Title(); got != "from the root" {
		t.Fatalf("terminal title = %q", got)
	}
}

func TestRootAssumesAPlainTerminalWhenItsTerminalReportsNothing(t *testing.T) {
	term := utils.NewTerminal(30, 4)
	root, err := ui.CreateRoot(ui.WithTerminal(rootBareTerminal{term}), ui.WithoutProbe())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Unmount()
	root.FlushSync(func() { root.Render(ui.Text("bare")) })
	if got, want := root.Capabilities(), (ui.Capabilities{ColorProfile: term.ColorProfile()}); got != want {
		t.Errorf("Capabilities() = %+v, want only the terminal's color profile: %+v", got, want)
	}
	if screen := root.Screen(); screen.Width != 80 || screen.Height != 24 {
		t.Errorf("the screen is %dx%d, want 80x24 for a terminal that cannot report its size", screen.Width, screen.Height)
	}
	if got := strings.TrimSpace(root.Screen().PlainText()); got != "bare" {
		t.Errorf("the screen shows %q, want %q", got, "bare")
	}
}

func TestInlineModeLeavesTheAlternateScreenOff(t *testing.T) {
	h := utils.Render(t, ui.Text("inline"), utils.WithRootOptions(ui.WithInlineMode()))
	if h.Terminal().AltScreen() {
		t.Fatal("an inline root left the terminal configured to enter the alternate screen")
	}
}

func TestRunContextReturnsWhenItsContextIsCanceled(t *testing.T) {
	term := utils.NewTerminal(30, 4)
	var renders atomic.Int32
	app := ui.Component0(func(*ui.Ctx) ui.Node {
		renders.Add(1)
		return ui.Text("running")
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- ui.RunContext(ctx, ui.StrictMode(app()), ui.WithTerminal(term), ui.WithoutProbe(), ui.WithTitle("demo"))
	}()
	rootWaitUntil(t, "the first frame", func() bool { return strings.Contains(term.Output(), "running") })
	if !term.RawMode() || term.Title() != "demo" {
		t.Fatalf("while running: raw mode %v, title %q", term.RawMode(), term.Title())
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunContext returned %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunContext did not return after its context was canceled")
	}
	if term.RawMode() {
		t.Fatal("the terminal was left in raw mode")
	}
	if got := renders.Load(); got < 2 {
		t.Fatalf("a StrictMode subtree rendered %d times, want at least 2", got)
	}
}

func TestRunWithACanceledContextNeverTakesTheTerminal(t *testing.T) {
	term := utils.NewTerminal(30, 4)
	root, err := ui.CreateRoot(ui.WithTerminal(term), ui.WithoutProbe())
	if err != nil {
		t.Fatal(err)
	}
	root.Render(ui.Text("never shown"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := root.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run returned %v, want context.Canceled", err)
	}
	if out := term.Output(); out != "" {
		t.Fatalf("Run wrote %q before noticing its context was canceled", out)
	}
}

func TestRunReturnsNilOnceAComponentQuits(t *testing.T) {
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		quit := ui.UseApp(c).Quit
		ui.UseKey(c, func(ev *ui.KeyEvent) {
			if ev.Matches("q") {
				quit()
			}
		})
		return ui.Text("press q")
	})
	term := utils.NewTerminal(20, 2)
	done := make(chan error, 1)
	go func() { done <- ui.Run(app(), ui.WithTerminal(term), ui.WithoutProbe()) }()
	rootWaitUntil(t, "the first frame", func() bool { return strings.Contains(term.Output(), "press q") })
	term.PushInput([]byte("q"))
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v after Quit, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the component quit")
	}
	if term.RawMode() {
		t.Fatal("the terminal was left in raw mode")
	}
}

func TestFlushSyncAppliesUpdatesWhileTheEventLoopRuns(t *testing.T) {
	setters := make(chan func(int), 1)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, setN := ui.UseState(c, 0)
		ui.UseEffect(c, func() ui.Cleanup {
			setters <- setN
			return nil
		}, ui.OnMount)
		return ui.Textf(ui.Style{}, "n=%d", n)
	})
	l := utils.Run(t, app(), utils.WithSize(20, 2))
	l.WaitText("n=0")
	setN := <-setters
	l.Root().FlushSync(func() { setN(7) })
	l.WaitText("n=7")
}

func TestCtrlCStopsTheEventLoopUnlessPrevented(t *testing.T) {
	var prevent atomic.Bool
	prevent.Store(true)
	var presses atomic.Int32
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, setN := ui.UseState(c, 0)
		ui.UseKey(c, func(ev *ui.KeyEvent) {
			if ev.Matches("ctrl+c") {
				if prevent.Load() {
					ev.PreventDefault()
				}
				presses.Add(1)
				setN(n + 1)
			}
		})
		return ui.Textf(ui.Style{}, "interrupts=%d", n)
	})
	l := utils.Run(t, app(), utils.WithSize(20, 2))
	l.WaitText("interrupts=0")
	l.Input("\x03")
	l.WaitText("interrupts=1")

	prevent.Store(false)
	time.Sleep(450 * time.Millisecond) // a second Ctrl+C within 400ms force-quits before any handler runs
	l.Input("\x03")
	if err := l.Wait(5 * time.Second); err != nil {
		t.Fatalf("Run returned %v after Ctrl+C, want nil", err)
	}
	if got := presses.Load(); got != 2 {
		t.Fatalf("the key handler saw %d Ctrl+C presses, want 2", got)
	}
}

func TestUnmountStopsARunningEventLoop(t *testing.T) {
	l := utils.Run(t, ui.Text("running"), utils.WithSize(20, 2))
	l.WaitText("running")
	l.Root().Unmount()
	if err := l.Wait(5 * time.Second); err != nil {
		t.Fatalf("Run returned %v after Unmount, want nil", err)
	}
}

func TestEndOfInputStopsTheEventLoop(t *testing.T) {
	l := utils.Run(t, ui.Text("running"), utils.WithSize(20, 2))
	l.WaitText("running")
	_ = l.Terminal().Close()
	if err := l.Wait(5 * time.Second); err != nil {
		t.Fatalf("Run returned %v after its input ended, want nil", err)
	}
}

func TestHostNodeInvalidateRepaintsWithoutReconcileOrLayout(t *testing.T) {
	var renders atomic.Int32
	var draws atomic.Int32
	var frame atomic.Int32
	var canvasNode *ui.HostNode

	app := ui.Component0(func(*ui.Ctx) ui.Node {
		renders.Add(1)
		return ui.Col(ui.Props{},
			ui.Text("header"),
			ui.Canvas(func(buf *ui.Buffer, r ui.Rect) {
				draws.Add(1)
				s := "tick=" + string('0'+frame.Load())
				buf.DrawText(r.X, r.Y, r.W, s, ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
			}, ui.Props{
				Ref:   func(n *ui.HostNode) { canvasNode = n },
				Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(2)},
			}),
		)
	})

	var observed []ui.FrameStats
	h := utils.Render(t, app(), utils.WithSize(30, 5), utils.WithRootOptions(
		ui.WithFrameStats(func(st ui.FrameStats) {
			observed = append(observed, st)
		}),
	))
	h.ExpectText("tick=0")
	if canvasNode == nil {
		t.Fatal("canvas ref was nil")
	}
	initialRenders := renders.Load()
	if len(observed) == 0 {
		t.Fatal("WithFrameStats callback was not invoked on initial frame")
	}
	if first := observed[len(observed)-1]; first.LayoutVisited == 0 || first.BytesWritten == 0 {
		t.Fatalf("initial FrameStats = %+v, want LayoutVisited > 0 and BytesWritten > 0", first)
	}

	// Nil receiver must be a safe no-op.
	var nilNode *ui.HostNode
	nilNode.Invalidate()

	frame.Store(1)
	canvasNode.Invalidate()
	h.Flush()

	h.ExpectText("tick=1")
	if got := renders.Load(); got != initialRenders {
		t.Fatalf("Invalidate triggered React reconciliation: renders=%d, want %d", got, initialRenders)
	}
	if got := draws.Load(); got != 2 {
		t.Fatalf("canvas draws=%d, want 2", got)
	}
	st := h.Root().LastFrameStats()
	if st != observed[len(observed)-1] {
		t.Fatalf("LastFrameStats() = %+v, callback got %+v", st, observed[len(observed)-1])
	}
	if st.LayoutVisited != 0 {
		t.Fatalf("LayoutVisited = %d, want 0", st.LayoutVisited)
	}
	if st.ReconcileDuration != 0 {
		t.Fatalf("ReconcileDuration = %v, want 0", st.ReconcileDuration)
	}
	if !st.CanvasOnlyPaint {
		t.Fatal("CanvasOnlyPaint = false, want true")
	}
	if st.BytesWritten <= 0 {
		t.Fatalf("BytesWritten = %d, want > 0", st.BytesWritten)
	}
	if st.FlushDuration <= 0 {
		t.Fatalf("FlushDuration = %v, want > 0", st.FlushDuration)
	}
}

// rootWaitUntil polls cond until it holds, failing the test if it has not after five seconds.
// rootBareTerminal is a terminal with nothing beyond what [ui.Terminal] requires, and no size.
type rootBareTerminal struct{ ui.Terminal }

func (rootBareTerminal) Size() (int, int, error) { return 0, 0, errors.New("not a window") }

func rootWaitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

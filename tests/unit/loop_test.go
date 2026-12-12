package matrix_test

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestBurstOfTypedKeysArrivesInOrder(t *testing.T) {
	s := startLoopSession(t)
	s.hold()
	var typed []ui.Event
	for i := range 5000 {
		r := rune('a' + i%26)
		s.live.Input(string(r))
		typed = append(typed, ui.KeyEvent{Key: ui.KeyRune, Rune: r})
	}
	s.resume()
	got := s.finish()
	if i := loopFirstDifference(got, typed); i >= 0 {
		t.Fatalf("%d keys typed in a burst arrived as %d events, first difference at %d", len(typed), len(got), i)
	}
}

func TestEventsQueuedWhileTheLoopIsBusyCoalesce(t *testing.T) {
	t.Parallel()
	move := func(x, y int) ui.MouseEvent { return ui.MouseEvent{X: x, Y: y, Action: ui.MouseMove} }
	drag := func(x, y int, b ui.MouseButton, mod ui.ModMask) ui.MouseEvent {
		return ui.MouseEvent{X: x, Y: y, Button: b, Action: ui.MouseDrag, Mod: mod}
	}
	key := ui.KeyEvent{Key: ui.KeyRune, Rune: 'k'}
	wheel := ui.MouseEvent{X: 1, Y: 1, Action: ui.MouseWheelDown}
	var manyMoves []ui.Event
	for i := range 100 {
		manyMoves = append(manyMoves, move(i%80, i/80))
	}
	for _, tc := range []struct {
		name   string
		queued []ui.Event
		want   []ui.Event
	}{
		{"pointer moves keep only the last position", manyMoves, []ui.Event{move(19, 1)}},
		{"a key between moves keeps them apart",
			[]ui.Event{move(1, 1), key, move(2, 2), move(3, 3)},
			[]ui.Event{move(1, 1), key, move(3, 3)}},
		{"drags merge only with the same button and modifiers",
			[]ui.Event{
				drag(1, 1, ui.MouseLeft, 0), drag(2, 2, ui.MouseLeft, 0),
				drag(3, 3, ui.MouseLeft, ui.ModShift), drag(4, 4, ui.MouseLeft, ui.ModShift),
				drag(5, 5, ui.MouseRight, 0),
			},
			[]ui.Event{drag(2, 2, ui.MouseLeft, 0), drag(4, 4, ui.MouseLeft, ui.ModShift), drag(5, 5, ui.MouseRight, 0)}},
		{"a move and a drag stay apart",
			[]ui.Event{move(1, 1), drag(2, 2, ui.MouseLeft, 0), move(3, 3)},
			[]ui.Event{move(1, 1), drag(2, 2, ui.MouseLeft, 0), move(3, 3)}},
		{"wheel steps are never merged", []ui.Event{wheel, wheel, wheel}, []ui.Event{wheel, wheel, wheel}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := startLoopSession(t)
			s.hold()
			for _, ev := range tc.queued {
				s.live.Root().Dispatch(ev)
			}
			s.resume()
			if got := s.finish(); !slices.Equal(got, tc.want) {
				t.Fatalf("queued %s while the loop was busy\n got %s\nwant %s", describeLoopEvents(tc.queued), describeLoopEvents(got), describeLoopEvents(tc.want))
			}
		})
	}
}

func TestLastPointerPositionOfABurstIsAlwaysDelivered(t *testing.T) {
	s := startLoopSession(t)
	var burst strings.Builder
	var sent []ui.Event
	for i := range 500 {
		x, y := i%80, i/80
		fmt.Fprintf(&burst, "\x1b[<35;%d;%dM", x+1, y+1)
		sent = append(sent, ui.MouseEvent{X: x, Y: y, Action: ui.MouseMove})
	}
	s.live.Input(burst.String())
	got := s.finish()
	if len(got) == 0 || got[len(got)-1] != sent[len(sent)-1] {
		t.Fatalf("after a burst of %d pointer moves the last one delivered was %s, want %s", len(sent), describeLoopEvents(got[max(0, len(got)-1):]), describeLoopEvents(sent[len(sent)-1:]))
	}
	rest := sent
	for _, ev := range got {
		i := slices.Index(rest, ev)
		if i < 0 {
			t.Fatalf("pointer moves arrived out of order or were invented: %s", describeLoopEvents(got))
		}
		rest = rest[i+1:]
	}
}

func TestInputQueuedBeyondTheQueueLimitIsDeliveredOnceTheHandlerReturns(t *testing.T) {
	s := startLoopSession(t)
	s.hold()
	// The event queue holds about 4 MiB of events (defaultEventQueueLimit in loop.go) and a paste
	// weighs its length: five 1 MiB pastes put it over the limit, so the input reader has to wait
	// for the busy handler before it can queue the keys typed next.
	piece := strings.Repeat("p", 1<<20)
	var want []ui.Event
	for range 5 {
		s.live.Root().Dispatch(ui.PasteEvent{Text: piece})
		want = append(want, ui.PasteEvent{Text: piece})
	}
	s.live.Input("abc")
	s.resume()
	for _, r := range "abc" {
		want = append(want, ui.KeyEvent{Key: ui.KeyRune, Rune: r})
	}
	if got := s.finish(); !slices.Equal(got, want) {
		t.Fatalf("got %s, want %s", describeLoopEvents(got), describeLoopEvents(want))
	}
}

func TestInputTypedWhileTheAppIsStuckWithAFullQueueIsDropped(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the 2s the input reader gives an application that takes no input")
	}
	t.Parallel()
	s := startLoopSession(t)
	s.hold()
	piece := strings.Repeat("p", 1<<20)
	var want []ui.Event
	for range 5 {
		s.live.Root().Dispatch(ui.PasteEvent{Text: piece})
		want = append(want, ui.PasteEvent{Text: piece})
	}
	s.live.Input("abc")
	// The reader and the terminal buffer a few hundred chunks between them, so this many focus
	// reports, which no handler of the session sees, are only all accepted once the reader has
	// given up on "abc".
	passed := make(chan struct{})
	go func() {
		defer close(passed)
		for range 1024 {
			s.live.Input("\x1b[I")
		}
	}()
	select {
	case <-passed:
	case <-time.After(10 * time.Second):
		t.Fatal("the input reader was still waiting for the stuck handler after 10s")
	}
	s.resume()
	// Input stays dropped until the application has taken something off the full queue.
	s.live.WaitFor(func() bool { return s.received() == len(want) }, 0)
	s.live.Input("z")
	want = append(want, ui.KeyEvent{Key: ui.KeyRune, Rune: 'z'})
	if got := s.finish(); !slices.Equal(got, want) {
		t.Fatalf("got %s, want %s", describeLoopEvents(got), describeLoopEvents(want))
	}
}

func TestTwoQuickCtrlCPressesHandTheTerminalBackWhenTheAppIsStuck(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the 2s a stuck application is given to quit")
	}
	t.Parallel()
	s := startLoopSession(t)
	s.hold()
	term := s.live.Terminal()
	if !term.RawMode() {
		t.Fatal("the running application has not put the terminal into raw mode")
	}
	s.live.Input("\x03\x03")
	s.live.WaitFor(func() bool { return !term.RawMode() }, 10*time.Second)
	s.resume()
	if err := s.live.Wait(5 * time.Second); err != nil {
		t.Fatalf("Run returned %v once the handler let go, want nil", err)
	}
}

func TestTwoQuickCtrlCPressesQuitEvenWhenTheAppPreventsCtrlC(t *testing.T) {
	var seen atomic.Int32
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseKey(c, func(ev *ui.KeyEvent) {
			if ev.Matches("ctrl+c") {
				ev.PreventDefault()
				seen.Add(1)
			}
		})
		return ui.Text("ignoring ctrl+c")
	})
	l := utils.Run(t, app())
	l.WaitText("ignoring ctrl+c")
	l.Input("\x03\x03")
	if err := l.Wait(5 * time.Second); err != nil {
		t.Fatalf("Run returned %v after a double Ctrl+C, want nil", err)
	}
	if n := seen.Load(); n > 1 {
		t.Fatalf("the app saw %d Ctrl+C presses; the second one must quit before any handler runs", n)
	}
}

func TestPreventedKittyCtrlCKeystrokeDoesNotQuit(t *testing.T) {
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		text, setText := ui.UseStateFunc(c, "")
		ui.UseKey(c, func(ev *ui.KeyEvent) {
			if ev.Matches("ctrl+c") {
				ev.PreventDefault()
				return
			}
			setText(func(s string) string { return s + string(ev.Rune) })
		})
		return ui.Text("typed:" + text)
	})
	l := utils.Run(t, app())
	l.WaitText("typed:")
	l.Input("\x1b[99;5u\x1b[99;5:3u")
	l.Input("k")
	l.WaitText("typed:k")
}

func TestColorSchemeReportSwitchesTheAutoTheme(t *testing.T) {
	l := utils.Run(t, loopThemeName(), utils.WithRootOptions(ui.WithAutoTheme(&ui.TokyoNight, &ui.GitHubLight)))
	l.WaitText("theme=" + ui.TokyoNight.Name)
	l.Input("\x1b[?997;2n")
	l.WaitText("theme=" + ui.GitHubLight.Name)
	l.Input("\x1b[?997;1n")
	l.WaitText("theme=" + ui.TokyoNight.Name)
}

func TestSetThemeLocksOutAutomaticThemeChanges(t *testing.T) {
	l := utils.Run(t, loopThemeName(), utils.WithRootOptions(ui.WithAutoTheme(&ui.TokyoNight, &ui.GitHubLight)))
	l.WaitText("theme=" + ui.TokyoNight.Name)
	l.Root().SetTheme(&ui.Nord)
	l.WaitText("theme=" + ui.Nord.Name)
	l.Input("\x1b[?997;2n")
	l.Input("k")
	l.WaitText("keys=1")
	if screen := l.Screen().Text(); !strings.Contains(screen, "theme="+ui.Nord.Name) {
		t.Fatalf("a light color-scheme report replaced the theme chosen with SetTheme:\n%s", screen)
	}
}

func TestSlowPassiveEffectDoesNotBlockInput(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, setN := ui.UseStateFunc(c, 0)
		ui.UseKey(c, func(*ui.KeyEvent) { setN(func(n int) int { return n + 1 }) })
		ui.UseEffect(c, func() ui.Cleanup {
			if n == 1 {
				close(entered)
				<-release
			}
			return nil
		}, n)
		return ui.Textf(ui.Style{}, "keys=%d", n)
	})
	l := utils.Run(t, app())
	t.Cleanup(func() { close(release) })
	l.WaitText("keys=0")
	l.Input("a")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the effect of the first key never ran")
	}
	l.Input("bc")
	l.WaitText("keys=3")
}

func TestStateUpdatesFromAGoroutineEndOnTheFinalValue(t *testing.T) {
	var renders atomic.Int32
	setters := make(chan func(int), 1)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		renders.Add(1)
		n, setN := ui.UseState(c, 0)
		ui.UseEffect(c, func() ui.Cleanup {
			setters <- setN
			return nil
		}, ui.OnMount)
		return ui.Textf(ui.Style{}, "n=%d", n)
	})
	l := utils.Run(t, app(), utils.WithRootOptions(ui.WithFPS(5)))
	l.WaitText("n=0")
	setN := <-setters
	before := renders.Load()
	go func() {
		for i := 1; i <= 100; i++ {
			setN(i)
		}
	}()
	l.WaitText("n=100")
	if n := renders.Load() - before; n > 20 {
		t.Fatalf("100 state updates rendered %d frames at 5 FPS", n)
	}
}

func TestWithFPSKeepsFramesAFrameIntervalApart(t *testing.T) {
	setters := make(chan func(int), 1)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, setN := ui.UseState(c, 0)
		ui.UseEffect(c, func() ui.Cleanup {
			setters <- setN
			return nil
		}, ui.OnMount)
		return ui.Textf(ui.Style{}, "n=%d", n)
	})
	const fps = 5
	l := utils.Run(t, app(), utils.WithRootOptions(ui.WithFPS(fps)))
	l.WaitText("n=0")
	setN := <-setters
	start := time.Now()
	setN(1)
	l.WaitText("n=1")
	setN(2)
	l.WaitText("n=2")
	if took := time.Since(start); took < time.Second/fps {
		t.Fatalf("two frames in a row were drawn %v apart at %d FPS, want at least %v", took, fps, time.Second/fps)
	}
}

func TestTerminalResizeRelayoutsTheApp(t *testing.T) {
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ws := ui.UseWindowSize(c)
		return ui.Row(ui.Props{}, ui.Spacer(), ui.Textf(ui.Style{}, "%dx%d", ws.W, ws.H))
	})
	l := utils.Run(t, app(), utils.WithSize(30, 4))
	l.WaitText("30x4")
	l.Resize(40, 6)
	l.WaitText("40x6")
	if got := l.Screen().RowText(0); got != strings.Repeat(" ", 36)+"40x6" {
		t.Fatalf("after the resize the first row is %q, want the size right-aligned in 40 columns", got)
	}
	if got := l.Root().WindowSize(); got != (ui.Rect{W: 40, H: 6}) {
		t.Fatalf("WindowSize() = %+v after the terminal was resized to 40x6", got)
	}
}

func TestInlineFrameIsAsTallAsItsContent(t *testing.T) {
	lines := func(n int) ui.Node {
		rows := make([]ui.Node, n)
		for i := range rows {
			rows[i] = ui.Textf(ui.Style{}, "line %d", i)
		}
		return ui.Col(ui.Props{}, rows...)
	}
	for _, tc := range []struct {
		name  string
		lines int
		want  int
	}{
		{"three lines", 3, 3},
		{"no content still takes a row", 0, 1},
		{"taller than the terminal", 12, 8},
	} {
		h := utils.Render(t, lines(tc.lines), utils.WithSize(20, 8), utils.WithRootOptions(ui.WithInlineMode()))
		if got := h.Screen().Height; got != tc.want {
			t.Errorf("%s: the inline frame is %d rows tall, want %d", tc.name, got, tc.want)
		}
	}
}

func TestWallClockRunsTimersWhenNoClockIsGiven(t *testing.T) {
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ticks, setTicks := ui.UseStateFunc(c, 0)
		fired, setFired := ui.UseState(c, false)
		ui.UseInterval(c, 5*time.Millisecond, func() { setTicks(func(n int) int { return n + 1 }) })
		ui.UseTimeout(c, 10*time.Millisecond, func() { setFired(true) })
		return ui.Textf(ui.Style{}, "ticks>=3:%v fired:%v", ticks >= 3, fired)
	})
	l := utils.Run(t, app())
	l.WaitText("ticks>=3:true fired:true")
}

func TestWallClockTimerArgumentsAreForgiving(t *testing.T) {
	l := utils.Run(t, ui.Text("running"))
	l.WaitText("running")
	clk := l.Root().Clock()

	late := make(chan struct{})
	clk.AfterFunc(-time.Hour, func() { close(late) })
	select {
	case <-late:
	case <-time.After(5 * time.Second):
		t.Fatal("a timer with a negative delay did not fire at once")
	}

	clk.AfterFunc(time.Millisecond, nil)()
	clk.Every(0, func() { t.Error("a ticker with no period ticked") })()
	clk.Every(time.Millisecond, nil)()

	var fired atomic.Bool
	stop := clk.AfterFunc(time.Hour, func() { fired.Store(true) })
	stop()
	stop()
	if fired.Load() {
		t.Fatal("stopping a timer fired it")
	}
}

func TestWallClockTimersDoNotFireOnceTheAppHasStopped(t *testing.T) {
	l := utils.Run(t, ui.Text("running"))
	l.WaitText("running")
	var fired atomic.Bool
	l.Root().Clock().AfterFunc(20*time.Millisecond, func() { fired.Store(true) })
	l.Root().Clock().Every(20*time.Millisecond, func() { fired.Store(true) })
	if err := l.Stop(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Stop returned %v", err)
	}
	time.Sleep(80 * time.Millisecond) // four times the delay of timers that must stay silent
	if fired.Load() {
		t.Fatal("a timer of the stopped application fired")
	}
}

func TestPanickingTimerCallbacksDoNotStopTheApp(t *testing.T) {
	var timeoutFired, intervalFired atomic.Bool
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		keys, setKeys := ui.UseStateFunc(c, 0)
		ui.UseKey(c, func(*ui.KeyEvent) { setKeys(func(n int) int { return n + 1 }) })
		ui.UseTimeout(c, time.Millisecond, func() {
			timeoutFired.Store(true)
			panic("timeout callback")
		})
		ui.UseInterval(c, time.Millisecond, func() {
			intervalFired.Store(true)
			panic("interval callback")
		})
		return ui.Textf(ui.Style{}, "keys=%d", keys)
	})
	l := utils.Run(t, app())
	l.WaitFor(func() bool { return timeoutFired.Load() && intervalFired.Load() }, 0)
	l.Input("k")
	l.WaitText("keys=1")
}

func TestGraphicsErrorReplyMakesTheAppUploadTheImageAgain(t *testing.T) {
	image := ui.PixelCanvas(ui.GraphicsKitty, func(pb *ui.PixelBuffer) {
		for i := range pb.Pix {
			pb.Pix[i] = 0xc0
		}
	}, ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(2)}})
	caps := ui.Capabilities{ColorProfile: ui.ProfileTrueColor, MouseSGR: true, KittyGraphics: true, CellWidthPx: 8, CellHeightPx: 16}
	l := utils.Run(t, image, utils.WithCapabilities(caps))
	uploads := regexp.MustCompile(`\x1b_Ga=t,f=32,s=\d+,v=\d+,i=(\d+)`)
	l.WaitFor(func() bool { return uploads.MatchString(l.Terminal().Output()) }, 0)
	id := uploads.FindStringSubmatch(l.Terminal().Output())[1]

	l.Input("\x1b_Gi=" + id + ";ENOENT:no such image\x1b\\")
	l.WaitFor(func() bool { return len(uploads.FindAllString(l.Terminal().Output(), -1)) >= 2 }, 0)
}

func TestHostNodeInvalidateFromGoroutineRepaintsLiveLoop(t *testing.T) {
	var renders atomic.Int32
	var frame atomic.Int32
	refCh := make(chan *ui.HostNode, 1)

	app := ui.Component0(func(*ui.Ctx) ui.Node {
		renders.Add(1)
		return ui.Canvas(func(buf *ui.Buffer, r ui.Rect) {
			s := fmt.Sprintf("live=%d", frame.Load())
			buf.DrawText(r.X, r.Y, r.W, s, ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
		}, ui.Props{
			Ref: func(n *ui.HostNode) {
				if n != nil {
					select {
					case refCh <- n:
					default:
					}
				}
			},
			Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(4)},
		})
	})

	var statsMu sync.Mutex
	var lastCallback ui.FrameStats
	var callbacks atomic.Int32
	l := utils.Run(t, app(), utils.WithSize(20, 4), utils.WithRootOptions(
		ui.WithFrameStats(func(st ui.FrameStats) {
			statsMu.Lock()
			lastCallback = st
			statsMu.Unlock()
			callbacks.Add(1)
		}),
	))
	l.WaitText("live=0")
	node := <-refCh
	initialRenders := renders.Load()
	beforeCallbacks := callbacks.Load()

	go func() {
		frame.Store(42)
		node.Invalidate()
	}()

	l.WaitText("live=42")
	l.WaitFor(func() bool { return callbacks.Load() > beforeCallbacks }, 0)

	if got := renders.Load(); got != initialRenders {
		t.Fatalf("Invalidate from goroutine caused React renders: got %d, want %d", got, initialRenders)
	}
	statsMu.Lock()
	cbStats := lastCallback
	statsMu.Unlock()
	if !cbStats.CanvasOnlyPaint {
		t.Fatalf("live Invalidate CanvasOnlyPaint=false, stats=%+v", cbStats)
	}
	if cbStats.LayoutVisited != 0 {
		t.Fatalf("live Invalidate LayoutVisited=%d, want 0", cbStats.LayoutVisited)
	}
	if cbStats.BytesWritten <= 0 {
		t.Fatalf("live Invalidate BytesWritten=%d, want > 0", cbStats.BytesWritten)
	}
	if snap := l.Root().LastFrameStats(); snap.BytesWritten <= 0 || !snap.CanvasOnlyPaint {
		t.Fatalf("LastFrameStats() = %+v, want CanvasOnlyPaint=true and BytesWritten>0", snap)
	}
}

func TestFramePacingThrottlesOverloadedTerminalAndReportsTerminalRTT(t *testing.T) {
	var frame atomic.Int32
	var canvasNode atomic.Pointer[ui.HostNode]
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseFrame(c, true, func(dt time.Duration) {
			if dt <= 0 {
				return
			}
			frame.Add(1)
			if n := canvasNode.Load(); n != nil {
				n.Invalidate()
			}
		})
		return ui.Canvas(func(buf *ui.Buffer, r ui.Rect) {
			buf.DrawText(r.X, r.Y, r.W, fmt.Sprintf("f=%d", frame.Load()), ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
		}, ui.Props{
			CanvasVersion: 1,
			Ref:           func(n *ui.HostNode) { canvasNode.Store(n) },
			Style:         ui.Style{Width: ui.Cells(20), Height: ui.Cells(2)},
		})
	})

	term := utils.NewTerminal(40, 10)
	var probes atomic.Int32
	var heldWrites atomic.Int32
	var holding atomic.Bool
	releaseCh := make(chan struct{})
	secondSeen := make(chan struct{}, 1)

	term.Respond(func(written []byte) []byte {
		if !strings.Contains(string(written), "\x1b[5n") {
			return nil
		}
		n := probes.Add(1)
		if n == 1 {
			return []byte("\x1b[0n")
		}
		if n == 2 {
			holding.Store(true)
			select {
			case secondSeen <- struct{}{}:
			default:
			}
			go func() {
				<-releaseCh
				holding.Store(false)
				term.PushInput([]byte("\x1b[0n"))
			}()
			return nil
		}
		if holding.Load() {
			heldWrites.Add(1)
		}
		return []byte("\x1b[0n")
	})

	var totalSkipped atomic.Int64
	var maxRTT atomic.Int64
	l := utils.Run(t, app(),
		utils.WithTerminal(term),
		utils.WithRootOptions(
			ui.WithFPS(60),
			ui.WithFramePacing(1),
			ui.WithFrameStats(func(st ui.FrameStats) {
				totalSkipped.Add(int64(st.SkippedFrames))
				for {
					prev := maxRTT.Load()
					if int64(st.TerminalRTT) <= prev || maxRTT.CompareAndSwap(prev, int64(st.TerminalRTT)) {
						break
					}
				}
			}),
		),
	)

	select {
	case <-secondSeen:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for second DSR frame probe")
	}

	// Hold the terminal's CSI 0 n ack for 75ms (~4-5 ticks at 60 FPS).
	time.Sleep(75 * time.Millisecond)
	if got := heldWrites.Load(); got != 0 {
		t.Fatalf("wrote %d extra frames while terminal ack was held (maxInFlight=1)", got)
	}
	close(releaseCh)

	l.WaitFor(func() bool { return probes.Load() >= 4 && maxRTT.Load() >= int64(45*time.Millisecond) }, 3*time.Second)

	if got := totalSkipped.Load(); got <= 0 {
		t.Fatalf("expected SkippedFrames > 0 while terminal ack was held, got %d", got)
	}
	if got := time.Duration(maxRTT.Load()); got < 45*time.Millisecond {
		t.Fatalf("expected TerminalRTT >= 45ms, got %v", got)
	}
}

func TestFramePacingSelfDisablesWhenTerminalIgnoresDSR(t *testing.T) {
	var frame atomic.Int32
	var canvasNode atomic.Pointer[ui.HostNode]
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseFrame(c, true, func(dt time.Duration) {
			if dt <= 0 {
				return
			}
			frame.Add(1)
			if n := canvasNode.Load(); n != nil {
				n.Invalidate()
			}
		})
		return ui.Canvas(func(buf *ui.Buffer, r ui.Rect) {
			buf.DrawText(r.X, r.Y, r.W, fmt.Sprintf("f=%d", frame.Load()), ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
		}, ui.Props{
			CanvasVersion: 1,
			Ref:           func(n *ui.HostNode) { canvasNode.Store(n) },
			Style:         ui.Style{Width: ui.Cells(20), Height: ui.Cells(2)},
		})
	})

	term := utils.NewTerminal(40, 10)
	var dsrCount atomic.Int32
	term.Respond(func(written []byte) []byte {
		if strings.Contains(string(written), "\x1b[5n") {
			dsrCount.Add(1)
		}
		return nil
	})

	l := utils.Run(t, app(),
		utils.WithTerminal(term),
		utils.WithRootOptions(ui.WithFPS(60), ui.WithFramePacing(1)),
	)
	l.WaitFor(func() bool { return frame.Load() >= 8 }, 3*time.Second)
	if got := dsrCount.Load(); got > 3 {
		t.Fatalf("expected DSR discovery probes to stop after 3 unanswered frames, got %d", got)
	}
}

func TestFramePacingDoubleBufferedAllowsTwoInFlight(t *testing.T) {
	var frame atomic.Int32
	var canvasNode atomic.Pointer[ui.HostNode]
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseFrame(c, true, func(dt time.Duration) {
			if dt <= 0 {
				return
			}
			frame.Add(1)
			if n := canvasNode.Load(); n != nil {
				n.Invalidate()
			}
		})
		return ui.Canvas(func(buf *ui.Buffer, r ui.Rect) {
			buf.DrawText(r.X, r.Y, r.W, fmt.Sprintf("f=%d", frame.Load()), ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
		}, ui.Props{
			CanvasVersion: 1,
			Ref:           func(n *ui.HostNode) { canvasNode.Store(n) },
			Style:         ui.Style{Width: ui.Cells(20), Height: ui.Cells(2)},
		})
	})

	term := utils.NewTerminal(40, 10)
	var probes atomic.Int32
	var heldWrites atomic.Int32
	var holding atomic.Bool
	thirdSeen := make(chan struct{}, 1)
	releaseCh := make(chan struct{})

	term.Respond(func(written []byte) []byte {
		if !strings.Contains(string(written), "\x1b[5n") {
			return nil
		}
		n := probes.Add(1)
		switch n {
		case 1:
			return []byte("\x1b[0n")
		case 2:
			go func() {
				<-releaseCh
				term.PushInput([]byte("\x1b[0n"))
			}()
			return nil
		case 3:
			holding.Store(true)
			select {
			case thirdSeen <- struct{}{}:
			default:
			}
			go func() {
				<-releaseCh
				holding.Store(false)
				term.PushInput([]byte("\x1b[0n"))
			}()
			return nil
		default:
			if holding.Load() {
				heldWrites.Add(1)
			}
			return []byte("\x1b[0n")
		}
	})

	l := utils.Run(t, app(),
		utils.WithTerminal(term),
		utils.WithRootOptions(ui.WithFPS(60), ui.WithFramePacing(2)),
	)

	select {
	case <-thirdSeen:
	case <-time.After(3 * time.Second):
		t.Fatal("double-buffered pacing did not allow 2 concurrent unacked frames in flight")
	}

	time.Sleep(60 * time.Millisecond)
	if got := heldWrites.Load(); got != 0 {
		t.Fatalf("wrote %d frames past maxInFlight=2 limit", got)
	}
	close(releaseCh)
	l.WaitFor(func() bool { return probes.Load() >= 5 }, 3*time.Second)
}

func TestAdaptiveBlitAutoScalesDownUnderLoadAndRecovers(t *testing.T) {
	var frame atomic.Int32
	var canvasNode atomic.Pointer[ui.HostNode]
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseFrame(c, true, func(dt time.Duration) {
			if dt <= 0 {
				return
			}
			frame.Add(1)
			if n := canvasNode.Load(); n != nil {
				n.Invalidate()
			}
		})
		return ui.PixelCanvas(ui.GraphicsHalfBlock, func(pb *ui.PixelBuffer) {
			v := uint8(frame.Load() * 7)
			pb.Clear(ui.RGB(v, 40, 80))
		}, ui.Props{
			CanvasVersion: 1,
			Ref:           func(n *ui.HostNode) { canvasNode.Store(n) },
			Style:         ui.Style{Width: ui.Cells(10), Height: ui.Cells(2)},
		})
	})

	term := utils.NewTerminal(20, 4)
	var slow atomic.Bool
	slow.Store(true)
	term.Respond(func(written []byte) []byte {
		if !strings.Contains(string(written), "\x1b[5n") {
			return nil
		}
		if slow.Load() {
			go func() {
				time.Sleep(30 * time.Millisecond)
				term.PushInput([]byte("\x1b[0n"))
			}()
			return nil
		}
		return []byte("\x1b[0n")
	})

	var sawCompact atomic.Bool
	var sawRecovery atomic.Bool
	l := utils.Run(t, app(),
		utils.WithTerminal(term),
		utils.WithRootOptions(
			ui.WithFPS(60),
			ui.WithFramePacing(1),
			ui.WithBlitQuality(ui.BlitAuto),
			ui.WithFrameStats(func(st ui.FrameStats) {
				if st.EffectiveBlitQuality == ui.BlitCompact {
					sawCompact.Store(true)
					slow.Store(false)
				} else if sawCompact.Load() && st.EffectiveBlitQuality == ui.BlitBalanced {
					sawRecovery.Store(true)
				}
			}),
		),
	)

	l.WaitFor(func() bool { return sawCompact.Load() }, 3*time.Second)
	l.WaitFor(func() bool { return sawRecovery.Load() }, 4*time.Second)
}

func loopThemeName() *ui.Element {
	return ui.Component0(func(c *ui.Ctx) ui.Node {
		keys, setKeys := ui.UseStateFunc(c, 0)
		ui.UseKey(c, func(*ui.KeyEvent) { setKeys(func(n int) int { return n + 1 }) })
		return ui.Textf(ui.Style{}, "theme=%s keys=%d", ui.UseTheme(c).Name, keys)
	})()
}

// loopSession is a running app that records the keys, pointer events, and pastes it receives.
// Typing '!' makes its key handler block until resume is called, holding up the event loop;
// typing '.' marks the end of the input.
type loopSession struct {
	t       *testing.T
	live    *utils.Live
	mu      sync.Mutex
	events  []ui.Event
	entered chan struct{}
	release chan struct{}
	done    chan struct{}
}

func startLoopSession(t *testing.T) *loopSession {
	t.Helper()
	s := &loopSession{t: t, entered: make(chan struct{}, 1), release: make(chan struct{}), done: make(chan struct{}, 1)}
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseKey(c, func(ev *ui.KeyEvent) {
			switch ev.Rune {
			case '!':
				s.entered <- struct{}{}
				<-s.release
			case '.':
				s.done <- struct{}{}
			default:
				s.record(ui.KeyEvent{Key: ev.Key, Rune: ev.Rune, Mod: ev.Mod})
			}
		})
		onMouse := func(ev *ui.MouseEvent) {
			s.record(ui.MouseEvent{X: ev.X, Y: ev.Y, Button: ev.Button, Action: ev.Action, Mod: ev.Mod})
		}
		return ui.Box(ui.Props{
			Style:       ui.Style{Width: ui.Pct(100), Height: ui.Pct(100)},
			OnMouseDown: onMouse,
			OnMouseUp:   onMouse,
			OnMouseMove: onMouse,
			OnWheel:     onMouse,
			OnPaste:     func(ev *ui.PasteEvent) { s.record(ui.PasteEvent{Text: ev.Text}) },
		})
	})
	s.live = utils.Run(t, app())
	t.Cleanup(s.resume)
	return s
}

func (s *loopSession) record(ev ui.Event) {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
}

// received returns how many events the app has been handed so far.
func (s *loopSession) received() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.events)
}

// hold types '!' and waits until the app's key handler is blocked on it.
func (s *loopSession) hold() {
	s.t.Helper()
	s.live.Input("!")
	select {
	case <-s.entered:
	case <-time.After(5 * time.Second):
		s.t.Fatal("the event loop never handled the key that holds it up")
	}
}

func (s *loopSession) resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.release:
	default:
		close(s.release)
	}
}

// finish types '.' and returns everything recorded once the app has received it.
func (s *loopSession) finish() []ui.Event {
	s.t.Helper()
	s.live.Input(".")
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		s.t.Fatal("the key typed after the input was never delivered")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events
}

func loopFirstDifference(got, want []ui.Event) int {
	for i := range max(len(got), len(want)) {
		if i >= len(got) || i >= len(want) || got[i] != want[i] {
			return i
		}
	}
	return -1
}

func describeLoopEvents(evs []ui.Event) string {
	parts := make([]string, len(evs))
	for i, ev := range evs {
		switch e := ev.(type) {
		case ui.KeyEvent:
			parts[i] = fmt.Sprintf("key %q", e.String())
		case ui.MouseEvent:
			parts[i] = fmt.Sprintf("mouse{X:%d Y:%d Button:%d Action:%d Mod:%d}", e.X, e.Y, e.Button, e.Action, e.Mod)
		case ui.PasteEvent:
			parts[i] = fmt.Sprintf("paste of %d bytes", len(e.Text))
		}
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

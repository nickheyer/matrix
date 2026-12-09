package matrix_test

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/anim"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
	"github.com/nickheyer/matrix/vdom"
)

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
	dtFactory := func(e *matrix.Engine) vdom.Node { return matrix.Text("dt") }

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

var memoRenders int

func memoChild(c *matrix.Ctx, label string) matrix.Node {
	memoRenders++
	return matrix.Text("memo=" + label)
}

func zeroPropBadge(c *matrix.Ctx) matrix.Node {
	return matrix.Text("fc0-badge")
}

func statefulCounter(c *matrix.Ctx) matrix.Node {
	n, setN := matrix.UseState(c, 0)
	return matrix.TextProps(fmt.Sprintf("act=%d", n), matrix.HostProps{
		TestID: "act-bump",
		Handlers: matrix.EventHandlers{
			OnClick: func(_ *matrix.SyntheticMouseEvent) { setN(n + 1) },
		},
	})
}

var ctxKey = matrix.NewContext("greeting", "default-hi")

func ctxReader(c *matrix.Ctx) matrix.Node {
	return matrix.Text("ctx=" + matrix.UseContext(c, ctxKey))
}

func mayPanicChild(c *matrix.Ctx, boom bool) matrix.Node {
	if boom {
		panic("kapow")
	}
	return matrix.Text("safe-child")
}

func TestMatrixVDOMConstructorsAndBoundaries(t *testing.T) {
	memoRenders = 0
	var setBoom func(bool)
	var setActMode func(matrix.ActivityMode)
	var setLabel func(string)

	app := func(c *matrix.Ctx) matrix.Node {
		boom, sb := matrix.UseState(c, false)
		mode, sm := matrix.UseState(c, matrix.ActivityVisible)
		lbl, sl := matrix.UseState(c, "A")
		setBoom = sb
		setActMode = sm
		setLabel = sl

		return matrix.StrictMode(
			matrix.Provider(ctxKey, "hello-ctx",
				matrix.Col(
					matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
					matrix.Row(
						matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Cells(1)}},
						matrix.Text("L"),
						matrix.Spacer(),
						matrix.Text("R"),
					),
					matrix.Grid(
						matrix.HostProps{Style: style.Style{
							Width:               style.Pct(100),
							Height:              style.Cells(2),
							GridTemplateColumns: []matrix.GridTrack{style.Fr(1), style.Fr(1)},
							GridTemplateRows:    []matrix.GridTrack{style.TrackCells(1)},
						}},
						matrix.Text("G1"),
						matrix.Text("G2"),
					),
					matrix.Fragment(
						matrix.FC0(zeroPropBadge),
						matrix.FC0(ctxReader),
					),
					matrix.Memo(memoChild, lbl, func(a, b string) bool { return a == b }),
					matrix.PixelCanvas(matrix.GraphicsHalfBlock, func(pb *matrix.PixelBuffer) {
						pb.SetPixel(0, 0, style.RGB(255, 0, 0))
					}, matrix.HostProps{TestID: "px", Style: style.Style{Width: style.Cells(4), Height: style.Cells(2)}}),
					matrix.PixelCanvas(matrix.GraphicsHalfBlock, nil, matrix.HostProps{Style: style.Style{Width: style.Cells(0), Height: style.Cells(0)}}),
					matrix.Activity(mode, matrix.FC0(statefulCounter)),
					matrix.Offscreen(matrix.ActivityHidden, matrix.Text("hidden-offscreen")),
					matrix.ErrorBoundary(matrix.ErrorBoundaryProps{
						Fallback: func(err error, _ string, reset func()) matrix.Node {
							return matrix.TextProps("err:"+err.Error(), matrix.HostProps{
								TestID:   "eb-reset",
								Handlers: matrix.EventHandlers{OnClick: func(_ *matrix.SyntheticMouseEvent) { reset() }},
							})
						},
					}, matrix.FC(mayPanicChild, boom)),
				),
			),
		)
	}

	h, err := testutil.New(app, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	for _, want := range []string{"fc0-badge", "ctx=hello-ctx", "memo=A", "G1", "G2", "safe-child", "act=0"} {
		if !h.Contains(want) {
			t.Fatalf("missing %q in screen:\n%s", want, h.ScreenText())
		}
	}
	if h.Contains("hidden-offscreen") {
		t.Fatalf("hidden Offscreen text should not be visible:\n%s", h.ScreenText())
	}

	// Verify Memo bails out when prop unchanged, re-renders when changed.
	beforeMemo := memoRenders
	h.ClickTestID("act-bump")
	if !h.Contains("act=1") {
		t.Fatalf("expected act=1 after click:\n%s", h.ScreenText())
	}
	if memoRenders != beforeMemo {
		t.Fatalf("expected Memo to bail out on unchanged prop: before=%d after=%d", beforeMemo, memoRenders)
	}
	setLabel("B")
	h.Flush()
	if !h.Contains("memo=B") || memoRenders <= beforeMemo {
		t.Fatalf("expected Memo update to B, renders=%d screen:\n%s", memoRenders, h.ScreenText())
	}

	// Hide Activity then re-show: state act=1 must survive!
	setActMode(matrix.ActivityHidden)
	h.Flush()
	if h.Contains("act=1") {
		t.Fatalf("expected ActivityHidden to hide act=1:\n%s", h.ScreenText())
	}
	setActMode(matrix.ActivityVisible)
	h.Flush()
	if !h.Contains("act=1") {
		t.Fatalf("expected ActivityVisible to restore act=1:\n%s", h.ScreenText())
	}

	// ErrorBoundary catches panic and recovers.
	setBoom(true)
	h.Flush()
	if !h.Contains("err:kapow") {
		t.Fatalf("expected ErrorBoundary fallback, got:\n%s", h.ScreenText())
	}
	setBoom(false)
	h.Flush()
	h.ClickTestID("eb-reset")
	if !h.Contains("safe-child") {
		t.Fatalf("expected ErrorBoundary recovery, got:\n%s", h.ScreenText())
	}
}

type extStore struct {
	mu   sync.Mutex
	val  string
	subs map[int]func()
	seq  int
}

func (s *extStore) Subscribe(fn func()) matrix.Cleanup {
	s.mu.Lock()
	s.seq++
	id := s.seq
	if s.subs == nil {
		s.subs = make(map[int]func())
	}
	s.subs[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

func (s *extStore) Set(v string) {
	s.mu.Lock()
	s.val = v
	fns := make([]func(), 0, len(s.subs))
	for _, fn := range s.subs {
		fns = append(fns, fn)
	}
	s.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func (s *extStore) Get() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.val
}

func resourceChild(c *matrix.Ctx, res *matrix.Resource[string]) matrix.Node {
	val, err := matrix.UseResource(c, res)
	if err != nil {
		return matrix.Text("res-err=" + err.Error())
	}
	return matrix.Text("res=" + val)
}

func TestMatrixAllHooks(t *testing.T) {
	store := &extStore{val: "s0"}
	streamCh := make(chan string, 4)
	resGate := make(chan struct{})
	res := matrix.NewResource(context.Background(), func(_ context.Context) (string, error) {
		<-resGate
		return "res-ok", nil
	})

	var triggerTransition func()
	var setRawInput func(string)
	var layoutEffectRan bool
	var scopedTriggered bool
	var measureRect matrix.Rect
	var appTitle string

	reducer := func(state int, action string) int {
		if action == "inc" {
			return state + 1
		}
		return state
	}

	app := func(c *matrix.Ctx) matrix.Node {
		stateVal, setStateVal := matrix.UseState(c, "v0")
		funcCount, updateFuncCount := matrix.UseStateFunc(c, 1)
		redVal, dispatch := matrix.UseReducer(c, reducer, 10)
		ref := matrix.UseRef(c, "ref-init")
		memoVal := matrix.UseMemo(c, func() string { return "m:" + stateVal }, stateVal)
		cb := matrix.UseCallback(c, func() { dispatch("inc") }, dispatch)
		uid := matrix.UseId(c)
		theme := matrix.UseTheme(c)
		pending, startTransition := matrix.UseTransition(c)
		deferred := matrix.UseDeferredValue(c, stateVal)
		rawIn, setRaw := matrix.UseState(c, "x")
		setRawInput = setRaw
		deb := matrix.UseDebounce(c, rawIn, 50*time.Millisecond)
		th := matrix.UseThrottle(c, rawIn, 50*time.Millisecond)

		ticks, setTicks := matrix.UseStateFunc(c, 0)
		matrix.UseInterval(c, 50*time.Millisecond, func() {
			setTicks(func(p int) int { return p + 1 })
		})
		sp := matrix.UseSpring(c, float64(ticks), anim.SpringSnappy)
		win := matrix.UseWindowSize(c)
		isWide := matrix.UseMediaQuery(c, matrix.MediaQuery{MinWidth: 50, Orientation: matrix.OrientationLandscape})
		focus := matrix.UseFocus(c, matrix.FocusOpts{ID: "hook-focus", AutoFocus: true})
		clip := matrix.UseClipboard(c)
		onMeasure, mRect := matrix.UseMeasure(c)
		measureRect = mRect

		asyncSt := matrix.UseAsync(c, func(_ context.Context) (string, error) {
			return "async-done", nil
		}, matrix.OnMount)
		streamVal, streamOK := matrix.UseStream(c, streamCh)
		extVal := matrix.UseSyncExternalStore(c, store.Subscribe, store.Get)
		extEqVal := matrix.UseSyncExternalStoreWithEqual(c, store.Subscribe, store.Get, func(a, b string) bool { return a == b })
		appH := matrix.UseApp(c)

		matrix.UseEffect(c, func() matrix.Cleanup {
			ref.Current = "ref-mounted"
			appH.SetTitle("HooksTitle")
			appTitle = "HooksTitle"
			return func() {}
		}, matrix.OnMount)

		matrix.UseLayoutEffect(c, func() matrix.Cleanup {
			layoutEffectRan = true
			return nil
		}, matrix.OnMount)

		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Matches("ctrl+u") {
				setStateVal("v1")
				updateFuncCount(func(n int) int { return n + 1 })
				cb()
				clip.Copy("clip-hello")
			}
		})
		matrix.UseScopedKey(c, "hook-focus", false, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Matches("ctrl+y") {
				scopedTriggered = true
			}
		})

		triggerTransition = func() {
			startTransition(func() {
				setStateVal("v2")
			})
		}

		return matrix.Col(
			matrix.HostProps{
				TestID:   "measure-box",
				OnLayout: onMeasure,
				Style:    style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			},
			matrix.TextProps("focus-target", matrix.HostProps{FocusID: focus.ID, Focusable: true}),
			matrix.Text(fmt.Sprintf("id=%s th=%s red=%d fn=%d pending=%v", uid, theme.Name, redVal, funcCount, pending)),
			matrix.Text(fmt.Sprintf("memo=%s def=%s deb=%s thr=%s sp=%.0f", memoVal, deferred, deb, th, sp)),
			matrix.Text(fmt.Sprintf("win=%dx%d wide=%v async=%s/%v stream=%s/%v", win.W, win.H, isWide, asyncSt.Data, asyncSt.Loading, streamVal, streamOK)),
			matrix.Text(fmt.Sprintf("ext=%s/%s ticks=%d clip=%s", extVal, extEqVal, ticks, clip.Text)),
			matrix.Suspense(matrix.Text("res=pending"), matrix.FC(resourceChild, res)),
		)
	}

	h, err := testutil.New(app, 80, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !layoutEffectRan || appTitle != "HooksTitle" {
		t.Fatalf("expected UseLayoutEffect and UseEffect to run")
	}
	if measureRect.W != 80 || measureRect.H != 20 {
		t.Fatalf("expected UseMeasure rect 80x20, got %+v", measureRect)
	}
	if !h.Contains("win=80x20 wide=true") || !h.Contains("res=pending") {
		t.Fatalf("missing initial hook outputs:\n%s", h.ScreenText())
	}

	// Send key events for UseKey and UseScopedKey.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'u', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'y', Mod: term.ModCtrl})
	if !scopedTriggered || !h.Contains("red=11 fn=2") || !h.Contains("memo=m:v1 def=v1") || h.Clipboard() != "clip-hello" {
		t.Fatalf("expected UseKey/UseScopedKey/UseReducer/UseCallback/UseClipboard updates, scoped=%v clip=%q:\n%s",
			scopedTriggered, h.Clipboard(), h.ScreenText())
	}

	// Trigger transition, debounce/throttle, interval, stream, external store, and Suspense resource.
	triggerTransition()
	setRawInput("xy")
	store.Set("s1")
	streamCh <- "msg1"
	close(resGate)
	h.AdvanceClock(100 * time.Millisecond)

	ok := h.WaitFor(time.Second, func() bool {
		return h.Contains("async=async-done/false") &&
			h.Contains("stream=msg1/true") &&
			h.Contains("ext=s1/s1") &&
			h.Contains("res=res-ok") &&
			h.Contains("deb=xy thr=xy")
	})
	if !ok {
		t.Fatalf("timed out waiting for async/stream/resource/store hooks:\n%s", h.ScreenText())
	}
}

// State of an interface type may hold nil: it is the zero value of the type, not a missing one.
func TestStateHooksAcceptNilInterfaceValues(t *testing.T) {
	var set func(error)
	var dispatch func(error)
	h, err := testutil.New(func(c *matrix.Ctx) matrix.Node {
		st, s := matrix.UseState[error](c, nil)
		red, d := matrix.UseReducer(c, func(_ error, next error) error { return next }, error(nil))
		set, dispatch = s, d
		txt := "state=nil"
		if st != nil {
			txt = "state=" + st.Error()
		}
		if red != nil {
			txt += " reduced=" + red.Error()
		}
		return matrix.Text(txt, style.Style{})
	}, 40, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()
	if !h.Contains("state=nil") {
		t.Fatalf("mount with nil interface state:\n%s", h.ScreenText())
	}
	set(fmt.Errorf("boom"))
	dispatch(fmt.Errorf("red"))
	h.Flush()
	if !h.Contains("state=boom reduced=red") {
		t.Fatalf("non-nil state:\n%s", h.ScreenText())
	}
	set(nil)
	dispatch(nil)
	h.Flush()
	if !h.Contains("state=nil") || h.Contains("reduced") {
		t.Fatalf("back to nil state:\n%s", h.ScreenText())
	}
}

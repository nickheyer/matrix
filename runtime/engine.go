package runtime

import (
	"context"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix/fiber"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/vdom"
)

// DevToolsFactory injects the live DevTools overlay without creating circular package imports.
type DevToolsFactory func(engine *Engine) vdom.Node

// DevToolsServerFactory starts an optional remote DevTools server (e.g. Unix domain socket)
// without creating circular package imports between runtime and devtools.
type DevToolsServerFactory func(engine *Engine, addr string) (io.Closer, error)

// Options configures the Matrix application runtime.
type Options struct {
	Terminal        term.Terminal
	Clock           fiber.Clock // Optional deterministic clock (defaults to supervised real OS clock)
	TargetFPS       int
	TimeSlice       time.Duration
	Theme                   *style.Theme
	AutoTheme               bool          // Automatically pick DarkTheme or LightTheme from OSC 11 / Mode 2031
	DarkTheme               *style.Theme  // Theme used by AutoTheme on dark terminals (defaults to Theme or TokyoNight)
	LightTheme              *style.Theme  // Theme used by AutoTheme on light terminals (defaults to GitHubLight)
	Title                   string
	SyncOutput              bool
	Inline                  bool          // Render without entering the alternate screen buffer
	DisableProbe            bool          // Skip active startup capability probing (use env heuristics only)
	ProbeTimeout            time.Duration // Maximum wait for active capability probing (default 120ms)
	SpatialNavigation       bool          // Enable built-in Alt+Arrow geometric spatial focus navigation
	StrictMode              bool          // Enable React StrictMode dev checks (double-render & effect remount)
	EnableDevTools          bool
	DevToolsFactory         DevToolsFactory
	DevToolsSock            string // Optional Unix socket path for remote DevTools attach (defaults to $MATRIX_DEVTOOLS_SOCK)
	DevToolsServerFactory   DevToolsServerFactory
	DisableOverflowTooltips bool // Disable automatic hover popover revealing truncated text
	Headless                bool
}

// DefaultOptions returns production-ready defaults (60fps VSync, 4ms concurrent slice, TokyoNight).
func DefaultOptions() Options {
	return Options{
		TargetFPS:      60,
		TimeSlice:      4 * time.Millisecond,
		Theme:          &style.TokyoNight,
		DarkTheme:      &style.TokyoNight,
		LightTheme:     &style.GitHubLight,
		SyncOutput:     true,
		ProbeTimeout:   term.DefaultProbeTimeout,
		EnableDevTools: true,
		DevToolsSock:   os.Getenv("MATRIX_DEVTOOLS_SOCK"),
	}
}

type keySub struct {
	id      uint64
	scopeID string
	global  bool
	fn      func(*layout.SyntheticKeyEvent)
}

type animSub struct {
	id uint64
	fn func(dt time.Duration) bool
}

type sizeSub struct {
	id uint64
	fn func(term.Rect)
}

// Engine is the lag-proof, multi-goroutine TUI runtime orchestrating:
// - Dedicated non-blocking terminal input reader
// - React Fiber concurrent reconciler
// - Retained Flexbox layout & hit-testing
// - Double-buffered zero-alloc ANSI cell diff renderer
// - Off-UI worker pool & post-paint passive effect runner
// - Adaptive VSync pacer with 0% idle CPU
type Engine struct {
	opts       Options
	term       term.Terminal
	clock      fiber.Clock
	renderer   *term.DiffRenderer
	reconciler *fiber.Reconciler
	focus      *FocusManager
	metrics    *Metrics

	rootFn func(c *fiber.Ctx) vdom.Node

	mu                sync.Mutex
	width, height     int
	theme             *style.Theme
	manualTheme       bool
	caps              term.Capabilities
	probeState        *term.ProbeState // Render-goroutine owned
	devToolsOpen      bool
	paintFlashing     bool
	commitProfiling   bool
	remoteDevTools    io.Closer
	flashPrevCells    []term.Cell
	flashPrevW        int
	flashPrevH        int
	highlightRect     *term.Rect
	hoveredNode       *layout.Node
	capturedNode      *layout.Node
	overflowTarget    *layout.Node // Render-goroutine owned
	overflowPendingID uint64       // Guarded by mu
	overflowReadyID   uint64       // Guarded by mu
	overflowStop      fiber.Cleanup
	forceFull         bool
	lastClipboard string
	hasClipboard  bool

	subSeq    atomic.Uint64
	keySubs   []keySub
	animSubs  []animSub
	sizeSubs  []sizeSub

	eventCh       chan term.Event
	wakeCh        chan struct{}
	effectCh      chan struct{}
	flushCh       chan []byte
	freeBufCh     chan []byte
	flushDoneCh   chan struct{}
	flushInFlight atomic.Int32
	flushWG       sync.WaitGroup
	termWriteMu   sync.Mutex
	quitOnce      sync.Once
	quitCh        chan struct{}
	workerWG      sync.WaitGroup
	baseCtx       context.Context
	cancel        context.CancelFunc
}

// NewEngine creates an Engine ready to Run (real TTY) or step deterministically (headless testing).
func NewEngine(rootFn func(c *fiber.Ctx) vdom.Node, opts Options) (*Engine, error) {
	if opts.TargetFPS <= 0 {
		opts.TargetFPS = 60
	}
	if opts.TimeSlice <= 0 {
		opts.TimeSlice = 4 * time.Millisecond
	}
	if opts.Theme == nil {
		opts.Theme = &style.TokyoNight
	}
	if opts.DarkTheme == nil {
		opts.DarkTheme = opts.Theme
	}
	if opts.LightTheme == nil {
		opts.LightTheme = &style.GitHubLight
	}
	if opts.ProbeTimeout <= 0 {
		opts.ProbeTimeout = term.DefaultProbeTimeout
	}

	t := opts.Terminal
	if t == nil {
		var err error
		t, err = term.OpenDefault()
		if err != nil {
			return nil, err
		}
	}
	if opts.Inline {
		if altSetter, ok := t.(interface{ SetAltScreen(bool) }); ok {
			altSetter.SetAltScreen(false)
		}
	}

	var initialCaps term.Capabilities
	if capProvider, ok := t.(interface{ Capabilities() term.Capabilities }); ok {
		initialCaps = capProvider.Capabilities()
	} else {
		initialCaps = term.Capabilities{ColorProfile: t.ColorProfile()}
	}

	w, h, err := t.Size()
	if err != nil || w <= 0 || h <= 0 {
		w, h = 80, 24
	}
	// Re-read capabilities after Size() so Unix TIOCGWINSZ cell pixel sizes are reflected.
	if capProvider, ok := t.(interface{ Capabilities() term.Capabilities }); ok {
		initialCaps = capProvider.Capabilities()
	}

	initialTheme := opts.Theme
	if opts.AutoTheme && initialCaps.HasBackground {
		if initialCaps.BackgroundIsDark {
			initialTheme = opts.DarkTheme
		} else {
			initialTheme = opts.LightTheme
		}
	}

	ctx, cancel := context.WithCancel(context.Background())

	e := &Engine{
		opts:     opts,
		term:     t,
		width:    w,
		height:   h,
		theme:    initialTheme,
		caps:     initialCaps,
		metrics:  &Metrics{},
		rootFn:   rootFn,
		eventCh:  make(chan term.Event, 512),
		wakeCh:   make(chan struct{}, 1),
		effectCh: make(chan struct{}, 1),
		quitCh:   make(chan struct{}),
		baseCtx:  ctx,
		cancel:   cancel,
	}
	if opts.Clock != nil {
		e.clock = opts.Clock
	} else {
		e.clock = &engineRealClock{engine: e}
	}

	e.renderer = term.NewDiffRenderer(w, h, initialCaps.ColorProfile)
	e.renderer.SyncOutput = opts.SyncOutput && initialCaps.SyncOutput

	e.focus = NewFocusManager(func() {
		e.scheduleRootRefresh(fiber.SyncLane)
	})

	container := layout.NewNode(layout.KindBox, "Viewport")
	container.Style.FlexDirection = style.Column
	container.Style.Width = style.Cells(w)
	container.Style.Height = style.Cells(h)

	e.reconciler = fiber.NewReconciler(container, e)
	e.reconciler.StrictMode = opts.StrictMode
	e.reconciler.OnSchedule = func(_ fiber.Lanes) {
		e.wake()
	}
	e.reconciler.ShouldYield = func() bool {
		return len(e.eventCh) > 0
	}

	// Mount root wrapper (provides ThemeContext + ErrorBoundary + optional DevTools Portal).
	e.reconciler.Render(e.buildRootElement())
	return e, nil
}

// buildRootElement wraps the user's app in a reactive shell with ThemeContext and optional DevTools overlay.
// Uses a package-level component function (rootShellComponent) so Fiber TypeID is guaranteed stable
// across Go compiler inlining on all Go versions and architectures.
func (e *Engine) buildRootElement() vdom.Node {
	return fiber.FC(rootShellComponent, e)
}

func rootShellComponent(c *fiber.Ctx, e *Engine) vdom.Node {
	e.mu.Lock()
	th := e.theme
	dtOpen := e.devToolsOpen
	dtFactory := e.opts.DevToolsFactory
	e.mu.Unlock()

	var children []vdom.Node
	if e.rootFn != nil {
		children = append(children, fiber.FC0(e.rootFn))
	}
	if dtOpen && dtFactory != nil {
		children = append(children, vdom.Portal(vdom.PortalProps{ZIndex: 9999}, dtFactory(e)))
	}
	return vdom.Provider(fiber.ThemeContext, th, children...)
}

// Run starts the full multi-goroutine terminal application and blocks until Quit.
func (e *Engine) Run() error {
	if !e.opts.Headless {
		if err := e.term.EnterRaw(); err != nil {
			return err
		}
		defer func() {
			_ = e.term.Restore()
		}()
		if e.opts.Title != "" {
			_ = e.term.SetTitle(e.opts.Title)
		}
	}

	// 1. Start dedicated non-blocking input reader goroutine.
	go e.inputLoop()

	// 2. Active DA1-fenced startup capability probing (single-reader pipeline:
	//    preserves any user input typed during the ~1-5ms probe window).
	var earlyEvents []term.Event
	if !e.opts.Headless && !e.opts.DisableProbe {
		earlyEvents = e.runActiveProbe()
	}

	// 3. Start dedicated 1-slot pipelined terminal flusher (live TTY only) so slow PTY/xterm.js
	//    writes never stall the UI/input loop, while flushInFlight provides exact PTY backpressure.
	if !e.opts.Headless {
		e.startFlusher()
	}

	// 3b. Start optional remote DevTools Unix-socket server if configured.
	if e.opts.EnableDevTools && e.opts.DevToolsSock != "" && e.opts.DevToolsServerFactory != nil {
		if srv, err := e.opts.DevToolsServerFactory(e, e.opts.DevToolsSock); err == nil && srv != nil {
			e.mu.Lock()
			e.remoteDevTools = srv
			e.commitProfiling = true
			e.mu.Unlock()
		}
	}

	// 4. Start off-UI passive effect runner goroutine (UseEffect never blocks paint!).
	e.workerWG.Add(1)
	go func() {
		defer e.workerWG.Done()
		for {
			select {
			case <-e.quitCh:
				return
			case <-e.effectCh:
				e.reconciler.FlushPassiveEffects()
			}
		}
	}()

	// Initial synchronous paint so the screen appears instantly with probed capabilities/theme.
	e.Step(0)

	// Replay any user input received during the brief startup probe window.
	if len(earlyEvents) > 0 {
		e.reconciler.RunWithUrgentLane(func() {
			for _, ev := range earlyEvents {
				e.handleEvent(ev)
			}
		})
		e.Step(0)
	}

	frameInterval := time.Second / time.Duration(e.opts.TargetFPS)
	lastTick := time.Now()
	var ticker *time.Ticker
	var tickCh <-chan time.Time

	startTicker := func() {
		if ticker == nil {
			ticker = time.NewTicker(frameInterval)
			tickCh = ticker.C
			lastTick = time.Now()
		}
	}
	stopTicker := func() {
		if ticker != nil {
			ticker.Stop()
			ticker = nil
			tickCh = nil
		}
	}
	defer stopTicker()

	var lastFrameDone time.Time
	var lastFlushDur time.Duration

	drainStaleTick := func() {
		if ticker != nil {
			ticker.Reset(frameInterval)
			select {
			case <-tickCh:
			default:
			}
		}
	}

	for {
		active := e.hasPendingActivity()
		if active {
			startTicker()
		} else {
			// 0% IDLE CPU: sleep completely until an input event or state update arrives!
			stopTicker()
		}

		select {
		case <-e.quitCh:
			e.shutdown()
			return nil

		case <-e.flushDoneCh:
			// PTY finished draining the in-flight frame; immediately paint any coalesced pending work!
			e.drainAllQueuedEvents()
			if e.hasPendingActivity() {
				now := time.Now()
				if flushed, flushDur := e.stepFrame(now.Sub(lastTick)); flushed {
					lastFrameDone = time.Now()
					lastFlushDur = flushDur
					drainStaleTick()
				}
				lastTick = now
			}

		case ev := <-e.eventCh:
			urgent := e.processEventBurst(ev)
			// Discrete input (keys, clicks, releases, wheels, resizes) renders immediately for
			// 0ms input-to-photon latency. Pure continuous motion (MouseMove/MouseDrag) waits
			// while a PTY write is in flight or inside frameInterval, coalescing cleanly.
			now := time.Now()
			minPace := max(frameInterval, lastFlushDur)
			if e.flushInFlight.Load() == 0 && (urgent || lastFrameDone.IsZero() || now.Sub(lastFrameDone) >= minPace) {
				if flushed, flushDur := e.stepFrame(now.Sub(lastTick)); flushed {
					lastFrameDone = time.Now()
					lastFlushDur = flushDur
					drainStaleTick()
				}
				lastTick = now
			}

		case <-e.wakeCh:
			if !active && e.flushInFlight.Load() == 0 {
				now := time.Now()
				if flushed, flushDur := e.stepFrame(0); flushed {
					lastFrameDone = time.Now()
					lastFlushDur = flushDur
					drainStaleTick()
				}
				lastTick = now
			}

		case now := <-tickCh:
			if e.flushInFlight.Load() > 0 {
				continue
			}
			dt := now.Sub(lastTick)
			lastTick = now
			e.drainAllQueuedEvents()
			if flushed, flushDur := e.stepFrame(dt); flushed {
				lastFrameDone = time.Now()
				lastFlushDur = flushDur
				if flushDur >= frameInterval {
					drainStaleTick()
				}
			}
		}
	}
}

func (e *Engine) startFlusher() {
	e.flushCh = make(chan []byte, 1)
	e.freeBufCh = make(chan []byte, 2)
	e.flushDoneCh = make(chan struct{}, 1)
	e.freeBufCh <- make([]byte, 0, 64*1024)
	e.freeBufCh <- make([]byte, 0, 64*1024)

	e.flushWG.Add(1)
	go func() {
		defer e.flushWG.Done()
		for b := range e.flushCh {
			e.termWriteMu.Lock()
			_, _ = e.term.Write(b)
			e.termWriteMu.Unlock()

			if cap(b) <= 2<<20 {
				select {
				case e.freeBufCh <- b[:0]:
				default:
				}
			}
			if e.flushInFlight.Add(-1) == 0 {
				select {
				case e.flushDoneCh <- struct{}{}:
				default:
				}
			}
		}
	}()
}

func (e *Engine) shutdown() {
	e.clearOverflowTooltip()
	e.mu.Lock()
	remoteSrv := e.remoteDevTools
	e.remoteDevTools = nil
	e.mu.Unlock()
	if remoteSrv != nil {
		_ = remoteSrv.Close()
	}
	if e.flushCh != nil {
		close(e.flushCh)
		e.flushWG.Wait()
		e.flushCh = nil
	}
	if !e.opts.Headless {
		e.termWriteMu.Lock()
		_ = e.renderer.ClearGraphics(e.term)
		e.termWriteMu.Unlock()
	}
	e.cancel()
	e.reconciler.Unmount()
	_ = e.term.Close()
	e.workerWG.Wait()
}

// Step advances one deterministic frame cycle: animations -> fiber reconcile -> layout -> paint -> diff flush.
// Used both by the live VSync loop and synchronously by headless tests!
func (e *Engine) Step(dt time.Duration) {
	_, _ = e.stepFrame(dt)
}

func (e *Engine) stepFrame(dt time.Duration) (flushed bool, flushDur time.Duration) {
	frameStart := time.Now()

	// Step active animations (UseSpring, etc.).
	if dt > 0 {
		e.stepAnimations(dt)
	}

	// Reconcile Fiber tree (synchronous for urgent lanes, time-sliced for transitions).
	committed, _ := e.reconciler.PerformWork(e.opts.TimeSlice)
	recStats := e.reconciler.LastStats()

	e.mu.Lock()
	forceFull := e.forceFull
	e.forceFull = false
	w, h := e.width, e.height
	th := e.theme
	hl := e.highlightRect
	paintFlashing := e.paintFlashing
	recordCommit := committed && (e.devToolsOpen || e.commitProfiling || e.remoteDevTools != nil)
	e.mu.Unlock()

	if !committed && !forceFull {
		return false, 0
	}

	// Layout pass (with O(1) dirty-subtree cache!).
	layoutStart := time.Now()
	container := e.reconciler.Container()
	container.Style.Width = style.Cells(w)
	container.Style.Height = style.Cells(h)
	layoutStats := layout.ComputeLayout(container, w, h)
	portals := e.reconciler.Portals()
	for _, p := range portals {
		ps := layout.ComputePortalLayout(p, w, h)
		layoutStats.NodesVisited += ps.NodesVisited
		layoutStats.NodesSkipped += ps.NodesSkipped
	}
	layoutDur := time.Since(layoutStart)

	// Paint pass into back CellBuffer (exposing active Caps for unified Canvas graphics).
	paintStart := time.Now()
	if forceFull {
		e.renderer.Back.ExternalDirty = true
	}
	e.renderer.Back.Caps = e.Capabilities()
	baseBG := style.Default
	if th != nil && th.Canvas.IsSet() {
		baseBG = th.Canvas
	}
	paintRes := layout.Paint(container, portals, e.renderer.Back, baseBG, hl)
	if !e.opts.DisableOverflowTooltips {
		e.mu.Lock()
		readyID := e.overflowReadyID
		e.mu.Unlock()
		if readyID != 0 && e.overflowTarget != nil && e.overflowTarget.ID == readyID {
			if e.overflowTarget.Truncated && e.overflowTarget.Text != "" && !e.overflowTarget.Rect.Empty() &&
				isNodeMounted(container, portals, e.overflowTarget) {
				layout.PaintOverflowTooltip(e.renderer.Back, e.overflowTarget.Rect, e.overflowTarget.Text, th)
				e.renderer.Back.ExternalDirty = true
			} else {
				e.clearOverflowTooltip()
			}
		}
	}
	e.renderer.Cursor = paintRes.Cursor
	if paintFlashing {
		e.applyPaintFlashing(e.renderer.Back)
		e.renderer.Back.ExternalDirty = true
	}
	paintDur := time.Since(paintStart)

	// Double-buffered zero-alloc ANSI diff & single-write (or pipelined async) flush.
	var diffStats term.DiffStats
	if e.flushCh != nil {
		var raw []byte
		raw, diffStats = e.renderer.DiffEncode(forceFull)
		if len(raw) > 0 {
			var outBuf []byte
			select {
			case outBuf = <-e.freeBufCh:
			default:
				outBuf = make([]byte, 0, max(64*1024, len(raw)))
			}
			outBuf = append(outBuf[:0], raw...)
			e.flushInFlight.Add(1)
			select {
			case e.flushCh <- outBuf:
			case <-e.quitCh:
				e.flushInFlight.Add(-1)
			}
		}
	} else {
		diffStats, _ = e.renderer.DiffAndFlush(e.term, forceFull)
	}

	totalDur := time.Since(frameStart)
	e.metrics.Record(FrameSample{
		Timestamp:     frameStart,
		Total:         totalDur,
		Reconcile:     recStats.RenderDuration,
		Commit:        recStats.CommitDuration,
		Layout:        layoutDur,
		Paint:         paintDur,
		Diff:          diffStats.DiffDuration,
		CellsChanged:  diffStats.CellsChanged,
		TotalCells:    diffStats.TotalCells,
		BytesWritten:  diffStats.BytesWritten,
		LayoutVisited: layoutStats.NodesVisited,
		LayoutSkipped: layoutStats.NodesSkipped,
		UnitsWorked:   recStats.UnitsProcessed,
		FibersBailed:  recStats.FibersBailed,
		Interrupted:   recStats.Interrupted,
	}, recStats.SlowComponents)

	if recordCommit {
		if flameRoot, appRendered := BuildFlameTree(e.reconciler.Snapshot()); flameRoot != nil && appRendered {
			e.metrics.RecordCommit(CommitRecord{
				Timestamp:    frameStart,
				Total:        int64(totalDur),
				Reconcile:    flameRoot.TreeTime,
				Commit:       int64(recStats.CommitDuration),
				Lanes:        uint32(recStats.Lanes),
				UnitsWorked:  recStats.UnitsProcessed,
				FibersBailed: recStats.FibersBailed,
				Root:         flameRoot,
			})
		}
	}

	// Trigger post-paint passive effects (UseEffect).
	if e.opts.Headless {
		e.reconciler.FlushPassiveEffects()
	} else {
		select {
		case e.effectCh <- struct{}{}:
		default:
		}
	}
	return true, diffStats.DiffDuration
}

// InjectEvent synchronously delivers an event on UrgentLane (used by headless test harness).
func (e *Engine) InjectEvent(ev term.Event) {
	e.reconciler.RunWithUrgentLane(func() {
		e.handleEvent(ev)
	})
}

// FlushSync runs reconciliation, layout, paint, and passive effects until quiescent (for headless tests).
func (e *Engine) FlushSync() {
	for i := 0; i < 16; i++ {
		e.Step(0)
		if !e.reconciler.HasPendingWork() {
			break
		}
	}
}

// AdvanceClock advances a FakeClock-backed Engine deterministically by d, firing all due timers
// (UseInterval, UseDebounce, UseThrottle, keymap chords) in exact chronological order, stepping
// active animations smoothly at frame intervals, and flushing renders & passive effects.
// If the Engine is not using a *fiber.FakeClock, AdvanceClock steps once by d and flushes.
func (e *Engine) AdvanceClock(d time.Duration) {
	if d < 0 {
		return
	}
	fc, ok := e.clock.(*fiber.FakeClock)
	if !ok {
		e.Step(d)
		e.FlushSync()
		return
	}

	target := fc.Now().Add(d)
	frameStep := time.Second / time.Duration(e.opts.TargetFPS)
	if frameStep <= 0 || frameStep > 16*time.Millisecond {
		frameStep = 16 * time.Millisecond
	}

	const maxIterations = 50_000
	for iter := 0; iter < maxIterations; iter++ {
		now := fc.Now()
		dl, hasDL := fc.NextDeadline()

		if hasDL && !dl.After(now) {
			fc.Advance(0)
			e.FlushSync()
			continue
		}
		if !now.Before(target) {
			break
		}

		next := target
		if hasDL && dl.Before(next) {
			next = dl
		}
		if e.hasActiveAnimations() && next.Sub(now) > frameStep {
			next = now.Add(frameStep)
		}

		step := next.Sub(now)
		fc.Advance(step)
		e.Step(step)
		e.FlushSync()
	}
	if e.reconciler.HasPendingWork() {
		e.FlushSync()
	}
}

func (e *Engine) hasActiveAnimations() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.animSubs) > 0
}

func (e *Engine) inputLoop() {
	var parser term.InputParser
	readCh := make(chan []byte, 32)

	// Raw reader goroutine
	go func() {
		buf := make([]byte, 4096)
		for {
			select {
			case <-e.quitCh:
				return
			default:
			}
			n, err := e.term.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				select {
				case readCh <- chunk:
				case <-e.quitCh:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	var escTimer *time.Timer
	var escCh <-chan time.Time
	var lastCtrlC time.Time

	push := func(ev term.Event) {
		// Emergency double Ctrl+C escape hatch right at the input boundary:
		// guarantees a buggy user component can NEVER trap the terminal!
		if ke, ok := ev.(term.KeyEvent); ok && ke.Matches("ctrl+c") {
			now := time.Now()
			if now.Sub(lastCtrlC) < 400*time.Millisecond {
				e.Quit()
				return
			}
			lastCtrlC = now
		}
		select {
		case e.eventCh <- ev:
		default:
			// Drop oldest mouse-move if channel full under extreme burst
			select {
			case <-e.eventCh:
			default:
			}
			select {
			case e.eventCh <- ev:
			default:
			}
		}
	}

	for {
		select {
		case <-e.quitCh:
			if escTimer != nil {
				escTimer.Stop()
			}
			return

		case rs := <-e.term.ResizeCh():
			push(rs)

		case chunk := <-readCh:
			if escTimer != nil {
				escTimer.Stop()
				escCh = nil
			}
			events := parser.Feed(chunk, false)
			for _, ev := range events {
				push(ev)
			}
			if parser.HasPendingEscape() {
				escTimer = time.NewTimer(25 * time.Millisecond)
				escCh = escTimer.C
			}

		case <-escCh:
			escCh = nil
			events := parser.Feed(nil, true)
			for _, ev := range events {
				push(ev)
			}
		}
	}
}

func (e *Engine) drainAllQueuedEvents() {
	select {
	case ev := <-e.eventCh:
		e.processEventBurst(ev)
	default:
	}
}

// processEventBurst drains all immediately available events and coalesces floods
// (consecutive MouseMoves, MouseDrags, and ResizeEvents collapse into the latest value!).
// Returns true if any event in the burst is discrete/urgent (non-motion) and should paint immediately.
func (e *Engine) processEventBurst(first term.Event) bool {
	batch := []term.Event{first}
	for {
		select {
		case ev := <-e.eventCh:
			batch = append(batch, ev)
		default:
			goto done
		}
	}
done:
	// Coalesce consecutive MouseMove, MouseDrag (matching button/mod), and Resize events.
	urgent := false
	coalesced := make([]term.Event, 0, len(batch))
	for _, ev := range batch {
		if mm, ok := ev.(term.MouseEvent); !ok || (mm.Action != term.MouseMove && mm.Action != term.MouseDrag) {
			urgent = true
		}
		if n := len(coalesced); n > 0 {
			if mm, ok := ev.(term.MouseEvent); ok {
				if prev, ok2 := coalesced[n-1].(term.MouseEvent); ok2 {
					if mm.Action == term.MouseMove && prev.Action == term.MouseMove {
						coalesced[n-1] = mm
						continue
					}
					if mm.Action == term.MouseDrag && prev.Action == term.MouseDrag &&
						mm.Button == prev.Button && mm.Mod == prev.Mod {
						coalesced[n-1] = mm
						continue
					}
				}
			}
			if rs, ok := ev.(term.ResizeEvent); ok {
				if _, ok2 := coalesced[n-1].(term.ResizeEvent); ok2 {
					coalesced[n-1] = rs
					continue
				}
			}
		}
		coalesced = append(coalesced, ev)
	}

	e.reconciler.RunWithUrgentLane(func() {
		for _, ev := range coalesced {
			e.handleEvent(ev)
		}
	})
	return urgent
}

func (e *Engine) handleEvent(ev term.Event) {
	switch ev := ev.(type) {
	case term.ResizeEvent:
		e.clearOverflowTooltip()
		if ev.Width <= 0 || ev.Height <= 0 {
			return
		}
		e.mu.Lock()
		e.width = ev.Width
		e.height = ev.Height
		e.forceFull = true
		subs := make([]sizeSub, len(e.sizeSubs))
		copy(subs, e.sizeSubs)
		e.mu.Unlock()

		e.renderer.Resize(ev.Width, ev.Height)
		e.reconciler.Container().MarkDirty()
		r := term.Rect{W: ev.Width, H: ev.Height}
		for _, s := range subs {
			s.fn(r)
		}
		e.scheduleRootRefresh(fiber.SyncLane)

	case term.KeyEvent:
		e.clearOverflowTooltip()
		// Toggle live DevTools on F12 or Ctrl+Shift+D.
		if e.opts.EnableDevTools && (ev.Key == term.KeyF12 || ev.Matches("ctrl+shift+d")) {
			e.ToggleDevTools()
			return
		}

		syn := &layout.SyntheticKeyEvent{KeyEvent: ev}
		activeID := e.focus.Active()
		focusedNode := findFocusedNode(e.reconciler.Container(), e.reconciler.Portals(), activeID)
		syn.Target = focusedNode

		// 1. Focused host node OnKeyDown (bubbling up).
		for cur := focusedNode; cur != nil && !syn.PropagationStopped(); cur = cur.Parent {
			if cur.Handlers.OnKeyDown != nil {
				cur.Handlers.OnKeyDown(syn)
			}
		}

		// 2. Scoped UseScopedKey subscribers for focused component.
		e.mu.Lock()
		subs := make([]keySub, len(e.keySubs))
		copy(subs, e.keySubs)
		e.mu.Unlock()

		for _, s := range subs {
			if syn.PropagationStopped() {
				break
			}
			if !s.global && s.scopeID != "" && s.scopeID == activeID {
				s.fn(syn)
			}
		}

		// 3. Global UseKey subscribers (reverse order so newest overlay/modal gets first crack!).
		for i := len(subs) - 1; i >= 0 && !syn.PropagationStopped(); i-- {
			if subs[i].global {
				subs[i].fn(syn)
			}
		}

		// 4. Built-in Tab / Shift+Tab focus ring cycling if unhandled.
		if !syn.PropagationStopped() {
			if ev.Key == term.KeyTab {
				e.focus.Cycle(e.reconciler.Container(), e.reconciler.Portals(), +1)
				return
			}
			if ev.Key == term.KeyBackTab {
				e.focus.Cycle(e.reconciler.Container(), e.reconciler.Portals(), -1)
				return
			}
			if e.opts.SpatialNavigation && ev.Mod == term.ModAlt {
				switch ev.Key {
				case term.KeyUp:
					e.MoveFocus(fiber.FocusUp)
					return
				case term.KeyDown:
					e.MoveFocus(fiber.FocusDown)
					return
				case term.KeyLeft:
					e.MoveFocus(fiber.FocusLeft)
					return
				case term.KeyRight:
					e.MoveFocus(fiber.FocusRight)
					return
				}
			}
			// Default Ctrl+C quits cleanly if application didn't intercept it.
			if ev.Matches("ctrl+c") {
				e.Quit()
			}
		}

	case term.PasteEvent:
		activeID := e.focus.Active()
		focusedNode := findFocusedNode(e.reconciler.Container(), e.reconciler.Portals(), activeID)
		for cur := focusedNode; cur != nil; cur = cur.Parent {
			if cur.Handlers.OnPaste != nil {
				cur.Handlers.OnPaste(ev)
				break
			}
		}

	case term.MouseEvent:
		hitTarget := layout.HitTest(e.reconciler.Container(), e.reconciler.Portals(), ev.X, ev.Y)

		// Pointer capture: while dragging with a captured node (e.g. Scrollbar thumb or SplitPane
		// divider), route drag/release events directly to the captured node even when cursor drifts
		// off its narrow 1-cell column!
		e.mu.Lock()
		captured := e.capturedNode
		prevHover := e.hoveredNode
		if captured == nil {
			e.hoveredNode = hitTarget
		}
		e.mu.Unlock()

		if captured == nil && prevHover != hitTarget {
			if prevHover != nil {
				leaveEv := &layout.SyntheticMouseEvent{MouseEvent: ev, Target: prevHover}
				layout.DispatchMouseEvent(prevHover, leaveEv, func(h layout.EventHandlers) func(*layout.SyntheticMouseEvent) {
					return h.OnMouseLeave
				})
			}
			if hitTarget != nil {
				enterEv := &layout.SyntheticMouseEvent{MouseEvent: ev, Target: hitTarget}
				layout.DispatchMouseEvent(hitTarget, enterEv, func(h layout.EventHandlers) func(*layout.SyntheticMouseEvent) {
					return h.OnMouseEnter
				})
			}
		}

		target := hitTarget
		if captured != nil && (ev.Action == term.MouseDrag || ev.Action == term.MouseRelease) {
			target = captured
		}
		if target == nil {
			if ev.Action == term.MouseRelease {
				e.mu.Lock()
				e.capturedNode = nil
				e.mu.Unlock()
			}
			return
		}
		syn := &layout.SyntheticMouseEvent{MouseEvent: ev, Target: target}

		switch ev.Action {
		case term.MousePress:
			e.clearOverflowTooltip()
			if ev.Button == term.MouseLeft {
				e.mu.Lock()
				e.capturedNode = target
				e.mu.Unlock()
			}
			// Auto-focus clicked focusable element (or nearest focusable ancestor).
			for cur := target; cur != nil; cur = cur.Parent {
				if cur.Focusable && cur.FocusID != "" {
					e.focus.SetFocus(cur.FocusID)
					break
				}
			}
			layout.DispatchMouseEvent(target, syn, func(h layout.EventHandlers) func(*layout.SyntheticMouseEvent) {
				return h.OnMouseDown
			})
			if ev.Button == term.MouseLeft {
				clickEv := &layout.SyntheticMouseEvent{MouseEvent: ev, Target: target}
				layout.DispatchMouseEvent(target, clickEv, func(h layout.EventHandlers) func(*layout.SyntheticMouseEvent) {
					return h.OnClick
				})
			}
		case term.MouseRelease:
			e.mu.Lock()
			e.capturedNode = nil
			e.mu.Unlock()
			layout.DispatchMouseEvent(target, syn, func(h layout.EventHandlers) func(*layout.SyntheticMouseEvent) {
				return h.OnMouseUp
			})
		case term.MouseMove, term.MouseDrag:
			if ev.Action == term.MouseMove && captured == nil && !e.opts.DisableOverflowTooltips {
				e.updateOverflowHover(findTruncatedTextAt(hitTarget, ev.X, ev.Y))
			} else if ev.Action == term.MouseDrag {
				e.clearOverflowTooltip()
			}
			layout.DispatchMouseEvent(target, syn, func(h layout.EventHandlers) func(*layout.SyntheticMouseEvent) {
				return h.OnMouseMove
			})
		case term.MouseWheelUp, term.MouseWheelDown, term.MouseWheelLeft, term.MouseWheelRight:
			e.clearOverflowTooltip()
			layout.DispatchMouseEvent(target, syn, func(h layout.EventHandlers) func(*layout.SyntheticMouseEvent) {
				return h.OnWheel
			})
		}

	case term.DA1Event, term.DECRPMEvent, term.KittyKeyboardEvent, term.KittyGraphicsEvent,
		term.XTVersionEvent, term.BackgroundColorEvent, term.CellSizeEvent, term.ColorSchemeEvent:
		// Handle late probe responses (e.g. high-latency SSH) and live Mode 2031 theme notifications.
		if e.probeState == nil {
			e.probeState = term.NewProbeState(e.Capabilities())
		}
		if consumed, _ := e.probeState.ApplyEvent(ev); consumed {
			e.applyProbedCapabilities(e.probeState.Finalize(), true)
		}
	}
}

func (e *Engine) runActiveProbe() []term.Event {
	base := e.Capabilities()
	seq := term.ProbeSequence(base)
	if seq == "" {
		return nil
	}
	e.probeState = term.NewProbeState(base)
	if _, err := e.term.Write([]byte(seq)); err != nil {
		return nil
	}

	timeout := e.opts.ProbeTimeout
	if timeout <= 0 {
		timeout = term.DefaultProbeTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var deferred []term.Event
	for {
		select {
		case <-e.quitCh:
			e.applyProbedCapabilities(e.probeState.Finalize(), false)
			return deferred
		case <-timer.C:
			e.applyProbedCapabilities(e.probeState.Finalize(), false)
			return deferred
		case ev := <-e.eventCh:
			consumed, done := e.probeState.ApplyEvent(ev)
			if !consumed {
				deferred = append(deferred, ev)
			}
			if done {
				e.applyProbedCapabilities(e.probeState.Finalize(), false)
				return deferred
			}
		}
	}
}

func (e *Engine) autoThemeFor(isDark bool) *style.Theme {
	if isDark {
		if e.opts.DarkTheme != nil {
			return e.opts.DarkTheme
		}
		return &style.TokyoNight
	}
	if e.opts.LightTheme != nil {
		return e.opts.LightTheme
	}
	return &style.GitHubLight
}

func (e *Engine) applyProbedCapabilities(caps term.Capabilities, scheduleRefresh bool) {
	e.mu.Lock()
	prevCaps := e.caps
	e.caps = caps
	autoTheme := e.opts.AutoTheme && !e.manualTheme
	curTheme := e.theme
	e.mu.Unlock()

	if applier, ok := e.term.(interface{ ApplyCapabilities(term.Capabilities) }); ok {
		applier.ApplyCapabilities(caps)
	}

	e.renderer.SyncOutput = e.opts.SyncOutput && caps.SyncOutput
	profileChanged := e.renderer.Profile != caps.ColorProfile
	if profileChanged {
		e.renderer.Profile = caps.ColorProfile
	}

	themeChanged := false
	if autoTheme && caps.HasBackground {
		desired := e.autoThemeFor(caps.BackgroundIsDark)
		if desired != nil && desired != curTheme {
			e.mu.Lock()
			if !e.manualTheme {
				e.theme = desired
				e.forceFull = true
				themeChanged = true
			}
			e.mu.Unlock()
		}
	}

	if scheduleRefresh && (themeChanged || profileChanged || caps != prevCaps) {
		if profileChanged {
			e.mu.Lock()
			e.forceFull = true
			e.mu.Unlock()
		}
		e.scheduleRootRefresh(fiber.SyncLane)
	}
}

const overflowTooltipDelay = 200 * time.Millisecond

func (e *Engine) updateOverflowHover(trunc *layout.Node) {
	if trunc == nil {
		e.clearOverflowTooltip()
		return
	}
	if trunc == e.overflowTarget {
		return
	}
	e.clearOverflowTooltip()
	e.overflowTarget = trunc
	id := trunc.ID

	e.mu.Lock()
	e.overflowPendingID = id
	e.overflowReadyID = 0
	clk := e.clock
	e.overflowStop = clk.AfterFunc(overflowTooltipDelay, func() {
		e.mu.Lock()
		if e.overflowPendingID != id {
			e.mu.Unlock()
			return
		}
		e.overflowReadyID = id
		e.forceFull = true
		e.mu.Unlock()
		e.wake()
	})
	e.mu.Unlock()
}

func (e *Engine) clearOverflowTooltip() {
	e.overflowTarget = nil
	e.mu.Lock()
	wasVisible := e.overflowReadyID != 0
	e.overflowPendingID = 0
	e.overflowReadyID = 0
	stop := e.overflowStop
	e.overflowStop = nil
	if wasVisible {
		e.forceFull = true
	}
	e.mu.Unlock()
	if stop != nil {
		stop()
	}
	if wasVisible {
		e.wake()
	}
}

func findTruncatedTextAt(n *layout.Node, x, y int) *layout.Node {
	if n == nil {
		return nil
	}
	if n.Kind == layout.KindText && n.Truncated && n.ClipRect.Contains(x, y) {
		return n
	}
	for i := len(n.Children) - 1; i >= 0; i-- {
		if found := findTruncatedTextAt(n.Children[i], x, y); found != nil {
			return found
		}
	}
	return nil
}

func isNodeMounted(root *layout.Node, portals []*layout.Node, target *layout.Node) bool {
	if target == nil {
		return false
	}
	for cur := target; cur != nil; cur = cur.Parent {
		if cur == root {
			return true
		}
		for _, p := range portals {
			if cur == p {
				return true
			}
		}
	}
	return false
}

func (e *Engine) hasPendingActivity() bool {
	if e.reconciler.HasPendingWork() || len(e.eventCh) > 0 {
		return true
	}
	e.mu.Lock()
	hasAnim := len(e.animSubs) > 0
	force := e.forceFull
	e.mu.Unlock()
	return hasAnim || force
}

func (e *Engine) stepAnimations(dt time.Duration) {
	e.mu.Lock()
	if len(e.animSubs) == 0 {
		e.mu.Unlock()
		return
	}
	subs := make([]animSub, len(e.animSubs))
	copy(subs, e.animSubs)
	e.mu.Unlock()

	var expired []uint64
	for _, s := range subs {
		if !s.fn(dt) {
			expired = append(expired, s.id)
		}
	}
	if len(expired) > 0 {
		e.mu.Lock()
		filtered := e.animSubs[:0]
		for _, s := range e.animSubs {
			drop := false
			for _, id := range expired {
				if s.id == id {
					drop = true
					break
				}
			}
			if !drop {
				filtered = append(filtered, s)
			}
		}
		e.animSubs = filtered
		e.mu.Unlock()
	}
}

func (e *Engine) wake() {
	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
}

func (e *Engine) scheduleRootRefresh(lane fiber.Lanes) {
	e.reconciler.Render(e.buildRootElement())
	_ = lane
}

// --- Public Engine inspection & control API (used by DevTools, tests, and apps) ---

// SetTheme dynamically switches the application theme at runtime.
// Calling SetTheme locks out automatic OSC 11 / Mode 2031 theme overrides.
func (e *Engine) SetTheme(th *style.Theme) {
	if th == nil {
		return
	}
	e.mu.Lock()
	e.theme = th
	e.manualTheme = true
	e.forceFull = true
	e.mu.Unlock()
	e.scheduleRootRefresh(fiber.SyncLane)
}

// Theme returns the currently active theme.
func (e *Engine) Theme() *style.Theme {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.theme
}

// ToggleDevTools opens or closes the live F12 DevTools overlay.
func (e *Engine) ToggleDevTools() {
	e.mu.Lock()
	e.devToolsOpen = !e.devToolsOpen
	if !e.devToolsOpen {
		e.highlightRect = nil
	}
	e.forceFull = true
	e.mu.Unlock()
	e.scheduleRootRefresh(fiber.SyncLane)
}

// DevToolsOpen reports whether the DevTools overlay is active.
func (e *Engine) DevToolsOpen() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.devToolsOpen
}

// SetPaintFlashing enables or disables DevTools Paint Flashing mode, which tints
// every cell modified since the previous frame so over-rendering is immediately visible.
func (e *Engine) SetPaintFlashing(enabled bool) {
	e.mu.Lock()
	e.paintFlashing = enabled
	if !enabled {
		e.flashPrevCells = nil
		e.flashPrevW = 0
		e.flashPrevH = 0
	}
	e.forceFull = true
	e.mu.Unlock()
	e.wake()
}

// PaintFlashing reports whether Paint Flashing mode is currently active.
func (e *Engine) PaintFlashing() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.paintFlashing
}

// SetCommitProfiling enables or disables per-commit Fiber flamegraph capture
// (automatically enabled whenever in-process or remote DevTools is attached).
func (e *Engine) SetCommitProfiling(enabled bool) {
	e.mu.Lock()
	e.commitProfiling = enabled
	e.mu.Unlock()
}

func (e *Engine) applyPaintFlashing(back *term.Buffer) {
	if back == nil || len(back.Cells) == 0 {
		return
	}
	n := len(back.Cells)
	sameSize := e.flashPrevW == back.Width && e.flashPrevH == back.Height && len(e.flashPrevCells) == n
	if !sameSize {
		e.flashPrevCells = make([]term.Cell, n)
		copy(e.flashPrevCells, back.Cells)
		e.flashPrevW = back.Width
		e.flashPrevH = back.Height
		return
	}
	tint := style.RGBA(247, 118, 142, 95)
	for i := 0; i < n; i++ {
		cur := back.Cells[i]
		prev := e.flashPrevCells[i]
		e.flashPrevCells[i] = cur
		if !cur.Equal(prev) {
			cur.BG = tint.BlendOver(cur.BG)
			back.Cells[i] = cur
			y := i / back.Width
			if y < len(back.DirtyRows) {
				back.DirtyRows[y] = true
			}
		}
	}
}

// SetHighlightRect sets or clears the DevTools live bounding-box overlay highlight.
func (e *Engine) SetHighlightRect(r *term.Rect) {
	e.mu.Lock()
	if r == nil {
		e.highlightRect = nil
	} else {
		cp := *r
		e.highlightRect = &cp
	}
	e.forceFull = true
	e.mu.Unlock()
	e.wake()
}

// MetricsSnapshot returns live frame timing, diff ratio, and slow-render diagnostics.
func (e *Engine) MetricsSnapshot() MetricsSnapshot {
	return e.metrics.Snapshot()
}

// FiberTreeSnapshot returns a read-only snapshot of the mounted Fiber tree for DevTools.
func (e *Engine) FiberTreeSnapshot() *fiber.FiberSnapshot {
	return e.reconciler.Snapshot()
}

// ScreenBuffer returns the current front CellBuffer (used by testutil).
func (e *Engine) ScreenBuffer() *term.Buffer {
	return e.renderer.Front
}

// FocusManager exposes focus ring operations.
func (e *Engine) Focus() *FocusManager {
	return e.focus
}

// --- fiber.RuntimeServices implementation ---

func (e *Engine) WindowSize() term.Rect {
	e.mu.Lock()
	defer e.mu.Unlock()
	return term.Rect{W: e.width, H: e.height}
}

func (e *Engine) SubscribeWindowSize(fn func(term.Rect)) fiber.Cleanup {
	id := e.subSeq.Add(1)
	e.mu.Lock()
	e.sizeSubs = append(e.sizeSubs, sizeSub{id: id, fn: fn})
	e.mu.Unlock()
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		for i, s := range e.sizeSubs {
			if s.id == id {
				e.sizeSubs = append(e.sizeSubs[:i], e.sizeSubs[i+1:]...)
				return
			}
		}
	}
}

func (e *Engine) RegisterFocus(id string, autoFocus bool) (bool, func(), fiber.Cleanup) {
	focused := e.focus.Register(id, autoFocus)
	focusFn := func() { e.focus.SetFocus(id) }
	unreg := func() { e.focus.Unregister(id) }
	return focused, focusFn, unreg
}

func (e *Engine) ActiveFocusID() string {
	return e.focus.Active()
}

func (e *Engine) SetFocus(id string) {
	e.focus.SetFocus(id)
}

// MoveFocus moves keyboard focus geometrically in dir using computed host layout Rects.
func (e *Engine) MoveFocus(dir fiber.FocusDirection) bool {
	return e.focus.MoveSpatial(e.reconciler.Container(), e.reconciler.Portals(), dir)
}

func (e *Engine) SubscribeKey(scopeID string, global bool, fn func(*layout.SyntheticKeyEvent)) fiber.Cleanup {
	id := e.subSeq.Add(1)
	e.mu.Lock()
	e.keySubs = append(e.keySubs, keySub{id: id, scopeID: scopeID, global: global, fn: fn})
	e.mu.Unlock()
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		for i, s := range e.keySubs {
			if s.id == id {
				e.keySubs = append(e.keySubs[:i], e.keySubs[i+1:]...)
				return
			}
		}
	}
}

func (e *Engine) RegisterAnimation(fn func(dt time.Duration) bool) fiber.Cleanup {
	id := e.subSeq.Add(1)
	e.mu.Lock()
	e.animSubs = append(e.animSubs, animSub{id: id, fn: fn})
	e.mu.Unlock()
	e.wake()
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		for i, s := range e.animSubs {
			if s.id == id {
				e.animSubs = append(e.animSubs[:i], e.animSubs[i+1:]...)
				return
			}
		}
	}
}

func (e *Engine) SpawnWorker(ctx context.Context, fn func(context.Context)) {
	e.workerWG.Add(1)
	go func() {
		defer e.workerWG.Done()
		defer func() {
			_ = recover()
		}()
		merged, cancel := context.WithCancel(e.baseCtx)
		defer cancel()
		if ctx != nil {
			go func() {
				select {
				case <-ctx.Done():
					cancel()
				case <-merged.Done():
				}
			}()
		}
		fn(merged)
	}()
}

func (e *Engine) Clock() fiber.Clock {
	return e.clock
}

func (e *Engine) Capabilities() term.Capabilities {
	if cp, ok := e.term.(interface{ Capabilities() term.Capabilities }); ok {
		return cp.Capabilities()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.caps
}

func (e *Engine) SetTitle(title string) {
	e.termWriteMu.Lock()
	_ = e.term.SetTitle(title)
	e.termWriteMu.Unlock()
}

func (e *Engine) CopyClipboard(text string) {
	e.mu.Lock()
	e.lastClipboard = text
	e.hasClipboard = true
	e.mu.Unlock()
	e.termWriteMu.Lock()
	_ = e.term.CopyClipboard(text)
	e.termWriteMu.Unlock()
}

func (e *Engine) ReadClipboard() (string, bool) {
	if r, ok := e.term.(interface{ ReadClipboard() (string, error) }); ok {
		if txt, err := r.ReadClipboard(); err == nil {
			return txt, true
		}
	}
	if m, ok := e.term.(interface{ Clipboard() string }); ok {
		txt := m.Clipboard()
		if txt != "" {
			return txt, true
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lastClipboard, e.hasClipboard
}

func (e *Engine) Quit() {
	e.quitOnce.Do(func() {
		close(e.quitCh)
	})
}

// engineRealClock supervises real-time timers and tickers under Engine's worker group
// so shutdown never leaks goroutines and callbacks cannot panic the process.
type engineRealClock struct {
	engine *Engine
}

func (c *engineRealClock) Now() time.Time { return time.Now() }

func (c *engineRealClock) AfterFunc(d time.Duration, fn func()) fiber.Cleanup {
	if fn == nil {
		return func() {}
	}
	if d < 0 {
		d = 0
	}
	var stopped atomic.Bool
	t := time.AfterFunc(d, func() {
		if stopped.Load() || c.engine.baseCtx.Err() != nil {
			return
		}
		defer func() { _ = recover() }()
		fn()
	})
	return func() {
		stopped.Store(true)
		t.Stop()
	}
}

func (c *engineRealClock) Every(d time.Duration, fn func()) fiber.Cleanup {
	if fn == nil || d <= 0 {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.engine.SpawnWorker(ctx, func(runCtx context.Context) {
		ticker := time.NewTicker(d)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				fn()
			}
		}
	})
	return func() { cancel() }
}

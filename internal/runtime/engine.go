package runtime

import (
	"context"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix/graphics/kitty"
	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/vdom"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// DevToolsFactory injects the live DevTools overlay without creating circular package imports.
type DevToolsFactory func(engine *Engine) vdom.Node

// DevToolsServerFactory starts an optional remote DevTools server (e.g. Unix domain socket)
// without creating circular package imports between runtime and devtools.
type DevToolsServerFactory func(engine *Engine, addr string) (io.Closer, error)

// Options configures the Matrix application runtime.
type Options struct {
	Terminal                term.Terminal
	Clock                   fiber.Clock // Optional deterministic clock (defaults to supervised real OS clock)
	TargetFPS               int
	TimeSlice               time.Duration
	Theme                   *style.Theme
	AutoTheme               bool         // Automatically pick DarkTheme or LightTheme from OSC 11 / Mode 2031
	DarkTheme               *style.Theme // Theme used by AutoTheme on dark terminals (defaults to Theme or TokyoNight)
	LightTheme              *style.Theme // Theme used by AutoTheme on light terminals (defaults to GitHubLight)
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
	// DisableScrollRegions makes the renderer write scrolled rows in full instead of having the
	// terminal move them (see term.DiffRenderer.NoScrollRegions).
	DisableScrollRegions bool
	Headless             bool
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
	capture bool // sees keys before the focused element (SubscribeKeyCapture)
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
	lastTreeSnap      *fiber.Snapshot
	treeSnapWanted    bool // FiberTreeSnapshot was called from outside the render loop (guarded by mu)
	flashPrevCells    []term.Cell
	flashPrevW        int
	flashPrevH        int
	highlightRect     *term.Rect
	hoveredNode       *layout.Node
	hoverPath         []*layout.Node   // Render-goroutine owned: hoveredNode and its ancestors when it was last hit
	mouseShape        style.MouseShape // Pointer shape last sent to the terminal (render goroutine only)
	capturedNode      *layout.Node
	hoverScratch      []*layout.Node // Render-goroutine owned
	overflowTarget    *layout.Node   // Render-goroutine owned
	overflowPendingID uint64         // Guarded by mu
	overflowReadyID   uint64         // Guarded by mu
	overflowStop      fiber.Cleanup
	flushing          bool      // inside FlushSync: renders are not time-sliced (render goroutine only)
	forceFull         bool      // the next frame repaints and rewrites the whole screen
	needFrame         bool      // the next frame is painted although nothing was committed
	work              frameWork // Render-goroutine owned: work done towards the next painted frame
	gfxErrIDs         []uint32  // Terminal image ids named by graphics error replies (guarded by mu)
	gfxHealDue        bool      // A debounced graphics heal became due (guarded by mu)
	gfxHealArmed      bool      // Render-goroutine owned: a debounce timer is pending
	gfxHealed         bool      // Render-goroutine owned: gfxHealAt is valid
	gfxHealAt         time.Time // Render-goroutine owned: when the image store was last healed
	lastClipboard     string
	hasClipboard      bool

	subSeq   atomic.Uint64
	keySubs  []keySub
	animSubs []animSub
	sizeSubs []sizeSub

	events        *eventQueue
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
	workerMu      sync.Mutex // Guards workersClosed and the WaitGroup's Add against shutdown's Wait
	workersClosed bool
	baseCtx       context.Context
	cancel        context.CancelFunc

	// loopActive is set while Run's render loop owns the Fiber and layout trees.
	loopActive atomic.Bool
	// runDone is closed when Run returns.
	runDone     chan struct{}
	runDoneOnce sync.Once
	// abandoned is set once the emergency exit took the terminal away from a hung UI goroutine.
	abandoned atomic.Bool
	// tornDown is set when Run has shut the engine down (Run's goroutine only).
	tornDown      bool
	emergencyOnce sync.Once
	// Shutdown patience (see shutdown and armEmergencyExit).
	workerGrace    time.Duration
	unmountGrace   time.Duration
	emergencyGrace time.Duration
	// inputStallPatience is how long the input reader waits on a full event queue from which
	// the render loop takes nothing before it treats the render loop as stuck (see inputLoop).
	inputStallPatience time.Duration
}

const (
	// defaultWorkerGrace is how long shutdown waits for background workers and the effect
	// runner after cancelling their contexts.
	defaultWorkerGrace = 250 * time.Millisecond
	// defaultUnmountGrace is how long shutdown waits for effect cleanups to finish.
	defaultUnmountGrace = time.Second
	// defaultEmergencyGrace is how long a double Ctrl+C waits for a regular shutdown before
	// taking the terminal back from a UI goroutine that is not responding.
	defaultEmergencyGrace = 2 * time.Second
	// defaultInputStallPatience is how long a full input queue may go untouched before input
	// that does not fit is dropped instead of held back.
	defaultInputStallPatience = 2 * time.Second
)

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
		if altSetter, ok := t.(term.AltScreenController); ok {
			altSetter.SetAltScreen(false)
		}
	}

	var initialCaps term.Capabilities
	if capProvider, ok := t.(term.CapabilityProvider); ok {
		initialCaps = capProvider.Capabilities()
	} else {
		initialCaps = term.Capabilities{ColorProfile: t.ColorProfile()}
	}

	w, h, err := t.Size()
	if err != nil || w <= 0 || h <= 0 {
		w, h = 80, 24
	}
	// Re-read capabilities after Size() so Unix TIOCGWINSZ cell pixel sizes are reflected.
	if capProvider, ok := t.(term.CapabilityProvider); ok {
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
		events:   newEventQueue(),
		wakeCh:   make(chan struct{}, 1),
		effectCh: make(chan struct{}, 1),
		quitCh:   make(chan struct{}),
		baseCtx:  ctx,
		cancel:   cancel,
		runDone:  make(chan struct{}),

		workerGrace:    defaultWorkerGrace,
		unmountGrace:   defaultUnmountGrace,
		emergencyGrace: defaultEmergencyGrace,

		inputStallPatience: defaultInputStallPatience,
	}
	if opts.Clock != nil {
		e.clock = opts.Clock
	} else {
		e.clock = &engineRealClock{engine: e}
	}

	e.renderer = term.NewDiffRenderer(w, h, initialCaps.ColorProfile)
	e.renderer.Inline = opts.Inline
	e.renderer.NoScrollRegions = opts.DisableScrollRegions
	e.renderer.SyncOutput = opts.SyncOutput && initialCaps.SyncOutput
	e.renderer.SyncHold = initialCaps.SyncHold
	e.renderer.Now = e.clock.Now

	// Components using UseFocus subscribe to focus changes and re-render on their own. The
	// root refresh keeps code that reads ActiveFocusID during render up to date as well.
	e.focus = NewFocusManager(func() {
		e.scheduleRootRefresh()
	})

	container := layout.NewNode(layout.KindBox, "Viewport")
	container.Style.FlexDirection = style.Column
	container.Style.Width = style.Cells(w)
	container.Style.Height = style.Cells(h)

	e.reconciler = fiber.NewReconciler(container, e)
	e.reconciler.SetStrictMode(opts.StrictMode)
	e.reconciler.SetOnSchedule(func(_ fiber.Lanes) {
		e.wake()
	})
	e.reconciler.SetShouldYield(func() bool {
		return e.events.pending() > 0
	})

	// Mount the root wrapper (provides ThemeContext and the optional DevTools Portal). It adds
	// no ErrorBoundary: an error no boundary of the application catches is fatal.
	e.reconciler.Render(e.buildRootElement())
	return e, nil
}

// buildRootElement wraps the user's app in rootShellComponent, the shell that provides
// ThemeContext and, while DevTools is open, its overlay Portal. The shell reads the theme and
// the DevTools state from the Engine when it renders, so scheduleRootRefresh re-renders it
// whenever either changes. It is a package-level function, which keeps its Fiber TypeID - and
// with it the whole mounted application below - stable across those re-renders.
func (e *Engine) buildRootElement() vdom.Node {
	return fiber.FC(rootShellComponent, e)
}

func rootShellComponent(c *fiber.Ctx, e *Engine) vdom.Node {
	e.mu.Lock()
	th := e.theme
	dtOpen := e.devToolsOpen && e.opts.EnableDevTools
	dtFactory := e.opts.DevToolsFactory
	e.mu.Unlock()

	var children []vdom.Node
	if e.rootFn != nil {
		children = append(children, fiber.FC0(e.rootFn))
	}
	if dtOpen && dtFactory != nil {
		children = append(children, vdom.Portal(vdom.PortalProps{ZIndex: 9999, DevTools: true}, dtFactory(e)))
	}
	return vdom.Provider(fiber.ThemeContext, th, children...)
}

// RunContext starts the multi-goroutine terminal application and blocks until Quit
// or until ctx is cancelled.
func (e *Engine) RunContext(ctx context.Context) error {
	if ctx == nil {
		return e.Run()
	}
	if err := ctx.Err(); err != nil {
		e.abortStart()
		return err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			e.Quit()
		case <-done:
		}
	}()
	err := e.Run()
	if err == nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// Run starts the full multi-goroutine terminal application and blocks until Quit.
//
// When Run returns, the engine is shut down and its terminal closed. When a panic leaves Run
// instead (an error no ErrorBoundary caught), the engine is shut down as well - nothing of it
// keeps running and the terminal's modes are restored - but the terminal is left open: code
// that recovers the panic can still use it to report the failure, and must close it.
func (e *Engine) Run() error {
	defer e.runDoneOnce.Do(func() { close(e.runDone) })
	e.loopActive.Store(true)
	defer e.loopActive.Store(false)
	if gate, ok := e.term.(term.OutputGate); ok && !e.opts.Headless {
		gate.GateOutputOnSuspend()
	}
	if !e.opts.Headless {
		if err := e.term.EnterRaw(); err != nil {
			e.abortStart()
			return err
		}
		defer func() {
			_ = e.term.Restore()
		}()
		if e.opts.Title != "" {
			_ = e.term.SetTitle(e.opts.Title)
		}
	}

	// A panic on its way out of the loop (a component outside any ErrorBoundary, an event
	// handler) passes the shutdown the loop ends with. It is the caller's to recover - a server
	// that runs an engine per session stays up when a session crashes - so the engine it leaves
	// behind is torn down all the same: flusher, effect runner, workers and timers stop, the
	// tree's effects are cleaned up and the terminal's modes are restored. Only closing the
	// terminal is left to the caller (see teardown), which also ends the input reader.
	defer func() {
		if !e.tornDown {
			e.Quit()
			e.teardown(true)
		}
	}()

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
		e.processEvents(earlyEvents)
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

	// The frame rate is a cap: work that arrives less than a frame interval after the last
	// frame began waits out the rest of it on this timer (an idle loop has no ticker running),
	// so a state that changes every 2ms, or a widget that reports back from its own paint,
	// costs TargetFPS frames a second and not one per change.
	var paceTimer *time.Timer
	var paceCh <-chan time.Time
	pace := func(wait time.Duration) {
		if paceCh != nil {
			return
		}
		if paceTimer == nil {
			paceTimer = time.NewTimer(wait)
		} else {
			paceTimer.Reset(wait)
		}
		paceCh = paceTimer.C
	}
	defer func() {
		if paceTimer != nil {
			paceTimer.Stop()
		}
	}()

	drainStaleTick := func() {
		if ticker != nil {
			ticker.Reset(frameInterval)
			select {
			case <-tickCh:
			default:
			}
		}
	}

	// backgroundCommitted is set once the loop has committed low-priority work ahead of the
	// frame tick, and cleared by the next tick or input: background commits are paced to the
	// frame rate just like everything else that paints.
	backgroundCommitted := false

	for {
		active := e.hasPendingActivity()
		switch {
		case paceCh != nil:
			// the pace timer paints what is pending
		case active:
			startTicker()
		default:
			// 0% IDLE CPU: sleep completely until an input event or state update arrives!
			stopTicker()
		}

		// Work ahead: a concurrent render that ran out of its time slice, or transition / idle /
		// hidden-Activity work that is waiting, uses the time until the next frame tick instead
		// of sleeping through it. Each slice still yields the moment input arrives, and a due
		// tick, queued input or shutdown always goes first.
		if e.canWorkAhead(backgroundCommitted) && len(tickCh) == 0 {
			select {
			case <-e.quitCh:
				e.shutdown()
				return nil
			default:
			}
			if flushed, flushDur := e.stepFrame(0); flushed {
				lastFrameDone = time.Now()
				lastFlushDur = flushDur
				backgroundCommitted = true
			}
			continue
		}

		select {
		case <-e.quitCh:
			e.shutdown()
			return nil

		case <-e.flushDoneCh:
			// PTY finished draining the in-flight frame: paint the work that piled up behind a
			// slow write at once. Behind a fast one it waits for its frame like any other.
			e.processQueuedEvents(frameInterval)
			if e.hasPendingActivity() {
				now := time.Now()
				if wait := frameInterval - now.Sub(lastTick); wait > 0 {
					if ticker == nil {
						pace(wait)
					}
					continue
				}
				if flushed, flushDur := e.stepFrame(now.Sub(lastTick)); flushed {
					lastFrameDone = time.Now()
					lastFlushDur = flushDur
					drainStaleTick()
				}
				lastTick = now
			}

		case <-e.events.ready:
			backgroundCommitted = false
			urgent := e.processQueuedEvents(frameInterval)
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
				if wait := frameInterval - now.Sub(lastTick); wait > 0 && !lastFrameDone.IsZero() {
					pace(wait)
					continue
				}
				if flushed, flushDur := e.stepFrame(0); flushed {
					lastFrameDone = time.Now()
					lastFlushDur = flushDur
					drainStaleTick()
				}
				lastTick = now
			}

		case now := <-paceCh:
			paceCh = nil
			if e.flushInFlight.Load() > 0 {
				continue // flushDoneCh takes it from here
			}
			e.processQueuedEvents(frameInterval)
			if flushed, flushDur := e.stepFrame(now.Sub(lastTick)); flushed {
				lastFrameDone = time.Now()
				lastFlushDur = flushDur
			}
			lastTick = now

		case now := <-tickCh:
			backgroundCommitted = false
			if e.flushInFlight.Load() > 0 {
				continue
			}
			dt := now.Sub(lastTick)
			lastTick = now
			e.processQueuedEvents(frameInterval)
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

// canWorkAhead reports whether the render loop should keep reconciling right now instead of
// waiting for the next frame tick.
func (e *Engine) canWorkAhead(backgroundCommitted bool) bool {
	if e.flushInFlight.Load() > 0 || e.events.pending() > 0 {
		return false
	}
	if e.reconciler.HasYieldedWork() {
		return true
	}
	return !backgroundCommitted && e.reconciler.HasOnlyBackgroundWork()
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
			if !e.abandoned.Load() {
				e.termWriteMu.Lock()
				_, _ = e.term.Write(b)
				e.termWriteMu.Unlock()
			}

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

// abortStart tears down an engine whose render loop is never going to run: RunContext was
// handed a context that is already cancelled, or the terminal could not be put into raw mode.
// Nothing was written to the terminal, so there is nothing to restore on it; everything else is
// what shutdown does - the engine's context is cancelled (workers and timers stop), whatever
// the caller already mounted by stepping the engine is unmounted so its effects are cleaned
// up, the terminal is closed, and Run counts as finished.
func (e *Engine) abortStart() {
	e.Quit()
	e.mu.Lock()
	remoteSrv := e.remoteDevTools
	e.remoteDevTools = nil
	e.mu.Unlock()
	if remoteSrv != nil {
		_ = remoteSrv.Close()
	}
	e.cancel()
	e.workerMu.Lock()
	e.workersClosed = true
	e.workerMu.Unlock()
	waitBounded(e.workerGrace, e.workerWG.Wait)
	waitBounded(e.unmountGrace, e.reconciler.Unmount)
	_ = e.term.Close()
	e.runDoneOnce.Do(func() { close(e.runDone) })
}

func (e *Engine) shutdown() { e.teardown(false) }

// teardown is the end of Run: everything the engine started is stopped and the terminal is
// given back. afterPanic says that a panic is leaving Run rather than Run returning.
func (e *Engine) teardown(afterPanic bool) {
	e.tornDown = true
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
	if !e.opts.Headless && !e.abandoned.Load() {
		e.setMouseShape(style.MouseShapeAuto) // the shell gets the terminal's own pointer back
		e.termWriteMu.Lock()
		_ = e.renderer.ClearGraphics(e.term)
		e.termWriteMu.Unlock()
	}
	e.cancel()
	// The user gets the terminal back before any more user code runs: modes reset, alternate
	// screen left. The transport itself stays open until the cleanups below have run, so that
	// a cleanup can still put the window title back or set the clipboard - also over SSH or a
	// WebSocket, where closing the terminal ends the session.
	if !e.opts.Headless && !e.abandoned.Load() {
		_ = e.term.Restore()
	}

	// From here on only user code is left: background workers and the effect runner (their
	// contexts are cancelled), then effect cleanups. All of it gets a fair chance to finish,
	// but none of it may keep the application from exiting - a task that ignores its context
	// or a cleanup that blocks is abandoned once its grace period is over.
	e.workerMu.Lock()
	e.workersClosed = true
	e.workerMu.Unlock()
	waitBounded(e.workerGrace, e.workerWG.Wait)
	unmount := e.reconciler.Unmount
	if afterPanic {
		// The tree is in whatever state the panic left it in. A cleanup that panics over it
		// must not turn a panic the caller can recover into one nobody can (it would be
		// raised on the goroutine waitBounded starts).
		unmount = func() {
			defer func() { _ = recover() }()
			e.reconciler.Unmount()
		}
	}
	waitBounded(e.unmountGrace, unmount)
	if afterPanic {
		// The terminal's modes are restored; the transport stays open for whoever recovers
		// the panic. It is their only way to tell the other end what happened (an exit
		// status over SSH, an exit frame to a browser) before they close it.
		return
	}
	_ = e.term.Close()
}

// waitBounded runs fn and returns when it finishes or after grace, whichever comes first.
func waitBounded(grace time.Duration, fn func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// armEmergencyExit backs the double Ctrl+C escape hatch. Quit only helps while the UI goroutine
// still reaches its event loop; if it is stuck inside user code it never will. So once the
// regular shutdown has had its chance, the terminal is closed and restored from here: the
// user gets a working terminal back (and, on a local TTY, Ctrl+C that interrupts the process
// again) no matter what the application is doing.
func (e *Engine) armEmergencyExit() {
	e.emergencyOnce.Do(func() {
		go func() {
			timer := time.NewTimer(e.emergencyGrace)
			defer timer.Stop()
			select {
			case <-e.runDone:
				return
			case <-timer.C:
			}
			e.abandoned.Store(true)
			_ = e.term.Close()
			_ = e.term.Restore()
		}()
	})
}

// Step advances one deterministic frame cycle: animations -> fiber reconcile -> layout -> paint -> diff flush.
// Used both by the live VSync loop and synchronously by headless tests!
func (e *Engine) Step(dt time.Duration) {
	_, _ = e.stepFrame(dt)
}

// frameWork accumulates the reconcile and layout work done towards the next painted frame.
// A frame usually consists of one reconcile and one layout pass, but state set while laying out
// and discrete input events that arrive together each add a commit of their own before
// anything is painted.
type frameWork struct {
	committed bool
	rec       fiber.RenderStats
	layout    layout.Stats
	layoutDur time.Duration
}

// reconcile runs one reconciliation step and folds its result into the frame being prepared.
func (e *Engine) reconcile() bool {
	e.ensureTreeSnapshot()
	slice := e.opts.TimeSlice
	if e.flushing {
		slice = 0 // render to completion, however long the machine takes
	}
	committed, _ := e.reconciler.PerformWork(slice)
	st := e.reconciler.LastStats()
	w := &e.work
	if !w.committed {
		// Nothing committed for this frame yet: these are the stats to report so far.
		w.rec = st
	} else if committed {
		w.rec.RenderDuration += st.RenderDuration
		w.rec.CommitDuration += st.CommitDuration
		w.rec.UnitsProcessed += st.UnitsProcessed
		w.rec.FibersBailed += st.FibersBailed
		w.rec.Lanes |= st.Lanes
		w.rec.SlowComponents = append(w.rec.SlowComponents, st.SlowComponents...)
	}
	w.committed = w.committed || committed
	if committed && e.focus.needsRepair() {
		e.focus.repair(e.reconciler.Container(), e.reconciler.Portals())
	}
	return committed
}

// layoutFrame brings layout up to date with the committed tree (with O(1) dirty-subtree cache!).
//
// A measurement reported while laying out (HostProps.OnLayout, UseMeasure) belongs to THIS
// frame: state it sets is committed and laid out again before anything is painted, so a
// component that positions itself from its measured size never shows one frame of its
// unmeasured layout first. The pass count is bounded; a layout that keeps changing its own
// measurements simply continues on the next frame.
func (e *Engine) layoutFrame() {
	layoutStart := time.Now()
	e.mu.Lock()
	w, h := e.width, e.height
	e.mu.Unlock()
	container := e.reconciler.Container()
	runLayout := func() {
		container.Style.Width = style.Cells(w)
		container.Style.Height = style.Cells(h)
		ls := layout.ComputeLayout(container, w, h)
		e.work.layout.NodesVisited += ls.NodesVisited
		e.work.layout.NodesSkipped += ls.NodesSkipped
		overlayH := h
		if e.opts.Inline {
			overlayH = e.fitInlineBlock(container, h)
		}
		for _, p := range e.reconciler.Portals() {
			ps := layout.ComputePortalLayout(p, w, overlayH)
			e.work.layout.NodesVisited += ps.NodesVisited
			e.work.layout.NodesSkipped += ps.NodesSkipped
		}
	}
	e.reconciler.RunWithUrgentLane(runLayout)
	for pass := 0; pass < maxLayoutPasses && e.reconciler.HasPendingUrgentWork(); pass++ {
		if !e.reconcile() {
			break
		}
		e.reconciler.RunWithUrgentLane(runLayout)
	}
	e.work.layoutDur += time.Since(layoutStart)
}

// fitInlineBlock sizes the inline block to the content that was just laid out: it is as tall
// as the application's root content (at least one row, at most the terminal), so an inline
// program occupies only the lines it needs below the prompt and grows or shrinks with its
// content. It returns the block height, which is also the viewport overlays are laid out in.
func (e *Engine) fitInlineBlock(container *layout.Node, maxRows int) int {
	rows := 0
	for _, ch := range container.Children {
		if bottom := ch.Rect.Y + ch.Rect.H; bottom > rows {
			rows = bottom
		}
	}
	rows = max(1, min(rows, maxRows))
	e.renderer.SetInlineHeight(rows)
	return rows
}

// flushDiscreteUpdates commits the urgent updates of the input event that was just dispatched
// and lays the result out, without painting. Input events that arrive together (fast typing,
// key repeat during a slow frame, a paste on a terminal without bracketed paste) are still
// handled one at a time: every handler runs against the state, the event handlers and the
// geometry its predecessor left behind, never against a render from before it. The frame is
// painted once, after the whole batch.
func (e *Engine) flushDiscreteUpdates() {
	if !e.reconciler.HasPendingUrgentWork() {
		return
	}
	if e.reconcile() {
		e.layoutFrame()
		if e.opts.Headless {
			e.reconciler.FlushPassiveEffects()
		}
	}
}

func (e *Engine) stepFrame(dt time.Duration) (flushed bool, flushDur time.Duration) {
	frameStart := time.Now()

	// Act on graphics error replies before painting: a lost terminal image store is re-uploaded
	// by this very frame.
	e.healGraphics()

	// Step active animations (UseSpring, etc.).
	if dt > 0 {
		e.stepAnimations(dt)
	}

	// Reconcile Fiber tree (synchronous for urgent lanes, time-sliced for transitions).
	e.reconcile()

	e.mu.Lock()
	forceFull := e.forceFull
	needFrame := e.needFrame
	e.forceFull, e.needFrame = false, false
	th := e.theme
	hl := e.highlightRect
	paintFlashing := e.paintFlashing
	captureSnap := e.devToolsOpen || e.commitProfiling || e.remoteDevTools != nil
	e.mu.Unlock()

	if !e.work.committed && !forceFull && !needFrame {
		return false, 0
	}

	e.layoutFrame()

	work := e.work
	e.work = frameWork{}
	committed := work.committed
	recStats := work.rec
	layoutStats := work.layout
	layoutDur := work.layoutDur
	recordCommit := committed && captureSnap
	container := e.reconciler.Container()
	portals := e.reconciler.Portals()

	// Paint pass into back CellBuffer (exposing active Caps for unified Canvas graphics).
	paintStart := time.Now()
	if forceFull {
		e.renderer.Back.ExternalDirty = true
	}
	e.renderer.Back.Caps = e.Capabilities()
	// A full-screen application paints the theme's canvas behind everything. An inline block
	// sits in the user's own terminal, between their other output: it keeps the terminal's
	// background unless the application gives its content one.
	baseBG := style.Default
	if th != nil && th.Canvas.IsSet() && !e.opts.Inline {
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
				// The tooltip is drawn over the finished frame; it tells the buffer which cells
				// it covers, and the next frame repaints those.
				layout.PaintOverflowTooltip(e.renderer.Back, e.overflowTarget.Rect, e.overflowTarget.DisplayText(), th)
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
		CellsPainted:  paintRes.CellsPainted,
		RowsScrolled:  diffStats.RowsScrolled,
		BytesWritten:  diffStats.BytesWritten,
		LayoutVisited: layoutStats.NodesVisited,
		LayoutSkipped: layoutStats.NodesSkipped,
		UnitsWorked:   recStats.UnitsProcessed,
		FibersBailed:  recStats.FibersBailed,
		Interrupted:   recStats.Interrupted,
	}, recStats.SlowComponents)

	if captureSnap {
		treeSnap := e.reconciler.Snapshot()
		e.mu.Lock()
		e.lastTreeSnap = treeSnap
		e.mu.Unlock()
		if recordCommit {
			if flameRoot, appRendered := BuildFlameTree(treeSnap); flameRoot != nil && appRendered {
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
	} else if !e.loopActive.Load() {
		// (Under Run a snapshot is only ever taken on request, and is kept for the next one.)
		e.mu.Lock()
		e.lastTreeSnap = nil
		e.mu.Unlock()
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

// maxLayoutPasses bounds how often one frame re-renders for state set by its own layout pass.
const maxLayoutPasses = 4

const (
	// graphicsHealDebounce is the minimum interval between two reply-driven re-uploads of the
	// terminal's image store.
	graphicsHealDebounce = 250 * time.Millisecond
	// maxQueuedGraphicsErrors bounds the error replies remembered between two frames.
	maxQueuedGraphicsErrors = 1024
)

// queueGraphicsReply records a Kitty graphics reply to one of the renderer's own commands. Such
// replies are protocol traffic, never user input: they are consumed here and only ever reach
// the renderer. Safe to call from any goroutine.
func (e *Engine) queueGraphicsReply(ev term.KittyGraphicsEvent) {
	if ev.OK || ev.ID <= 0 {
		return
	}
	e.mu.Lock()
	if len(e.gfxErrIDs) < maxQueuedGraphicsErrors {
		e.gfxErrIDs = append(e.gfxErrIDs, uint32(ev.ID))
	}
	e.mu.Unlock()
	e.wake()
}

// healGraphics hands queued graphics error replies to the renderer and, when they show that the
// terminal no longer stores an image the renderer relies on (the user cleared the terminal's
// scrollback, a storage quota evicted it, ...), invalidates the renderer's view of the terminal
// image store and forces a redraw so this frame uploads everything again. Heals are debounced,
// and the renderer itself stops retrying an image the terminal keeps refusing, so a
// misbehaving terminal can never cause a redraw loop. Runs on the render goroutine.
func (e *Engine) healGraphics() {
	e.mu.Lock()
	ids := e.gfxErrIDs
	e.gfxErrIDs = nil
	due := e.gfxHealDue
	e.gfxHealDue = false
	e.mu.Unlock()
	if due {
		// The debounce timer has fired: none is pending any more. Whatever this frame decides
		// - nothing left to heal, or (with a Clock whose timers run ahead of its Now) a heal
		// that is still not due - the next deferral has to arm a timer of its own, or the loss
		// would stay pending with nothing left to wake the loop for it.
		e.gfxHealArmed = false
	}

	for _, id := range ids {
		e.renderer.ReportGraphicsError(id)
	}
	if !e.renderer.GraphicsLossPending() {
		return
	}

	now := e.clock.Now()
	if e.gfxHealed {
		if wait := graphicsHealDebounce - now.Sub(e.gfxHealAt); wait > 0 {
			if !e.gfxHealArmed {
				e.gfxHealArmed = true
				e.clock.AfterFunc(wait, func() {
					e.mu.Lock()
					e.gfxHealDue = true
					e.mu.Unlock()
					e.wake()
				})
			}
			return
		}
	}
	e.gfxHealed, e.gfxHealAt, e.gfxHealArmed = true, now, false
	e.renderer.InvalidateGraphics()
	e.mu.Lock()
	e.forceFull = true
	e.mu.Unlock()
}

// InjectEvent synchronously delivers an event on UrgentLane (used by headless test harness).
func (e *Engine) InjectEvent(ev term.Event) {
	e.reconciler.RunWithUrgentLane(func() {
		// Like live input: the event sees the state every earlier event left behind, even when
		// no frame was stepped in between.
		e.flushDiscreteUpdates()
		e.handleEvent(ev)
	})
}

// FlushSync runs reconciliation, layout, paint, and passive effects until quiescent (for headless tests).
// Renders that would normally be spread over several frames in time slices are finished in
// one, so what is on screen afterwards does not depend on how fast the machine is. The loop
// is for updates that effects and layout callbacks schedule in turn.
func (e *Engine) FlushSync() {
	e.flushing = true
	defer func() { e.flushing = false }()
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
		defer close(readCh)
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
	stalled := false // The render loop stopped taking input (see push)

	push := func(ev term.Event) {
		// Replies to the renderer's own Kitty graphics commands are consumed right at the input
		// boundary: a burst of them (one per failed placement) must neither crowd real input
		// out of the event queue nor ever be mistaken for keys.
		if ge, ok := ev.(term.KittyGraphicsEvent); ok && ge.ID > 0 && kitty.IsStoreImageID(uint32(ge.ID)) {
			e.queueGraphicsReply(ge)
			return
		}
		// Emergency double Ctrl+C escape hatch right at the input boundary:
		// guarantees a buggy user component can NEVER trap the terminal!
		if ke, ok := ev.(term.KeyEvent); ok && ke.Matches("ctrl+c") {
			now := time.Now()
			if now.Sub(lastCtrlC) < 400*time.Millisecond {
				e.Quit()
				e.armEmergencyExit()
				return
			}
			lastCtrlC = now
		}
		if _, ok := ev.(term.ResizeEvent); ok {
			e.events.push(ev) // folds into a queued resize; never worth holding the reader up
			return
		}
		// Queue the event, waiting while the render loop is behind: the reader then stops
		// reading the terminal and the sender is slowed down by the transport. A render loop
		// that takes nothing at all for inputStallPatience is not slow but stuck (in user
		// code); from then on input that does not fit is dropped until it comes back, so this
		// goroutine keeps reading and can still see the emergency double Ctrl+C above.
		patience := e.inputStallPatience
		if stalled {
			patience = 0
		}
		stalled = !e.events.offer(ev, e.quitCh, patience)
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

		case chunk, ok := <-readCh:
			if escTimer != nil {
				escTimer.Stop()
				escCh = nil
			}
			if !ok {
				if parser.HasPendingEscape() {
					for _, ev := range parser.Feed(nil, true) {
						push(ev)
					}
				}
				e.Quit()
				return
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

// processQueuedEvents dispatches queued events in arrival order and reports whether any of them
// was discrete (non-motion) input, which should be painted immediately. With a budget, it stops
// once that much time has been spent and leaves the rest queued (the queue stays signalled):
// under a flood of input - a huge paste on a terminal without bracketed paste, a file piped
// into stdin, a fast remote peer - the screen keeps being painted between slices instead of
// freezing until all of it has been handled.
func (e *Engine) processQueuedEvents(budget time.Duration) (urgent bool) {
	if e.events.pending() == 0 {
		return false
	}
	var deadline time.Time
	if budget > 0 {
		deadline = time.Now().Add(budget)
	}
	e.reconciler.RunWithUrgentLane(func() {
		for {
			ev, ok := e.events.pop()
			if !ok {
				return
			}
			if !isMotion(ev) {
				urgent = true
			}
			// Whatever earlier input changed is committed before this event is dispatched,
			// including input from a previous slice whose frame is still waiting to be painted.
			e.flushDiscreteUpdates()
			e.handleEvent(ev)
			if budget > 0 && e.events.pending() > 0 && !time.Now().Before(deadline) {
				e.events.signal()
				return
			}
		}
	})
	return urgent
}

// processEvents dispatches a batch of queued events (floods of pointer motion and resizes were
// already collapsed into their latest value when they were queued).
// Returns true if any event in the batch is discrete/urgent (non-motion) and should paint immediately.
func (e *Engine) processEvents(batch []term.Event) bool {
	if len(batch) == 0 {
		return false
	}
	urgent := false
	for _, ev := range batch {
		if !isMotion(ev) {
			urgent = true
			break
		}
	}
	e.reconciler.RunWithUrgentLane(func() {
		for _, ev := range batch {
			// Whatever earlier input changed is committed before this event is dispatched,
			// including input from a previous batch whose frame is still waiting to be painted.
			e.flushDiscreteUpdates()
			e.handleEvent(ev)
		}
	})
	return urgent
}

// acknowledgeResume reopens a terminal that holds output back across a suspend (term.OutputGate).
// It is called once the renderer has been told that the screen it drew is gone, so the next
// frame is a full one; frames encoded before that are still discarded by the terminal, which is
// why the flusher is given a moment to get rid of the one it may be holding.
func (e *Engine) acknowledgeResume() {
	gate, ok := e.term.(term.OutputGate)
	if !ok {
		return
	}
	for deadline := time.Now().Add(100 * time.Millisecond); e.flushInFlight.Load() > 0 && time.Now().Before(deadline); {
		time.Sleep(100 * time.Microsecond)
	}
	gate.ResumeOutput()
}

func (e *Engine) handleEvent(ev term.Event) {
	if ge, ok := ev.(term.KittyGraphicsEvent); ok && ge.ID > 0 && kitty.IsStoreImageID(uint32(ge.ID)) {
		// A reply to one of the renderer's image commands, not a capability probe answer.
		e.queueGraphicsReply(ge)
		return
	}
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

		if e.opts.Inline {
			// The block keeps its own height; the next layout refits it to the new width.
			if ev.Resumed {
				e.renderer.ResetInline()
			}
			e.renderer.Resize(ev.Width, e.renderer.Back.Height)
		} else {
			e.renderer.Resize(ev.Width, ev.Height)
		}
		if ev.Resumed {
			e.acknowledgeResume()
		}
		e.reconciler.Container().MarkDirty()
		r := term.Rect{W: ev.Width, H: ev.Height}
		for _, s := range subs {
			s.fn(r)
		}
		e.scheduleRootRefresh()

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

		// 0. Capture subscribers (UseKeyCapture), newest first: a key whose meaning is settled
		// before it is anybody's input - the one that continues a keymap's chord in progress -
		// is taken here, ahead of the focused element.
		var captures []keySub
		e.mu.Lock()
		for _, s := range e.keySubs {
			if s.capture {
				captures = append(captures, s)
			}
		}
		e.mu.Unlock()
		for i := len(captures) - 1; i >= 0 && !syn.PropagationStopped(); i-- {
			captures[i].fn(syn)
		}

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
		if focusedNode == nil {
			focusedNode = unfocusedPasteTarget(e.reconciler.Container(), e.reconciler.Portals())
		}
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
		// off its narrow 1-cell column! Guard against nodes unmounted mid-drag.
		e.mu.Lock()
		captured := e.capturedNode
		e.mu.Unlock()
		if captured != nil && !isNodeMounted(e.reconciler.Container(), e.reconciler.Portals(), captured) {
			captured = nil
			e.mu.Lock()
			e.capturedNode = nil
			e.mu.Unlock()
		}
		// The pointer takes the shape of what it is over; during a drag, of what is dragged,
		// and what was hovered when the drag began stays hovered until it ends.
		if captured != nil {
			e.showMouseShape(captured)
		} else {
			e.moveHover(hitTarget, ev)
			e.showMouseShape(hitTarget)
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
			if captured != nil {
				// The drag is over: hover and pointer shape follow the pointer again, starting
				// with where it is right now. A terminal reports no motion for a pointer that
				// is simply released, so waiting for the next move could leave the element
				// under it unhovered, and the dragged element's pointer shape on screen,
				// indefinitely.
				e.moveHover(hitTarget, ev)
				e.showMouseShape(hitTarget)
			}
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

// showMouseShape gives the mouse pointer the shape that n asks for: the Style.MouseShape of n
// or of its nearest ancestor that sets one, the terminal's own pointer otherwise. Nothing is
// written unless the shape changes, and nothing at all on a terminal without pointer shapes.
func (e *Engine) showMouseShape(n *layout.Node) {
	shape := style.MouseShapeAuto
	for cur := n; cur != nil; cur = cur.Parent {
		if cur.Style.MouseShape != style.MouseShapeAuto {
			shape = cur.Style.MouseShape
			break
		}
	}
	e.setMouseShape(shape)
}

func (e *Engine) setMouseShape(shape style.MouseShape) {
	if shape == e.mouseShape {
		return
	}
	caps := e.Capabilities()
	if !caps.MouseShapes {
		return
	}
	e.mouseShape = shape
	e.termWriteMu.Lock()
	_, _ = io.WriteString(e.term, term.FormatMouseShape(shape, caps.MouseShapeX11Names()))
	e.termWriteMu.Unlock()
}

// moveHover records next as the node under the pointer and delivers the leave / enter events
// of the move. Render goroutine only.
//
// The node hovered so far may have been unmounted since the pointer last moved. It gets no
// OnMouseLeave then - its handlers belong to a component that is gone - and the move is
// treated as starting from its nearest ancestor that is still mounted (the hover path is
// remembered for this: an unmounted node no longer links to what it was attached to). The
// ancestors the pointer is still inside are thereby neither left nor entered a second time,
// and the ones it did leave still hear about it.
func (e *Engine) moveHover(next *layout.Node, ev term.MouseEvent) {
	e.mu.Lock()
	prev := e.hoveredNode
	e.hoveredNode = next
	e.mu.Unlock()

	if prev != next {
		if prev != nil {
			root, portals := e.reconciler.Container(), e.reconciler.Portals()
			if !isNodeMounted(root, portals, prev) {
				prev = nil
				for _, anc := range e.hoverPath {
					if isNodeMounted(root, portals, anc) {
						prev = anc
						break
					}
				}
			}
		}
		if prev != next {
			e.dispatchHoverChange(prev, next, ev)
		}
	}
	// Remember the path as it is now, also when the target did not change: its ancestors may.
	clear(e.hoverPath)
	e.hoverPath = e.hoverPath[:0]
	for n := next; n != nil; n = n.Parent {
		e.hoverPath = append(e.hoverPath, n)
	}
}

// dispatchHoverChange delivers OnMouseLeave / OnMouseEnter for a pointer that moved from prev
// to next, with the semantics of DOM mouseleave / mouseenter: the events do not bubble, and an
// element that contains both the old and the new target is neither left nor entered - the
// pointer never crossed its boundary. Leave runs from the old target outwards, enter from the
// outermost newly entered element inwards.
func (e *Engine) dispatchHoverChange(prev, next *layout.Node, ev term.MouseEvent) {
	common := commonAncestor(prev, next)
	for n := prev; n != nil && n != common; n = n.Parent {
		if fn := n.Handlers.OnMouseLeave; fn != nil {
			fn(hoverEvent(ev, n))
		}
	}
	e.hoverScratch = e.hoverScratch[:0]
	for n := next; n != nil && n != common; n = n.Parent {
		e.hoverScratch = append(e.hoverScratch, n)
	}
	for i := len(e.hoverScratch) - 1; i >= 0; i-- {
		n := e.hoverScratch[i]
		if fn := n.Handlers.OnMouseEnter; fn != nil {
			fn(hoverEvent(ev, n))
		}
	}
	clear(e.hoverScratch)
}

func hoverEvent(ev term.MouseEvent, n *layout.Node) *layout.SyntheticMouseEvent {
	return &layout.SyntheticMouseEvent{
		MouseEvent:    ev,
		Target:        n,
		CurrentTarget: n,
		LocalX:        ev.X - n.ContentRect.X,
		LocalY:        ev.Y - n.ContentRect.Y,
	}
}

// commonAncestor returns the deepest node that contains both a and b (possibly one of them),
// or nil when they share none.
func commonAncestor(a, b *layout.Node) *layout.Node {
	if a == nil || b == nil {
		return nil
	}
	depth := func(n *layout.Node) int {
		d := 0
		for ; n != nil; n = n.Parent {
			d++
		}
		return d
	}
	da, db := depth(a), depth(b)
	for ; da > db; da-- {
		a = a.Parent
	}
	for ; db > da; db-- {
		b = b.Parent
	}
	for a != b {
		a, b = a.Parent, b.Parent
	}
	return a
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
		case <-e.events.ready:
			finished := false
			for _, ev := range e.events.drain() {
				if finished {
					// Input that arrived behind the last probe reply is replayed, in order.
					deferred = append(deferred, ev)
					continue
				}
				consumed, done := e.probeState.ApplyEvent(ev)
				if !consumed {
					deferred = append(deferred, ev)
				}
				finished = done
			}
			if finished {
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

	if applier, ok := e.term.(term.CapabilityApplier); ok {
		e.termWriteMu.Lock()
		applier.ApplyCapabilities(caps)
		e.termWriteMu.Unlock()
	}

	e.renderer.SyncOutput = e.opts.SyncOutput && caps.SyncOutput
	e.renderer.SyncHold = caps.SyncHold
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
		e.scheduleRootRefresh()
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
		e.needFrame = true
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
		e.needFrame = true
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
	if e.reconciler.HasPendingWork() || e.events.pending() > 0 || e.work.committed {
		return true
	}
	e.mu.Lock()
	hasAnim := len(e.animSubs) > 0
	force := e.forceFull || e.needFrame || len(e.gfxErrIDs) > 0 || e.gfxHealDue || e.treeSnapWanted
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

// scheduleRootRefresh re-renders the root shell (see buildRootElement) on SyncLane, the lane
// Reconciler.Render always uses.
func (e *Engine) scheduleRootRefresh() {
	e.reconciler.Render(e.buildRootElement())
}

// --- Public Engine inspection & control API (used by DevTools, tests, and apps) ---

// SetTheme dynamically switches the application theme at runtime.
// Calling SetTheme locks out automatic OSC 11 / Mode 2031 theme overrides.
func (e *Engine) SetTheme(th *style.Theme) {
	if th == nil {
		return
	}
	e.mu.Lock()
	if e.theme != nil && *e.theme == *th && e.manualTheme {
		e.mu.Unlock()
		return
	}
	e.theme = th
	e.manualTheme = true
	e.forceFull = true
	e.mu.Unlock()
	e.scheduleRootRefresh()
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
	if !e.opts.EnableDevTools {
		e.devToolsOpen = false
		e.mu.Unlock()
		return
	}
	e.devToolsOpen = !e.devToolsOpen
	if !e.devToolsOpen {
		e.highlightRect = nil
		if !e.commitProfiling && e.remoteDevTools == nil {
			e.lastTreeSnap = nil
		}
	}
	e.forceFull = true
	e.mu.Unlock()
	e.scheduleRootRefresh()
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
	needSnap := enabled && e.lastTreeSnap == nil
	if needSnap {
		e.forceFull = true
	}
	e.mu.Unlock()
	if needSnap {
		e.wake()
	}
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
	backdrop := back.Caps.DefaultBackdrop()
	for i := 0; i < n; i++ {
		cur := back.Cells[i]
		prev := e.flashPrevCells[i]
		e.flashPrevCells[i] = cur
		if !cur.Equal(prev) {
			cur.BG = tint.BlendOverBackdrop(cur.BG, backdrop)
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
	e.needFrame = true
	e.mu.Unlock()
	e.wake()
}

// MetricsSnapshot returns live frame timing, diff ratio, and slow-render diagnostics.
func (e *Engine) MetricsSnapshot() MetricsSnapshot {
	return e.metrics.Snapshot()
}

// FiberTreeSnapshot returns a read-only snapshot of the mounted Fiber tree for DevTools. It is
// safe to call from any goroutine.
//
// While Run is active, the Fiber tree, the layout tree and the state held in hooks belong to
// the render goroutine, and only that goroutine walks them: the snapshot returned is the one it
// captured last (at the end of every frame while DevTools or commit profiling is on, otherwise
// when a call asks for one), and it is nil until the first capture exists - a call that finds
// none requests it, so a later call gets it. Without a running render loop (Headless stepping,
// tests) the caller drives the engine itself and gets the tree as it is now.
func (e *Engine) FiberTreeSnapshot() *fiber.Snapshot {
	e.mu.Lock()
	snap := e.lastTreeSnap
	capturing := e.devToolsOpen || e.commitProfiling || e.remoteDevTools != nil
	e.mu.Unlock()
	if capturing && snap != nil {
		return snap
	}
	if !e.loopActive.Load() {
		return e.reconciler.Snapshot()
	}
	e.mu.Lock()
	e.treeSnapWanted = true
	e.mu.Unlock()
	e.wake()
	return snap
}

// VisitHostNodes calls fn with the live layout node of every mounted host element in Fiber tree
// order (Portal content included, hidden Activity content excluded) until fn returns false.
//
// Live layout nodes belong to the goroutine that renders. This is for callers that drive the
// engine themselves (Headless stepping, tests); while Run's render loop is active it visits
// nothing and returns false.
func (e *Engine) VisitHostNodes(fn func(*layout.Node) bool) bool {
	if e.loopActive.Load() {
		return false
	}
	e.reconciler.VisitHostNodes(fn)
	return true
}

// ensureTreeSnapshot captures the Fiber tree when someone is waiting for a snapshot that does
// not exist yet: a FiberTreeSnapshot call from another goroutine, DevTools that was just
// opened, a remote client that just attached. Render goroutine only.
func (e *Engine) ensureTreeSnapshot() {
	e.mu.Lock()
	need := e.treeSnapWanted ||
		((e.devToolsOpen || e.commitProfiling || e.remoteDevTools != nil) && e.lastTreeSnap == nil)
	e.treeSnapWanted = false
	e.mu.Unlock()
	if !need {
		return
	}
	snap := e.reconciler.Snapshot()
	e.mu.Lock()
	e.lastTreeSnap = snap
	e.mu.Unlock()
}

// ScreenBuffer returns the current front CellBuffer (used by testutil).
func (e *Engine) ScreenBuffer() *term.Buffer {
	return e.renderer.Front
}

// Focus returns the runtime's FocusManager for managing focus rings and spatial focus.
func (e *Engine) Focus() *FocusManager {
	return e.focus
}

// --- fiber.RuntimeServices implementation ---

// WindowSize returns the current terminal viewport rectangle.
func (e *Engine) WindowSize() term.Rect {
	e.mu.Lock()
	defer e.mu.Unlock()
	return term.Rect{W: e.width, H: e.height}
}

// SubscribeWindowSize registers fn to be invoked on terminal viewport size changes
// and returns an unsubscribe cleanup function.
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

// RegisterFocus registers focus target id with the focus manager, returning whether
// it is currently focused, a callback to request focus, and an unregister cleanup.
func (e *Engine) RegisterFocus(id string, autoFocus bool) (bool, func(), fiber.Cleanup) {
	focused := e.focus.Register(id, autoFocus)
	focusFn := func() { e.focus.SetFocus(id) }
	unreg := func() { e.focus.Unregister(id) }
	return focused, focusFn, unreg
}

// SubscribeFocus registers fn to be invoked with the new active focus ID whenever keyboard
// focus moves, and returns an unsubscribe cleanup function (implements [fiber.FocusSubscriber]).
func (e *Engine) SubscribeFocus(fn func(activeID string)) fiber.Cleanup {
	return e.focus.Subscribe(fn)
}

// ActiveFocusID returns the ID of the currently focused element, if any.
func (e *Engine) ActiveFocusID() string {
	return e.focus.Active()
}

// SetFocus moves keyboard focus to the element identified by id.
func (e *Engine) SetFocus(id string) {
	e.focus.SetFocus(id)
}

// MoveFocus moves keyboard focus geometrically in dir using computed host layout Rects.
func (e *Engine) MoveFocus(dir fiber.FocusDirection) bool {
	return e.focus.MoveSpatial(e.reconciler.Container(), e.reconciler.Portals(), dir)
}

// SubscribeKey registers a global or focus-scoped keyboard event listener and returns
// an unsubscribe cleanup function.
func (e *Engine) SubscribeKey(scopeID string, global bool, fn func(*layout.SyntheticKeyEvent)) fiber.Cleanup {
	return e.subscribeKey(keySub{scopeID: scopeID, global: global, fn: fn})
}

// SubscribeKeyCapture implements [fiber.KeyCapturer]: fn sees every key event before the
// focused element and the SubscribeKey subscribers do, the newest capture subscriber first.
func (e *Engine) SubscribeKeyCapture(fn func(*layout.SyntheticKeyEvent)) fiber.Cleanup {
	return e.subscribeKey(keySub{capture: true, fn: fn})
}

func (e *Engine) subscribeKey(sub keySub) fiber.Cleanup {
	id := e.subSeq.Add(1)
	sub.id = id
	e.mu.Lock()
	e.keySubs = append(e.keySubs, sub)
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

// RegisterAnimation registers a frame-driven animation callback and returns a cleanup
// function to stop it.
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

// SpawnWorker executes fn inside a supervised background goroutine canceled on ctx
// cancellation or engine shutdown.
func (e *Engine) SpawnWorker(ctx context.Context, fn func(context.Context)) {
	// A WaitGroup must not be added to while it is being waited on from zero, and workers are
	// started from any goroutine at any time - including while shutdown waits for the ones it
	// has. From that point on a new worker still runs (its context is already cancelled, so it
	// returns at once), but shutdown no longer waits for it.
	e.workerMu.Lock()
	tracked := !e.workersClosed
	if tracked {
		e.workerWG.Add(1)
	}
	e.workerMu.Unlock()
	go func() {
		if tracked {
			defer e.workerWG.Done()
		}
		defer func() {
			_ = recover()
		}()
		merged, cancel := context.WithCancel(e.baseCtx)
		defer cancel()
		if ctx != nil {
			stop := context.AfterFunc(ctx, cancel)
			defer stop()
		}
		fn(merged)
	}()
}

// Clock returns the active [fiber.Clock] used by timers and time-based hooks.
func (e *Engine) Clock() fiber.Clock {
	return e.clock
}

// Capabilities returns the negotiated or simulated [term.Capabilities].
func (e *Engine) Capabilities() term.Capabilities {
	if cp, ok := e.term.(term.CapabilityProvider); ok {
		return cp.Capabilities()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.caps
}

// SetTitle updates the host terminal window title.
func (e *Engine) SetTitle(title string) {
	e.termWriteMu.Lock()
	_ = e.term.SetTitle(title)
	e.termWriteMu.Unlock()
}

// CopyClipboard writes text to the terminal clipboard and caches it as a local fallback.
func (e *Engine) CopyClipboard(text string) {
	e.mu.Lock()
	e.lastClipboard = text
	e.hasClipboard = true
	e.mu.Unlock()
	e.termWriteMu.Lock()
	_ = e.term.CopyClipboard(text)
	e.termWriteMu.Unlock()
}

// ReadClipboard retrieves the clipboard contents from the terminal backend or fallback cache.
func (e *Engine) ReadClipboard() (string, bool) {
	if r, ok := e.term.(term.ClipboardReader); ok {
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

// Reconciler returns the engine's underlying Fiber reconciler for internal inspection.
func (e *Engine) Reconciler() *fiber.Reconciler { return e.reconciler }

// Quit initiates a clean, idempotent shutdown of the engine event loop.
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

// Now returns the current OS wall-clock time.
func (c *engineRealClock) Now() time.Time { return time.Now() }

// AfterFunc schedules fn to run once after duration d unless stopped or engine shuts down.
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

// Every schedules fn to run repeatedly every duration d in a supervised worker.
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

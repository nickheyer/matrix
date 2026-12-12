package matrix

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// Clock abstracts wall-clock time and scheduled timers so time-dependent UI logic can be
// driven deterministically in tests (see package tests/utils).
type Clock interface {
	// Now returns the current clock time.
	Now() time.Time
	// AfterFunc schedules fn to run once after d and returns an idempotent stop Cleanup.
	AfterFunc(d time.Duration, fn func()) Cleanup
	// Every schedules fn to run repeatedly every d (d > 0) until the returned Cleanup is called.
	Every(d time.Duration, fn func()) Cleanup
}

type options struct {
	Terminal                Terminal
	Clock                   Clock
	TargetFPS               int
	TimeSlice               time.Duration
	Theme                   *Theme
	AutoTheme               bool
	DarkTheme               *Theme
	LightTheme              *Theme
	Title                   string
	SyncOutput              bool
	Inline                  bool
	DisableProbe            bool
	ProbeTimeout            time.Duration
	SpatialNavigation       bool
	StrictMode              bool
	DisableOverflowTooltips bool
	DisableScrollRegions    bool
	BlitQuality             BlitQuality
	ColorTolerance          uint8
	MaxInFlightFrames       int
	FramePacingSet          bool
	MaxFrameBytes           int
	MaxFrameBytesSet        bool
	OnFrameStats            func(FrameStats)
}

// FrameStats reports per-frame timing, layout, paint, and terminal flush telemetry.
type FrameStats struct {
	// ReconcileDuration is the time spent in React fiber reconciliation and commit for the frame.
	ReconcileDuration time.Duration
	// LayoutDuration is the time spent computing flexbox/grid layout for the frame.
	LayoutDuration time.Duration
	// PaintDuration is the time spent painting host nodes into the back buffer for the frame.
	PaintDuration time.Duration
	// DiffDuration is the time spent diffing buffers and encoding terminal escape sequences.
	DiffDuration time.Duration
	// FlushDuration is the wall-clock duration of the terminal write for the frame.
	FlushDuration time.Duration
	// BytesWritten is the number of encoded bytes emitted to the terminal for the frame.
	BytesWritten int
	// LayoutVisited is the number of host nodes visited during layout (0 when layout was skipped).
	LayoutVisited int
	// CanvasOnlyPaint reports whether the frame took the incremental canvas-only damage fast path.
	CanvasOnlyPaint bool
	// SkippedFrames is the number of frame ticks skipped due to terminal flush backpressure since the previous frame.
	SkippedFrames int
	// TerminalRTT is the end-to-end terminal round-trip latency measured from frame write to in-band
	// DSR acknowledgment (CSI 5 n / CSI 0 n), or 0 when in-band pacing is inactive or unsupported.
	TerminalRTT time.Duration
	// FramesInFlight is the number of frames currently unacknowledged by the terminal after emitting this frame.
	FramesInFlight int
	// EffectiveBlitQuality is the concrete [BlitQuality] applied to this frame (resolving [BlitAuto]).
	EffectiveBlitQuality BlitQuality
}

const defaultMaxFrameBytes = 48 * 1024

func defaultOptions() options {
	return options{
		TargetFPS:         60,
		TimeSlice:         4 * time.Millisecond,
		Theme:             &TokyoNight,
		DarkTheme:         &TokyoNight,
		LightTheme:        &GitHubLight,
		SyncOutput:        true,
		ProbeTimeout:      defaultProbeTimeout,
		MaxInFlightFrames: 1,
		MaxFrameBytes:     defaultMaxFrameBytes,
	}
}

// Option configures a [Root] passed to [Run], [RunContext], or [CreateRoot].
type Option func(*options)

// WithTheme sets the active theme.
func WithTheme(t *Theme) Option { return func(o *options) { o.Theme = t } }

// WithAutoTheme picks the dark or light theme from the terminal's background (OSC 11) and
// follows live color-scheme changes (DEC mode 2031). A nil theme keeps [TokyoNight] (dark) or
// [GitHubLight] (light).
func WithAutoTheme(dark, light *Theme) Option {
	return func(o *options) {
		o.AutoTheme = true
		if dark != nil {
			o.DarkTheme = dark
		}
		if light != nil {
			o.LightTheme = light
		}
	}
}

// WithTitle sets the terminal window title on startup.
func WithTitle(title string) Option { return func(o *options) { o.Title = title } }

// WithFPS sets the target frame rate cap (default 60).
func WithFPS(fps int) Option { return func(o *options) { o.TargetFPS = fps } }

// WithTimeSlice sets how long a concurrent transition render may run before yielding to input.
func WithTimeSlice(d time.Duration) Option { return func(o *options) { o.TimeSlice = d } }

// WithInlineMode renders an auto-sizing interactive block below the shell prompt instead of on
// the alternate screen.
func WithInlineMode() Option { return func(o *options) { o.Inline = true } }

// WithTerminal runs on a custom [Terminal] backend (for SSH, WebSockets, or headless tests).
func WithTerminal(t Terminal) Option { return func(o *options) { o.Terminal = t } }

// WithClock replaces the runtime [Clock].
func WithClock(clk Clock) Option { return func(o *options) { o.Clock = clk } }

// WithoutSyncOutput disables DEC mode 2026 synchronized output framing.
func WithoutSyncOutput() Option { return func(o *options) { o.SyncOutput = false } }

// WithoutProbe skips the startup terminal capability probe.
func WithoutProbe() Option { return func(o *options) { o.DisableProbe = true } }

// WithProbeTimeout bounds the startup terminal capability probe duration.
func WithProbeTimeout(d time.Duration) Option { return func(o *options) { o.ProbeTimeout = d } }

// WithSpatialNavigation enables Alt+Arrow geometric focus movement.
func WithSpatialNavigation() Option { return func(o *options) { o.SpatialNavigation = true } }

// WithStrictMode double-invokes render functions and effects to expose impure components.
func WithStrictMode() Option { return func(o *options) { o.StrictMode = true } }

// WithoutOverflowTooltips disables the hover tooltip that reveals truncated text.
func WithoutOverflowTooltips() Option { return func(o *options) { o.DisableOverflowTooltips = true } }

// WithoutScrollRegions makes the renderer rewrite scrolled rows instead of using VT102 scroll
// margins, for terminals that mishandle DECSTBM.
func WithoutScrollRegions() Option { return func(o *options) { o.DisableScrollRegions = true } }

// WithFrameStats registers a callback invoked on the render loop after each rendered frame with
// its [FrameStats] telemetry snapshot.
func WithFrameStats(fn func(FrameStats)) Option {
	return func(o *options) { o.OnFrameStats = fn }
}

// WithBlitQuality sets the default [BlitQuality] for Unicode subcell pixel blitters across the root.
func WithBlitQuality(q BlitQuality) Option {
	return func(o *options) { o.BlitQuality = q }
}

// WithColorTolerance sets a per-channel RGB deadband (0..255) for incremental buffer diffing.
// Cells whose rune and attributes are unchanged and whose RGB colors remain within delta of
// the currently displayed cell are skipped without mutating the front buffer, cutting wire
// traffic on smooth animations without accumulating color drift.
func WithColorTolerance(delta uint8) Option {
	return func(o *options) { o.ColorTolerance = delta }
}

// WithFramePacing configures end-to-end in-band terminal frame pacing via standard VT100 DSR
// (CSI 5 n / CSI 0 n). When maxInFlight > 0, the render loop caps unacknowledged frames in flight
// to maxInFlight (default 1 on probed terminals for zero-backlog pacing; pass 2 for double-buffered
// pipelining on high-RTT links, or 0 to disable) and reports real [FrameStats.TerminalRTT].
func WithFramePacing(maxInFlight int) Option {
	return func(o *options) {
		if maxInFlight < 0 {
			maxInFlight = 0
		}
		o.MaxInFlightFrames = maxInFlight
		o.FramePacingSet = true
	}
}

// WithoutFramePacing disables end-to-end in-band DSR frame pacing.
func WithoutFramePacing() Option {
	return WithFramePacing(0)
}

// WithMaxFrameBytes caps incremental encoded frame output to approximately n bytes
// (default 48 KiB in live mode; 0 disables the cap). High-contrast and glyph/attribute
// changes are always emitted atomically in pass 1, while subtle color drift is deferred
// across subsequent frames until the display converges exactly.
func WithMaxFrameBytes(n int) Option {
	return func(o *options) {
		if n < 0 {
			n = 0
		}
		o.MaxFrameBytes = n
		o.MaxFrameBytesSet = true
	}
}

func buildOptions(opts []Option) options {
	o := defaultOptions()
	for _, fn := range opts {
		if fn != nil {
			fn(&o)
		}
	}
	return o
}

type keySub struct {
	id uint64
	fn func(*KeyEvent)
}

type sizeSub struct {
	id uint64
	fn func(Rect)
}

type frameSub struct {
	id uint64
	fn func(time.Duration)
}

type focusMove struct{ prev, next string }

// Root runs a Matrix application: terminal input, a concurrent React fiber reconciler, layout,
// damage-tracked painting, and a double-buffered diffing terminal renderer.
type Root struct {
	opts       options
	term       Terminal
	clock      Clock
	renderer   *diffRenderer
	host       *hostTree
	reconciler *reconciler
	focus      *focusManager

	rootEl Node

	mu                sync.Mutex
	width, height     int
	theme             *Theme
	manualTheme       bool
	caps              Capabilities
	probeState        *probeState
	hoveredNode       *HostNode
	hoverPath         []*HostNode
	mouseShape        MouseShape
	capturedNode      *HostNode
	hoverScratch      []*HostNode
	overflowTarget    *HostNode
	overflowPendingID uint64
	overflowReadyID   uint64
	overflowStop      Cleanup
	flushing          bool
	forceFull         bool
	needFrame         bool
	work              frameWork
	gfxErrIDs         []uint32
	gfxHealDue        bool
	gfxHealArmed      bool
	gfxHealed         bool
	gfxHealAt         time.Time
	lastClipboard     string
	hasClipboard      bool

	subSeq           atomic.Uint64
	keySubs          []keySub
	sizeSubs         []sizeSub
	frameSubs        []frameSub
	frameSubSnap     []frameSub
	frameClockActive bool
	hasFrameSubs     atomic.Bool
	dirtyNodes       []*HostNode
	focusQ           []focusMove
	lastStats        FrameStats
	lastWriteDur     atomic.Int64
	skippedFrames    atomic.Int64

	ackMu           sync.Mutex
	ackSent         []time.Time
	ackProbesSent   int
	ackTimeouts     int
	ackSupported    atomic.Bool
	ackSuspended    atomic.Bool
	lastTerminalRTT atomic.Int64
	frameAckCh      chan struct{}
	probeDone       atomic.Bool
	adaptive        adaptiveBlit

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
	workerMu      sync.Mutex
	workersClosed bool
	baseCtx       context.Context
	cancel        context.CancelFunc

	loopActive         atomic.Bool
	runDone            chan struct{}
	runDoneOnce        sync.Once
	abandoned          atomic.Bool
	tornDown           bool
	emergencyOnce      sync.Once
	workerGrace        time.Duration
	unmountGrace       time.Duration
	emergencyGrace     time.Duration
	inputStallPatience time.Duration
}

const (
	defaultWorkerGrace        = 250 * time.Millisecond
	defaultUnmountGrace       = time.Second
	defaultEmergencyGrace     = 2 * time.Second
	defaultInputStallPatience = 2 * time.Second
)

// Run mounts element, draws it on the terminal, and blocks until the application quits.
func Run(element Node, opts ...Option) error {
	return RunContext(context.Background(), element, opts...)
}

// RunContext mounts element like [Run] and also stops cleanly when ctx is canceled.
func RunContext(ctx context.Context, element Node, opts ...Option) error {
	root, err := CreateRoot(opts...)
	if err != nil {
		return err
	}
	root.Render(element)
	return root.Run(ctx)
}

// CreateRoot opens (or wraps) the configured terminal and returns a [Root] ready to render into.
// Call [Root.Render] to set the element tree and [Root.Run] (or [Root.FlushSync] in headless mode)
// to render frames.
func CreateRoot(opts ...Option) (*Root, error) {
	return newRoot(buildOptions(opts))
}

func newRoot(opts options) (*Root, error) {
	if opts.TargetFPS <= 0 {
		opts.TargetFPS = 60
	}
	if opts.TimeSlice <= 0 {
		opts.TimeSlice = 4 * time.Millisecond
	}
	if opts.Theme == nil {
		opts.Theme = &TokyoNight
	}
	if opts.DarkTheme == nil {
		opts.DarkTheme = opts.Theme
	}
	if opts.LightTheme == nil {
		opts.LightTheme = &GitHubLight
	}
	if opts.ProbeTimeout <= 0 {
		opts.ProbeTimeout = defaultProbeTimeout
	}

	t := opts.Terminal
	if t == nil {
		var err error
		t, err = openDefaultTTY()
		if err != nil {
			return nil, err
		}
	}
	if opts.Inline {
		if altSetter, ok := t.(AltScreenController); ok {
			altSetter.SetAltScreen(false)
		}
	}

	var initialCaps Capabilities
	if capProvider, ok := t.(CapabilityProvider); ok {
		initialCaps = capProvider.Capabilities()
	} else {
		initialCaps = Capabilities{ColorProfile: t.ColorProfile()}
	}

	w, h, err := t.Size()
	if err != nil || w <= 0 || h <= 0 {
		w, h = 80, 24
	}
	if capProvider, ok := t.(CapabilityProvider); ok {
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

	e := &Root{
		opts:               opts,
		term:               t,
		width:              w,
		height:             h,
		theme:              initialTheme,
		caps:               initialCaps,
		events:             newEventQueue(),
		wakeCh:             make(chan struct{}, 1),
		effectCh:           make(chan struct{}, 1),
		frameAckCh:         make(chan struct{}, 1),
		quitCh:             make(chan struct{}),
		baseCtx:            ctx,
		cancel:             cancel,
		runDone:            make(chan struct{}),
		workerGrace:        defaultWorkerGrace,
		unmountGrace:       defaultUnmountGrace,
		emergencyGrace:     defaultEmergencyGrace,
		inputStallPatience: defaultInputStallPatience,
	}
	if opts.Clock != nil {
		e.clock = opts.Clock
	} else {
		e.clock = &engineRealClock{engine: e}
	}

	e.renderer = newDiffRenderer(w, h, initialCaps.ColorProfile)
	e.renderer.Inline = opts.Inline
	e.renderer.NoScrollRegions = opts.DisableScrollRegions
	e.renderer.SyncOutput = opts.SyncOutput && initialCaps.SyncOutput
	e.renderer.SyncHold = initialCaps.SyncHold
	e.renderer.Now = e.clock.Now

	e.focus = newFocusManager(func(prev, next string) {
		e.focusChanged(prev, next)
		e.scheduleRootRefresh()
	})

	e.host = newHostTree()
	e.host.onInvalidate = e.invalidateNode
	e.host.Root.style.Width = Cells(w)
	e.host.Root.style.Height = Cells(h)

	e.reconciler = newReconciler(e.host, e)
	e.reconciler.SetStrictMode(opts.StrictMode)
	e.reconciler.SetOnSchedule(func(_ laneMask) {
		e.wake()
	})
	e.reconciler.SetShouldYield(func() bool {
		return e.events.pending() > 0
	})
	return e, nil
}

var rootShell = Component(rootShellComponent)

func (e *Root) buildRootElement() Node {
	return rootShell(e)
}

func rootShellComponent(_ *Ctx, e *Root) Node {
	e.mu.Lock()
	th, el := e.theme, e.rootEl
	e.mu.Unlock()
	return ThemeContext.Provider(th, el)
}

// Render sets the root element tree, replacing any previous one. It may be called before [Root.Run]
// and, from any goroutine, while the application is running.
func (e *Root) Render(element Node) {
	e.mu.Lock()
	e.rootEl = element
	e.mu.Unlock()
	e.reconciler.Render(e.buildRootElement())
}

// Run starts the terminal event and render loop and blocks until [Root.Unmount], [AppHandle.Quit],
// Ctrl+C, or ctx cancellation. A nil ctx never cancels.
func (e *Root) Run(ctx context.Context) error {
	if ctx == nil {
		return e.run()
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
			e.quit()
		case <-done:
		}
	}()
	err := e.run()
	if err == nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// Unmount stops the root: effect cleanups run, refs detach, and when [Root.Run] is active the
// terminal is restored and Run returns.
func (e *Root) Unmount() {
	e.quit()
	if !e.loopActive.Load() {
		e.mu.Lock()
		already := e.tornDown
		e.tornDown = true
		e.mu.Unlock()
		if !already {
			e.clearOverflowTooltip()
			e.cancel()
			e.workerMu.Lock()
			e.workersClosed = true
			e.workerMu.Unlock()
			waitBounded(e.workerGrace, e.workerWG.Wait)
			waitBounded(e.unmountGrace, e.reconciler.Unmount)
		}
	}
}

// FlushSync runs fn (when non-nil) so that every state update inside it is urgent. When [Root.Run]
// is not active (headless mode), it also drives reconciliation, layout, paint, and passive effects
// to completion before returning.
func (e *Root) FlushSync(fn func()) {
	if fn != nil {
		e.reconciler.RunWithUrgentLane(fn)
	}
	if e.loopActive.Load() {
		e.wake()
		return
	}
	e.flushSync()
}

// StartTransition runs fn so that every state update inside it is scheduled on an interruptible
// low-priority transition lane.
func (e *Root) StartTransition(fn func()) {
	if fn != nil {
		e.reconciler.StartTransition(fn)
	}
}

// Dispatch delivers an input [Event] ([KeyEvent], [MouseEvent], [PasteEvent], or [ResizeEvent])
// to the root. When [Root.Run] is active the event is queued onto the input stream; otherwise it
// is processed synchronously on the urgent priority lane.
func (e *Root) Dispatch(ev Event) {
	if ev == nil {
		return
	}
	if e.loopActive.Load() {
		e.events.push(ev)
		return
	}
	e.injectEvent(ev)
	e.flushSync()
}

// Screen returns the front [Buffer] containing the cells most recently flushed by the renderer.
func (e *Root) Screen() *Buffer {
	return e.renderer.Front
}

// SetTheme dynamically switches the application theme at runtime and locks out automatic
// OSC 11 / DEC mode 2031 theme overrides.
func (e *Root) SetTheme(th *Theme) {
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

// Theme returns the currently active [Theme].
func (e *Root) Theme() *Theme {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.theme
}

// WindowSize returns the current terminal viewport rectangle.
func (e *Root) WindowSize() Rect {
	e.mu.Lock()
	defer e.mu.Unlock()
	return Rect{W: e.width, H: e.height}
}

// ActiveFocusID returns the ID of the currently focused element, or "" when nothing is focused.
func (e *Root) ActiveFocusID() string {
	return e.focus.Active()
}

// SetFocus moves keyboard focus to the element identified by id.
func (e *Root) SetFocus(id string) {
	e.focus.SetFocus(id)
}

// MoveFocus moves keyboard focus geometrically in dir using computed host layout rectangles
// and reports whether focus moved to a new element.
func (e *Root) MoveFocus(dir FocusDirection) bool {
	return e.focus.MoveSpatial(e.host.Root, e.host.Portals, dir)
}

// Clock returns the active [Clock] used by timers and time-based hooks.
func (e *Root) Clock() Clock {
	return e.clock
}

// Capabilities returns the negotiated or simulated terminal [Capabilities].
func (e *Root) Capabilities() Capabilities {
	if cp, ok := e.term.(CapabilityProvider); ok {
		return cp.Capabilities()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.caps
}

// SetTitle updates the host terminal window title.
func (e *Root) SetTitle(title string) {
	e.termWriteMu.Lock()
	_ = e.term.SetTitle(title)
	e.termWriteMu.Unlock()
}

// LastFrameStats returns a thread-safe snapshot of the most recently rendered frame's [FrameStats].
func (e *Root) LastFrameStats() FrameStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lastStats
}

func (e *Root) invalidateNode(n *HostNode) {
	if n == nil {
		return
	}
	e.mu.Lock()
	e.dirtyNodes = append(e.dirtyNodes, n)
	e.mu.Unlock()
	e.wake()
}

func (e *Root) registerFrame(fn func(dt time.Duration)) Cleanup {
	if fn == nil {
		return func() {}
	}
	id := e.subSeq.Add(1)
	e.mu.Lock()
	wasEmpty := len(e.frameSubs) == 0
	e.frameSubs = append(e.frameSubs, frameSub{id: id, fn: fn})
	e.hasFrameSubs.Store(true)
	e.mu.Unlock()
	if wasEmpty {
		e.wake()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			e.mu.Lock()
			for i, s := range e.frameSubs {
				if s.id == id {
					e.frameSubs = append(e.frameSubs[:i], e.frameSubs[i+1:]...)
					break
				}
			}
			active := len(e.frameSubs) > 0
			e.hasFrameSubs.Store(active)
			if !active {
				e.frameClockActive = false
			}
			e.mu.Unlock()
		})
	}
}

func (e *Root) subscribeWindowSize(fn func(Rect)) Cleanup {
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

func (e *Root) registerFocus(id string, autoFocus bool) (bool, func(), Cleanup) {
	focused := e.focus.Register(id, autoFocus)
	focusFn := func() { e.focus.SetFocus(id) }
	unreg := func() { e.focus.Unregister(id) }
	return focused, focusFn, unreg
}

func (e *Root) subscribeFocus(fn func(activeID string)) Cleanup {
	return e.focus.Subscribe(fn)
}

func (e *Root) subscribeKey(fn func(*KeyEvent)) Cleanup {
	return e.addKeySub(keySub{fn: fn})
}

func (e *Root) addKeySub(sub keySub) Cleanup {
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

func (e *Root) spawnWorker(ctx context.Context, fn func(context.Context)) {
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

func (e *Root) copyClipboard(text string) {
	e.mu.Lock()
	e.lastClipboard = text
	e.hasClipboard = true
	e.mu.Unlock()
	e.termWriteMu.Lock()
	_ = e.term.CopyClipboard(text)
	e.termWriteMu.Unlock()
}

func (e *Root) readClipboard() (string, bool) {
	if r, ok := e.term.(ClipboardReader); ok {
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

func (e *Root) wake() {
	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
}

func (e *Root) scheduleRootRefresh() {
	e.mu.Lock()
	rendered := e.rootEl != nil
	if !rendered {
		e.needFrame = true
	}
	e.mu.Unlock()
	if !rendered {
		e.wake()
		return
	}
	e.reconciler.Render(e.buildRootElement())
}

func (e *Root) quit() {
	e.quitOnce.Do(func() {
		close(e.quitCh)
	})
}

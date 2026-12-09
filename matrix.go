package matrix

import (
	"context"
	"fmt"
	"image"
	"time"

	"github.com/nickheyer/matrix/anim"
	"github.com/nickheyer/matrix/fiber"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/runtime"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/vdom"
)

// Core type aliases for ergonomic single-import usage.
type (
	// Node is an alias for [vdom.Node].
	Node = vdom.Node
	// Element is an alias for [vdom.Element].
	Element = vdom.Element
	// HostProps is an alias for [vdom.HostProps].
	HostProps = vdom.HostProps
	// PortalProps is an alias for [vdom.PortalProps].
	PortalProps = vdom.PortalProps
	// ErrorBoundaryProps is an alias for [vdom.ErrorBoundaryProps].
	ErrorBoundaryProps = vdom.ErrorBoundaryProps
	// ActivityMode is an alias for [vdom.ActivityMode].
	ActivityMode = vdom.ActivityMode
	// ActivityProps is an alias for [vdom.ActivityProps].
	ActivityProps = vdom.ActivityProps
	// ContextKey is an alias for [vdom.ContextKey].
	ContextKey[T any] = vdom.ContextKey[T]

	// Ctx is an alias for [fiber.Ctx].
	Ctx = fiber.Ctx
	// Cleanup is an alias for [fiber.Cleanup].
	Cleanup = fiber.Cleanup
	// Ref is an alias for [fiber.Ref].
	Ref[T any] = fiber.Ref[T]
	// AsyncState is an alias for [fiber.AsyncState].
	AsyncState[T any] = fiber.AsyncState[T]
	// Resource is an alias for [fiber.Resource].
	Resource[T any] = fiber.Resource[T]
	// FocusOpts is an alias for [fiber.FocusOpts].
	FocusOpts = fiber.FocusOpts
	// FocusHandle is an alias for [fiber.FocusHandle].
	FocusHandle = fiber.FocusHandle
	// FocusDirection is an alias for [fiber.FocusDirection].
	FocusDirection = fiber.FocusDirection
	// ClipboardHandle is an alias for [fiber.ClipboardHandle].
	ClipboardHandle = fiber.ClipboardHandle
	// Orientation is an alias for [fiber.Orientation].
	Orientation = fiber.Orientation
	// MediaQuery is an alias for [fiber.MediaQuery].
	MediaQuery = fiber.MediaQuery
	// AppHandle is an alias for [fiber.AppHandle].
	AppHandle = fiber.AppHandle
	// RuntimeServices is an alias for [fiber.RuntimeServices].
	RuntimeServices = fiber.RuntimeServices
	// FocusSubscriber is an alias for [fiber.FocusSubscriber], the optional extension of
	// RuntimeServices that reports keyboard focus moves.
	FocusSubscriber = fiber.FocusSubscriber
	// SpringConfig is an alias for [anim.SpringConfig], the spring [UseSpring] animates with.
	SpringConfig = anim.SpringConfig
	// Clock is an alias for [fiber.Clock].
	Clock = fiber.Clock
	// FakeClock is an alias for [fiber.FakeClock].
	FakeClock = fiber.FakeClock

	// Style is an alias for [style.Style].
	Style = style.Style
	// Color is an alias for [style.Color].
	Color = style.Color
	// Theme is an alias for [style.Theme].
	Theme = style.Theme
	// Edges is an alias for [style.Edges].
	Edges = style.Edges
	// Dimension is an alias for [style.Dimension].
	Dimension = style.Dimension
	// GridTrack is an alias for [style.GridTrack].
	GridTrack = style.GridTrack
	// EventHandlers is an alias for [layout.EventHandlers].
	EventHandlers = layout.EventHandlers
	// CursorRequest is an alias for [layout.CursorRequest].
	CursorRequest = layout.CursorRequest
	// SyntheticKeyEvent is an alias for [layout.SyntheticKeyEvent].
	SyntheticKeyEvent = layout.SyntheticKeyEvent
	// SyntheticMouseEvent is an alias for [layout.SyntheticMouseEvent].
	SyntheticMouseEvent = layout.SyntheticMouseEvent

	// Rect is an alias for [term.Rect].
	Rect = term.Rect
	// KeyEvent is an alias for [term.KeyEvent].
	KeyEvent = term.KeyEvent
	// MouseEvent is an alias for [term.MouseEvent].
	MouseEvent = term.MouseEvent
	// PasteEvent is an alias for [term.PasteEvent].
	PasteEvent = term.PasteEvent
	// ResizeEvent is an alias for [term.ResizeEvent].
	ResizeEvent = term.ResizeEvent
	// FocusEvent is an alias for [term.FocusEvent].
	FocusEvent = term.FocusEvent
	// ColorSchemeEvent is an alias for [term.ColorSchemeEvent].
	ColorSchemeEvent = term.ColorSchemeEvent
	// BackgroundColorEvent is an alias for [term.BackgroundColorEvent].
	BackgroundColorEvent = term.BackgroundColorEvent
	// Capabilities is an alias for [term.Capabilities].
	Capabilities = term.Capabilities
	// PixelBuffer is an alias for [term.PixelBuffer].
	PixelBuffer = term.PixelBuffer
	// Buffer is an alias for [term.Buffer], the cell grid a [Canvas] draws into.
	Buffer = term.Buffer
	// Terminal is an alias for [term.Terminal], the backend interface [WithTerminal] accepts.
	Terminal = term.Terminal
	// GraphicsMode is an alias for [term.GraphicsMode].
	GraphicsMode = term.GraphicsMode

	// Engine is an alias for [runtime.Engine].
	Engine = runtime.Engine
	// Options is an alias for [runtime.Options].
	Options = runtime.Options
	// DevToolsFactory is an alias for [runtime.DevToolsFactory].
	DevToolsFactory = runtime.DevToolsFactory
)

// Spring presets for [UseSpring], re-exported from package anim. They are variables there,
// and copies here: assign a custom [SpringConfig] where you use one rather than to these.
var (
	// SpringSnappy is fast and crisp, ideal for focus rings and tab indicators.
	SpringSnappy = anim.SpringSnappy
	// SpringSmooth is fluid with zero overshoot, ideal for drawers and progress bars.
	SpringSmooth = anim.SpringSmooth
	// SpringBouncy gives slight playful overshoot.
	SpringBouncy = anim.SpringBouncy
	// SpringGentle is calm and subtle.
	SpringGentle = anim.SpringGentle
)

// NewFakeClock creates a deterministic Clock for testing time-based Hooks and keymaps.
func NewFakeClock(start time.Time) *FakeClock {
	return fiber.NewFakeClock(start)
}

// RealClock returns the standard OS-backed Clock.
func RealClock() Clock {
	return fiber.RealClock()
}

// GraphicsMode constants for PixelCanvas, Buffer.DrawImage, and ui.Image.
const (
	GraphicsAuto      = term.GraphicsAuto
	GraphicsHalfBlock = term.GraphicsHalfBlock
	GraphicsQuadrant  = term.GraphicsQuadrant
	GraphicsSextant   = term.GraphicsSextant
	GraphicsBraille   = term.GraphicsBraille
	GraphicsSixel     = term.GraphicsSixel
	GraphicsKitty     = term.GraphicsKitty
)

// NewPixelBuffer allocates a width x height RGBA software framebuffer.
func NewPixelBuffer(w, h int) *PixelBuffer {
	return term.NewPixelBuffer(w, h)
}

// PixelBufferFromImage converts any Go image.Image into a Matrix PixelBuffer.
func PixelBufferFromImage(img image.Image) *PixelBuffer {
	return term.PixelBufferFromImage(img)
}

// ActivityMode constants for Activity / Offscreen Fiber boundaries.
const (
	ActivityVisible = vdom.ActivityVisible
	ActivityHidden  = vdom.ActivityHidden
)

// FocusDirection constants for spatial directional focus navigation (MoveFocus).
const (
	FocusUp    = fiber.FocusUp
	FocusDown  = fiber.FocusDown
	FocusLeft  = fiber.FocusLeft
	FocusRight = fiber.FocusRight
)

// Orientation constants for UseMediaQuery.
const (
	OrientationAny       = fiber.OrientationAny
	OrientationLandscape = fiber.OrientationLandscape
	OrientationPortrait  = fiber.OrientationPortrait
)

// OnMount is a sentinel dependency for running UseEffect / UseMemo once on initial mount.
var OnMount = fiber.OnMount

// ThemeContext provides the active *style.Theme throughout the component tree.
var ThemeContext = fiber.ThemeContext

// DefaultOptions returns recommended runtime options (60fps VSync, 4ms concurrent slice, TokyoNight).
func DefaultOptions() Options {
	return runtime.DefaultOptions()
}

// Option is a functional configuration option for RunWith and NewEngineWith.
type Option func(*Options)

// WithTheme sets the active theme for the application.
func WithTheme(t *Theme) Option { return func(o *Options) { o.Theme = t } }

// WithAutoTheme enables automatic dark/light theme selection using active OSC 11 background
// probing and live DEC Mode 2031 color-scheme notifications. Passing nil for dark or light
// defaults to style.TokyoNight and style.GitHubLight respectively.
func WithAutoTheme(dark, light *Theme) Option {
	return func(o *Options) {
		o.AutoTheme = true
		if dark != nil {
			o.DarkTheme = dark
		}
		if light != nil {
			o.LightTheme = light
		}
	}
}

// WithTitle sets the terminal window title via OSC 2.
func WithTitle(title string) Option { return func(o *Options) { o.Title = title } }

// WithFPS sets the target frame rate in frames per second.
func WithFPS(fps int) Option { return func(o *Options) { o.TargetFPS = fps } }

// WithTimeSlice sets the concurrent Fiber work-loop time slice before yielding to urgent input.
func WithTimeSlice(d time.Duration) Option { return func(o *Options) { o.TimeSlice = d } }

// WithInlineMode renders below the current shell prompt instead of entering the alternate screen buffer.
func WithInlineMode() Option { return func(o *Options) { o.Inline = true } }

// WithTerminal injects a custom [term.Terminal] backend implementation.
func WithTerminal(t Terminal) Option { return func(o *Options) { o.Terminal = t } }

// WithClock overrides the runtime [Clock] (for example with [NewFakeClock] in tests).
func WithClock(clk Clock) Option { return func(o *Options) { o.Clock = clk } }

// WithoutSyncOutput disables DEC Mode 2026 synchronized frame output even if supported.
func WithoutSyncOutput() Option { return func(o *Options) { o.SyncOutput = false } }

// WithoutProbe disables active startup terminal capability probing.
func WithoutProbe() Option { return func(o *Options) { o.DisableProbe = true } }

// WithProbeTimeout bounds active startup terminal capability probing duration.
func WithProbeTimeout(d time.Duration) Option { return func(o *Options) { o.ProbeTimeout = d } }

// WithSpatialNavigation enables geometric directional arrow-key focus navigation across widgets.
func WithSpatialNavigation() Option { return func(o *Options) { o.SpatialNavigation = true } }

// WithStrictMode enables React StrictMode development checks across the entire application tree.
func WithStrictMode() Option { return func(o *Options) { o.StrictMode = true } }

// WithoutDevTools disables the built-in F12 / Ctrl+Shift+D DevTools shortcut and overlay.
func WithoutDevTools() Option { return func(o *Options) { o.EnableDevTools = false } }

// WithoutOverflowTooltips disables automatic hover tooltips for truncated text nodes.
func WithoutOverflowTooltips() Option { return func(o *Options) { o.DisableOverflowTooltips = true } }

// WithoutScrollRegions makes the renderer write scrolled rows in full instead of having the
// terminal move them with scroll margins: for a terminal that mishandles those. Setting
// MATRIX_SCROLL=off in the environment does the same without rebuilding.
func WithoutScrollRegions() Option { return func(o *Options) { o.DisableScrollRegions = true } }

// WithDevTools enables DevTools with a custom overlay factory.
func WithDevTools(fn DevToolsFactory) Option {
	return func(o *Options) {
		o.EnableDevTools = true
		o.DevToolsFactory = fn
	}
}

// WithDevToolsSocket configures a Unix domain socket path for remote out-of-process DevTools attach.
func WithDevToolsSocket(sockPath string) Option {
	return func(o *Options) {
		o.EnableDevTools = true
		o.DevToolsSock = sockPath
	}
}

// BuildOptions applies functional options onto DefaultOptions.
func BuildOptions(opts ...Option) Options {
	o := DefaultOptions()
	for _, fn := range opts {
		if fn != nil {
			fn(&o)
		}
	}
	return o
}

// soleOptions resolves the optional Options argument of Run, RunContext and NewEngine: none
// means DefaultOptions, one is used as given. More than one is an error rather than a guess -
// an Options value is a complete configuration (its zero fields mean "off", not "unset"), so
// several cannot be merged, and quietly using only the first would drop the rest. To combine
// independent settings use the functional options (RunWith, RunWithContext, NewEngineWith).
func soleOptions(fn string, opts []Options) (Options, error) {
	switch len(opts) {
	case 0:
		return DefaultOptions(), nil
	case 1:
		return opts[0], nil
	}
	return Options{}, fmt.Errorf("matrix: %s accepts at most one Options value, got %d (combine settings with functional options instead)", fn, len(opts))
}

// Run launches a Matrix TUI application with the given root component and optional Options
// struct (at most one; passing several is an error).
func Run(root func(c *Ctx) Node, opts ...Options) error {
	o, err := soleOptions("Run", opts)
	if err != nil {
		return err
	}
	eng, err := runtime.NewEngine(root, o)
	if err != nil {
		return err
	}
	return eng.Run()
}

// RunWith launches a Matrix TUI application configured with ergonomic functional options.
func RunWith(root func(c *Ctx) Node, opts ...Option) error {
	return Run(root, BuildOptions(opts...))
}

// RunContext launches a Matrix TUI application with the given root component and cancels
// cleanly when ctx is done. It takes at most one Options value, like Run.
func RunContext(ctx context.Context, root func(c *Ctx) Node, opts ...Options) error {
	o, err := soleOptions("RunContext", opts)
	if err != nil {
		return err
	}
	eng, err := runtime.NewEngine(root, o)
	if err != nil {
		return err
	}
	return eng.RunContext(ctx)
}

// RunWithContext launches a Matrix TUI application configured with functional options
// and cancels cleanly when ctx is done.
func RunWithContext(ctx context.Context, root func(c *Ctx) Node, opts ...Option) error {
	return RunContext(ctx, root, BuildOptions(opts...))
}

// NewEngine creates a Matrix runtime Engine without immediately starting the terminal loop.
// It takes at most one Options value, like Run.
func NewEngine(root func(c *Ctx) Node, opts ...Options) (*Engine, error) {
	o, err := soleOptions("NewEngine", opts)
	if err != nil {
		return nil, err
	}
	return runtime.NewEngine(root, o)
}

// NewEngineWith creates a Matrix runtime Engine configured with functional options.
func NewEngineWith(root func(c *Ctx) Node, opts ...Option) (*Engine, error) {
	return runtime.NewEngine(root, BuildOptions(opts...))
}

// --- VDOM Element Constructors ---

// Box creates a Flexbox layout container (default Column direction).
//
// Element constructors keep the children slice they are given rather than copying it. When
// spreading a slice of your own (Box(props, kids...)), do not modify its elements afterwards.
func Box(props HostProps, children ...Node) *Element {
	return vdom.Box(props, children...)
}

// Row creates a horizontal Flexbox container (FlexDirection: style.Row).
func Row(props HostProps, children ...Node) *Element {
	props.Style.FlexDirection = style.Row
	return vdom.Box(props, children...)
}

// Col creates a vertical Flexbox container (FlexDirection: style.Column).
func Col(props HostProps, children ...Node) *Element {
	props.Style.FlexDirection = style.Column
	return vdom.Box(props, children...)
}

// Grid creates a 2D CSS Grid container (Display: style.DisplayGrid).
func Grid(props HostProps, children ...Node) *Element {
	props.Style.Display = style.DisplayGrid
	return vdom.Box(props, children...)
}

// Text renders styled text (wraps/truncates according to Style.TextWrap).
func Text(content string, st ...Style) *Element {
	var hp HostProps
	if len(st) > 0 {
		hp.Style = st[0]
	}
	return vdom.Text(content, hp)
}

// TextProps renders text with full HostProps (event handlers, test ID, etc.).
func TextProps(content string, props HostProps) *Element {
	return vdom.Text(content, props)
}

// Canvas renders custom cell-level graphics (charts, Braille plots, heatmaps).
func Canvas(draw func(buf *Buffer, rect Rect), props HostProps) *Element {
	return vdom.Canvas(draw, props)
}

// PixelCanvas renders an RGBA PixelBuffer automatically sized to the target rect and resolved
// GraphicsMode (Kitty -> Sixel -> HalfBlock under GraphicsAuto), then blits it to the terminal.
//
// The PixelBuffer handed to draw is transparent, and it is only draw's for the duration of the
// call: buffers are pooled by size and recycled between paints (as soon as the terminal no
// longer shows their pixels), so a canvas that repaints every frame does not allocate a
// framebuffer per frame. Do not keep the buffer; copy what you need out of it.
func PixelCanvas(mode GraphicsMode, draw func(pb *PixelBuffer), props HostProps) *Element {
	return vdom.Canvas(func(buf *term.Buffer, rect term.Rect) {
		if draw == nil || rect.Empty() {
			return
		}
		resolved := term.ResolveGraphicsMode(mode, buf.Caps)
		sx, sy := term.SubcellDimensions(resolved, buf.Caps)
		pb := buf.AcquirePixels(rect.W*sx, rect.H*sy)
		defer buf.ReleasePixels(pb)
		draw(pb)
		buf.DrawImage(rect, pb, resolved)
	}, props)
}

// Keyed gives a node the reconciliation key that identifies it among its siblings, and returns
// it. Widgets return a Node rather than an *Element, so this is how one of them is keyed
// (ui.Button(...) in a list, an editor per open tab) without a type assertion; a nil node, or
// one that is not an element, is returned as it is.
func Keyed(key string, n Node) Node {
	if el, ok := n.(*Element); ok && el != nil {
		return el.WithKey(key)
	}
	return n
}

// Spacer expands to consume available FlexGrow space between siblings.
func Spacer() *Element {
	return vdom.Box(HostProps{Style: Style{FlexGrow: 1}})
}

// Fragment groups children without introducing an extra host layout node.
func Fragment(children ...Node) *Element {
	return vdom.Fragment(children...)
}

// FC mounts a strongly-typed functional component.
// Pass a named package-level function so the Fiber TypeID remains stable across renders.
func FC[P any](fn func(c *Ctx, props P) Node, props P) *Element {
	return fiber.FC(fn, props)
}

// FC0 mounts a zero-prop functional component.
// Pass a named package-level function so the Fiber TypeID remains stable across renders.
func FC0(fn func(c *Ctx) Node) *Element {
	return fiber.FC0(fn)
}

// Memo wraps a functional component with React.memo prop-equality bailout.
// Pass a named package-level function so the Fiber TypeID remains stable across renders.
func Memo[P any](fn func(c *Ctx, props P) Node, props P, compare func(prev, next P) bool) *Element {
	return fiber.Memo(fn, props, compare)
}

// NewContext creates a typed ContextKey for Provider/UseContext.
func NewContext[T any](name string, defaultValue T) ContextKey[T] {
	return vdom.NewContext(name, defaultValue)
}

// Provider supplies a Context value to all descendants (including through Portals!).
func Provider[T any](key ContextKey[T], value T, children ...Node) *Element {
	return vdom.Provider(key, value, children...)
}

// Portal renders children into a top-level z-index overlay layer (modals, palettes, tooltips).
func Portal(props PortalProps, children ...Node) *Element {
	return vdom.Portal(props, children...)
}

// ErrorBoundary catches component panics in its subtree and renders Fallback instead of crashing the TUI.
func ErrorBoundary(props ErrorBoundaryProps, children ...Node) *Element {
	return vdom.ErrorBoundary(props, children...)
}

// Suspense shows fallback while any descendant UseResource is pending.
func Suspense(fallback Node, children ...Node) *Element {
	return vdom.Suspense(fallback, children...)
}

// Activity renders children visibly or hides them offscreen while preserving
// component Fiber state, Hook values, and scroll offsets cleanly.
func Activity(mode ActivityMode, children ...Node) *Element {
	return vdom.Activity(mode, children...)
}

// Offscreen is an alias for Activity.
func Offscreen(mode ActivityMode, children ...Node) *Element {
	return vdom.Offscreen(mode, children...)
}

// StrictMode enables React StrictMode dev checks (double-invoking pure render functions
// and running mount -> cleanup -> remount effect verification) for its subtree.
func StrictMode(children ...Node) *Element {
	return vdom.StrictMode(children...)
}

// --- React & TUI Hooks ---

// UseState manages typed component state paired with a thread-safe setter.
func UseState[T any](c *Ctx, initial T) (T, func(T)) {
	return fiber.UseState(c, initial)
}

// UseStateFunc manages typed component state paired with a functional updater func(prev T) T.
func UseStateFunc[T any](c *Ctx, initial T) (T, func(func(T) T)) {
	return fiber.UseStateFunc(c, initial)
}

// UseReducer manages state transitions via a pure reducer(state, action) function.
func UseReducer[S, A any](c *Ctx, reducer func(S, A) S, initial S) (S, func(A)) {
	return fiber.UseReducer(c, reducer, initial)
}

// UseRef returns a stable mutable *Ref[T] persisting across renders without causing re-renders.
func UseRef[T any](c *Ctx, initial T) *Ref[T] {
	return fiber.UseRef(c, initial)
}

// UseMemo caches an expensive derived value and recomputes only when deps change.
func UseMemo[T any](c *Ctx, compute func() T, deps ...any) T {
	return fiber.UseMemo(c, compute, deps...)
}

// UseCallback memoizes a callback value across renders while deps stay equal.
func UseCallback[F any](c *Ctx, fn F, deps ...any) F {
	return fiber.UseCallback(c, fn, deps...)
}

// UseEffect schedules a side effect to run asynchronously after frame paint.
// Passing no deps runs on every render; pass [OnMount] for mount-only effects.
func UseEffect(c *Ctx, create func() Cleanup, deps ...any) {
	fiber.UseEffect(c, create, deps...)
}

// UseLayoutEffect schedules a synchronous side effect during the commit phase before paint.
func UseLayoutEffect(c *Ctx, create func() Cleanup, deps ...any) {
	fiber.UseLayoutEffect(c, create, deps...)
}

// UseContext reads the nearest ancestor [Provider] value for key, or key.DefaultValue().
func UseContext[T any](c *Ctx, key ContextKey[T]) T {
	return fiber.UseContext(c, key)
}

// UseTheme returns the active [*Theme] from [ThemeContext].
func UseTheme(c *Ctx) *Theme {
	return fiber.UseTheme(c)
}

// UseTransition returns (isPending, startTransition) so non-urgent updates run on an
// interruptible transition lane and yield immediately to user input.
func UseTransition(c *Ctx) (bool, func(func())) {
	return fiber.UseTransition(c)
}

// UseDeferredValue defers updating a value to a transition lane so urgent UI interactions stay responsive.
func UseDeferredValue[T any](c *Ctx, value T) T {
	return fiber.UseDeferredValue(c, value)
}

// UseId returns a deterministic, unique string ID stable for the lifetime of this component instance.
func UseId(c *Ctx) string {
	return fiber.UseId(c)
}

// UseAsync runs an async task in the runtime's supervised worker pool without blocking the UI thread,
// automatically canceling its context on unmount or when deps change.
func UseAsync[T any](c *Ctx, task func(context.Context) (T, error), deps ...any) AsyncState[T] {
	return fiber.UseAsync(c, task, deps...)
}

// NewResource starts a background loader goroutine and returns a [Suspense]-compatible [Resource].
func NewResource[T any](ctx context.Context, load func(context.Context) (T, error)) *Resource[T] {
	return fiber.NewResource(ctx, load)
}

// UseResource reads a [Resource] inside a component, suspending to the nearest [Suspense]
// boundary until loading completes.
func UseResource[T any](c *Ctx, res *Resource[T]) (T, error) {
	return fiber.UseResource(c, res)
}

// UseStream subscribes to a Go channel off the UI thread with automatic frame coalescing.
func UseStream[T any](c *Ctx, ch <-chan T, deps ...any) (T, bool) {
	return fiber.UseStream(c, ch, deps...)
}

// UseInterval runs fn periodically via the runtime [Clock] with automatic cleanup on unmount
// or interval change.
func UseInterval(c *Ctx, d time.Duration, fn func()) {
	fiber.UseInterval(c, d, fn)
}

// UseSpring animates a float64 smoothly toward target using damped spring physics at 60fps,
// dropping to 0% CPU once settled.
func UseSpring(c *Ctx, target float64, cfg SpringConfig) float64 {
	return fiber.UseSpring(c, target, cfg)
}

// UseWindowSize subscribes to terminal viewport dimensions and re-renders on resize.
func UseWindowSize(c *Ctx) Rect {
	return fiber.UseWindowSize(c)
}

// UseFocus registers a focusable element with the runtime focus manager.
func UseFocus(c *Ctx, opts FocusOpts) FocusHandle {
	return fiber.UseFocus(c, opts)
}

// UseKey subscribes to global keyboard events.
func UseKey(c *Ctx, fn func(*SyntheticKeyEvent)) {
	fiber.UseKey(c, fn)
}

// UseScopedKey subscribes to keyboard events either globally or only when scopeID is focused.
func UseScopedKey(c *Ctx, scopeID string, global bool, fn func(*SyntheticKeyEvent)) {
	fiber.UseScopedKey(c, scopeID, global, fn)
}

// UseKeyCapture subscribes to keyboard events before the focused element and the [UseKey]
// subscribers see them; a handler that stops propagation keeps the event from all of them.
// It is for keys whose meaning is settled before they are anybody's input (the key that
// continues a chord in progress); ordinary shortcuts belong in [UseKey].
func UseKeyCapture(c *Ctx, fn func(*SyntheticKeyEvent)) {
	fiber.UseKeyCapture(c, fn)
}

// UseMeasure returns an OnLayout callback for [HostProps].OnLayout paired with the last measured [Rect].
func UseMeasure(c *Ctx) (func(Rect), Rect) {
	return fiber.UseMeasure(c)
}

// UseDebounce returns a debounced copy of value that updates only after delay elapses without changes.
func UseDebounce[T any](c *Ctx, value T, delay time.Duration) T {
	return fiber.UseDebounce(c, value, delay)
}

// UseThrottle returns a throttled copy of value updating at most once per interval with leading
// and trailing edge semantics.
func UseThrottle[T any](c *Ctx, value T, interval time.Duration) T {
	return fiber.UseThrottle(c, value, interval)
}

// UseClipboard exposes terminal clipboard read and write operations to components.
func UseClipboard(c *Ctx) ClipboardHandle {
	return fiber.UseClipboard(c)
}

// UseMediaQuery evaluates a responsive [MediaQuery] and re-renders only when the match flips.
func UseMediaQuery(c *Ctx, query MediaQuery) bool {
	return fiber.UseMediaQuery(c, query)
}

// UseSyncExternalStore subscribes a component to an external concurrent store using subscribe
// and getSnapshot callbacks.
func UseSyncExternalStore[T any](c *Ctx, subscribe func(onStoreChange func()) Cleanup, getSnapshot func() T, deps ...any) T {
	return fiber.UseSyncExternalStore(c, subscribe, getSnapshot, deps...)
}

// UseSyncExternalStoreWithEqual is like [UseSyncExternalStore] with a custom snapshot equality predicate.
func UseSyncExternalStoreWithEqual[T any](c *Ctx, subscribe func(onStoreChange func()) Cleanup, getSnapshot func() T, equal func(a, b T) bool, deps ...any) T {
	return fiber.UseSyncExternalStoreWithEqual(c, subscribe, getSnapshot, equal, deps...)
}

// UseApp returns an [AppHandle] wired to the active runtime engine for quitting, changing themes,
// moving focus spatially, setting window titles, or toggling DevTools.
func UseApp(c *Ctx) AppHandle {
	return fiber.UseApp(c)
}

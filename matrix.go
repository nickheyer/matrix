package matrix

import (
	"context"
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

// Package matrix provides a React Fiber-inspired, concurrent Virtual DOM TUI framework
// engineered for very large, lag-proof, visually modern terminal applications in Go.

// Core type aliases for ergonomic single-import usage.
type (
	Node               = vdom.Node
	Element            = vdom.Element
	HostProps          = vdom.HostProps
	PortalProps        = vdom.PortalProps
	ErrorBoundaryProps = vdom.ErrorBoundaryProps
	ActivityMode       = vdom.ActivityMode
	ActivityProps      = vdom.ActivityProps
	ContextKey[T any]  = vdom.ContextKey[T]

	Ctx               = fiber.Ctx
	Cleanup           = fiber.Cleanup
	Ref[T any]        = fiber.Ref[T]
	AsyncState[T any] = fiber.AsyncState[T]
	Resource[T any]   = fiber.Resource[T]
	FocusOpts         = fiber.FocusOpts
	FocusHandle       = fiber.FocusHandle
	FocusDirection    = fiber.FocusDirection
	ClipboardHandle   = fiber.ClipboardHandle
	Orientation       = fiber.Orientation
	MediaQuery        = fiber.MediaQuery
	AppHandle         = fiber.AppHandle
	RuntimeServices   = fiber.RuntimeServices
	Clock             = fiber.Clock
	FakeClock         = fiber.FakeClock

	Style               = style.Style
	Color               = style.Color
	Theme               = style.Theme
	Edges               = style.Edges
	Dimension           = style.Dimension
	GridTrack           = style.GridTrack
	EventHandlers       = layout.EventHandlers
	CursorRequest       = layout.CursorRequest
	SyntheticKeyEvent   = layout.SyntheticKeyEvent
	SyntheticMouseEvent = layout.SyntheticMouseEvent

	Rect                 = term.Rect
	KeyEvent             = term.KeyEvent
	MouseEvent           = term.MouseEvent
	PasteEvent           = term.PasteEvent
	ResizeEvent          = term.ResizeEvent
	FocusEvent           = term.FocusEvent
	ColorSchemeEvent     = term.ColorSchemeEvent
	BackgroundColorEvent = term.BackgroundColorEvent
	Capabilities         = term.Capabilities
	PixelBuffer          = term.PixelBuffer
	GraphicsMode         = term.GraphicsMode

	Engine          = runtime.Engine
	Options         = runtime.Options
	DevToolsFactory = runtime.DevToolsFactory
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

func WithTitle(title string) Option           { return func(o *Options) { o.Title = title } }
func WithFPS(fps int) Option                  { return func(o *Options) { o.TargetFPS = fps } }
func WithTimeSlice(d time.Duration) Option    { return func(o *Options) { o.TimeSlice = d } }
func WithInlineMode() Option                  { return func(o *Options) { o.Inline = true } }
func WithTerminal(t term.Terminal) Option     { return func(o *Options) { o.Terminal = t } }
func WithClock(clk Clock) Option              { return func(o *Options) { o.Clock = clk } }
func WithoutSyncOutput() Option               { return func(o *Options) { o.SyncOutput = false } }
func WithoutProbe() Option                    { return func(o *Options) { o.DisableProbe = true } }
func WithProbeTimeout(d time.Duration) Option { return func(o *Options) { o.ProbeTimeout = d } }
func WithSpatialNavigation() Option           { return func(o *Options) { o.SpatialNavigation = true } }
func WithStrictMode() Option                  { return func(o *Options) { o.StrictMode = true } }
func WithoutDevTools() Option                 { return func(o *Options) { o.EnableDevTools = false } }
func WithoutOverflowTooltips() Option         { return func(o *Options) { o.DisableOverflowTooltips = true } }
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

// Run launches a Matrix TUI application with the given root component and optional Options struct.
func Run(root func(c *Ctx) Node, opts ...Options) error {
	o := DefaultOptions()
	if len(opts) > 0 {
		o = opts[0]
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

// NewEngine creates a Matrix runtime Engine without immediately starting the terminal loop.
func NewEngine(root func(c *Ctx) Node, opts ...Options) (*Engine, error) {
	o := DefaultOptions()
	if len(opts) > 0 {
		o = opts[0]
	}
	return runtime.NewEngine(root, o)
}

// NewEngineWith creates a Matrix runtime Engine configured with functional options.
func NewEngineWith(root func(c *Ctx) Node, opts ...Option) (*Engine, error) {
	return runtime.NewEngine(root, BuildOptions(opts...))
}

// --- VDOM Element Constructors ---

// Box creates a Flexbox layout container (default Column direction).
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
func Canvas(draw func(buf *term.Buffer, rect term.Rect), props HostProps) *Element {
	return vdom.Canvas(draw, props)
}

// PixelCanvas renders an RGBA PixelBuffer automatically sized to the target rect and resolved
// GraphicsMode (Kitty -> Sixel -> HalfBlock under GraphicsAuto), then blits it to the terminal.
func PixelCanvas(mode GraphicsMode, draw func(pb *PixelBuffer), props HostProps) *Element {
	return vdom.Canvas(func(buf *term.Buffer, rect term.Rect) {
		if draw == nil || rect.Empty() {
			return
		}
		resolved := term.ResolveGraphicsMode(mode, buf.Caps)
		sx, sy := term.SubcellDimensions(resolved, buf.Caps)
		pb := term.NewPixelBuffer(rect.W*sx, rect.H*sy)
		draw(pb)
		buf.DrawImage(rect, pb, resolved)
	}, props)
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

func UseState[T any](c *Ctx, initial T) (T, func(T)) {
	return fiber.UseState(c, initial)
}

func UseStateFunc[T any](c *Ctx, initial T) (T, func(func(T) T)) {
	return fiber.UseStateFunc(c, initial)
}

func UseReducer[S, A any](c *Ctx, reducer func(S, A) S, initial S) (S, func(A)) {
	return fiber.UseReducer(c, reducer, initial)
}

func UseRef[T any](c *Ctx, initial T) *Ref[T] {
	return fiber.UseRef(c, initial)
}

func UseMemo[T any](c *Ctx, compute func() T, deps ...any) T {
	return fiber.UseMemo(c, compute, deps...)
}

func UseCallback[F any](c *Ctx, fn F, deps ...any) F {
	return fiber.UseCallback(c, fn, deps...)
}

func UseEffect(c *Ctx, create func() Cleanup, deps ...any) {
	fiber.UseEffect(c, create, deps...)
}

func UseLayoutEffect(c *Ctx, create func() Cleanup, deps ...any) {
	fiber.UseLayoutEffect(c, create, deps...)
}

func UseContext[T any](c *Ctx, key ContextKey[T]) T {
	return fiber.UseContext(c, key)
}

func UseTheme(c *Ctx) *Theme {
	return fiber.UseTheme(c)
}

func UseTransition(c *Ctx) (bool, func(func())) {
	return fiber.UseTransition(c)
}

func UseDeferredValue[T any](c *Ctx, value T) T {
	return fiber.UseDeferredValue(c, value)
}

func UseId(c *Ctx) string {
	return fiber.UseId(c)
}

func UseAsync[T any](c *Ctx, task func(context.Context) (T, error), deps ...any) AsyncState[T] {
	return fiber.UseAsync(c, task, deps...)
}

func NewResource[T any](ctx context.Context, load func(context.Context) (T, error)) *Resource[T] {
	return fiber.NewResource(ctx, load)
}

func UseResource[T any](c *Ctx, res *Resource[T]) (T, error) {
	return fiber.UseResource(c, res)
}

func UseStream[T any](c *Ctx, ch <-chan T, deps ...any) (T, bool) {
	return fiber.UseStream(c, ch, deps...)
}

func UseInterval(c *Ctx, d time.Duration, fn func()) {
	fiber.UseInterval(c, d, fn)
}

func UseSpring(c *Ctx, target float64, cfg anim.SpringConfig) float64 {
	return fiber.UseSpring(c, target, cfg)
}

func UseWindowSize(c *Ctx) Rect {
	return fiber.UseWindowSize(c)
}

func UseFocus(c *Ctx, opts FocusOpts) FocusHandle {
	return fiber.UseFocus(c, opts)
}

func UseKey(c *Ctx, fn func(*SyntheticKeyEvent)) {
	fiber.UseKey(c, fn)
}

func UseScopedKey(c *Ctx, scopeID string, global bool, fn func(*SyntheticKeyEvent)) {
	fiber.UseScopedKey(c, scopeID, global, fn)
}

func UseMeasure(c *Ctx) (func(Rect), Rect) {
	return fiber.UseMeasure(c)
}

func UseDebounce[T any](c *Ctx, value T, delay time.Duration) T {
	return fiber.UseDebounce(c, value, delay)
}

func UseThrottle[T any](c *Ctx, value T, interval time.Duration) T {
	return fiber.UseThrottle(c, value, interval)
}

func UseClipboard(c *Ctx) ClipboardHandle {
	return fiber.UseClipboard(c)
}

func UseMediaQuery(c *Ctx, query MediaQuery) bool {
	return fiber.UseMediaQuery(c, query)
}

func UseSyncExternalStore[T any](c *Ctx, subscribe func(onStoreChange func()) Cleanup, getSnapshot func() T, deps ...any) T {
	return fiber.UseSyncExternalStore(c, subscribe, getSnapshot, deps...)
}

func UseSyncExternalStoreWithEqual[T any](c *Ctx, subscribe func(onStoreChange func()) Cleanup, getSnapshot func() T, equal func(a, b T) bool, deps ...any) T {
	return fiber.UseSyncExternalStoreWithEqual(c, subscribe, getSnapshot, equal, deps...)
}

func UseApp(c *Ctx) AppHandle {
	return fiber.UseApp(c)
}

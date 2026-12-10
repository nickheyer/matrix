package matrix

import (
	"context"
	"time"

	"github.com/nickheyer/matrix/interact"
	ifiber "github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/term"
)

// Hook and runtime support types.
type (
	// Ctx is the component render context passed to functional components.
	Ctx = ifiber.Ctx
	// Cleanup is a function returned by [UseEffect] / [UseLayoutEffect] to tear down side effects.
	Cleanup = ifiber.Cleanup
	// Ref holds a mutable value persisting across renders without triggering re-renders.
	Ref[T any] = ifiber.Ref[T]
	// Resource is a [Suspense]-compatible handle for an asynchronous value.
	Resource[T any] = ifiber.Resource[T]
	// FocusDirection specifies a cardinal direction for spatial focus movement.
	FocusDirection = ifiber.FocusDirection
	// Orientation classifies viewport aspect ratio for [MediaQuery].
	Orientation = ifiber.Orientation
	// RuntimeServices exposes runtime services (clock, focus, clipboard, workers) to hooks.
	RuntimeServices = ifiber.RuntimeServices
	// FocusSubscriber is an optional [RuntimeServices] extension reporting focus transitions.
	FocusSubscriber = ifiber.FocusSubscriber
	// Clock provides current time and timers for animations and hooks.
	Clock = ifiber.Clock
	// FakeClock is a deterministic [Clock] for testing time-based hooks and springs.
	FakeClock = ifiber.FakeClock
	// AsyncOptions configures [UseAsyncWith] behavior.
	AsyncOptions = ifiber.AsyncOptions
)

// AsyncState reports the loading status, result, error, and reload trigger of [UseAsync].
type AsyncState[T any] struct {
	Data    T
	Err     error
	Loading bool
	Reload  func()
}

// FocusOpts configures a focusable element registered via [UseFocus].
type FocusOpts struct {
	ID        string
	AutoFocus bool
}

// FocusHandle reports live focus state and allows programmatic and spatial focus movement.
type FocusHandle struct {
	ID      string
	Focused bool
	Focus   func()
	Move    func(dir FocusDirection) bool
}

// MediaQuery describes responsive terminal viewport and color capability constraints for [UseMediaQuery].
type MediaQuery struct {
	MinWidth         int
	MaxWidth         int
	MinHeight        int
	MaxHeight        int
	Orientation      Orientation
	RequireColor     bool
	RequireTrueColor bool
}

// Matches reports whether viewport r and terminal capabilities caps satisfy q.
func (q MediaQuery) Matches(r term.Rect, caps term.Capabilities) bool {
	return ifiber.MediaQuery{
		MinWidth:         q.MinWidth,
		MaxWidth:         q.MaxWidth,
		MinHeight:        q.MinHeight,
		MaxHeight:        q.MaxHeight,
		Orientation:      q.Orientation,
		RequireColor:     q.RequireColor,
		RequireTrueColor: q.RequireTrueColor,
	}.Matches(r, caps)
}

// ClipboardHandle exposes terminal clipboard read and write operations from [UseClipboard].
type ClipboardHandle struct {
	Text string
	Copy func(text string)
	Read func() (string, bool)
}

// AppHandle exposes application-level controls returned by [UseApp].
type AppHandle struct {
	Quit           func()
	SetTheme       func(*Theme)
	Theme          func() *Theme
	SetTitle       func(string)
	ToggleDevTools func()
	Capabilities   func() term.Capabilities
	MoveFocus      func(dir FocusDirection) bool
}

// HoverHandle exposes pointer hover state and mouse-enter/leave handlers from [UseHover].
type HoverHandle struct {
	Hovered bool
	OnEnter func(*SyntheticMouseEvent)
	OnLeave func(*SyntheticMouseEvent)
}

// ScrollHandle exposes headless scroll offsets and handlers returned by [UseScroll].
type ScrollHandle struct {
	State     interact.ScrollState
	ScrollBy  func(dx, dy int)
	ScrollToY func(y int)
	PageUp    func()
	PageDown  func()
	ToTop     func()
	ToBottom  func()
	OnWheel   func(*SyntheticMouseEvent)
}

// DragHandle exposes headless pointer drag tracking and handlers returned by [UseDrag].
type DragHandle struct {
	State       interact.DragState
	OnMouseDown func(*SyntheticMouseEvent)
	OnMouseMove func(*SyntheticMouseEvent)
	OnMouseUp   func(*SyntheticMouseEvent)
}

// FocusDirection constants for spatial directional focus navigation.
const (
	// FocusUp moves focus to the nearest element above.
	FocusUp = ifiber.FocusUp
	// FocusDown moves focus to the nearest element below.
	FocusDown = ifiber.FocusDown
	// FocusLeft moves focus to the nearest element to the left.
	FocusLeft = ifiber.FocusLeft
	// FocusRight moves focus to the nearest element to the right.
	FocusRight = ifiber.FocusRight
)

// Orientation constants for [MediaQuery].
const (
	// OrientationAny matches any terminal aspect ratio.
	OrientationAny = ifiber.OrientationAny
	// OrientationLandscape matches terminals wider than they are tall.
	OrientationLandscape = ifiber.OrientationLandscape
	// OrientationPortrait matches terminals taller than they are wide.
	OrientationPortrait = ifiber.OrientationPortrait
)

// OnMount is a sentinel dependency for running [UseEffect] / [UseMemo] once on initial mount.
var OnMount = ifiber.OnMount

// ThemeContext provides the active *Theme throughout the component tree.
var ThemeContext = ifiber.ThemeContext

// NewFakeClock creates a deterministic [Clock] for testing time-based Hooks and keymaps.
func NewFakeClock(start time.Time) *FakeClock {
	return ifiber.NewFakeClock(start)
}

// RealClock returns the standard OS-backed [Clock].
func RealClock() Clock {
	return ifiber.RealClock()
}

// UseState manages typed component state paired with a thread-safe setter.
func UseState[T any](c *Ctx, initial T) (T, func(T)) {
	return ifiber.UseState(c, initial)
}

// UseStateFunc manages typed component state paired with a functional updater func(prev T) T.
func UseStateFunc[T any](c *Ctx, initial T) (T, func(func(T) T)) {
	return ifiber.UseStateFunc(c, initial)
}

// UseReducer manages state transitions via a pure reducer(state, action) function.
func UseReducer[S, A any](c *Ctx, reducer func(S, A) S, initial S) (S, func(A)) {
	return ifiber.UseReducer(c, reducer, initial)
}

// UseRef returns a stable mutable *Ref[T] persisting across renders without causing re-renders.
func UseRef[T any](c *Ctx, initial T) *Ref[T] {
	return ifiber.UseRef(c, initial)
}

// UsePrevious returns the committed value from the previous render along with
// whether a previous render existed.
func UsePrevious[T any](c *Ctx, value T) (T, bool) {
	return ifiber.UsePrevious(c, value)
}

// UseMemo caches an expensive derived value and recomputes only when deps change.
func UseMemo[T any](c *Ctx, compute func() T, deps ...any) T {
	return ifiber.UseMemo(c, compute, deps...)
}

// UseCallback memoizes a callback value across renders while deps stay equal.
func UseCallback[F any](c *Ctx, fn F, deps ...any) F {
	return ifiber.UseCallback(c, fn, deps...)
}

// UseEffect schedules a side effect to run asynchronously after frame paint.
// Passing no deps runs on every render; pass [OnMount] for mount-only effects.
func UseEffect(c *Ctx, create func() Cleanup, deps ...any) {
	ifiber.UseEffect(c, create, deps...)
}

// UseLayoutEffect schedules a synchronous side effect during the commit phase before paint.
func UseLayoutEffect(c *Ctx, create func() Cleanup, deps ...any) {
	ifiber.UseLayoutEffect(c, create, deps...)
}

// UseContext reads the nearest ancestor [Provider] value for key, or key.DefaultValue().
func UseContext[T any](c *Ctx, key ContextKey[T]) T {
	return ifiber.UseContext(c, key)
}

// UseTheme returns the active *Theme from [ThemeContext].
func UseTheme(c *Ctx) *Theme {
	return ifiber.UseTheme(c)
}

// UseTransition returns (isPending, startTransition) so non-urgent updates run on an
// interruptible transition lane and yield immediately to user input.
func UseTransition(c *Ctx) (bool, func(func())) {
	return ifiber.UseTransition(c)
}

// UseDeferredValue defers updating a value to a transition lane so urgent UI interactions stay responsive.
func UseDeferredValue[T any](c *Ctx, value T) T {
	return ifiber.UseDeferredValue(c, value)
}

// UseID returns a deterministic, unique string ID stable for the lifetime of this component instance.
func UseID(c *Ctx) string {
	return ifiber.UseID(c)
}

// UseAsync runs an async task in the runtime's supervised worker pool without blocking the UI thread,
// retaining previous Data across reloads and canceling its context on unmount or dependency changes.
func UseAsync[T any](c *Ctx, task func(context.Context) (T, error), deps ...any) AsyncState[T] {
	return UseAsyncWith(c, task, AsyncOptions{KeepPreviousData: true}, deps...)
}

// UseAsyncWith runs an async task like [UseAsync] configured with opts.
func UseAsyncWith[T any](c *Ctx, task func(context.Context) (T, error), opts AsyncOptions, deps ...any) AsyncState[T] {
	st := ifiber.UseAsyncWith(c, task, opts, deps...)
	return AsyncState[T]{
		Data:    st.Data,
		Err:     st.Err,
		Loading: st.Loading,
		Reload:  st.Reload,
	}
}

// NewResource starts a background loader goroutine and returns a [Suspense]-compatible [Resource].
func NewResource[T any](ctx context.Context, load func(context.Context) (T, error)) *Resource[T] {
	return ifiber.NewResource(ctx, load)
}

// UseResource reads a [Resource] inside a component, suspending to the nearest [Suspense]
// boundary until loading completes.
func UseResource[T any](c *Ctx, res *Resource[T]) (T, error) {
	return ifiber.UseResource(c, res)
}

// UseStream subscribes to a Go channel off the UI thread with automatic frame coalescing.
func UseStream[T any](c *Ctx, ch <-chan T, deps ...any) (T, bool) {
	return ifiber.UseStream(c, ch, deps...)
}

// UseInterval runs fn periodically via the runtime [Clock] with automatic cleanup on unmount
// or interval change.
func UseInterval(c *Ctx, d time.Duration, fn func()) {
	ifiber.UseInterval(c, d, fn)
}

// UseSpring animates a float64 smoothly toward target using damped spring physics at 60fps,
// dropping to 0% CPU once settled.
func UseSpring(c *Ctx, target float64, cfg SpringConfig) float64 {
	return ifiber.UseSpring(c, target, cfg.toInternal())
}

// UseWindowSize subscribes to terminal viewport dimensions and re-renders on resize.
func UseWindowSize(c *Ctx) Rect {
	return ifiber.UseWindowSize(c)
}

// UseFocus registers a focusable element with the runtime focus manager.
func UseFocus(c *Ctx, opts FocusOpts) FocusHandle {
	h := ifiber.UseFocus(c, ifiber.FocusOpts{ID: opts.ID, AutoFocus: opts.AutoFocus})
	return FocusHandle{
		ID:      h.ID,
		Focused: h.Focused,
		Focus:   h.Focus,
		Move:    h.Move,
	}
}

// UseKey subscribes to global keyboard events.
func UseKey(c *Ctx, fn func(*SyntheticKeyEvent)) {
	ifiber.UseKey(c, fn)
}

// UseScopedKey subscribes to keyboard events either globally or only when scopeID is focused.
func UseScopedKey(c *Ctx, scopeID string, global bool, fn func(*SyntheticKeyEvent)) {
	ifiber.UseScopedKey(c, scopeID, global, fn)
}

// UseKeyCapture subscribes to keyboard events before the focused element and the [UseKey]
// subscribers see them; a handler that stops propagation keeps the event from all of them.
func UseKeyCapture(c *Ctx, fn func(*SyntheticKeyEvent)) {
	ifiber.UseKeyCapture(c, fn)
}

// UseMeasure returns an OnLayout callback for [HostProps].OnLayout paired with the last measured [Rect].
func UseMeasure(c *Ctx) (func(Rect), Rect) {
	return ifiber.UseMeasure(c)
}

// UseDebounce returns a debounced copy of value that updates only after delay elapses without changes.
func UseDebounce[T any](c *Ctx, value T, delay time.Duration) T {
	return ifiber.UseDebounce(c, value, delay)
}

// UseThrottle returns a throttled copy of value updating at most once per interval with leading
// and trailing edge semantics.
func UseThrottle[T any](c *Ctx, value T, interval time.Duration) T {
	return ifiber.UseThrottle(c, value, interval)
}

// UseClipboard exposes terminal clipboard read and write operations to components.
func UseClipboard(c *Ctx) ClipboardHandle {
	h := ifiber.UseClipboard(c)
	return ClipboardHandle{
		Text: h.Text,
		Copy: h.Copy,
		Read: h.Read,
	}
}

// UseMediaQuery evaluates a responsive [MediaQuery] and re-renders only when the match flips.
func UseMediaQuery(c *Ctx, query MediaQuery) bool {
	return ifiber.UseMediaQuery(c, ifiber.MediaQuery{
		MinWidth:         query.MinWidth,
		MaxWidth:         query.MaxWidth,
		MinHeight:        query.MinHeight,
		MaxHeight:        query.MaxHeight,
		Orientation:      query.Orientation,
		RequireColor:     query.RequireColor,
		RequireTrueColor: query.RequireTrueColor,
	})
}

// UseSyncExternalStore subscribes a component to an external concurrent store using subscribe
// and getSnapshot callbacks.
func UseSyncExternalStore[T any](c *Ctx, subscribe func(onStoreChange func()) Cleanup, getSnapshot func() T, deps ...any) T {
	return ifiber.UseSyncExternalStore(c, subscribe, getSnapshot, deps...)
}

// UseSyncExternalStoreWithEqual is like [UseSyncExternalStore] with a custom snapshot equality predicate.
func UseSyncExternalStoreWithEqual[T any](c *Ctx, subscribe func(onStoreChange func()) Cleanup, getSnapshot func() T, equal func(a, b T) bool, deps ...any) T {
	return ifiber.UseSyncExternalStoreWithEqual(c, subscribe, getSnapshot, equal, deps...)
}

// UseApp returns an [AppHandle] wired to the active runtime engine for quitting, changing themes,
// moving focus spatially, setting window titles, or toggling DevTools.
func UseApp(c *Ctx) AppHandle {
	h := ifiber.UseApp(c)
	return AppHandle{
		Quit:           h.Quit,
		SetTheme:       h.SetTheme,
		Theme:          h.Theme,
		SetTitle:       h.SetTitle,
		ToggleDevTools: h.ToggleDevTools,
		Capabilities:   h.Capabilities,
		MoveFocus:      h.MoveFocus,
	}
}

// UseHover manages boolean hover state paired with OnMouseEnter and OnMouseLeave callbacks.
func UseHover(c *Ctx) HoverHandle {
	hovered, setHovered := UseState(c, false)
	return HoverHandle{
		Hovered: hovered,
		OnEnter: func(*SyntheticMouseEvent) { setHovered(true) },
		OnLeave: func(*SyntheticMouseEvent) { setHovered(false) },
	}
}

// UseScroll manages an [interact.ScrollState] clamped against content/viewport sizes
// and provides wheel and navigation helpers.
func UseScroll(c *Ctx, contentW, contentH, viewW, viewH int) ScrollHandle {
	state, setState := UseStateFunc(c, interact.ScrollState{
		ContentW:  contentW,
		ContentH:  contentH,
		ViewportW: viewW,
		ViewportH: viewH,
	})
	synced := state
	synced.ContentW = contentW
	synced.ContentH = contentH
	synced.ViewportW = viewW
	synced.ViewportH = viewH
	synced = synced.Clamp()

	update := func(fn func(interact.ScrollState) interact.ScrollState) {
		setState(func(prev interact.ScrollState) interact.ScrollState {
			prev.ContentW = contentW
			prev.ContentH = contentH
			prev.ViewportW = viewW
			prev.ViewportH = viewH
			return fn(prev)
		})
	}

	return ScrollHandle{
		State: synced,
		ScrollBy: func(dx, dy int) {
			update(func(s interact.ScrollState) interact.ScrollState { return s.ScrollBy(dx, dy) })
		},
		ScrollToY: func(y int) { update(func(s interact.ScrollState) interact.ScrollState { return s.ScrollToY(y) }) },
		PageUp:    func() { update(func(s interact.ScrollState) interact.ScrollState { return s.PageUp() }) },
		PageDown:  func() { update(func(s interact.ScrollState) interact.ScrollState { return s.PageDown() }) },
		ToTop:     func() { update(func(s interact.ScrollState) interact.ScrollState { return s.ScrollToTop() }) },
		ToBottom:  func() { update(func(s interact.ScrollState) interact.ScrollState { return s.ScrollToBottom() }) },
		OnWheel: func(ev *SyntheticMouseEvent) {
			if ev == nil {
				return
			}
			dy := 0
			switch ev.Action {
			case term.MouseWheelUp:
				dy = -3
			case term.MouseWheelDown:
				dy = 3
			}
			if dy != 0 {
				update(func(s interact.ScrollState) interact.ScrollState { return s.ScrollBy(0, dy) })
				ev.StopPropagation()
			}
		},
	}
}

// UseDrag manages an [interact.DragState] with left-button pointer handlers.
func UseDrag(c *Ctx) DragHandle {
	drag, setDrag := UseStateFunc(c, interact.DragState{})
	return DragHandle{
		State: drag,
		OnMouseDown: func(ev *SyntheticMouseEvent) {
			if ev != nil && ev.Button == term.MouseLeft {
				x, y, gx, gy := ev.X, ev.Y, ev.LocalX, ev.LocalY
				setDrag(func(d interact.DragState) interact.DragState {
					return d.Begin(x, y, gx, gy)
				})
				ev.StopPropagation()
			}
		},
		OnMouseMove: func(ev *SyntheticMouseEvent) {
			if ev != nil {
				x, y := ev.X, ev.Y
				setDrag(func(d interact.DragState) interact.DragState {
					return d.Move(x, y)
				})
			}
		},
		OnMouseUp: func(ev *SyntheticMouseEvent) {
			if ev != nil {
				setDrag(func(d interact.DragState) interact.DragState {
					next, _, _ := d.End()
					return next
				})
			}
		},
	}
}

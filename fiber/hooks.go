package fiber

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix/anim"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/vdom"
)

// Cleanup is an optional teardown callback returned from UseEffect / UseLayoutEffect.
type Cleanup func()

// effectKind distinguishes passive post-paint effects from synchronous layout effects.
type effectKind uint8

const (
	effectPassive effectKind = iota
	effectLayout
)

// effect represents a queued UseEffect or UseLayoutEffect entry on a Fiber.
type effect struct {
	kind              effectKind
	create            func() Cleanup
	destroy           Cleanup
	deps              []any
	changed           bool
	active            bool
	strictDoubleMount bool
}

// hookKind identifies the hook constructor that allocated a hook slot (used by DevTools Pro).
type hookKind uint8

const (
	hookUnknown hookKind = iota
	hookState
	hookReducer
	hookRef
	hookMemo
	hookEffect
	hookLayoutEffect
	hookId
)

func (k hookKind) String() string {
	switch k {
	case hookState:
		return "State"
	case hookReducer:
		return "Reducer"
	case hookRef:
		return "Ref"
	case hookMemo:
		return "Memo"
	case hookEffect:
		return "Effect"
	case hookLayoutEffect:
		return "LayoutEffect"
	case hookId:
		return "Id"
	default:
		return "Hook"
	}
}

// Ref holds a mutable value that persists across renders without triggering re-renders.
type Ref[T any] struct {
	Current T
}

// hook is a single node in a Fiber's linked hook list (mirrors ReactFiberHooks.js).
type hook struct {
	kind          hookKind
	memoizedState any
	queue         *updateQueue
	next          *hook
}

// stateUpdate is an atomic queued state mutation (supports both value & functional updaters).
type stateUpdate struct {
	lane   Lanes
	action func(prev any) any
}

// updateQueue is a mutex-protected pending update queue so SetState is 100% safe from ANY goroutine.
// Updates remain in pending until commitRoot clears committed updates, so interrupted concurrent
// renders never lose queued state mutations (mirrors React's baseQueue / rollback semantics).
type updateQueue struct {
	mu                sync.Mutex
	pending           []stateUpdate
	appliedInWIP      int
	lastRenderedState any
	fiber             *Fiber
	reconciler        *Reconciler
}

// enqueue appends an update and schedules the owning fiber on the given priority lane.
func (q *updateQueue) enqueue(lane Lanes, action func(prev any) any) {
	q.mu.Lock()
	q.pending = append(q.pending, stateUpdate{lane: lane, action: action})
	f := q.fiber
	rec := q.reconciler
	q.mu.Unlock()

	if rec != nil && f != nil {
		rec.ScheduleUpdateOnFiber(f, lane)
	}
}

func (q *updateQueue) peek(renderLanes Lanes) (applied []stateUpdate, skippedLanes Lanes) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		q.appliedInWIP = 0
		return nil, NoLanes
	}
	for _, u := range q.pending {
		if IsSubsetOfLanes(renderLanes, u.lane) || u.lane == NoLanes || IncludesSomeLane(renderLanes, OffscreenLane) {
			applied = append(applied, u)
		} else {
			skippedLanes = MergeLanes(skippedLanes, u.lane)
		}
	}
	q.appliedInWIP = len(q.pending)
	return applied, skippedLanes
}

func (q *updateQueue) commit(committedLanes Lanes) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 || q.appliedInWIP == 0 {
		return
	}
	limit := q.appliedInWIP
	if limit > len(q.pending) {
		limit = len(q.pending)
	}
	remaining := make([]stateUpdate, 0, len(q.pending))
	for i := 0; i < limit; i++ {
		u := q.pending[i]
		if !IsSubsetOfLanes(committedLanes, u.lane) && u.lane != NoLanes && !IncludesSomeLane(committedLanes, OffscreenLane) {
			remaining = append(remaining, u)
		}
	}
	remaining = append(remaining, q.pending[limit:]...)
	q.pending = remaining
	q.appliedInWIP = 0
}

// FocusDirection specifies a geometric direction for spatial focus navigation.
type FocusDirection uint8

const (
	FocusUp FocusDirection = iota
	FocusDown
	FocusLeft
	FocusRight
)

// RuntimeServices bridges Hooks to the runtime (window size, focus, animations, clock,
// worker pool, key listeners, clipboard, capabilities, and application controls).
type RuntimeServices interface {
	WindowSize() term.Rect
	SubscribeWindowSize(fn func(term.Rect)) Cleanup
	RegisterFocus(id string, autoFocus bool) (focused bool, focusFn func(), unregister Cleanup)
	ActiveFocusID() string
	SetFocus(id string)
	MoveFocus(dir FocusDirection) bool
	SubscribeKey(scopeID string, global bool, fn func(*layout.SyntheticKeyEvent)) Cleanup
	RegisterAnimation(fn func(dt time.Duration) (keepAlive bool)) Cleanup
	SpawnWorker(ctx context.Context, fn func(context.Context))
	Clock() Clock
	Capabilities() term.Capabilities
	CopyClipboard(text string)
	ReadClipboard() (string, bool)
	SetTheme(th *style.Theme)
	Theme() *style.Theme
	SetTitle(title string)
	ToggleDevTools()
	Quit()
}

// Ctx is the Hook execution context passed into every functional component.
type Ctx struct {
	reconciler       *Reconciler
	current          *Fiber
	workInProgress   *Fiber
	renderLanes      Lanes
	currentHook      *hook
	workInProgressHk *hook
	isMount          bool
	idCounter        int
}

// Services exposes runtime capabilities (such as Quit, Clock, Theme, or CopyClipboard) to components.
func (c *Ctx) Services() RuntimeServices {
	if c == nil || c.reconciler == nil {
		return nil
	}
	return c.reconciler.Services
}

func (c *Ctx) clock() Clock {
	if s := c.Services(); s != nil {
		if clk := s.Clock(); clk != nil {
			return clk
		}
	}
	return RealClock()
}

func (c *Ctx) nextHook() (*hook, bool) {
	if c.isMount {
		hk := &hook{}
		if c.workInProgressHk == nil {
			c.workInProgress.MemoizedState = hk
		} else {
			c.workInProgressHk.next = hk
		}
		c.workInProgressHk = hk
		return hk, true
	}

	var cur *hook
	if c.currentHook == nil {
		if c.current != nil {
			cur = c.current.MemoizedState
		}
	} else {
		cur = c.currentHook.next
	}
	if cur == nil {
		panic("matrix/fiber: rendered more hooks than during the previous render (hooks must be called unconditionally in the same order)")
	}
	c.currentHook = cur

	clone := &hook{
		kind:          cur.kind,
		memoizedState: cur.memoizedState,
		queue:         cur.queue,
	}
	if clone.queue != nil {
		clone.queue.mu.Lock()
		clone.queue.fiber = c.workInProgress
		clone.queue.mu.Unlock()
	}
	if c.workInProgressHk == nil {
		c.workInProgress.MemoizedState = clone
	} else {
		c.workInProgressHk.next = clone
	}
	c.workInProgressHk = clone
	return clone, false
}

// ThemeContext is the built-in ContextKey carrying the active *style.Theme across the component tree.
var ThemeContext = vdom.NewContext("Theme", &style.TokyoNight)

// UseState is React's core state hook with full Go generic type safety.
// The setter is thread-safe and may be called from event handlers, effects, or background goroutines.
func UseState[T any](c *Ctx, initial T) (T, func(T)) {
	val, setFn := UseStateFunc(c, initial)
	return val, func(next T) {
		setFn(func(_ T) T { return next })
	}
}

// UseStateFunc returns state paired with a functional updater func(prev T) T (avoids stale closures!).
func UseStateFunc[T any](c *Ctx, initial T) (T, func(func(T) T)) {
	hk, mounted := c.nextHook()
	if mounted {
		hk.kind = hookState
		q := &updateQueue{
			lastRenderedState: initial,
			fiber:             c.workInProgress,
			reconciler:        c.reconciler,
		}
		hk.memoizedState = initial
		hk.queue = q
	}

	q := hk.queue
	state := hk.memoizedState.(T)

	if !mounted {
		updates, skipped := q.peek(c.renderLanes)
		if skipped != NoLanes {
			c.workInProgress.Lanes = MergeLanes(c.workInProgress.Lanes, skipped)
		}
		for _, u := range updates {
			res := u.action(state)
			state = res.(T)
		}
		hk.memoizedState = state
		q.mu.Lock()
		q.lastRenderedState = state
		q.mu.Unlock()
	}

	rec := c.reconciler
	setter := func(updater func(T) T) {
		lane := rec.RequestUpdateLane()
		q.enqueue(lane, func(prev any) any {
			return updater(prev.(T))
		})
	}
	return state, setter
}

// UseReducer manages complex state transitions via a pure reducer(state, action) function.
func UseReducer[S, A any](c *Ctx, reducer func(S, A) S, initial S) (S, func(A)) {
	state, setFn := UseStateFunc(c, initial)
	if c.workInProgressHk != nil {
		c.workInProgressHk.kind = hookReducer
	}
	dispatch := func(action A) {
		setFn(func(prev S) S {
			return reducer(prev, action)
		})
	}
	return state, dispatch
}

// UseRef returns a stable mutable *Ref[T] persisting across the lifetime of the component.
func UseRef[T any](c *Ctx, initial T) *Ref[T] {
	hk, mounted := c.nextHook()
	if mounted {
		hk.kind = hookRef
		r := &Ref[T]{Current: initial}
		hk.memoizedState = r
		return r
	}
	return hk.memoizedState.(*Ref[T])
}

type valueInspectable interface {
	inspectValue() any
}

type memoState[T any] struct {
	value T
	deps  []any
}

func (m *memoState[T]) inspectValue() any { return m.value }

// UseMemo caches an expensive derived calculation and recomputes only when deps change.
func UseMemo[T any](c *Ctx, compute func() T, deps ...any) T {
	hk, mounted := c.nextHook()
	if mounted {
		hk.kind = hookMemo
		val := compute()
		hk.memoizedState = &memoState[T]{value: val, deps: cloneDeps(deps)}
		return val
	}
	prev := hk.memoizedState.(*memoState[T])
	if len(deps) > 0 && depsEqual(prev.deps, deps) {
		return prev.value
	}
	val := compute()
	hk.memoizedState = &memoState[T]{value: val, deps: cloneDeps(deps)}
	return val
}

// UseCallback memoizes a callback function across renders while deps stay equal.
func UseCallback[F any](c *Ctx, fn F, deps ...any) F {
	return UseMemo(c, func() F { return fn }, deps...)
}

// UseEffect schedules a side effect to run asynchronously AFTER paint (never blocks the UI frame!).
// Passing no deps runs on every render; pass matrix.OnMount for mount-only effects.
func UseEffect(c *Ctx, create func() Cleanup, deps ...any) {
	pushEffect(c, effectPassive, create, deps)
}

// UseLayoutEffect schedules a synchronous side effect during the commit phase before paint.
func UseLayoutEffect(c *Ctx, create func() Cleanup, deps ...any) {
	pushEffect(c, effectLayout, create, deps)
}

// OnMount is a convenient single-dependency sentinel to run UseEffect/UseMemo only once on mount.
var OnMount = struct{ mountOnly bool }{mountOnly: true}

func pushEffect(c *Ctx, kind effectKind, create func() Cleanup, deps []any) {
	hk, mounted := c.nextHook()
	if kind == effectLayout {
		hk.kind = hookLayoutEffect
	} else {
		hk.kind = hookEffect
	}
	var prevEff *effect
	if !mounted && hk.memoizedState != nil {
		prevEff = hk.memoizedState.(*effect)
	}

	changed := mounted || len(deps) == 0 || !depsEqual(prevEff.deps, deps)
	eff := &effect{
		kind:              kind,
		create:            create,
		deps:              cloneDeps(deps),
		changed:           changed,
		strictDoubleMount: mounted && c.workInProgress != nil && c.workInProgress.Mode&ModeStrict != 0,
	}
	if prevEff != nil {
		eff.destroy = prevEff.destroy
		eff.active = prevEff.active
	}
	hk.memoizedState = eff

	if changed {
		c.workInProgress.Effects = append(c.workInProgress.Effects, eff)
		if kind == effectPassive {
			c.workInProgress.Flags |= Passive
		} else {
			c.workInProgress.Flags |= Layout
		}
	}
}

// UseContext reads the nearest ancestor ContextProvider value for key, or key.DefaultValue().
// Registers a context dependency on the current Fiber so Provider updates pierce Memo bailouts.
func UseContext[T any](c *Ctx, key vdom.ContextKey[T]) T {
	if c != nil && c.workInProgress != nil {
		id := key.ID()
		found := false
		for _, existing := range c.workInProgress.ContextDeps {
			if existing == id {
				found = true
				break
			}
		}
		if !found {
			c.workInProgress.ContextDeps = append(c.workInProgress.ContextDeps, id)
		}
	}
	if val, ok := c.reconciler.readContext(key.ID()); ok {
		if typed, ok2 := val.(T); ok2 {
			return typed
		}
	}
	return key.DefaultValue()
}

// UseTheme returns the active *style.Theme from ThemeContext.
func UseTheme(c *Ctx) *style.Theme {
	t := UseContext(c, ThemeContext)
	if t == nil {
		return &style.TokyoNight
	}
	return t
}

// UseTransition returns (isPending, startTransition). Updates triggered inside startTransition
// run on an interruptible TransitionLane so urgent user input always preempts them!
func UseTransition(c *Ctx) (bool, func(func())) {
	isPending, setPending := UseState(c, false)
	rec := c.reconciler
	startTransition := func(fn func()) {
		setPending(true)
		rec.StartTransition(func() {
			fn()
			setPending(false)
		})
	}
	return isPending, startTransition
}

// UseDeferredValue defers updating a value to a TransitionLane so urgent typing/scrolling stays 60fps.
func UseDeferredValue[T any](c *Ctx, value T) T {
	deferred, setDeferred := UseState(c, value)
	rec := c.reconciler
	UseEffect(c, func() Cleanup {
		if !valuesEqual(deferred, value) {
			rec.StartTransition(func() {
				setDeferred(value)
			})
		}
		return nil
	}, value)
	return deferred
}

// UseId returns a deterministic, unique string ID stable for the lifetime of this component instance.
func UseId(c *Ctx) string {
	hk, mounted := c.nextHook()
	if mounted {
		hk.kind = hookId
		c.idCounter++
		id := fmt.Sprintf(":r%d-%d:", c.workInProgress.ID, c.idCounter)
		hk.memoizedState = id
		return id
	}
	return hk.memoizedState.(string)
}

type syncStoreState[T any] struct {
	mu          sync.Mutex
	value       T
	getSnapshot func() T
	equal       func(a, b T) bool
}

// UseSyncExternalStore subscribes a component to an external mutable store with
// zero-tearing semantics (React 18 useSyncExternalStore).
//
// subscribe must invoke onStoreChange whenever the external store mutates and return
// a Cleanup that unsubscribes. getSnapshot must return the current immutable snapshot
// and be safe to call concurrently. Pass optional deps if the backing store instance
// can swap across renders (omitting deps subscribes once on mount).
func UseSyncExternalStore[T any](
	c *Ctx,
	subscribe func(onStoreChange func()) Cleanup,
	getSnapshot func() T,
	deps ...any,
) T {
	return UseSyncExternalStoreWithEqual(c, subscribe, getSnapshot, nil, deps...)
}

// UseSyncExternalStoreWithEqual is like UseSyncExternalStore but uses a custom
// equality predicate to avoid reflection overhead on non-comparable snapshot types.
func UseSyncExternalStoreWithEqual[T any](
	c *Ctx,
	subscribe func(onStoreChange func()) Cleanup,
	getSnapshot func() T,
	equal func(a, b T) bool,
	deps ...any,
) T {
	value := getSnapshot()
	_, forceUpdate := UseStateFunc(c, uint64(0))
	stRef := UseRef(c, (*syncStoreState[T])(nil))
	if stRef.Current == nil {
		stRef.Current = &syncStoreState[T]{}
	}
	st := stRef.Current
	st.mu.Lock()
	st.value = value
	st.getSnapshot = getSnapshot
	st.equal = equal
	st.mu.Unlock()

	effDeps := deps
	if len(effDeps) == 0 {
		effDeps = []any{OnMount}
	}

	UseLayoutEffect(c, func() Cleanup {
		if subscribe == nil {
			return nil
		}
		check := func() {
			st.mu.Lock()
			snapFn := st.getSnapshot
			eqFn := st.equal
			prev := st.value
			st.mu.Unlock()

			if snapFn == nil {
				return
			}
			next := snapFn()
			same := false
			if eqFn != nil {
				same = eqFn(prev, next)
			} else {
				same = valuesEqual(prev, next)
			}
			if !same {
				forceUpdate(func(n uint64) uint64 { return n + 1 })
			}
		}

		unsub := subscribe(check)
		// Catch any mutation that occurred between render and subscribe.
		check()
		return unsub
	}, effDeps...)

	return value
}

// AsyncState represents the status of a background goroutine managed by UseAsync.
type AsyncState[T any] struct {
	Data    T
	Err     error
	Loading bool
	Reload  func()
}

// UseAsync runs an async task in the runtime's supervised worker pool without ever blocking the UI thread.
// Automatically cancels the context on unmount or when deps change!
func UseAsync[T any](c *Ctx, task func(context.Context) (T, error), deps ...any) AsyncState[T] {
	type box struct {
		data    T
		err     error
		loading bool
	}
	state, setState := UseState(c, box{loading: true})
	rev, setRev := UseState(c, 0)
	services := c.Services()

	allDeps := make([]any, 0, len(deps)+1)
	allDeps = append(allDeps, rev)
	allDeps = append(allDeps, deps...)

	UseEffect(c, func() Cleanup {
		ctx, cancel := context.WithCancel(context.Background())
		setState(box{data: state.data, loading: true})

		run := func(runCtx context.Context) {
			data, err := task(runCtx)
			if runCtx.Err() != nil {
				return
			}
			setState(box{data: data, err: err, loading: false})
		}

		if services != nil {
			services.SpawnWorker(ctx, run)
		} else {
			go run(ctx)
		}
		return func() { cancel() }
	}, allDeps...)

	return AsyncState[T]{
		Data:    state.data,
		Err:     state.err,
		Loading: state.loading,
		Reload:  func() { setRev(rev + 1) },
	}
}

// UseStream subscribes to a Go channel off the UI thread with automatic frame coalescing,
// so even 100,000 messages/sec never overwhelm the reconciler.
func UseStream[T any](c *Ctx, ch <-chan T, deps ...any) (T, bool) {
	type box struct {
		val T
		ok  bool
	}
	state, setState := UseState(c, box{})
	services := c.Services()

	allDeps := make([]any, 0, len(deps)+1)
	allDeps = append(allDeps, ch)
	allDeps = append(allDeps, deps...)

	UseEffect(c, func() Cleanup {
		if ch == nil {
			return nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		run := func(runCtx context.Context) {
			for {
				select {
				case <-runCtx.Done():
					return
				case v, ok := <-ch:
					if !ok {
						return
					}
					// Drain any immediately buffered items to coalesce bursts!
					latest := v
				drain:
					for {
						select {
						case next, ok2 := <-ch:
							if !ok2 {
								setState(box{val: latest, ok: true})
								return
							}
							latest = next
						default:
							break drain
						}
					}
					setState(box{val: latest, ok: true})
				}
			}
		}
		if services != nil {
			services.SpawnWorker(ctx, run)
		} else {
			go run(ctx)
		}
		return func() { cancel() }
	}, allDeps...)

	return state.val, state.ok
}

// UseInterval runs fn periodically via the runtime Clock (real OS ticker in production,
// deterministic FakeClock in tests) with automatic cleanup on unmount or interval change.
func UseInterval(c *Ctx, d time.Duration, fn func()) {
	fnSlot := UseRef(c, &atomic.Pointer[func()]{})
	fnCopy := fn
	fnSlot.Current.Store(&fnCopy)
	clk := c.clock()

	UseEffect(c, func() Cleanup {
		if d <= 0 {
			return nil
		}
		return clk.Every(d, func() {
			if fp := fnSlot.Current.Load(); fp != nil && *fp != nil {
				(*fp)()
			}
		})
	}, d, clk)
}

// UseDebounce returns a debounced copy of value that only updates after delay
// has elapsed without value changing. Backed by the runtime Clock so it runs
// deterministically under FakeClock in tests and cleans up cleanly on unmount.
func UseDebounce[T any](c *Ctx, value T, delay time.Duration) T {
	debounced, setDebounced := UseState(c, value)
	clk := c.clock()

	UseEffect(c, func() Cleanup {
		if valuesEqual(debounced, value) {
			return nil
		}
		if delay <= 0 {
			setDebounced(value)
			return nil
		}
		target := value
		return clk.AfterFunc(delay, func() {
			setDebounced(target)
		})
	}, value, delay, clk)

	if delay <= 0 {
		return value
	}
	return debounced
}

type throttleState[T any] struct {
	mu       sync.Mutex
	lastEmit time.Time
	hasEmit  bool
	emitted  T
	latest   T
	stop     Cleanup
}

// UseThrottle returns a throttled copy of value that updates at most once per
// interval using leading + trailing edge semantics (the final settled value is
// never lost). Backed by the runtime Clock for deterministic testing.
func UseThrottle[T any](c *Ctx, value T, interval time.Duration) T {
	throttled, setThrottled := UseState(c, value)
	clk := c.clock()
	stRef := UseRef(c, (*throttleState[T])(nil))
	if stRef.Current == nil {
		stRef.Current = &throttleState[T]{
			lastEmit: clk.Now(),
			hasEmit:  true,
			emitted:  value,
			latest:   value,
		}
	}
	st := stRef.Current

	// Cancel any pending trailing timer on unmount or when interval/clock changes.
	UseEffect(c, func() Cleanup {
		return func() {
			st.mu.Lock()
			stop := st.stop
			st.stop = nil
			st.mu.Unlock()
			if stop != nil {
				stop()
			}
		}
	}, interval, clk)

	UseEffect(c, func() Cleanup {
		st.mu.Lock()
		st.latest = value
		if interval <= 0 {
			stop := st.stop
			st.stop = nil
			changed := !valuesEqual(st.emitted, value)
			if changed {
				st.emitted = value
				st.lastEmit = clk.Now()
				st.hasEmit = true
			}
			st.mu.Unlock()
			if stop != nil {
				stop()
			}
			if changed {
				setThrottled(value)
			}
			return nil
		}

		now := clk.Now()
		elapsed := now.Sub(st.lastEmit)
		if !st.hasEmit || elapsed >= interval {
			stop := st.stop
			st.stop = nil
			changed := !valuesEqual(st.emitted, value)
			if changed {
				st.emitted = value
				st.lastEmit = now
				st.hasEmit = true
			}
			st.mu.Unlock()
			if stop != nil {
				stop()
			}
			if changed {
				setThrottled(value)
			}
			return nil
		}

		// Within throttle window: ensure a single trailing timer is armed for the
		// remainder of the window without resetting an already-armed deadline.
		if !valuesEqual(st.emitted, value) && st.stop == nil {
			remaining := interval - elapsed
			st.stop = clk.AfterFunc(remaining, func() {
				st.mu.Lock()
				st.stop = nil
				latest := st.latest
				changed := !valuesEqual(st.emitted, latest)
				if changed {
					st.emitted = latest
					st.lastEmit = clk.Now()
					st.hasEmit = true
				}
				st.mu.Unlock()
				if changed {
					setThrottled(latest)
				}
			})
		}
		st.mu.Unlock()
		return nil
	}, value, interval, clk)

	if interval <= 0 {
		return value
	}
	return throttled
}

// UseSpring animates a float64 smoothly toward target using damped spring physics at 60fps,
// automatically going idle (0% CPU) once settled!
func UseSpring(c *Ctx, target float64, cfg anim.SpringConfig) float64 {
	val, setVal := UseState(c, target)
	springRef := UseRef(c, anim.NewSpring(target, cfg))
	springRef.Current.Target = target
	springRef.Current.Config = cfg
	services := c.Services()

	UseLayoutEffect(c, func() Cleanup {
		if services == nil || springRef.Current.IsSettled() {
			return nil
		}
		return services.RegisterAnimation(func(dt time.Duration) bool {
			next := springRef.Current.Step(dt.Seconds())
			setVal(next)
			return !springRef.Current.IsSettled()
		})
	}, target)

	return val
}

// UseWindowSize subscribes to terminal viewport dimensions (re-renders automatically on SIGWINCH).
func UseWindowSize(c *Ctx) term.Rect {
	services := c.Services()
	initial := term.Rect{W: 80, H: 24}
	if services != nil {
		initial = services.WindowSize()
	}
	size, setSize := UseState(c, initial)
	UseEffect(c, func() Cleanup {
		if services == nil {
			return nil
		}
		return services.SubscribeWindowSize(func(r term.Rect) {
			setSize(r)
		})
	}, OnMount)
	return size
}

// Orientation classifies terminal viewport aspect orientation for MediaQuery.
type Orientation uint8

const (
	OrientationAny       Orientation = iota
	OrientationLandscape             // Width >= Height
	OrientationPortrait              // Height > Width
)

// MediaQuery describes responsive terminal viewport and capability breakpoints.
// Zero-valued numeric fields are unconstrained.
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
	if q.MinWidth > 0 && r.W < q.MinWidth {
		return false
	}
	if q.MaxWidth > 0 && r.W > q.MaxWidth {
		return false
	}
	if q.MinHeight > 0 && r.H < q.MinHeight {
		return false
	}
	if q.MaxHeight > 0 && r.H > q.MaxHeight {
		return false
	}
	switch q.Orientation {
	case OrientationLandscape:
		if r.W < r.H {
			return false
		}
	case OrientationPortrait:
		if r.H <= r.W {
			return false
		}
	}
	if q.RequireColor && caps.ColorProfile == style.ProfileNone {
		return false
	}
	if q.RequireTrueColor && caps.ColorProfile != style.ProfileTrueColor {
		return false
	}
	return true
}

// UseMediaQuery evaluates a responsive terminal MediaQuery and ONLY re-renders
// the component when the boolean match result actually flips across a breakpoint.
func UseMediaQuery(c *Ctx, query MediaQuery) bool {
	services := c.Services()
	eval := func(r term.Rect) bool {
		var caps term.Capabilities
		if services != nil {
			caps = services.Capabilities()
		}
		return query.Matches(r, caps)
	}

	curSize := term.Rect{W: 80, H: 24}
	if services != nil {
		curSize = services.WindowSize()
	}
	liveMatch := eval(curSize)
	_, setMatched := UseState(c, liveMatch)
	lastRef := UseRef(c, liveMatch)
	lastRef.Current = liveMatch

	UseLayoutEffect(c, func() Cleanup {
		if services == nil {
			return nil
		}
		if cur := eval(services.WindowSize()); cur != lastRef.Current {
			lastRef.Current = cur
			setMatched(cur)
		}
		return services.SubscribeWindowSize(func(r term.Rect) {
			next := eval(r)
			if next != lastRef.Current {
				lastRef.Current = next
				setMatched(next)
			}
		})
	}, query)

	return liveMatch
}

// FocusOpts configures a component's participation in the Tab / spatial focus ring.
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

// UseFocus registers a focusable element with the runtime's focus manager.
func UseFocus(c *Ctx, opts FocusOpts) FocusHandle {
	autoID := UseId(c)
	id := opts.ID
	if id == "" {
		id = autoID
	}
	services := c.Services()
	focused := false
	focusFn := func() {}
	moveFn := func(FocusDirection) bool { return false }
	if services != nil {
		focused, focusFn, _ = services.RegisterFocus(id, false)
		moveFn = services.MoveFocus
		UseLayoutEffect(c, func() Cleanup {
			_, _, unreg := services.RegisterFocus(id, opts.AutoFocus)
			return unreg
		}, id, opts.AutoFocus)
	}
	return FocusHandle{ID: id, Focused: focused, Focus: focusFn, Move: moveFn}
}

// UseKey subscribes to global keyboard events (or scoped to a focus ID if non-empty).
func UseKey(c *Ctx, fn func(*layout.SyntheticKeyEvent)) {
	UseScopedKey(c, "", true, fn)
}

// UseScopedKey subscribes to keyboard events either globally or only when scopeID is focused.
// Registered synchronously on commit (UseLayoutEffect) so overlays and modals intercept keys immediately.
func UseScopedKey(c *Ctx, scopeID string, global bool, fn func(*layout.SyntheticKeyEvent)) {
	fnRef := UseRef(c, fn)
	fnRef.Current = fn
	services := c.Services()
	UseLayoutEffect(c, func() Cleanup {
		if services == nil {
			return nil
		}
		return services.SubscribeKey(scopeID, global, func(ev *layout.SyntheticKeyEvent) {
			if f := fnRef.Current; f != nil {
				f(ev)
			}
		})
	}, scopeID, global)
}

// UseMeasure returns an OnLayout callback to attach to HostProps.OnLayout and the last measured Rect.
func UseMeasure(c *Ctx) (func(term.Rect), term.Rect) {
	rect, setRect := UseState(c, term.Rect{})
	lastRef := UseRef(c, term.Rect{})
	onLayout := func(r term.Rect) {
		if r != lastRef.Current {
			lastRef.Current = r
			setRect(r)
		}
	}
	return onLayout, rect
}

// ClipboardHandle provides terminal clipboard write (OSC 52) and session/test read access.
type ClipboardHandle struct {
	// Text holds the most recently copied or read clipboard string tracked by this hook.
	Text string
	// Copy writes text to the host terminal clipboard (OSC 52 on TTY, MemoryTerminal in tests).
	Copy func(text string)
	// Read returns the current clipboard contents when supported by the terminal backend
	// or the last text copied during this session.
	Read func() (string, bool)
}

// UseClipboard exposes terminal clipboard operations to components.
func UseClipboard(c *Ctx) ClipboardHandle {
	services := c.Services()
	initial := ""
	if services != nil {
		if txt, ok := services.ReadClipboard(); ok {
			initial = txt
		}
	}
	text, setText := UseState(c, initial)

	copyFn := func(s string) {
		if services != nil {
			services.CopyClipboard(s)
		}
		setText(s)
	}
	readFn := func() (string, bool) {
		if services != nil {
			if txt, ok := services.ReadClipboard(); ok {
				return txt, true
			}
		}
		if text != "" {
			return text, true
		}
		return "", false
	}

	return ClipboardHandle{
		Text: text,
		Copy: copyFn,
		Read: readFn,
	}
}

// AppHandle provides ergonomic access to application-level runtime controls from any component.
type AppHandle struct {
	Quit           func()
	SetTheme       func(*style.Theme)
	Theme          func() *style.Theme
	SetTitle       func(string)
	ToggleDevTools func()
	Capabilities   func() term.Capabilities
	MoveFocus      func(dir FocusDirection) bool
}

// UseApp returns an AppHandle wired to the active runtime Engine, allowing components
// to quit, switch themes, move focus spatially, set the window title, or toggle DevTools
// without threading *runtime.Engine pointers through props.
func UseApp(c *Ctx) AppHandle {
	services := c.Services()
	return AppHandle{
		Quit: func() {
			if services != nil {
				services.Quit()
			}
		},
		SetTheme: func(th *style.Theme) {
			if services != nil {
				services.SetTheme(th)
			}
		},
		Theme: func() *style.Theme {
			if services != nil {
				if th := services.Theme(); th != nil {
					return th
				}
			}
			return &style.TokyoNight
		},
		SetTitle: func(title string) {
			if services != nil {
				services.SetTitle(title)
			}
		},
		ToggleDevTools: func() {
			if services != nil {
				services.ToggleDevTools()
			}
		},
		Capabilities: func() term.Capabilities {
			if services != nil {
				return services.Capabilities()
			}
			return term.Capabilities{}
		},
		MoveFocus: func(dir FocusDirection) bool {
			if services != nil {
				return services.MoveFocus(dir)
			}
			return false
		},
	}
}

func cloneDeps(deps []any) []any {
	if len(deps) == 0 {
		return nil
	}
	cp := make([]any, len(deps))
	copy(cp, deps)
	return cp
}

func depsEqual(a, b []any) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !valuesEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func valuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb {
		return false
	}
	if ta.Comparable() {
		return a == b
	}
	return reflect.DeepEqual(a, b)
}

func formatHookValue(hk *hook) string {
	if hk == nil {
		return "<nil>"
	}
	switch hk.kind {
	case hookEffect, hookLayoutEffect:
		if eff, ok := hk.memoizedState.(*effect); ok && eff != nil {
			status := "inactive"
			if eff.active {
				status = "active"
			}
			return fmt.Sprintf("%s (deps=%d)", status, len(eff.deps))
		}
		return "effect"
	case hookRef:
		if hk.memoizedState == nil {
			return "ref(<nil>)"
		}
		rv := reflect.ValueOf(hk.memoizedState)
		if rv.Kind() == reflect.Pointer && !rv.IsNil() && rv.Elem().Kind() == reflect.Struct && rv.Elem().NumField() > 0 {
			f0 := rv.Elem().Field(0)
			if f0.CanInterface() {
				return truncateHookStr(formatAnyShort(f0.Interface()), 80)
			}
		}
		return truncateHookStr(formatAnyShort(hk.memoizedState), 80)
	case hookMemo:
		if vi, ok := hk.memoizedState.(valueInspectable); ok {
			return truncateHookStr(formatAnyShort(vi.inspectValue()), 80)
		}
		return truncateHookStr(formatAnyShort(hk.memoizedState), 80)
	default:
		return truncateHookStr(formatAnyShort(hk.memoizedState), 80)
	}
}

func formatAnyShort(v any) string {
	if v == nil {
		return "<nil>"
	}
	switch x := v.(type) {
	case string:
		return fmt.Sprintf("%q", x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return fmt.Sprintf("%v", x)
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Func:
		return "func"
	case reflect.Slice:
		if rv.Len() > 8 {
			return fmt.Sprintf("%T(len=%d)", v, rv.Len())
		}
	case reflect.Map:
		if rv.Len() > 6 {
			return fmt.Sprintf("%T(len=%d)", v, rv.Len())
		}
	}
	return fmt.Sprintf("%+v", v)
}

func truncateHookStr(s string, maxRunes int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", "")
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}

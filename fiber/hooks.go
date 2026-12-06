package fiber

import (
	"context"
	"fmt"
	"reflect"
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

// EffectKind distinguishes passive post-paint effects from synchronous layout effects.
type EffectKind uint8

const (
	EffectPassive EffectKind = iota
	EffectLayout
)

// Effect represents a queued UseEffect or UseLayoutEffect entry on a Fiber.
type Effect struct {
	Kind    EffectKind
	Create  func() Cleanup
	Destroy Cleanup
	Deps    []any
	Changed bool
}

// Ref holds a mutable value that persists across renders without triggering re-renders.
type Ref[T any] struct {
	Current T
}

// Hook is a single node in a Fiber's linked hook list (mirrors ReactFiberHooks.js).
type Hook struct {
	MemoizedState any
	Queue         *UpdateQueue
	Next          *Hook
}

// StateUpdate is an atomic queued state mutation (supports both value & functional updaters).
type StateUpdate struct {
	Lane   Lanes
	Action func(prev any) any
}

// UpdateQueue is a mutex-protected pending update queue so SetState is 100% safe from ANY goroutine.
// Updates remain in pending until commitRoot clears committed updates, so interrupted concurrent
// renders never lose queued state mutations (mirrors React's baseQueue / rollback semantics).
type UpdateQueue struct {
	mu                sync.Mutex
	pending           []StateUpdate
	appliedInWIP      int
	lastRenderedState any
	fiber             *Fiber
	reconciler        *Reconciler
}

// Enqueue appends an update and schedules the owning fiber on the given priority lane.
func (q *UpdateQueue) Enqueue(lane Lanes, action func(prev any) any) {
	q.mu.Lock()
	q.pending = append(q.pending, StateUpdate{Lane: lane, Action: action})
	f := q.fiber
	rec := q.reconciler
	q.mu.Unlock()

	if rec != nil && f != nil {
		rec.ScheduleUpdateOnFiber(f, lane)
	}
}

func (q *UpdateQueue) peek(renderLanes Lanes) (applied []StateUpdate, skippedLanes Lanes) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		q.appliedInWIP = 0
		return nil, NoLanes
	}
	for _, u := range q.pending {
		if IsSubsetOfLanes(renderLanes, u.Lane) || u.Lane == NoLanes {
			applied = append(applied, u)
		} else {
			skippedLanes = MergeLanes(skippedLanes, u.Lane)
		}
	}
	q.appliedInWIP = len(q.pending)
	return applied, skippedLanes
}

func (q *UpdateQueue) commit(committedLanes Lanes) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 || q.appliedInWIP == 0 {
		return
	}
	limit := q.appliedInWIP
	if limit > len(q.pending) {
		limit = len(q.pending)
	}
	remaining := make([]StateUpdate, 0, len(q.pending))
	for i := 0; i < limit; i++ {
		u := q.pending[i]
		if !IsSubsetOfLanes(committedLanes, u.Lane) && u.Lane != NoLanes {
			remaining = append(remaining, u)
		}
	}
	remaining = append(remaining, q.pending[limit:]...)
	q.pending = remaining
	q.appliedInWIP = 0
}

// RuntimeServices bridges Hooks to the runtime (window size, focus, animations, worker pool, key listeners).
type RuntimeServices interface {
	WindowSize() term.Rect
	SubscribeWindowSize(fn func(term.Rect)) Cleanup
	RegisterFocus(id string, autoFocus bool) (focused bool, focusFn func(), unregister Cleanup)
	SubscribeKey(scopeID string, global bool, fn func(*layout.SyntheticKeyEvent)) Cleanup
	RegisterAnimation(fn func(dt time.Duration) (keepAlive bool)) Cleanup
	SpawnWorker(ctx context.Context, fn func(context.Context))
	CopyClipboard(text string)
	Quit()
}

// Ctx is the Hook execution context passed into every functional component.
type Ctx struct {
	reconciler       *Reconciler
	current          *Fiber
	workInProgress   *Fiber
	renderLanes      Lanes
	currentHook      *Hook
	workInProgressHk *Hook
	isMount          bool
	idCounter        int
}

// Services exposes runtime capabilities (such as Quit or CopyClipboard) to components.
func (c *Ctx) Services() RuntimeServices {
	if c == nil || c.reconciler == nil {
		return nil
	}
	return c.reconciler.Services
}

func (c *Ctx) nextHook() (*Hook, bool) {
	if c.isMount {
		hk := &Hook{}
		if c.workInProgressHk == nil {
			c.workInProgress.MemoizedState = hk
		} else {
			c.workInProgressHk.Next = hk
		}
		c.workInProgressHk = hk
		return hk, true
	}

	var cur *Hook
	if c.currentHook == nil {
		if c.current != nil {
			cur = c.current.MemoizedState
		}
	} else {
		cur = c.currentHook.Next
	}
	if cur == nil {
		panic("matrix/fiber: rendered more hooks than during the previous render (hooks must be called unconditionally in the same order)")
	}
	c.currentHook = cur

	clone := &Hook{
		MemoizedState: cur.MemoizedState,
		Queue:         cur.Queue,
	}
	if clone.Queue != nil {
		clone.Queue.mu.Lock()
		clone.Queue.fiber = c.workInProgress
		clone.Queue.mu.Unlock()
	}
	if c.workInProgressHk == nil {
		c.workInProgress.MemoizedState = clone
	} else {
		c.workInProgressHk.Next = clone
	}
	c.workInProgressHk = clone
	return clone, false
}

// ThemeContext is the built-in ContextKey carrying the active *style.Theme across the component tree.
var ThemeContext = vdom.NewContext[*style.Theme]("Theme", &style.TokyoNight)

// UseState is React's core state hook with full Go generic type safety.
// The setter is thread-safe and may be called from event handlers, effects, or background goroutines.
func UseState[T any](c *Ctx, initial T) (T, func(T)) {
	val, setFn := UseStateFunc[T](c, initial)
	return val, func(next T) {
		setFn(func(_ T) T { return next })
	}
}

// UseStateFunc returns state paired with a functional updater func(prev T) T (avoids stale closures!).
func UseStateFunc[T any](c *Ctx, initial T) (T, func(func(T) T)) {
	hk, mounted := c.nextHook()
	if mounted {
		q := &UpdateQueue{
			lastRenderedState: initial,
			fiber:             c.workInProgress,
			reconciler:        c.reconciler,
		}
		hk.MemoizedState = initial
		hk.Queue = q
	}

	q := hk.Queue
	state := hk.MemoizedState.(T)

	if !mounted {
		updates, skipped := q.peek(c.renderLanes)
		if skipped != NoLanes {
			c.workInProgress.Lanes = MergeLanes(c.workInProgress.Lanes, skipped)
		}
		for _, u := range updates {
			res := u.Action(state)
			state = res.(T)
		}
		hk.MemoizedState = state
		q.mu.Lock()
		q.lastRenderedState = state
		q.mu.Unlock()
	}

	rec := c.reconciler
	setter := func(updater func(T) T) {
		lane := rec.RequestUpdateLane()
		q.Enqueue(lane, func(prev any) any {
			return updater(prev.(T))
		})
	}
	return state, setter
}

// UseReducer manages complex state transitions via a pure reducer(state, action) function.
func UseReducer[S, A any](c *Ctx, reducer func(S, A) S, initial S) (S, func(A)) {
	state, setFn := UseStateFunc[S](c, initial)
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
		r := &Ref[T]{Current: initial}
		hk.MemoizedState = r
		return r
	}
	return hk.MemoizedState.(*Ref[T])
}

type memoState[T any] struct {
	value T
	deps  []any
}

// UseMemo caches an expensive derived calculation and recomputes only when deps change.
func UseMemo[T any](c *Ctx, compute func() T, deps ...any) T {
	hk, mounted := c.nextHook()
	if mounted {
		val := compute()
		hk.MemoizedState = &memoState[T]{value: val, deps: cloneDeps(deps)}
		return val
	}
	prev := hk.MemoizedState.(*memoState[T])
	if len(deps) > 0 && depsEqual(prev.deps, deps) {
		return prev.value
	}
	val := compute()
	hk.MemoizedState = &memoState[T]{value: val, deps: cloneDeps(deps)}
	return val
}

// UseCallback memoizes a callback function across renders while deps stay equal.
func UseCallback[F any](c *Ctx, fn F, deps ...any) F {
	return UseMemo(c, func() F { return fn }, deps...)
}

// UseEffect schedules a side effect to run asynchronously AFTER paint (never blocks the UI frame!).
// Passing no deps runs on every render; pass a sentinel like nil or []any{}? In Go, pass `matrix.OnMount` (struct{}{}) for mount-only!
func UseEffect(c *Ctx, create func() Cleanup, deps ...any) {
	pushEffect(c, EffectPassive, create, deps)
}

// UseLayoutEffect schedules a synchronous side effect during the commit phase before paint.
func UseLayoutEffect(c *Ctx, create func() Cleanup, deps ...any) {
	pushEffect(c, EffectLayout, create, deps)
}

// OnMount is a convenient single-dependency sentinel to run UseEffect/UseMemo only once on mount.
var OnMount = struct{ mountOnly bool }{mountOnly: true}

func pushEffect(c *Ctx, kind EffectKind, create func() Cleanup, deps []any) {
	hk, mounted := c.nextHook()
	var prevEff *Effect
	if !mounted && hk.MemoizedState != nil {
		prevEff = hk.MemoizedState.(*Effect)
	}

	changed := mounted || len(deps) == 0 || !depsEqual(prevEff.Deps, deps)
	eff := &Effect{
		Kind:    kind,
		Create:  create,
		Deps:    cloneDeps(deps),
		Changed: changed,
	}
	if prevEff != nil {
		eff.Destroy = prevEff.Destroy
	}
	hk.MemoizedState = eff

	if changed {
		c.workInProgress.Effects = append(c.workInProgress.Effects, eff)
		if kind == EffectPassive {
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
		c.idCounter++
		id := fmt.Sprintf(":r%d-%d:", c.workInProgress.ID, c.idCounter)
		hk.MemoizedState = id
		return id
	}
	return hk.MemoizedState.(string)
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

// suspensePending is an internal sentinel panic caught by the nearest Suspense boundary.
type suspensePending struct{}

// UseSuspenseResource integrates UseAsync with React-style Suspense boundaries:
// while loading, it yields to the nearest ancestor Suspense fallback!
func UseSuspenseResource[T any](c *Ctx, task func(context.Context) (T, error), deps ...any) (T, error) {
	res := UseAsync(c, task, deps...)
	if res.Loading {
		panic(suspensePending{})
	}
	return res.Data, res.Err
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

// UseInterval runs fn periodically off the UI thread with automatic cleanup.
func UseInterval(c *Ctx, d time.Duration, fn func()) {
	fnSlot := UseRef(c, &atomic.Pointer[func()]{})
	fnCopy := fn
	fnSlot.Current.Store(&fnCopy)
	services := c.Services()

	UseEffect(c, func() Cleanup {
		if d <= 0 {
			return nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		run := func(runCtx context.Context) {
			ticker := time.NewTicker(d)
			defer ticker.Stop()
			for {
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
					if fp := fnSlot.Current.Load(); fp != nil && *fp != nil {
						(*fp)()
					}
				}
			}
		}
		if services != nil {
			services.SpawnWorker(ctx, run)
		} else {
			go run(ctx)
		}
		return func() { cancel() }
	}, d)
}

// UseSpring animates a float64 smoothly toward target using damped spring physics at 60fps,
// automatically going idle (0% CPU) once settled!
func UseSpring(c *Ctx, target float64, cfg anim.SpringConfig) float64 {
	val, setVal := UseState(c, target)
	springRef := UseRef(c, anim.NewSpring(target, cfg))
	springRef.Current.Target = target
	springRef.Current.Config = cfg
	services := c.Services()

	UseEffect(c, func() Cleanup {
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

// FocusOpts configures a component's participation in the Tab / spatial focus ring.
type FocusOpts struct {
	ID        string
	AutoFocus bool
}

// FocusHandle reports live focus state and allows programmatic focus.
type FocusHandle struct {
	ID      string
	Focused bool
	Focus   func()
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
	if services != nil {
		focused, focusFn, _ = services.RegisterFocus(id, false)
		UseLayoutEffect(c, func() Cleanup {
			_, _, unreg := services.RegisterFocus(id, opts.AutoFocus)
			return unreg
		}, id, opts.AutoFocus)
	}
	return FocusHandle{ID: id, Focused: focused, Focus: focusFn}
}

// UseKey subscribes to global keyboard events (or scoped to a focus ID if non-empty).
func UseKey(c *Ctx, fn func(*layout.SyntheticKeyEvent)) {
	UseScopedKey(c, "", true, fn)
}

// UseScopedKey subscribes to keyboard events either globally or only when scopeID is focused.
func UseScopedKey(c *Ctx, scopeID string, global bool, fn func(*layout.SyntheticKeyEvent)) {
	fnRef := UseRef(c, fn)
	fnRef.Current = fn
	services := c.Services()
	UseEffect(c, func() Cleanup {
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

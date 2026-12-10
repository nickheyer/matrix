package fiber

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/nickheyer/matrix/internal/anim"
	"github.com/nickheyer/matrix/internal/vdom"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Cleanup is an optional teardown callback returned from UseEffect / UseLayoutEffect.
type Cleanup = func()

// effectKind distinguishes passive post-paint effects from synchronous layout effects.
type effectKind uint8

const (
	effectPassive effectKind = iota
	effectLayout
)

// effectState holds shared lifecycle state for an effect slot synchronized
// between UI-thread renders/commits and off-UI FlushPassiveEffects execution.
type effectState struct {
	mu      sync.Mutex
	destroy Cleanup
	active  bool
	cleaned bool
}

func (s *effectState) isActive() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	a := s.active
	s.mu.Unlock()
	return a
}

// effect represents a queued UseEffect or UseLayoutEffect entry on a Fiber.
type effect struct {
	kind              effectKind
	create            func() Cleanup
	state             *effectState
	deps              []any
	changed           bool
	strictDoubleMount bool
	// fiber is the component the effect belongs to: a panic inside the effect is reported to
	// the nearest ErrorBoundary above it.
	fiber *Fiber
	// queuedPass is the render pass whose commit last queued this effect (render-goroutine owned).
	queuedPass uint64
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
	hookID
)

// String returns the display label for the hook kind in DevTools snapshots.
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
	case hookID:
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
	// baseState is the state before the first update the last render had to skip. Renders
	// replay the queue from here, so a low-priority update that was skipped is later applied
	// in its original position (React's update rebasing) instead of after newer updates.
	baseState any
	queue     *updateQueue
	next      *hook
}

// stateUpdate is an atomic queued state mutation (supports both value & functional updaters).
// A lane of NoLanes marks an update that has already been committed once but must be replayed
// on top of an earlier, still pending update.
type stateUpdate struct {
	lane   Lanes
	action func(prev any) any
	// seq is the update's dispatch number (Reconciler.updateSeq).
	seq uint64
	// eager is the result dispatch already computed for this update (hasEager), valid while
	// the update is applied to the state it was computed against: it was queued first, onto
	// the committed state, and stays first until a commit removes it. eagerReducer is the
	// identity of the queue's reducer at that time; the result of another reducer is not reused.
	eager        any
	hasEager     bool
	eagerReducer unsafe.Pointer
}

// appliesTo reports whether a render applies u: its lane is being rendered, it is a replay
// (NoLanes), or - in hidden content being caught up - the rest of the tree already committed it.
func (u *stateUpdate) appliesTo(r *Reconciler, lanes Lanes, catchUp bool) bool {
	if u.lane == NoLanes || IsSubsetOfLanes(lanes, u.lane) {
		return true
	}
	return catchUp && u.seq <= r.laneCommitSeq[LaneIndex(u.lane)]
}

// updateQueue is a mutex-protected pending update queue so SetState is safe from ANY goroutine.
// Updates stay in pending, in dispatch order, until the render pass that applied them commits,
// so an interrupted concurrent render never loses a queued state mutation.
type updateQueue struct {
	mu      sync.Mutex
	pending []stateUpdate
	// lastRenderedState is the state the most recent render arrived at. While pending is empty
	// it is the committed state, which is what makes the dispatch-time no-op check sound.
	lastRenderedState any
	// gen changes whenever pending or lastRenderedState does, so dispatch can tell that
	// nothing happened to the queue while it had the lock released.
	gen        uint64
	fiber      *Fiber
	reconciler *Reconciler
	// dead is set once the owning component unmounted: later dispatches are inert.
	dead bool

	// Stable setter identities handed out by UseStateFunc / UseState / UseReducer.
	setFn      any
	setValueFn any
	dispatchFn any
	// reducer is the reducer of the latest render (UseReducer), read when an action is applied.
	reducer any

	// Bookkeeping of the render pass that last processed the queue (render-goroutine owned).
	passSeq          uint64
	processedN       int
	processedLanes   Lanes
	processedCatchUp bool
}

// dispatch queues an update and schedules the owning fiber. When nothing else is queued and the
// update provably leaves the state identical, nothing is scheduled at all: no render, no commit,
// no frame.
//
// The updater is evaluated for that check with the queue unlocked (it is user code and may
// dispatch itself), so the check is only trusted if the queue is found exactly as it was left:
// an update another goroutine queued meanwhile, or a render that moved the state on, means the
// updater would be applied to something else than it was evaluated against. An evaluation that
// does hold is kept with the update, and the render that applies it does not run the updater
// (or reducer) a second time.
func (q *updateQueue) dispatch(action func(prev any) any) {
	q.mu.Lock()
	if q.dead {
		q.mu.Unlock()
		return
	}
	u := stateUpdate{action: action}
	if len(q.pending) == 0 {
		base, gen, reducer := q.lastRenderedState, q.gen, funcIdentity(q.reducer)
		q.mu.Unlock()
		next, ok := tryUpdate(action, base)
		q.mu.Lock()
		if q.dead {
			q.mu.Unlock()
			return
		}
		if ok && q.gen == gen && len(q.pending) == 0 {
			if identicalState(base, next) {
				q.mu.Unlock()
				return
			}
			u.eager, u.hasEager, u.eagerReducer = next, true, reducer
		}
	}
	rec := q.reconciler
	u.lane = rec.RequestUpdateLane()
	u.seq = rec.updateSeq.Add(1)
	q.pending = append(q.pending, u)
	q.gen++
	f := q.fiber
	lane := u.lane
	q.mu.Unlock()

	if f != nil {
		rec.ScheduleUpdateOnFiber(f, lane)
	}
}

// tryUpdate evaluates an updater outside the render phase. A panicking updater is simply
// queued; the panic then surfaces during render, where an ErrorBoundary can catch it.
func tryUpdate(action func(prev any) any, base any) (next any, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return action(base), true
}

// commitProcessed drops the updates applied by the committed render pass. Updates the pass had
// to skip stay queued, and every update applied after the first skipped one stays as well,
// relabelled NoLanes, so the next render replays it on top of the skipped update.
func (q *updateQueue) commitProcessed() {
	q.mu.Lock()
	n := min(q.processedN, len(q.pending))
	lanes, catchUp := q.processedLanes, q.processedCatchUp
	out := q.pending[:0]
	skipped := false
	for i := 0; i < n; i++ {
		u := q.pending[i]
		switch {
		case !u.appliesTo(q.reconciler, lanes, catchUp):
			skipped = true
			out = append(out, u)
		case skipped:
			u.lane = NoLanes
			out = append(out, u)
		}
	}
	out = append(out, q.pending[n:]...)
	clear(q.pending[len(out):])
	q.pending = out
	q.gen++
	q.processedN = 0
	q.mu.Unlock()
}

// kill makes the queue inert once its component unmounted and releases the fiber it pinned.
func (q *updateQueue) kill() {
	q.mu.Lock()
	q.dead = true
	q.fiber = nil
	clear(q.pending)
	q.pending = nil
	q.gen++
	q.mu.Unlock()
}

// processQueue replays the hook's pending updates for the current render lanes, starting from
// the hook's base state, and records what the render pass consumed so its commit can drop it.
func (c *Ctx) processQueue(hk *hook) {
	q := hk.queue
	rec := c.reconciler

	q.mu.Lock()
	n := len(q.pending)
	if n == 0 {
		q.mu.Unlock()
		return
	}
	rec.updateScratch = append(rec.updateScratch[:0], q.pending...)
	reducer := funcIdentity(q.reducer)
	q.mu.Unlock()

	// Inside hidden content being caught up the subtree is visited with AllLanes, but only the
	// updates of this pass's lanes, and those the rest of the tree has already committed, apply.
	lanes := c.renderLanes
	if c.catchUp {
		lanes = rec.wipRenderLanes
	}
	state := hk.baseState
	newBase := state
	skippedAny := false
	var skippedLanes Lanes
	for i := range rec.updateScratch {
		u := &rec.updateScratch[i]
		if !u.appliesTo(rec, lanes, c.catchUp) {
			if !skippedAny {
				skippedAny = true
				newBase = state
			}
			skippedLanes = MergeLanes(skippedLanes, u.lane)
			continue
		}
		if i == 0 && u.hasEager && u.eagerReducer == reducer {
			// Queued first onto the committed state, which is this hook's base state until a
			// commit removes the update: dispatch already computed exactly this step.
			state = u.eager
		} else {
			state = u.action(state)
		}
	}
	clear(rec.updateScratch)
	if !skippedAny {
		newBase = state
	}

	if !identicalState(hk.memoizedState, state) {
		c.stateChanged = true
	}
	hk.memoizedState = state
	hk.baseState = newBase

	q.mu.Lock()
	q.lastRenderedState = state
	q.gen++
	q.mu.Unlock()
	q.processedN = n
	q.processedLanes = lanes
	q.processedCatchUp = c.catchUp
	if q.passSeq != rec.passSeq {
		q.passSeq = rec.passSeq
		rec.passQueues = append(rec.passQueues, q)
	}
	if skippedLanes != NoLanes {
		c.workInProgress.Lanes = MergeLanes(c.workInProgress.Lanes, skippedLanes)
	}
}

// FocusDirection specifies a geometric direction for spatial focus navigation.
type FocusDirection uint8

// FocusDirection constants specify spatial focus movement directions.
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
	// stateChanged reports whether any state hook arrived at a different value in this render.
	stateChanged bool
	// catchUp is set while rendering hidden content that is being caught up (see
	// Reconciler.updateOffscreenComponent).
	catchUp bool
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
			c.workInProgress.memoizedState = hk
		} else {
			c.workInProgressHk.next = hk
		}
		c.workInProgressHk = hk
		return hk, true
	}

	var cur *hook
	if c.currentHook == nil {
		if c.current != nil {
			cur = c.current.memoizedState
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
		baseState:     cur.baseState,
		queue:         cur.queue,
	}
	if clone.queue != nil {
		clone.queue.mu.Lock()
		clone.queue.fiber = c.workInProgress
		clone.queue.mu.Unlock()
	}
	if c.workInProgressHk == nil {
		c.workInProgress.memoizedState = clone
	} else {
		c.workInProgressHk.next = clone
	}
	c.workInProgressHk = clone
	return clone, false
}

// ThemeContext is the built-in ContextKey carrying the active *style.Theme across the component tree.
var ThemeContext = vdom.NewContext("Theme", &style.TokyoNight)

// UseState is React's core state hook with full Go generic type safety.
// The setter is thread-safe, may be called from event handlers, effects, or background
// goroutines, and keeps the same identity for the lifetime of the component.
// Setting the value the state already has does not re-render.
func UseState[T any](c *Ctx, initial T) (T, func(T)) {
	val, setFn := UseStateFunc(c, initial)
	q := c.workInProgressHk.queue
	set, ok := q.setValueFn.(func(T))
	if !ok {
		set = func(next T) {
			setFn(func(T) T { return next })
		}
		q.setValueFn = set
	}
	return val, set
}

// UseStateFunc returns state paired with a functional updater func(prev T) T (avoids stale closures!).
// The updater must be pure: it may run more than once, and it runs outside the component.
func UseStateFunc[T any](c *Ctx, initial T) (T, func(func(T) T)) {
	return useStateFunc(c, initial, nil)
}

// useStateFunc implements UseStateFunc. A non-nil reducer (UseReducer) is installed before the
// queue is processed, so queued actions are applied with the reducer of the render that
// processes them.
func useStateFunc[T any](c *Ctx, initial T, reducer any) (T, func(func(T) T)) {
	hk, mounted := c.nextHook()
	if mounted {
		hk.kind = hookState
		q := &updateQueue{
			lastRenderedState: initial,
			fiber:             c.workInProgress,
			reconciler:        c.reconciler,
			reducer:           reducer,
		}
		q.setFn = func(updater func(T) T) {
			q.dispatch(func(prev any) any {
				return updater(stateAs[T](prev))
			})
		}
		hk.memoizedState = initial
		hk.baseState = initial
		hk.queue = q
	} else {
		if reducer != nil {
			hk.queue.mu.Lock()
			hk.queue.reducer = reducer
			hk.queue.mu.Unlock()
		}
		c.processQueue(hk)
	}
	return stateAs[T](hk.memoizedState), hk.queue.setFn.(func(func(T) T))
}

// stateAs unboxes a state value kept as any. When T is an interface type (error, vdom.Node, ...)
// a nil state is stored as a nil any, which a plain type assertion to T rejects; it is the zero
// value of T.
func stateAs[T any](v any) T {
	if v == nil {
		var zero T
		return zero
	}
	return v.(T)
}

// UseReducer manages complex state transitions via a pure reducer(state, action) function.
// dispatch keeps the same identity for the lifetime of the component and always applies the
// reducer of the latest render.
func UseReducer[S, A any](c *Ctx, reducer func(S, A) S, initial S) (S, func(A)) {
	state, setFn := useStateFunc(c, initial, reducer)
	hk := c.workInProgressHk
	hk.kind = hookReducer
	q := hk.queue
	dispatch, ok := q.dispatchFn.(func(A))
	if !ok {
		dispatch = func(action A) {
			setFn(func(prev S) S {
				q.mu.Lock()
				r, _ := q.reducer.(func(S, A) S)
				q.mu.Unlock()
				return r(prev, action)
			})
		}
		q.dispatchFn = dispatch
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
	var st *effectState
	if prevEff != nil && prevEff.state != nil {
		st = prevEff.state
	} else {
		st = &effectState{}
	}
	eff := &effect{
		kind:              kind,
		create:            create,
		state:             st,
		deps:              cloneDeps(deps),
		changed:           changed,
		strictDoubleMount: mounted && c.workInProgress != nil && c.workInProgress.Mode&ModeStrict != 0,
		fiber:             c.workInProgress,
	}
	hk.memoizedState = eff

	if changed {
		c.workInProgress.effects = append(c.workInProgress.effects, eff)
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
// startTransition keeps the same identity for the lifetime of the component.
func UseTransition(c *Ctx) (bool, func(func())) {
	isPending, setPending := UseState(c, false)
	startRef := UseRef(c, (func(func()))(nil))
	if startRef.Current == nil {
		// Built once: everything it closes over (the state setter, the reconciler) is stable.
		rec := c.reconciler
		startRef.Current = func(fn func()) {
			setPending(true)
			rec.StartTransition(func() {
				fn()
				setPending(false)
			})
		}
	}
	return isPending, startRef.Current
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

// UseID returns a deterministic, unique string ID stable for the lifetime of this component instance.
func UseID(c *Ctx) string {
	hk, mounted := c.nextHook()
	if mounted {
		hk.kind = hookID
		c.idCounter++
		id := fmt.Sprintf(":r%d-%d:", c.workInProgress.ID, c.idCounter)
		hk.memoizedState = id
		return id
	}
	return hk.memoizedState.(string)
}

// syncStoreState is what a store subscription compares a change against: the snapshot that is
// on screen. It is written by commits only, never by a render - a render may be preempted and
// thrown away, and a snapshot it read was never shown to anyone.
type syncStoreState[T any] struct {
	mu          sync.Mutex
	value       T
	getSnapshot func() T
	equal       func(a, b T) bool
	// check re-reads the store and re-renders the component if the snapshot on screen is
	// stale. Stable for the lifetime of the component; safe to call from any goroutine.
	check func()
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
	rec := c.reconciler
	_, forceUpdate := UseStateFunc(c, uint64(0))
	stRef := UseRef(c, (*syncStoreState[T])(nil))
	if stRef.Current == nil {
		st := &syncStoreState[T]{}
		st.check = func() {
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
				forceUpdate(incrementCounter)
			}
		}
		stRef.Current = st
	}
	st := stRef.Current

	// Every commit of this component records the snapshot it put on screen, then checks that
	// the store has not moved past it since the render read it. A component that rendered a
	// snapshot the store has already left is out of step with every component that rendered
	// after the change, so the correction is urgent: it is rendered before this commit is
	// painted, and the torn state never reaches the screen.
	UseLayoutEffect(c, func() Cleanup {
		st.mu.Lock()
		st.value = value
		st.getSnapshot = getSnapshot
		st.equal = equal
		st.mu.Unlock()
		rec.RunWithUrgentLane(st.check)
		return nil
	})

	effDeps := deps
	if len(effDeps) == 0 {
		effDeps = []any{OnMount}
	}

	UseLayoutEffect(c, func() Cleanup {
		if subscribe == nil {
			return nil
		}
		unsub := subscribe(st.check)
		// Catch any mutation that occurred between the commit-time check above and subscribing.
		rec.RunWithUrgentLane(st.check)
		return unsub
	}, effDeps...)

	return value
}

// AsyncOptions configures [UseAsyncWith] behavior.
type AsyncOptions struct {
	// KeepPreviousData retains the last Data value while a reload or dependency
	// re-run is in flight instead of resetting Data to the zero value.
	KeepPreviousData bool
}

// AsyncState represents the status of a background goroutine managed by UseAsync.
type AsyncState[T any] struct {
	Data    T
	Err     error
	Loading bool
	Reload  func()
}

// UseAsync runs an async task in the runtime's supervised worker pool without ever blocking the UI thread,
// retaining previous Data across reloads and canceling on unmount or dependency changes.
func UseAsync[T any](c *Ctx, task func(context.Context) (T, error), deps ...any) AsyncState[T] {
	return UseAsyncWith(c, task, AsyncOptions{KeepPreviousData: true}, deps...)
}

// UseAsyncWith runs an async task like [UseAsync] configured by opts.
func UseAsyncWith[T any](c *Ctx, task func(context.Context) (T, error), opts AsyncOptions, deps ...any) AsyncState[T] {
	type box struct {
		data    T
		err     error
		loading bool
	}
	state, setState := UseStateFunc(c, box{loading: true})
	rev, setRev := UseStateFunc(c, 0)
	services := c.Services()

	allDeps := make([]any, 0, len(deps)+1)
	allDeps = append(allDeps, rev)
	allDeps = append(allDeps, deps...)

	UseEffect(c, func() Cleanup {
		ctx, cancel := context.WithCancel(context.Background())
		// superseded is checked when the result is applied, not when it is sent: a task that
		// finishes in the instant its run is being replaced can never overwrite the newer run.
		var superseded atomic.Bool
		setState(func(prev box) box {
			if prev.loading && opts.KeepPreviousData {
				return prev
			}
			var data T
			if opts.KeepPreviousData {
				data = prev.data
			}
			return box{data: data, loading: true}
		})

		run := func(runCtx context.Context) {
			data, err := runAsyncTask(runCtx, task)
			if runCtx.Err() != nil {
				return
			}
			setState(func(prev box) box {
				if superseded.Load() {
					return prev
				}
				return box{data: data, err: err, loading: false}
			})
		}

		if services != nil {
			services.SpawnWorker(ctx, run)
		} else {
			go run(ctx)
		}
		return func() {
			superseded.Store(true)
			cancel()
		}
	}, allDeps...)

	return AsyncState[T]{
		Data:    state.data,
		Err:     state.err,
		Loading: state.loading,
		Reload:  func() { setRev(func(n int) int { return n + 1 }) },
	}
}

// UsePrevious returns the committed value from the previous render along with
// whether a previous render existed.
func UsePrevious[T any](c *Ctx, value T) (T, bool) {
	type prevBox struct {
		has   bool
		value T
	}
	ref := UseRef(c, prevBox{})
	prev := ref.Current
	UseEffect(c, func() Cleanup {
		ref.Current = prevBox{has: true, value: value}
		return nil
	})
	return prev.value, prev.has
}

// runAsyncTask runs a UseAsync task, turning a panic into the task's error: a crashed task
// reports a failure instead of leaving its component loading forever.
func runAsyncTask[T any](ctx context.Context, task func(context.Context) (T, error)) (data T, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			var zero T
			data = zero
			if e, ok := rec.(error); ok {
				err = fmt.Errorf("matrix: UseAsync task panicked: %w", e)
			} else {
				err = fmt.Errorf("matrix: UseAsync task panicked: %v", rec)
			}
		}
	}()
	return task(ctx)
}

// streamDrainCap bounds how many buffered items UseStream coalesces before it publishes the
// latest one: a producer that never lets the channel run dry still reaches the screen.
const streamDrainCap = 1024

// UseStream subscribes to a Go channel off the UI thread with automatic frame coalescing,
// so even 100,000 messages/sec never overwhelm the reconciler.
func UseStream[T any](c *Ctx, ch <-chan T, deps ...any) (T, bool) {
	type box struct {
		val T
		ok  bool
	}
	state, setState := UseStateFunc(c, box{})
	services := c.Services()

	allDeps := make([]any, 0, len(deps)+1)
	allDeps = append(allDeps, ch)
	allDeps = append(allDeps, deps...)

	UseEffect(c, func() Cleanup {
		if ch == nil {
			return nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		// superseded is checked when a value is applied, not when it is sent: a value the
		// worker had already taken off the channel when its run was replaced (unmount, channel
		// swap) can never overwrite what the newer run shows.
		var superseded atomic.Bool
		publish := func(v T) {
			setState(func(prev box) box {
				if superseded.Load() {
					return prev
				}
				return box{val: v, ok: true}
			})
		}
		run := func(runCtx context.Context) {
			for {
				select {
				case <-runCtx.Done():
					return
				case v, ok := <-ch:
					if !ok {
						return
					}
					// Drain any immediately buffered items to coalesce bursts - but only so
					// many, and never past cancellation: a channel that is always ready would
					// otherwise keep this loop from ever publishing or ending.
					latest := v
				drain:
					for n := 0; n < streamDrainCap; n++ {
						select {
						case <-runCtx.Done():
							return
						case next, ok2 := <-ch:
							if !ok2 {
								publish(latest)
								return
							}
							latest = next
						default:
							break drain
						}
					}
					if runCtx.Err() != nil {
						return
					}
					publish(latest)
				}
			}
		}
		if services != nil {
			services.SpawnWorker(ctx, run)
		} else {
			go run(ctx)
		}
		return func() {
			superseded.Store(true)
			cancel()
		}
	}, allDeps...)

	return state.val, state.ok
}

// UseInterval runs fn periodically via the runtime Clock (real OS ticker in production,
// deterministic FakeClock in tests) with automatic cleanup on unmount or interval change.
func UseInterval(c *Ctx, d time.Duration, fn func()) {
	// The slot holding the latest fn is allocated once, on mount (the initial value of a ref
	// is evaluated by every render), and written in place: a re-render allocates nothing here.
	slot := UseRef(c, (*intervalFn)(nil))
	if slot.Current == nil {
		slot.Current = &intervalFn{}
	}
	latest := slot.Current
	latest.set(fn)
	clk := c.clock()

	UseEffect(c, func() Cleanup {
		if d <= 0 {
			return nil
		}
		return clk.Every(d, latest.call)
	}, d, clk)
}

// intervalFn is the callback of the latest render of a UseInterval, read by the clock's
// goroutine.
type intervalFn struct {
	mu sync.Mutex
	fn func()
}

func (s *intervalFn) set(fn func()) {
	s.mu.Lock()
	s.fn = fn
	s.mu.Unlock()
}

func (s *intervalFn) call() {
	s.mu.Lock()
	fn := s.fn
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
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
	// Subscribing in the commit (not after paint) and re-reading the size right after closes
	// the window in which a resize could land between this render and the subscription.
	UseLayoutEffect(c, func() Cleanup {
		if services == nil {
			return nil
		}
		unsub := services.SubscribeWindowSize(func(r term.Rect) {
			setSize(r)
		})
		setSize(services.WindowSize())
		return unsub
	}, OnMount)
	return size
}

// Orientation classifies terminal viewport aspect orientation for MediaQuery.
type Orientation uint8

// Orientation constants classify viewport aspect ratios for [MediaQuery].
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
	report := useLiveBool(c, liveMatch, func() bool {
		if services == nil {
			return liveMatch
		}
		return eval(services.WindowSize())
	})

	UseLayoutEffect(c, func() Cleanup {
		if services == nil {
			return nil
		}
		unsub := services.SubscribeWindowSize(func(r term.Rect) {
			report(eval(r))
		})
		// The size may have changed between the commit-time check and the subscription.
		report(eval(services.WindowSize()))
		return unsub
	}, query)

	return liveMatch
}

// useLiveBool backs a hook that hands out a boolean it reads live on every render (a media
// query match, focused-ness). rendered is that value for the render in progress and read
// fetches it afresh. The returned report is called with the value as it is observed to be
// later, from any goroutine, and re-renders the component whenever that differs from what is
// on screen.
//
// The trigger is a counter, never the boolean itself: stored as state, the boolean drifts away
// from what was rendered as soon as a render picks up a change by another route (new props, a
// parent re-render), and a later change back to the stored value would be dropped as a no-op.
//
// What report compares against is the value of the last render that was committed, recorded
// in the commit itself - a render that is interrupted and thrown away leaves no trace - and
// the same commit reads the value once more, so a change that slipped in between the render
// and its commit is not lost either (the check useSyncExternalStore makes).
// report keeps the same identity for the lifetime of the component.
func useLiveBool(c *Ctx, rendered bool, read func() bool) (report func(now bool)) {
	_, bump := UseStateFunc(c, uint64(0))
	ref := UseRef(c, (*liveBool)(nil))
	lb := ref.Current
	if lb == nil {
		lb = &liveBool{}
		lb.report = func(now bool) {
			if lb.shown.Swap(now) != now {
				bump(incrementCounter)
			}
		}
		ref.Current = lb
	}
	UseLayoutEffect(c, func() Cleanup {
		lb.shown.Store(rendered)
		lb.report(read())
		return nil
	})
	return lb.report
}

type liveBool struct {
	shown  atomic.Bool
	report func(bool)
}

func incrementCounter(n uint64) uint64 { return n + 1 }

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

// FocusSubscriber is an optional [RuntimeServices] extension that reports keyboard focus
// changes. When the runtime implements it, UseFocus re-renders exactly the components whose
// focused state flipped, including ones below a Memo boundary that a root refresh cannot reach.
type FocusSubscriber interface {
	// SubscribeFocus registers fn to be called with the new active focus ID whenever keyboard
	// focus moves, and returns an unsubscribe Cleanup.
	SubscribeFocus(fn func(activeID string)) Cleanup
}

// UseFocus registers a focusable element with the runtime's focus manager.
func UseFocus(c *Ctx, opts FocusOpts) FocusHandle {
	autoID := UseID(c)
	id := opts.ID
	if id == "" {
		id = autoID
	}
	services := c.Services()
	focused := false
	focusFn := func() {}
	moveFn := func(FocusDirection) bool { return false }
	if services != nil {
		focused = services.ActiveFocusID() == id
		focusFn = func() { services.SetFocus(id) }
		moveFn = services.MoveFocus
	}
	// The value handed out is always the live one read above; report re-renders this component
	// when its focused-ness no longer is what it rendered.
	report := useLiveBool(c, focused, func() bool {
		return services != nil && services.ActiveFocusID() == id
	})
	UseLayoutEffect(c, func() Cleanup {
		if services == nil {
			return nil
		}
		_, _, unreg := services.RegisterFocus(id, opts.AutoFocus)
		var unsub Cleanup
		if fs, ok := services.(FocusSubscriber); ok {
			unsub = fs.SubscribeFocus(func(activeID string) {
				report(activeID == id)
			})
		}
		// Registering can itself move focus here (AutoFocus, first focusable), and focus may
		// have moved between the render and this commit.
		report(services.ActiveFocusID() == id)
		return func() {
			if unsub != nil {
				unsub()
			}
			unreg()
		}
	}, id, opts.AutoFocus)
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

// KeyCapturer is an optional [RuntimeServices] extension that lets a subscriber see key events
// before the focused element does. [UseKeyCapture] needs a runtime that implements it.
type KeyCapturer interface {
	// SubscribeKeyCapture registers fn to be called with every key event ahead of the focused
	// element and the SubscribeKey subscribers, and returns an unsubscribe Cleanup.
	SubscribeKeyCapture(fn func(*layout.SyntheticKeyEvent)) Cleanup
}

// UseKeyCapture subscribes to keyboard events ahead of everyone else: before the focused
// element's OnKeyDown and the [UseKey] and [UseScopedKey] subscribers, the newest subscriber
// first. A handler that calls StopPropagation keeps the event from all of them and from the
// built-in Tab and Ctrl+C handling.
//
// It is for a key whose meaning is settled before it is anybody's input: a keymap in the
// middle of a chord takes the key that continues the chord, whatever has focus. Ordinary
// shortcuts belong in UseKey, where the focused element has had its say first. On a runtime
// that does not implement [KeyCapturer] the handler is never called.
func UseKeyCapture(c *Ctx, fn func(*layout.SyntheticKeyEvent)) {
	fnRef := UseRef(c, fn)
	fnRef.Current = fn
	services := c.Services()
	UseLayoutEffect(c, func() Cleanup {
		kc, ok := services.(KeyCapturer)
		if !ok {
			return nil
		}
		return kc.SubscribeKeyCapture(func(ev *layout.SyntheticKeyEvent) {
			if f := fnRef.Current; f != nil {
				f(ev)
			}
		})
	}, OnMount)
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

// valuesEqual is the equality used for Hook dependencies, Memo props and context values.
// Scalars compare by value (floats bit for bit, except that any NaN equals any NaN), pointers
// and channels by identity, functions by closure identity (so a UseCallback result or a state
// setter is equal to itself across renders), and structs, arrays, slices, maps and interfaces
// element by element - two distinct slices or maps with equal contents are equal, a nil one
// differs from an empty one. Values of different types are never equal, and nesting deeper
// than maxEqualDepth compares unequal. It never panics.
func valuesEqual(a, b any) bool {
	switch av := a.(type) {
	case nil:
		return b == nil
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case int:
		bv, ok := b.(int)
		return ok && av == bv
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case float64:
		bv, ok := b.(float64)
		return ok && floatsIdentical(av, bv)
	}
	if b == nil {
		return false
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	t := va.Type()
	if t != vb.Type() {
		return false
	}
	switch plainKindOf(t) {
	case plainExact:
		return a == b
	case plainWithFloats:
		// The same bits are the same value, and a value that did not change is the usual case
		// (a theme of a few hundred floats compared on every render of its provider). Only bytes
		// that are not part of the value (padding) or two different NaNs can make equal values
		// differ in their bits; the walk over the fields settles those.
		if sameBits(a, b, t.Size()) {
			return true
		}
		return reflectEqual(va, vb, 0)
	}
	switch va.Kind() {
	case reflect.Func:
		return funcIdentity(a) == funcIdentity(b)
	case reflect.Pointer, reflect.Chan, reflect.UnsafePointer:
		return va.Pointer() == vb.Pointer()
	case reflect.Struct, reflect.Array:
		if needsAddressableCompare(t) {
			// Function fields are compared by closure identity, which reflection only
			// exposes through an addressable value.
			pa, pb := reflect.New(t).Elem(), reflect.New(t).Elem()
			pa.Set(va)
			pb.Set(vb)
			va, vb = pa, pb
		}
	}
	return reflectEqual(va, vb, 0)
}

// efaceData returns the data word of an interface value.
func efaceData(v any) unsafe.Pointer {
	return (*[2]unsafe.Pointer)(unsafe.Pointer(&v))[1]
}

// funcIdentity returns the closure pointer of a func value boxed in an interface. Func values
// are pointer-shaped, so the interface data word is the closure pointer itself.
func funcIdentity(fn any) unsafe.Pointer {
	return efaceData(fn)
}

// sameBits reports whether two values of the same plainWithFloats type of the given size,
// boxed in interfaces, consist of the same bytes. A plainWithFloats type always includes at
// least one float or complex field (so it is never pointer-shaped/directIface, even when it
// also contains string fields, whose identical header bytes imply identical immutable strings
// while differing backing pointers fall back to reflectEqual). The data word of each interface
// therefore points at its size bytes.
func sameBits(a, b any, size uintptr) bool {
	if size == 0 {
		return true
	}
	pa, pb := efaceData(a), efaceData(b)
	if pa == pb {
		return true
	}
	return bytes.Equal(unsafe.Slice((*byte)(pa), size), unsafe.Slice((*byte)(pb), size))
}

const maxEqualDepth = 64

func reflectEqual(a, b reflect.Value, depth int) bool {
	if depth > maxEqualDepth {
		return false
	}
	switch a.Kind() {
	case reflect.Bool:
		return a.Bool() == b.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return a.Int() == b.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return a.Uint() == b.Uint()
	case reflect.Float32, reflect.Float64:
		return floatsIdentical(a.Float(), b.Float())
	case reflect.Complex64, reflect.Complex128:
		x, y := a.Complex(), b.Complex()
		return floatsIdentical(real(x), real(y)) && floatsIdentical(imag(x), imag(y))
	case reflect.String:
		return a.String() == b.String()
	case reflect.Pointer, reflect.Chan, reflect.UnsafePointer:
		return a.Pointer() == b.Pointer()
	case reflect.Func:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() && b.IsNil()
		}
		if a.CanAddr() && b.CanAddr() {
			return *(*unsafe.Pointer)(a.Addr().UnsafePointer()) == *(*unsafe.Pointer)(b.Addr().UnsafePointer())
		}
		if a.CanInterface() && b.CanInterface() {
			return funcIdentity(a.Interface()) == funcIdentity(b.Interface())
		}
		return false
	case reflect.Map:
		if a.IsNil() != b.IsNil() || a.Len() != b.Len() {
			return false
		}
		if a.Pointer() == b.Pointer() {
			return true
		}
		iter := a.MapRange()
		for iter.Next() {
			bv := b.MapIndex(iter.Key())
			if !bv.IsValid() || !reflectEqual(iter.Value(), bv, depth+1) {
				return false
			}
		}
		return true
	case reflect.Slice:
		if a.IsNil() != b.IsNil() || a.Len() != b.Len() {
			return false
		}
		if a.Pointer() == b.Pointer() {
			return true
		}
		for i := 0; i < a.Len(); i++ {
			if !reflectEqual(a.Index(i), b.Index(i), depth+1) {
				return false
			}
		}
		return true
	case reflect.Array:
		for i := 0; i < a.Len(); i++ {
			if !reflectEqual(a.Index(i), b.Index(i), depth+1) {
				return false
			}
		}
		return true
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			if !reflectEqual(a.Field(i), b.Field(i), depth+1) {
				return false
			}
		}
		return true
	case reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() && b.IsNil()
		}
		ae, be := a.Elem(), b.Elem()
		if ae.Type() != be.Type() {
			return false
		}
		return reflectEqual(ae, be, depth+1)
	}
	return false
}

var addressableCompareCache sync.Map // reflect.Type -> bool

// needsAddressableCompare reports whether t holds a func value directly inside its struct or
// array layout (not behind a pointer, slice, map or interface).
func needsAddressableCompare(t reflect.Type) bool {
	if v, ok := addressableCompareCache.Load(t); ok {
		return v.(bool)
	}
	var walk func(t reflect.Type, depth int) bool
	walk = func(t reflect.Type, depth int) bool {
		if depth > maxEqualDepth {
			return false
		}
		switch t.Kind() {
		case reflect.Func:
			return true
		case reflect.Array:
			return t.Len() > 0 && walk(t.Elem(), depth+1)
		case reflect.Struct:
			for i := 0; i < t.NumField(); i++ {
				if walk(t.Field(i).Type, depth+1) {
					return true
				}
			}
		}
		return false
	}
	res := walk(t, 0)
	addressableCompareCache.Store(t, res)
	return res
}

// identicalState reports whether a state update left the state provably untouched, which lets
// the update skip its render. Only plain values qualify (booleans, numbers, strings, and
// structs or arrays made of them): they compare by value and cannot be mutated behind the
// comparison. Anything that can alias mutable data - pointers, slices, maps, interfaces,
// functions - never counts as identical, so mutating shared data and setting it again still
// re-renders.
func identicalState(a, b any) bool {
	switch av := a.(type) {
	case nil:
		return b == nil
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case int:
		bv, ok := b.(int)
		return ok && av == bv
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case float64:
		bv, ok := b.(float64)
		return ok && floatsIdentical(av, bv)
	}
	if b == nil {
		return false
	}
	t := reflect.TypeOf(a)
	if t != reflect.TypeOf(b) {
		return false
	}
	switch plainKindOf(t) {
	case plainExact:
		return a == b
	case plainWithFloats:
		if sameBits(a, b, t.Size()) {
			return true
		}
		return reflectEqual(reflect.ValueOf(a), reflect.ValueOf(b), 0)
	}
	return false
}

// floatsIdentical reports whether two floats are the same value: negative zero differs from
// zero (it prints differently), and NaN is identical to NaN.
func floatsIdentical(x, y float64) bool {
	return math.Float64bits(x) == math.Float64bits(y) || (x != x && y != y)
}

// plainKind classifies a type for value comparison.
type plainKind uint8

const (
	// notPlain types can alias mutable data (pointers, slices, maps, interfaces, functions...).
	notPlain plainKind = iota
	// plainExact types are plain values for which == is exact identity.
	plainExact
	// plainWithFloats types are plain values holding floats, which == does not tell apart
	// exactly (-0 == 0, NaN != NaN).
	plainWithFloats
)

var plainValueTypeCache sync.Map // reflect.Type -> plainKind

func plainKindOf(t reflect.Type) plainKind {
	if v, ok := plainValueTypeCache.Load(t); ok {
		return v.(plainKind)
	}
	var walk func(t reflect.Type, depth int) plainKind
	walk = func(t reflect.Type, depth int) plainKind {
		if depth > maxEqualDepth {
			return notPlain
		}
		switch t.Kind() {
		case reflect.Bool,
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
			reflect.String:
			return plainExact
		case reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
			return plainWithFloats
		case reflect.Array:
			return walk(t.Elem(), depth+1)
		case reflect.Struct:
			res := plainExact
			for i := 0; i < t.NumField(); i++ {
				switch walk(t.Field(i).Type, depth+1) {
				case notPlain:
					return notPlain
				case plainWithFloats:
					res = plainWithFloats
				}
			}
			return res
		}
		return notPlain
	}
	res := walk(t, 0)
	plainValueTypeCache.Store(t, res)
	return res
}

func formatHookValue(hk *hook) string {
	if hk == nil {
		return "<nil>"
	}
	switch hk.kind {
	case hookEffect, hookLayoutEffect:
		if eff, ok := hk.memoizedState.(*effect); ok && eff != nil {
			status := "inactive"
			if eff.state.isActive() {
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

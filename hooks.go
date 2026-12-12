package matrix

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// Cleanup is an optional teardown callback returned by [UseEffect], [UseLayoutEffect],
// [UseInsertionEffect], or callback refs.
type Cleanup = func()

type effectKind uint8

const (
	effectPassive effectKind = iota
	effectLayout
	effectInsertion
)

type effectState struct {
	mu      sync.Mutex
	destroy Cleanup
	active  bool
	cleaned bool
}

type effect struct {
	kind              effectKind
	create            func() Cleanup
	state             *effectState
	deps              []any
	changed           bool
	strictDoubleMount bool
	fiber             *fiber
	queuedPass        uint64
}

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

// Ref holds a mutable value that persists across renders without scheduling re-renders.
type Ref[T any] struct {
	Current T
}

type hook struct {
	kind          hookKind
	memoizedState any
	baseState     any
	queue         *updateQueue
	next          *hook
}

type stateUpdate struct {
	lane         laneMask
	action       func(prev any) any
	seq          uint64
	eager        any
	hasEager     bool
	eagerReducer unsafe.Pointer
}

func (u *stateUpdate) appliesTo(r *reconciler, lanes laneMask, catchUp bool) bool {
	if u.lane == noLanes || isSubsetOfLanes(lanes, u.lane) {
		return true
	}
	return catchUp && u.seq <= r.laneCommitSeq[laneIndex(u.lane)]
}

type updateQueue struct {
	mu                sync.Mutex
	pending           []stateUpdate
	lastRenderedState any
	gen               uint64
	fiber             *fiber
	reconciler        *reconciler
	dead              bool

	setFn      any
	setValueFn any
	dispatchFn any
	reducer    any

	passSeq          uint64
	processedN       int
	processedLanes   laneMask
	processedCatchUp bool
}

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

func tryUpdate(action func(prev any) any, base any) (next any, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return action(base), true
}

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
			u.lane = noLanes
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

func (q *updateQueue) kill() {
	q.mu.Lock()
	q.dead = true
	q.fiber = nil
	clear(q.pending)
	q.pending = nil
	q.gen++
	q.mu.Unlock()
}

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

	lanes := c.renderLanes
	if c.catchUp {
		lanes = rec.wipRenderLanes
	}
	state := hk.baseState
	newBase := state
	skippedAny := false
	var skippedLanes laneMask
	for i := range rec.updateScratch {
		u := &rec.updateScratch[i]
		if !u.appliesTo(rec, lanes, c.catchUp) {
			if !skippedAny {
				skippedAny = true
				newBase = state
			}
			skippedLanes = mergeLanes(skippedLanes, u.lane)
			continue
		}
		if i == 0 && u.hasEager && u.eagerReducer == reducer {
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
	if skippedLanes != noLanes {
		c.workInProgress.Lanes = mergeLanes(c.workInProgress.Lanes, skippedLanes)
	}
}

type runtimeServices interface {
	WindowSize() Rect
	subscribeWindowSize(fn func(Rect)) Cleanup
	registerFocus(id string, autoFocus bool) (focused bool, focusFn func(), unregister Cleanup)
	ActiveFocusID() string
	SetFocus(id string)
	MoveFocus(dir FocusDirection) bool
	subscribeKey(fn func(*KeyEvent)) Cleanup
	spawnWorker(ctx context.Context, fn func(context.Context))
	Clock() Clock
	Capabilities() Capabilities
	copyClipboard(text string)
	readClipboard() (string, bool)
	SetTheme(th *Theme)
	Theme() *Theme
	SetTitle(title string)
	quit()
}

// Ctx is the hook execution context passed into every functional component during render.
type Ctx struct {
	reconciler       *reconciler
	current          *fiber
	workInProgress   *fiber
	renderLanes      laneMask
	currentHook      *hook
	workInProgressHk *hook
	isMount          bool
	idCounter        int
	stateChanged     bool
	catchUp          bool
}

// Children returns the child elements passed to the component by its caller.
func (c *Ctx) Children() []Node {
	if c == nil || c.workInProgress == nil {
		return nil
	}
	return c.workInProgress.PendingChild
}

func (c *Ctx) services() runtimeServices {
	if c == nil || c.reconciler == nil {
		return nil
	}
	return c.reconciler.Services
}

func (c *Ctx) nextHook() (*hook, bool) {
	if c.isMount {
		c.workInProgress.hookCount++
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

	var clone *hook
	idx := c.workInProgress.hookCount
	c.workInProgress.hookCount++
	if idx < len(c.workInProgress.hookBuf) {
		clone = &c.workInProgress.hookBuf[idx]
		*clone = hook{
			kind:          cur.kind,
			memoizedState: cur.memoizedState,
			baseState:     cur.baseState,
			queue:         cur.queue,
		}
	} else {
		clone = &hook{
			kind:          cur.kind,
			memoizedState: cur.memoizedState,
			baseState:     cur.baseState,
			queue:         cur.queue,
		}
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

// UseState declares component state of type T with initial value initial. The returned setter is
// goroutine-safe, keeps a stable identity across renders, and skips re-rendering on identical values.
func UseState[T any](c *Ctx, initial T) (T, func(T)) {
	return useState(c, initial, nil)
}

// UseStateInit is [UseState] with a lazy initializer called only when the component mounts.
func UseStateInit[T any](c *Ctx, init func() T) (T, func(T)) {
	var zero T
	return useState(c, zero, init)
}

func useState[T any](c *Ctx, initial T, lazy func() T) (T, func(T)) {
	val, setFn := useStateFunc(c, initial, lazy, nil)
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

// UseStateFunc declares component state paired with a pure functional updater `func(prev T) T`.
func UseStateFunc[T any](c *Ctx, initial T) (T, func(func(T) T)) {
	return useStateFunc(c, initial, nil, nil)
}

// UseStateFuncInit is [UseStateFunc] with a lazy initializer called only on mount.
func UseStateFuncInit[T any](c *Ctx, init func() T) (T, func(func(T) T)) {
	var zero T
	return useStateFunc(c, zero, init, nil)
}

func useStateFunc[T any](c *Ctx, initial T, lazy func() T, reducer any) (T, func(func(T) T)) {
	hk, mounted := c.nextHook()
	if mounted {
		if lazy != nil {
			initial = lazy()
		}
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

func stateAs[T any](v any) T {
	if v == nil {
		var zero T
		return zero
	}
	return v.(T)
}

// UseReducer manages state transitions via a pure `reducer(state, action)` function.
func UseReducer[S, A any](c *Ctx, reducer func(S, A) S, initial S) (S, func(A)) {
	return useReducer(c, reducer, initial, nil)
}

// UseReducerInit is [UseReducer] with a lazy initial state `init(initialArg)` evaluated on mount.
func UseReducerInit[S, A, I any](c *Ctx, reducer func(S, A) S, initialArg I, init func(I) S) (S, func(A)) {
	var zero S
	return useReducer(c, reducer, zero, func() S { return init(initialArg) })
}

func useReducer[S, A any](c *Ctx, reducer func(S, A) S, initial S, lazy func() S) (S, func(A)) {
	state, setFn := useStateFunc(c, initial, lazy, reducer)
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

// UseRef returns a stable mutable [*Ref] persisting for the lifetime of the component.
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

type memoState[T any] struct {
	value T
	deps  []any
}

// UseMemo caches the result of compute and recomputes it only when deps change.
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

// UseCallback memoizes a callback function across renders while deps remain equal.
func UseCallback[F any](c *Ctx, fn F, deps ...any) F {
	return UseMemo(c, func() F { return fn }, deps...)
}

// UseEffect schedules a passive side effect to execute asynchronously after paint.
// Omitting deps runs after every commit; pass [OnMount] to run once on mount.
func UseEffect(c *Ctx, create func() Cleanup, deps ...any) {
	pushEffect(c, effectPassive, create, deps)
}

// UseLayoutEffect schedules a synchronous side effect during the commit phase before paint.
func UseLayoutEffect(c *Ctx, create func() Cleanup, deps ...any) {
	pushEffect(c, effectLayout, create, deps)
}

// UseInsertionEffect runs create synchronously during commit before any host mutations or layout effects.
func UseInsertionEffect(c *Ctx, create func() Cleanup, deps ...any) {
	pushEffect(c, effectInsertion, create, deps)
}

// OnMount is a dependency sentinel passed to [UseEffect], [UseLayoutEffect], or [UseMemo] to run
// only once when the component mounts.
var OnMount = struct{ mountOnly bool }{mountOnly: true}

func pushEffect(c *Ctx, kind effectKind, create func() Cleanup, deps []any) {
	hk, mounted := c.nextHook()
	if kind == effectPassive {
		hk.kind = hookEffect
	} else {
		hk.kind = hookLayoutEffect
	}
	var prevEff *effect
	if !mounted && hk.memoizedState != nil {
		prevEff = hk.memoizedState.(*effect)
	}

	changed := mounted || len(deps) == 0 || !depsEqual(prevEff.deps, deps)
	if !changed && prevEff != nil && prevEff.kind == kind {
		return
	}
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
		strictDoubleMount: mounted && c.workInProgress != nil && c.workInProgress.Mode&modeStrict != 0,
		fiber:             c.workInProgress,
	}
	hk.memoizedState = eff

	if changed {
		c.workInProgress.effects = append(c.workInProgress.effects, eff)
		switch kind {
		case effectPassive:
			c.workInProgress.Flags |= flagPassive
		case effectInsertion:
			c.workInProgress.Flags |= flagInsertion
		default:
			c.workInProgress.Flags |= flagLayout
		}
	}
}

// UseContext reads the nearest ancestor [Context.Provider] value for key (or `key.DefaultValue()`),
// subscribing the component so Provider updates pierce [Memo] bailouts.
func UseContext[T any](c *Ctx, key Context[T]) T {
	if c != nil && c.workInProgress != nil {
		id := key.id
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
		c.workInProgress.contextMask |= contextBit(id)
	}
	if val, ok := c.reconciler.readContext(key.id); ok {
		if typed, ok2 := val.(T); ok2 {
			return typed
		}
	}
	return key.DefaultValue()
}

// UseTheme returns the active [*Theme] from [ThemeContext].
func UseTheme(c *Ctx) *Theme {
	t := UseContext(c, ThemeContext)
	if t == nil {
		return &TokyoNight
	}
	return t
}

// UseTransition returns `(isPending, startTransition)` for scheduling interruptible low-priority
// state updates that yield to urgent user input.
func UseTransition(c *Ctx) (bool, func(func())) {
	isPending, setPending := UseState(c, false)
	startRef := UseRef(c, (func(func()))(nil))
	if startRef.Current == nil {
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

// UseAsyncTransition runs long-lived async work on a supervised background goroutine while keeping
// `isPending` true and holding [UseOptimistic] updates until the goroutine finishes.
func UseAsyncTransition(c *Ctx) (bool, func(func(context.Context))) {
	pending, setPending := UseStateFunc(c, 0)
	startRef := UseRef(c, (func(func(context.Context)))(nil))
	if startRef.Current == nil {
		rec, services := c.reconciler, c.services()
		startRef.Current = func(fn func(context.Context)) {
			setPending(func(n int) int { return n + 1 })
			rec.beginAsyncTransition()
			run := func(ctx context.Context) {
				func() {
					defer func() { _ = recover() }()
					fn(ctx)
				}()
				rec.StartTransition(func() {
					setPending(func(n int) int { return n - 1 })
					rec.endAsyncTransition()
				})
			}
			if services != nil {
				services.spawnWorker(context.Background(), run)
			} else {
				go run(context.Background())
			}
		}
	}
	return pending > 0, startRef.Current
}

// UseDeferredValue returns a deferred copy of value updated on an interruptible transition lane.
func UseDeferredValue[T any](c *Ctx, value T, initial ...T) T {
	start := value
	if len(initial) > 0 {
		start = initial[0]
	}
	deferred, setDeferred := UseState(c, start)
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

// UseID returns a deterministic unique string ID stable for the lifetime of the component instance.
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

type syncStoreState[T any] struct {
	mu          sync.Mutex
	value       T
	getSnapshot func() T
	equal       func(a, b T) bool
	check       func()
}

// UseSyncExternalStore subscribes a component to an external mutable store with zero-tearing semantics.
func UseSyncExternalStore[T any](
	c *Ctx,
	subscribe func(onStoreChange func()) Cleanup,
	getSnapshot func() T,
	deps ...any,
) T {
	return UseSyncExternalStoreWithEqual(c, subscribe, getSnapshot, nil, deps...)
}

// UseSyncExternalStoreWithEqual is [UseSyncExternalStore] with a custom snapshot equality predicate.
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
		rec.RunWithUrgentLane(st.check)
		return unsub
	}, effDeps...)

	return value
}

// UseWindowSize subscribes to terminal viewport dimensions and re-renders on resize.
func UseWindowSize(c *Ctx) Rect {
	services := c.services()
	initial := Rect{W: 80, H: 24}
	if services != nil {
		initial = services.WindowSize()
	}
	size, setSize := UseState(c, initial)
	UseLayoutEffect(c, func() Cleanup {
		if services == nil {
			return nil
		}
		unsub := services.subscribeWindowSize(func(r Rect) {
			setSize(r)
		})
		setSize(services.WindowSize())
		return unsub
	}, OnMount)
	return size
}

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

// FocusOpts configures a component's participation in the keyboard focus ring via [UseFocus].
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

type focusSubscriber interface {
	subscribeFocus(fn func(activeID string)) Cleanup
}

// UseFocus registers a focusable target with the runtime focus manager and re-renders when its
// focused state flips.
func UseFocus(c *Ctx, opts FocusOpts) FocusHandle {
	autoID := UseID(c)
	id := opts.ID
	if id == "" {
		id = autoID
	}
	services := c.services()
	focused := false
	focusFn := func() {}
	moveFn := func(FocusDirection) bool { return false }
	if services != nil {
		focused = services.ActiveFocusID() == id
		focusFn = func() { services.SetFocus(id) }
		moveFn = services.MoveFocus
	}
	report := useLiveBool(c, focused, func() bool {
		return services != nil && services.ActiveFocusID() == id
	})
	UseLayoutEffect(c, func() Cleanup {
		if services == nil {
			return nil
		}
		_, _, unreg := services.registerFocus(id, opts.AutoFocus)
		var unsub Cleanup
		if fs, ok := services.(focusSubscriber); ok {
			unsub = fs.subscribeFocus(func(activeID string) {
				report(activeID == id)
			})
		}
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

// UseKey subscribes fn to every key event that reaches the root (newest subscriber first).
func UseKey(c *Ctx, fn func(*KeyEvent)) {
	fnRef := UseRef(c, fn)
	fnRef.Current = fn
	services := c.services()
	UseLayoutEffect(c, func() Cleanup {
		if services == nil {
			return nil
		}
		return services.subscribeKey(func(ev *KeyEvent) {
			if f := fnRef.Current; f != nil {
				f(ev)
			}
		})
	}, OnMount)
}

// ClipboardHandle provides terminal clipboard write (OSC 52) and session/test read access.
type ClipboardHandle struct {
	Text string
	Copy func(text string)
	Read func() (string, bool)
}

// UseClipboard exposes terminal clipboard operations to components.
func UseClipboard(c *Ctx) ClipboardHandle {
	services := c.services()
	initial := ""
	if services != nil {
		if txt, ok := services.readClipboard(); ok {
			initial = txt
		}
	}
	text, setText := UseState(c, initial)

	copyFn := func(s string) {
		if services != nil {
			services.copyClipboard(s)
		}
		setText(s)
	}
	readFn := func() (string, bool) {
		if services != nil {
			if txt, ok := services.readClipboard(); ok {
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

// AppHandle provides access to application-level runtime controls from any component via [UseApp].
type AppHandle struct {
	Quit         func()
	SetTheme     func(*Theme)
	Theme        func() *Theme
	SetTitle     func(string)
	Capabilities func() Capabilities
	MoveFocus    func(dir FocusDirection) bool
	Clock        func() Clock
}

// UseApp returns an [AppHandle] wired to the active [Root].
func UseApp(c *Ctx) AppHandle {
	services := c.services()
	return AppHandle{
		Quit: func() {
			if services != nil {
				services.quit()
			}
		},
		SetTheme: func(th *Theme) {
			if services != nil {
				services.SetTheme(th)
			}
		},
		Theme: func() *Theme {
			if services != nil {
				if th := services.Theme(); th != nil {
					return th
				}
			}
			return &TokyoNight
		},
		SetTitle: func(title string) {
			if services != nil {
				services.SetTitle(title)
			}
		},
		Capabilities: func() Capabilities {
			if services != nil {
				return services.Capabilities()
			}
			return Capabilities{}
		},
		MoveFocus: func(dir FocusDirection) bool {
			if services != nil {
				return services.MoveFocus(dir)
			}
			return false
		},
		Clock: func() Clock {
			if services != nil {
				return services.Clock()
			}
			return nil
		},
	}
}

type frameRegistrar interface {
	registerFrame(fn func(dt time.Duration)) Cleanup
}

// UseFrame registers fn to run on every rendered frame while active is true, receiving the
// elapsed duration dt since the previous frame. Because fn is wrapped via [UseEffectEvent],
// it always observes current component state without re-registering on every render.
func UseFrame(c *Ctx, active bool, fn func(dt time.Duration)) {
	onFrame := UseEffectEvent(c, func(dt time.Duration) {
		if fn != nil {
			fn(dt)
		}
	})
	services := c.services()
	UseEffect(c, func() Cleanup {
		if !active || services == nil {
			return nil
		}
		if fr, ok := services.(frameRegistrar); ok {
			return fr.registerFrame(onFrame)
		}
		return nil
	}, active)
}

// UseInterval runs fn repeatedly every d on the active [Root] [Clock] while the component is mounted
// and d > 0. Because fn is wrapped via [UseEffectEvent], it always observes current component state
// without restarting the interval on every render.
func UseInterval(c *Ctx, d time.Duration, fn func()) {
	onTick := UseEffectEvent(c, func() {
		if fn != nil {
			fn()
		}
	})
	services := c.services()
	UseEffect(c, func() Cleanup {
		if d <= 0 || services == nil {
			return nil
		}
		clk := services.Clock()
		if clk == nil {
			return nil
		}
		return clk.Every(d, onTick)
	}, d)
}

// UseTimeout schedules fn to run once after d on the active [Root] [Clock] while the component is
// mounted and d >= 0 (pass a negative duration to disable).
func UseTimeout(c *Ctx, d time.Duration, fn func()) {
	onFire := UseEffectEvent(c, func() {
		if fn != nil {
			fn()
		}
	})
	services := c.services()
	UseEffect(c, func() Cleanup {
		if d < 0 || services == nil {
			return nil
		}
		clk := services.Clock()
		if clk == nil {
			return nil
		}
		return clk.AfterFunc(d, onFire)
	}, d)
}

// UseImperativeHandle assigns `create()` to `ref.Current` during commit and resets it on unmount.
func UseImperativeHandle[T any](c *Ctx, ref *Ref[T], create func() T, deps ...any) {
	if len(deps) > 0 {
		deps = append(deps, ref)
	}
	UseLayoutEffect(c, func() Cleanup {
		if ref == nil {
			return nil
		}
		ref.Current = create()
		return func() {
			var zero T
			ref.Current = zero
		}
	}, deps...)
}

type actionState[S, P any] struct {
	mu       sync.Mutex
	latest   S
	amu      sync.Mutex
	action   func(context.Context, S, P) S
	dispatch func(P)
}

func (as *actionState[S, P]) setAction(fn func(context.Context, S, P) S) {
	as.amu.Lock()
	as.action = fn
	as.amu.Unlock()
}

func (as *actionState[S, P]) currentAction() func(context.Context, S, P) S {
	as.amu.Lock()
	defer as.amu.Unlock()
	return as.action
}

// UseActionState serializes asynchronous actions off the render goroutine, returning `(state, dispatch, isPending)`.
func UseActionState[S, P any](c *Ctx, action func(ctx context.Context, prev S, payload P) S, initial S) (S, func(P), bool) {
	state, setState := UseState(c, initial)
	pending, setPending := UseStateFunc(c, 0)
	holder := UseRef(c, (*actionState[S, P])(nil))
	if holder.Current == nil {
		as := &actionState[S, P]{latest: initial}
		rec, services := c.reconciler, c.services()
		as.dispatch = func(p P) {
			setPending(func(n int) int { return n + 1 })
			rec.beginAsyncTransition()
			run := func(ctx context.Context) {
				as.mu.Lock()
				defer as.mu.Unlock()
				next, ok := as.latest, false
				func() {
					defer func() { _ = recover() }()
					next = as.currentAction()(ctx, as.latest, p)
					ok = true
				}()
				if ok {
					as.latest = next
				}
				rec.StartTransition(func() {
					if ok {
						setState(next)
					}
					setPending(func(n int) int { return n - 1 })
					rec.endAsyncTransition()
				})
			}
			if services != nil {
				services.spawnWorker(context.Background(), run)
			} else {
				go run(context.Background())
			}
		}
		holder.Current = as
	}
	holder.Current.setAction(action)
	return state, holder.Current.dispatch, pending > 0
}

type optimisticState[T, A any] struct {
	base  T
	items []A
}

// UseOptimistic overlays temporary optimistic updates onto passthrough through reducer until the
// enclosing transition settles or passthrough advances.
func UseOptimistic[T, A any](c *Ctx, passthrough T, reducer func(current T, optimistic A) T) (T, func(A)) {
	st, setSt := UseStateFunc(c, optimisticState[T, A]{})
	holder := UseRef(c, (*optimisticHolder[T, A])(nil))
	if holder.Current == nil {
		holder.Current = newOptimisticHolder(c.reconciler, passthrough, setSt)
	}
	h := holder.Current
	h.setLatest(passthrough)
	value := passthrough
	if len(st.items) > 0 && valuesEqual(st.base, passthrough) {
		for _, a := range st.items {
			value = reducer(value, a)
		}
	}
	return value, h.add
}

type optimisticHolder[T, A any] struct {
	mu     sync.Mutex
	latest T
	setSt  func(func(optimisticState[T, A]) optimisticState[T, A])
	rec    *reconciler
	clear  *optimisticClear
}

func newOptimisticHolder[T, A any](rec *reconciler, passthrough T, setSt func(func(optimisticState[T, A]) optimisticState[T, A])) *optimisticHolder[T, A] {
	h := &optimisticHolder[T, A]{latest: passthrough, setSt: setSt, rec: rec}
	h.clear = &optimisticClear{fn: func() {
		setSt(func(optimisticState[T, A]) optimisticState[T, A] { return optimisticState[T, A]{} })
	}}
	return h
}

func (h *optimisticHolder[T, A]) setLatest(v T) {
	h.mu.Lock()
	h.latest = v
	h.mu.Unlock()
}

func (h *optimisticHolder[T, A]) getLatest() T {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.latest
}

func (h *optimisticHolder[T, A]) add(a A) {
	inTransition := h.rec.inTransition()
	h.rec.RunWithUrgentLane(func() {
		h.setSt(func(s optimisticState[T, A]) optimisticState[T, A] {
			if latest := h.getLatest(); len(s.items) == 0 || !valuesEqual(s.base, latest) {
				s = optimisticState[T, A]{base: latest}
			}
			s.items = append(slices.Clone(s.items), a)
			return s
		})
	})
	switch {
	case h.rec.deferOptimisticClear(h.clear):
	case inTransition:
		h.clear.fn()
	}
}

// UseEffectEvent returns a stable function wrapper that always invokes the latest fn closure,
// allowing effects to read current props and state without re-subscribing.
func UseEffectEvent[F any](c *Ctx, fn F) F {
	switch f := any(fn).(type) {
	case func():
		cell := UseRef(c, (*atomic.Pointer[func()])(nil))
		if cell.Current == nil {
			cell.Current = new(atomic.Pointer[func()])
			cell.Current.Store(&f)
		}
		latest := cell.Current
		UseInsertionEffect(c, func() Cleanup {
			latest.Store(&f)
			return nil
		})
		stable := UseRef(c, (func())(nil))
		if stable.Current == nil {
			stable.Current = func() {
				if cur := latest.Load(); cur != nil && *cur != nil {
					(*cur)()
				}
			}
		}
		return any(stable.Current).(F)
	case func(time.Duration):
		cell := UseRef(c, (*atomic.Pointer[func(time.Duration)])(nil))
		if cell.Current == nil {
			cell.Current = new(atomic.Pointer[func(time.Duration)])
			cell.Current.Store(&f)
		}
		latest := cell.Current
		UseInsertionEffect(c, func() Cleanup {
			latest.Store(&f)
			return nil
		})
		stable := UseRef(c, (func(time.Duration))(nil))
		if stable.Current == nil {
			stable.Current = func(dt time.Duration) {
				if cur := latest.Load(); cur != nil && *cur != nil {
					(*cur)(dt)
				}
			}
		}
		return any(stable.Current).(F)
	}
	v := reflect.ValueOf(fn)
	if v.Kind() != reflect.Func {
		panic("matrix: UseEffectEvent needs a function")
	}
	// The wrapper is called from timer goroutines (UseInterval, UseTimeout on the wall clock)
	// while a commit on the loop goroutine swaps in the next render's closure.
	cell := UseRef(c, (*atomic.Pointer[reflect.Value])(nil))
	if cell.Current == nil {
		cell.Current = new(atomic.Pointer[reflect.Value])
		cell.Current.Store(&v)
	}
	latest := cell.Current
	UseInsertionEffect(c, func() Cleanup {
		latest.Store(&v)
		return nil
	})
	stable := UseRef(c, any(nil))
	if stable.Current == nil {
		t := v.Type()
		stable.Current = reflect.MakeFunc(t, func(args []reflect.Value) []reflect.Value {
			fn := latest.Load()
			if t.IsVariadic() {
				return fn.CallSlice(args)
			}
			return fn.Call(args)
		}).Interface()
	}
	return stable.Current.(F)
}

// UseDebugValue records a custom hook debug label in its hook slot.
func UseDebugValue(c *Ctx, value any, _ ...func(any) any) {
	hk, mounted := c.nextHook()
	if mounted {
		hk.kind = hookUnknown
	}
	hk.memoizedState = value
}

// StartTransition marks all state updates dispatched inside fn as an interruptible transition.
func StartTransition(c *Ctx, fn func()) { c.reconciler.StartTransition(fn) }

// FlushSync marks all state updates dispatched inside fn as urgent so they commit ahead of transitions.
func FlushSync(c *Ctx, fn func()) { c.reconciler.RunWithUrgentLane(fn) }

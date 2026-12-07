package fiber

import (
	"fmt"
	"math/bits"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/vdom"
)

// RenderStats reports timing and fiber work counts for a single render/commit pass.
type RenderStats struct {
	UnitsProcessed int
	FibersBailed   int
	RenderDuration time.Duration
	CommitDuration time.Duration
	Lanes          Lanes
	ExpiredLanes   Lanes
	Interrupted    bool
	SlowComponents []SlowRenderRecord
}

// SlowRenderRecord flags any component whose render exceeded the frame budget.
type SlowRenderRecord struct {
	Name     string
	Duration time.Duration
}

// fiberRoot is the top-level container anchoring the double-buffered Fiber trees.
type fiberRoot struct {
	current         *Fiber
	container       *layout.Node
	portals         []*layout.Node
	pendingLanes    Lanes
	expiredLanes    Lanes
	expirationTimes [32]time.Time
	rootElement     vdom.Node
}

type contextEntry struct {
	id    uint64
	value any
}

type scheduledUpdate struct {
	fiber *Fiber
	lane  Lanes
}

// Reconciler executes the React Fiber concurrent work loop, lane scheduling,
// double-buffered commits, and post-paint passive effect flushing.
type Reconciler struct {
	mu sync.Mutex

	root        *fiberRoot
	Services    RuntimeServices
	OnSchedule  func(Lanes)
	ShouldYield func() bool

	// Thread-safe inbox of updates dispatched from any goroutine; drained on the reconciler goroutine
	// so Fiber structs are NEVER mutated concurrently across goroutines!
	pendingSchedules []scheduledUpdate

	// Active concurrent WIP state (preserved across time slices!)
	wipRoot          *Fiber
	wip              *Fiber
	wipRenderLanes   Lanes
	transitionDepth  atomic.Int32
	urgentDepth      atomic.Int32
	nextTransLaneBit atomic.Uint32

	// Context stack during render phase
	contextStack []contextEntry

	// Queued effects from last commit
	pendingLayoutDestroys []Cleanup
	pendingLayoutEffects  []*effect
	pendingPassiveEffects []*effect
	pendingDestroyEffects []Cleanup

	// StrictMode enables double-invoking pure render functions and double-mounting effects.
	StrictMode bool

	// Watchdog threshold for slow-render profiling
	SlowThreshold        time.Duration
	lastStats            RenderStats
	starvationPromotions atomic.Uint64
	commitSeq            uint64
	renderSeq            uint64
}

// NewReconciler creates a Reconciler mounted onto a root layout.Node container.
func NewReconciler(container *layout.Node, services RuntimeServices) *Reconciler {
	if container == nil {
		container = layout.NewNode(layout.KindBox, "root")
		container.Style.FlexDirection = style.Column
	}
	hostRoot := newFiber(HostRoot, nil, "")
	hostRoot.Name = "HostRoot"
	root := &fiberRoot{
		current:   hostRoot,
		container: container,
	}
	hostRoot.StateNode = root

	return &Reconciler{
		root:          root,
		Services:      services,
		SlowThreshold: 8 * time.Millisecond,
	}
}

// Container returns the root host layout container managed by this Reconciler.
func (r *Reconciler) Container() *layout.Node {
	return r.root.container
}

// Portals returns the currently committed top-level Portal overlay nodes.
func (r *Reconciler) Portals() []*layout.Node {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.root.portals
}

// Snapshot returns a read-only FiberSnapshot of the currently committed Fiber tree.
func (r *Reconciler) Snapshot() *FiberSnapshot {
	r.mu.Lock()
	cur := r.root.current
	seq := r.commitSeq
	r.mu.Unlock()
	return snapshotTreeWithSeq(cur, seq)
}

// Render schedules a root VDOM element update on SyncLane.
func (r *Reconciler) Render(el vdom.Node) {
	r.mu.Lock()
	r.root.rootElement = el
	r.pendingSchedules = append(r.pendingSchedules, scheduledUpdate{fiber: nil, lane: SyncLane})
	r.root.pendingLanes = MergeLanes(r.root.pendingLanes, SyncLane)
	cb := r.OnSchedule
	r.mu.Unlock()
	if cb != nil {
		cb(SyncLane)
	}
}

// RunWithUrgentLane executes fn so any SetState calls inside use SyncLane.
func (r *Reconciler) RunWithUrgentLane(fn func()) {
	r.urgentDepth.Add(1)
	defer r.urgentDepth.Add(-1)
	fn()
}

// StartTransition executes fn so any SetState calls inside use an interruptible TransitionLane.
func (r *Reconciler) StartTransition(fn func()) {
	r.transitionDepth.Add(1)
	defer r.transitionDepth.Add(-1)
	fn()
}

// RequestUpdateLane determines the priority lane for a newly dispatched state update.
func (r *Reconciler) RequestUpdateLane() Lanes {
	if r.urgentDepth.Load() > 0 {
		return SyncLane
	}
	if r.transitionDepth.Load() > 0 {
		// Cycle across TransitionLane1..TransitionLane4
		idx := (r.nextTransLaneBit.Add(1) - 1) % 4
		return TransitionLane1 << idx
	}
	return DefaultLane
}

// ScheduleUpdateOnFiber enqueues a lane update on f safely from any goroutine.
// Actual Fiber lane propagation runs exclusively on the reconciler goroutine in drainScheduledUpdates.
func (r *Reconciler) ScheduleUpdateOnFiber(f *Fiber, lane Lanes) {
	r.mu.Lock()
	r.pendingSchedules = append(r.pendingSchedules, scheduledUpdate{fiber: f, lane: lane})
	r.root.pendingLanes = MergeLanes(r.root.pendingLanes, lane)
	cb := r.OnSchedule
	r.mu.Unlock()

	if cb != nil {
		cb(lane)
	}
}

func (r *Reconciler) drainScheduledUpdates() {
	r.mu.Lock()
	if len(r.pendingSchedules) == 0 {
		r.mu.Unlock()
		return
	}
	batch := r.pendingSchedules
	r.pendingSchedules = nil
	r.mu.Unlock()

	for _, s := range batch {
		if s.fiber == nil {
			r.root.current.Lanes = MergeLanes(r.root.current.Lanes, s.lane)
			continue
		}
		markUpdateLaneFromFiberToRoot(s.fiber, s.lane)
	}
}

func markUpdateLaneFromFiberToRoot(f *Fiber, lane Lanes) {
	f.Lanes = MergeLanes(f.Lanes, lane)
	if f.Alternate != nil {
		f.Alternate.Lanes = MergeLanes(f.Alternate.Lanes, lane)
	}
	cur := f.Return
	for cur != nil {
		cur.ChildLanes = MergeLanes(cur.ChildLanes, lane)
		if cur.Alternate != nil {
			cur.Alternate.ChildLanes = MergeLanes(cur.Alternate.ChildLanes, lane)
		}
		cur = cur.Return
	}
}

// HasPendingWork reports whether any priority lanes are awaiting reconciliation.
func (r *Reconciler) HasPendingWork() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.root.pendingLanes != NoLanes
}

// LastStats returns telemetry from the most recent work slice / commit.
func (r *Reconciler) LastStats() RenderStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastStats
}

// StarvationPromotions returns the total count of starved low-priority lanes promoted to urgent.
func (r *Reconciler) StarvationPromotions() uint64 {
	return r.starvationPromotions.Load()
}

func (r *Reconciler) now() time.Time {
	if r.Services != nil {
		if clk := r.Services.Clock(); clk != nil {
			return clk.Now()
		}
	}
	return time.Now()
}

// markStarvedLanesAsExpired assigns expiration deadlines to pending lanes and promotes
// any lane whose deadline has elapsed so low-priority work can never starve under continuous input.
// Caller must hold r.mu.
func (r *Reconciler) markStarvedLanesAsExpired(now time.Time) {
	lanes := r.root.pendingLanes
	for lanes != NoLanes {
		idx := bits.TrailingZeros32(uint32(lanes))
		lane := Lanes(1 << idx)
		lanes &^= lane

		exp := r.root.expirationTimes[idx]
		if exp.IsZero() {
			timeout := LaneExpirationTimeout(lane)
			if timeout > 0 {
				r.root.expirationTimes[idx] = now.Add(timeout)
			}
			continue
		}
		if !now.Before(exp) {
			if !IncludesSomeLane(r.root.expiredLanes, lane) {
				r.starvationPromotions.Add(1)
			}
			r.root.expiredLanes = MergeLanes(r.root.expiredLanes, lane)
		}
	}
}

// PerformWork runs one synchronous or time-sliced concurrent reconciliation step.
// Returns (committed, hasMoreWork).
func (r *Reconciler) PerformWork(timeSlice time.Duration) (bool, bool) {
	r.drainScheduledUpdates()

	r.mu.Lock()
	pending := r.root.pendingLanes
	if pending == NoLanes {
		r.mu.Unlock()
		return false, false
	}
	r.markStarvedLanesAsExpired(r.now())

	expired := r.root.expiredLanes & pending
	nextLane := GetHighestPriorityLane(pending)
	urgent := IsUrgent(nextLane)
	if expired != NoLanes {
		// Promote expired lanes to synchronous execution alongside the highest pending lane
		// so starved transitions/defaults commit promptly without dropping urgent input.
		nextLane = MergeLanes(nextLane, expired)
		urgent = true
	}

	// If a higher-priority lane arrived while we had a paused lower-priority WIP tree,
	// preempt it cleanly by starting a fresh WIP pass for the urgent lane!
	if r.wipRoot == nil || r.wipRenderLanes != nextLane {
		r.prepareFreshStack(nextLane)
	}
	r.mu.Unlock()

	renderStart := time.Now()
	deadline := renderStart.Add(timeSlice)
	stats := RenderStats{Lanes: nextLane, ExpiredLanes: expired}

	// Work loop (synchronous for UrgentLanes, time-sliced interruptible for Concurrent lanes!)
	for r.wip != nil {
		if !urgent && timeSlice > 0 {
			if time.Now().After(deadline) || (r.ShouldYield != nil && r.ShouldYield()) {
				stats.Interrupted = true
				break
			}
			// Check if an urgent lane arrived mid-slice!
			r.mu.Lock()
			hasUrgent := IsUrgent(r.root.pendingLanes)
			r.mu.Unlock()
			if hasUrgent {
				stats.Interrupted = true
				break
			}
		}

		r.performUnitOfWork(r.wip, &stats)
		stats.UnitsProcessed++
	}

	stats.RenderDuration = time.Since(renderStart)

	if r.wip != nil {
		// Yielded mid-render; we will resume on the next frame slice (or after urgent work commits).
		r.mu.Lock()
		r.lastStats = stats
		more := r.root.pendingLanes != NoLanes
		r.mu.Unlock()
		return false, more
	}

	// Render phase complete -> atomic Commit phase!
	commitStart := time.Now()
	finishedWork := r.wipRoot
	r.wipRoot = nil
	r.wipRenderLanes = NoLanes

	r.commitRoot(finishedWork, nextLane)
	stats.CommitDuration = time.Since(commitStart)

	r.mu.Lock()
	r.lastStats = stats
	more := r.root.pendingLanes != NoLanes
	r.mu.Unlock()

	return true, more
}

// FlushPassiveEffects runs all queued UseEffect cleanups and callbacks off the paint path.
func (r *Reconciler) FlushPassiveEffects() {
	r.mu.Lock()
	destroys := r.pendingDestroyEffects
	r.pendingDestroyEffects = nil
	passives := r.pendingPassiveEffects
	r.pendingPassiveEffects = nil
	r.mu.Unlock()

	for _, d := range destroys {
		safeCallCleanup(d)
	}
	for _, eff := range passives {
		if eff.destroy != nil {
			safeCallCleanup(eff.destroy)
			eff.destroy = nil
		}
		eff.active = false
		if eff.create != nil {
			if eff.strictDoubleMount {
				d1 := safeCallEffect(eff.create)
				if d1 != nil {
					safeCallCleanup(d1)
				}
				eff.strictDoubleMount = false
			}
			eff.destroy = safeCallEffect(eff.create)
			eff.active = true
		}
	}
}

// Unmount cleans up every mounted component's effects cleanly when the application exits.
func (r *Reconciler) Unmount() {
	r.mu.Lock()
	cur := r.root.current
	r.mu.Unlock()
	if cur != nil {
		r.collectSubtreeCleanups(cur)
	}
	for _, d := range r.pendingLayoutDestroys {
		safeCallCleanup(d)
	}
	r.pendingLayoutDestroys = r.pendingLayoutDestroys[:0]
	r.FlushPassiveEffects()
}

func (r *Reconciler) prepareFreshStack(lanes Lanes) {
	r.contextStack = r.contextStack[:0]
	r.wipRenderLanes = lanes
	r.renderSeq = r.commitSeq + 1
	r.wipRoot = createWorkInProgress(r.root.current, nil)
	if r.StrictMode {
		r.wipRoot.Mode |= ModeStrict
	} else {
		r.wipRoot.Mode &^= ModeStrict
	}
	r.wip = r.wipRoot
}

func (r *Reconciler) performUnitOfWork(unit *Fiber, stats *RenderStats) {
	current := unit.Alternate
	start := time.Now()

	next := r.beginWork(current, unit, r.wipRenderLanes, stats)
	unit.MemoizedProps = unit.PendingProps

	if unit.Tag == FunctionComponent || unit.Tag == MemoComponent {
		if unit.LastCommitSeq == r.renderSeq {
			dur := time.Since(start)
			unit.ActualDuration = dur
			if r.SlowThreshold > 0 && dur > r.SlowThreshold {
				stats.SlowComponents = append(stats.SlowComponents, SlowRenderRecord{
					Name:     unit.Name,
					Duration: dur,
				})
			}
		}
	}

	if next != nil {
		r.wip = next
		return
	}
	r.completeUnitOfWork(unit)
}

func (r *Reconciler) beginWork(current, wip *Fiber, renderLanes Lanes, stats *RenderStats) *Fiber {
	// Fast early bailout (ReactFiberBeginWork.js):
	// 1. HostRoot with no own lanes (update came from a descendant SetState) skips root reconciliation.
	if current != nil && wip.Tag == HostRoot && current.Child != nil && !IncludesSomeLane(wip.Lanes, renderLanes) {
		stats.FibersBailed++
		return r.bailoutOnAlreadyFinishedWork(current, wip, renderLanes)
	}

	// 2. Any fiber reached via parent bailout (ClonedWithoutUpdate) with no own scheduled lanes
	//    skips rendering and descends ONLY down dirty ChildLanes paths!
	//    A boundary re-entering beginWork after capturing an error/suspension (DidCapture)
	//    must never bail out, or it would re-clone already-cloned WIP children.
	if current != nil && wip.Tag != HostRoot && wip.Tag != OffscreenComponent && wip.Flags&DidCapture == 0 && !IncludesSomeLane(wip.Lanes, renderLanes) {
		canBail := wip.ClonedWithoutUpdate
		if !canBail && wip.Tag == MemoComponent {
			if wip.CompareFn != nil {
				canBail = wip.CompareFn(current.MemoizedProps, wip.PendingProps)
			} else {
				canBail = valuesEqual(current.MemoizedProps, wip.PendingProps)
			}
		}
		if canBail {
			// ContextProvider must still push its value onto contextStack for dirty descendants.
			if wip.Tag == ContextProvider {
				if p, ok := wip.PendingProps.(vdom.ContextProviderProps); ok {
					r.contextStack = append(r.contextStack, contextEntry{id: p.ContextID, value: p.Value})
				}
			}
			stats.FibersBailed++
			return r.bailoutOnAlreadyFinishedWork(current, wip, renderLanes)
		}
	}

	wip.Lanes = RemoveLanes(wip.Lanes, renderLanes)

	switch wip.Tag {
	case HostRoot:
		r.mu.Lock()
		rootEl := r.root.rootElement
		r.mu.Unlock()
		var children []vdom.Node
		if rootEl != nil {
			children = []vdom.Node{rootEl}
		}
		wip.Child = reconcileChildFibers(wip, childOf(current), children, renderLanes)
		return wip.Child

	case HostComponent, HostText, HostCanvas, Fragment:
		wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, renderLanes)
		return wip.Child

	case Portal:
		wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, renderLanes)
		return wip.Child

	case ContextProvider:
		if p, ok := wip.PendingProps.(vdom.ContextProviderProps); ok {
			r.contextStack = append(r.contextStack, contextEntry{id: p.ContextID, value: p.Value})
			if current != nil {
				prevP, _ := current.MemoizedProps.(vdom.ContextProviderProps)
				if !valuesEqual(prevP.Value, p.Value) {
					propagateContextChange(wip, p.ContextID, renderLanes)
				}
			}
		}
		wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, renderLanes)
		return wip.Child

	case ErrorBoundary:
		props, _ := wip.PendingProps.(vdom.ErrorBoundaryProps)
		if wip.CapturedError != nil {
			var fallbackNode vdom.Node
			if props.Fallback != nil {
				reset := func() {
					wip.CapturedError = nil
					wip.CapturedStack = ""
					if wip.Alternate != nil {
						wip.Alternate.CapturedError = nil
						wip.Alternate.CapturedStack = ""
					}
					r.ScheduleUpdateOnFiber(wip, r.RequestUpdateLane())
				}
				fallbackNode = props.Fallback(wip.CapturedError, wip.CapturedStack, reset)
			}
			var children []vdom.Node
			if fallbackNode != nil {
				children = []vdom.Node{fallbackNode}
			}
			wip.Child = reconcileChildFibers(wip, childOf(current), children, renderLanes)
			return wip.Child
		}
		wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, renderLanes)
		return wip.Child

	case Suspense:
		props, _ := wip.PendingProps.(vdom.SuspenseProps)
		if wip.Flags&DidCapture != 0 {
			// Just unwound from a suspended child in this render pass: show fallback.
			wip.Suspended = true
			var children []vdom.Node
			if props.Fallback != nil {
				children = []vdom.Node{props.Fallback}
			}
			wip.Child = reconcileChildFibers(wip, childOf(current), children, renderLanes)
			return wip.Child
		}
		// Fresh render attempt: try real children!
		wip.Suspended = false
		wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, renderLanes)
		return wip.Child

	case StrictMode:
		wip.Mode |= ModeStrict
		wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, renderLanes)
		return wip.Child

	case OffscreenComponent:
		return r.updateOffscreenComponent(current, wip, renderLanes)

	case FunctionComponent, MemoComponent:
		return r.updateFunctionComponent(current, wip, renderLanes)
	}

	return nil
}

func (r *Reconciler) updateOffscreenComponent(current, wip *Fiber, renderLanes Lanes) *Fiber {
	props, _ := wip.PendingProps.(vdom.ActivityProps)
	nextHidden := props.Mode == vdom.ActivityHidden
	wasHidden := current != nil && current.Hidden
	wip.Hidden = nextHidden

	if nextHidden {
		if current != nil && !wasHidden {
			// Visible -> Hidden transition: tear down effects & detach host nodes on commit,
			// preserving all child Fibers, Hook state, and scroll offsets intact!
			wip.Flags |= Visibility
		}
		if !IncludesSomeLane(renderLanes, OffscreenLane) {
			// Defer hidden subtree reconciliation to lowest-priority OffscreenLane so hidden
			// tabs never steal frame budget from visible UI.
			wip.Lanes = MergeLanes(wip.Lanes, OffscreenLane)
			if current != nil {
				wip.Child = current.Child
				return nil
			}
			return nil
		}
		// OffscreenLane pre-render pass: reconcile hidden children quietly (effects stay suspended).
		wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, renderLanes)
		return wip.Child
	}

	// Visible mode!
	if current != nil && wasHidden {
		// Hidden -> Visible transition: re-attach host nodes and re-mount suspended effects.
		wip.Flags |= Visibility
		// Promote any pending OffscreenLane work in the subtree so reveal renders fresh state immediately.
		promoteOffscreenSubtree(current.Child, renderLanes)
	}
	wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, renderLanes)
	return wip.Child
}

func promoteOffscreenSubtree(f *Fiber, lane Lanes) {
	for cur := f; cur != nil; cur = cur.Sibling {
		if IncludesSomeLane(cur.Lanes, OffscreenLane) {
			cur.Lanes = MergeLanes(RemoveLanes(cur.Lanes, OffscreenLane), lane)
			if cur.Alternate != nil {
				cur.Alternate.Lanes = MergeLanes(RemoveLanes(cur.Alternate.Lanes, OffscreenLane), lane)
			}
		}
		if IncludesSomeLane(cur.ChildLanes, OffscreenLane) {
			cur.ChildLanes = MergeLanes(RemoveLanes(cur.ChildLanes, OffscreenLane), lane)
			if cur.Alternate != nil {
				cur.Alternate.ChildLanes = MergeLanes(RemoveLanes(cur.Alternate.ChildLanes, OffscreenLane), lane)
			}
			promoteOffscreenSubtree(cur.Child, lane)
		}
	}
}

func (r *Reconciler) updateFunctionComponent(current, wip *Fiber, renderLanes Lanes) *Fiber {
	strict := wip.Mode&ModeStrict != 0
	isMount := current == nil || current.MemoizedState == nil
	wip.RenderCount++
	wip.LastCommitSeq = r.renderSeq

	runOnce := func() (rendered vdom.Node, caughtErr error, caughtStack string, suspended bool, suspSig suspenseSignal) {
		ctx := &Ctx{
			reconciler:     r,
			current:        current,
			workInProgress: wip,
			renderLanes:    renderLanes,
			isMount:        isMount,
		}
		wip.ContextDeps = nil
		wip.Effects = wip.Effects[:0]
		wip.Flags &^= Passive | Layout
		if isMount {
			wip.MemoizedState = nil
		}

		defer func() {
			if rec := recover(); rec != nil {
				if sig, ok := rec.(suspenseSignal); ok {
					suspended = true
					suspSig = sig
					return
				}
				if err, ok := rec.(error); ok {
					caughtErr = err
				} else {
					caughtErr = fmt.Errorf("%v", rec)
				}
				caughtStack = string(debug.Stack())
			}
		}()
		if wip.RenderFn != nil {
			rendered = wip.RenderFn(ctx, wip.PendingProps)
		}
		return
	}

	rendered, caughtErr, caughtStack, suspended, suspSig := runOnce()
	if strict && !suspended && caughtErr == nil {
		// StrictMode: double-invoke pure render function to surface impure side effects.
		rendered, caughtErr, caughtStack, suspended, suspSig = runOnce()
	}

	if suspended {
		// Unwind to nearest eligible Suspense boundary and subscribe it to wake when ready.
		if sb := r.unwindToBoundary(wip, Suspense); sb != nil {
			sb.Suspended = true
			if suspSig.subscribe != nil {
				target := sb
				suspSig.subscribe(func() {
					r.ScheduleUpdateOnFiber(target, DefaultLane)
				})
			}
			r.wip = sb
			return sb
		}
		return nil
	}

	if caughtErr != nil {
		// Unwind to nearest eligible ErrorBoundary!
		if eb := r.unwindToBoundary(wip, ErrorBoundary); eb != nil {
			eb.CapturedError = caughtErr
			eb.CapturedStack = caughtStack
			if props, ok := eb.PendingProps.(vdom.ErrorBoundaryProps); ok && props.OnError != nil {
				props.OnError(caughtErr, caughtStack)
			}
			r.wip = eb
			return eb
		}
		// No ErrorBoundary ancestor: propagate cleanly so caller/watchdog sees it.
		panic(fmt.Sprintf("matrix: uncaught error in component %s: %v\n%s", wip.Name, caughtErr, caughtStack))
	}

	// Clear Suspense flag on nearest ancestor if we rendered without suspending.
	var children []vdom.Node
	if rendered != nil {
		children = []vdom.Node{rendered}
	}
	wip.Child = reconcileChildFibers(wip, childOf(current), children, renderLanes)
	return wip.Child
}

func (r *Reconciler) bailoutOnAlreadyFinishedWork(current, wip *Fiber, renderLanes Lanes) *Fiber {
	if !IncludesSomeLane(wip.ChildLanes, renderLanes) {
		// Entire subtree has zero pending work -> O(1) skip!
		return nil
	}
	// Clone immediate children so work loop can descend to the dirty descendant.
	cloneChildFibers(current, wip)
	return wip.Child
}

func cloneChildFibers(current, wip *Fiber) {
	// Double-buffer invariant (ReactChildFiber.js): wip.Child must still point to the
	// committed current.Child list. Calling createWorkInProgress on an already-cloned
	// WIP child would follow wipChild.Alternate back into the live committed fiber and
	// mutate current in place.
	if current != nil && wip.Child != current.Child {
		panic("matrix/fiber: cloneChildFibers called with already-cloned workInProgress children")
	}
	if wip.Child == nil {
		return
	}
	curChild := wip.Child
	newChild := createWorkInProgress(curChild, curChild.PendingProps)
	newChild.ClonedWithoutUpdate = true
	wip.Child = newChild
	newChild.Return = wip

	for curChild.Sibling != nil {
		curChild = curChild.Sibling
		next := createWorkInProgress(curChild, curChild.PendingProps)
		next.ClonedWithoutUpdate = true
		next.Return = wip
		newChild.Sibling = next
		newChild = next
	}
	newChild.Sibling = nil
}

func (r *Reconciler) completeUnitOfWork(unit *Fiber) {
	cur := unit
	for cur != nil {
		r.completeWork(cur.Alternate, cur)
		if cur.Sibling != nil {
			r.wip = cur.Sibling
			return
		}
		cur = cur.Return
		r.wip = cur
	}
}

func (r *Reconciler) completeWork(current, wip *Fiber) {
	switch wip.Tag {
	case ContextProvider:
		if _, ok := wip.PendingProps.(vdom.ContextProviderProps); ok && len(r.contextStack) > 0 {
			r.contextStack = r.contextStack[:len(r.contextStack)-1]
		}

	case HostComponent, HostText, HostCanvas:
		props, _ := wip.PendingProps.(vdom.HostProps)
		if current != nil && wip.StateNode != nil {
			// Existing host node: skip prop diff completely on bailed-out fibers!
			if !wip.ClonedWithoutUpdate {
				prevProps, _ := current.MemoizedProps.(vdom.HostProps)
				if !hostPropsEqual(prevProps, props) {
					wip.Flags |= Update
				}
			}
		} else {
			var kind layout.NodeKind
			switch wip.Tag {
			case HostText:
				kind = layout.KindText
			case HostCanvas:
				kind = layout.KindCanvas
			default:
				kind = layout.KindBox
			}
			node := layout.NewNode(kind, wip.Name)
			applyHostProps(node, props)
			wip.StateNode = node
			// Attach initial children immediately for newly mounted subtrees.
			appendInitialHostChildren(node, wip)
		}

	case Portal:
		props, _ := wip.PendingProps.(vdom.PortalProps)
		if wip.StateNode == nil {
			pNode := layout.NewNode(layout.KindBox, "Portal")
			pNode.Style.ZIndex = props.ZIndex
			pNode.Style.PointerEvents = style.PointerNone
			pNode.FocusTrap = props.FocusTrap
			wip.StateNode = pNode
			appendInitialHostChildren(pNode, wip)
		} else {
			pNode := wip.StateNode.(*layout.Node)
			pNode.Style.ZIndex = props.ZIndex
			pNode.Style.PointerEvents = style.PointerNone
			pNode.FocusTrap = props.FocusTrap
		}
	}

	// Bubble SubtreeFlags, ChildLanes, and profiler TreeBaseDuration.
	var subtreeFlags Flags
	var childLanes Lanes
	treeDur := wip.ActualDuration
	for ch := wip.Child; ch != nil; ch = ch.Sibling {
		subtreeFlags |= ch.SubtreeFlags | ch.Flags
		childLanes = MergeLanes(childLanes, MergeLanes(ch.Lanes, ch.ChildLanes))
		treeDur += ch.TreeBaseDuration
	}
	wip.SubtreeFlags = subtreeFlags
	if wip.Tag == OffscreenComponent && wip.Hidden {
		// Collapse any pending lanes inside a hidden Activity into OffscreenLane so
		// hidden-tab updates never keep higher-priority lanes spinning at the root.
		if childLanes != NoLanes {
			childLanes = OffscreenLane
		}
	}
	wip.ChildLanes = childLanes
	wip.TreeBaseDuration = treeDur
}

// commitRoot executes React's atomic Commit phase:
// 1. Mutation pass (apply host DOM updates, run unmount cleanups, rebuild host children & portals)
// 2. Swap root.Current = finishedWork
// 3. Synchronous Layout effects (UseLayoutEffect)
// 4. Queue Passive effects (UseEffect) for post-paint asynchronous execution
func (r *Reconciler) commitRoot(finishedWork *Fiber, committedLanes Lanes) {
	r.pendingLayoutDestroys = r.pendingLayoutDestroys[:0]
	r.pendingLayoutEffects = r.pendingLayoutEffects[:0]

	// 1. Commit hook update queues for committedLanes, apply deletions, host updates, and collect effects.
	commitHookQueues(finishedWork, committedLanes)
	r.commitMutationEffects(finishedWork, false)

	// Synchronize host container children cleanly from the committed fiber tree.
	r.syncHostTree(r.root.container, finishedWork)

	// Collect mounted Portal roots (excluding portals inside hidden Activity boundaries).
	var portals []*layout.Node
	collectPortals(finishedWork, &portals)

	// 2. Swap current pointer atomically and preserve any lanes queued concurrently during render!
	r.mu.Lock()
	r.commitSeq = r.renderSeq
	r.root.current = finishedWork
	r.root.portals = portals
	remaining := MergeLanes(finishedWork.Lanes, finishedWork.ChildLanes)
	for _, s := range r.pendingSchedules {
		remaining = MergeLanes(remaining, s.lane)
	}
	r.root.pendingLanes = remaining
	r.root.expiredLanes = RemoveLanes(r.root.expiredLanes, committedLanes) & remaining
	// Clear expiration deadlines for any lanes no longer pending.
	for i := 0; i < 32; i++ {
		if !IncludesSomeLane(remaining, Lanes(1<<i)) {
			r.root.expirationTimes[i] = time.Time{}
		}
	}
	r.mu.Unlock()

	// 3. Execute synchronous Layout cleanups (from unmounts / Activity hide) and Layout effects.
	for _, d := range r.pendingLayoutDestroys {
		safeCallCleanup(d)
	}
	r.pendingLayoutDestroys = r.pendingLayoutDestroys[:0]
	for _, eff := range r.pendingLayoutEffects {
		if eff.destroy != nil {
			safeCallCleanup(eff.destroy)
			eff.destroy = nil
		}
		eff.active = false
		if eff.create != nil {
			if eff.strictDoubleMount {
				d1 := safeCallEffect(eff.create)
				if d1 != nil {
					safeCallCleanup(d1)
				}
				eff.strictDoubleMount = false
			}
			eff.destroy = safeCallEffect(eff.create)
			eff.active = true
		}
	}
	r.pendingLayoutEffects = r.pendingLayoutEffects[:0]
}

func commitHookQueues(f *Fiber, committedLanes Lanes) {
	if f == nil {
		return
	}
	for hk := f.MemoizedState; hk != nil; hk = hk.next {
		if hk.queue != nil {
			hk.queue.commit(committedLanes)
		}
	}
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		commitHookQueues(ch, committedLanes)
	}
}

func (r *Reconciler) commitMutationEffects(f *Fiber, inHidden bool) {
	if f == nil {
		return
	}

	// Handle Activity/Offscreen visibility transitions!
	if f.Tag == OffscreenComponent {
		if f.Hidden {
			if f.Flags&Visibility != 0 && !inHidden {
				// Visible -> Hidden: run effect cleanups without unmounting Fibers or Hook state.
				r.collectSubtreeCleanups(f)
			}
			// Suppress effect execution inside hidden subtrees, while still committing deletions/host updates.
			r.commitMutationEffectsChildren(f, true)
			return
		}
		if f.Flags&Visibility != 0 && !inHidden {
			// Hidden -> Visible: commit normal child updates first, then reappear any suspended effects.
			r.commitMutationEffectsChildren(f, false)
			r.reappearSubtreeEffects(f)
			return
		}
	}

	// Process deletions first (runs component unmount cleanups!).
	if f.Flags&ChildDeletion != 0 {
		for _, del := range f.Deletions {
			r.collectSubtreeCleanups(del)
		}
		f.Deletions = f.Deletions[:0]
	}

	// Descend only if subtree actually has flags.
	if f.SubtreeFlags != NoFlags {
		r.commitMutationEffectsChildren(f, inHidden)
	}

	// Apply host property mutations.
	if f.Flags&Update != 0 {
		if node, ok := f.StateNode.(*layout.Node); ok {
			if props, ok2 := f.PendingProps.(vdom.HostProps); ok2 {
				posOnly := false
				if node.Style.Layer && props.Style.Layer && f.Alternate != nil {
					if prevProps, ok3 := f.Alternate.MemoizedProps.(vdom.HostProps); ok3 {
						posOnly = hostPropsOnlyPositionChanged(prevProps, props)
					}
				}
				applyHostProps(node, props)
				if posOnly {
					node.MarkLayoutOnlyDirty()
				} else {
					node.MarkDirty()
				}
			}
		}
	}

	// Queue Layout and Passive effects discovered on this fiber (suppressed while inside hidden Activity).
	if len(f.Effects) > 0 {
		if !inHidden {
			r.mu.Lock()
			for _, eff := range f.Effects {
				if eff.kind == effectLayout {
					r.pendingLayoutEffects = append(r.pendingLayoutEffects, eff)
				} else {
					r.pendingPassiveEffects = append(r.pendingPassiveEffects, eff)
				}
			}
			r.mu.Unlock()
		}
		f.Effects = f.Effects[:0]
	}
}

func (r *Reconciler) commitMutationEffectsChildren(f *Fiber, inHidden bool) {
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		r.commitMutationEffects(ch, inHidden)
	}
}

func (r *Reconciler) reappearSubtreeEffects(f *Fiber) {
	if f == nil {
		return
	}
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		if ch.Tag == OffscreenComponent && ch.Hidden {
			// Keep nested hidden Activities suspended.
			continue
		}
		r.reappearSubtreeEffects(ch)
	}
	for hk := f.MemoizedState; hk != nil; hk = hk.next {
		eff, ok := hk.memoizedState.(*effect)
		if !ok || eff == nil || eff.active || eff.create == nil {
			continue
		}
		// Skip if already queued by this commit's render pass.
		r.mu.Lock()
		queued := false
		if eff.kind == effectLayout {
			for _, existing := range r.pendingLayoutEffects {
				if existing == eff {
					queued = true
					break
				}
			}
			if !queued {
				r.pendingLayoutEffects = append(r.pendingLayoutEffects, eff)
			}
		} else {
			for _, existing := range r.pendingPassiveEffects {
				if existing == eff {
					queued = true
					break
				}
			}
			if !queued {
				r.pendingPassiveEffects = append(r.pendingPassiveEffects, eff)
			}
		}
		r.mu.Unlock()
	}
}

func (r *Reconciler) collectSubtreeCleanups(f *Fiber) {
	if f == nil {
		return
	}
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		r.collectSubtreeCleanups(ch)
	}
	for hk := f.MemoizedState; hk != nil; hk = hk.next {
		if eff, ok := hk.memoizedState.(*effect); ok && eff != nil {
			eff.active = false
			if eff.destroy != nil {
				destroy := eff.destroy
				eff.destroy = nil
				if eff.kind == effectLayout {
					r.pendingLayoutDestroys = append(r.pendingLayoutDestroys, destroy)
				} else {
					r.mu.Lock()
					r.pendingDestroyEffects = append(r.pendingDestroyEffects, destroy)
					r.mu.Unlock()
				}
			}
		}
	}
}

// syncHostTree ensures every host layout.Node's Children slice matches the committed Fiber order,
// marking Dirty ONLY when a parent's child list actually changed!
func (r *Reconciler) syncHostTree(hostParent *layout.Node, fiberParent *Fiber) {
	var desired []*layout.Node
	collectDirectHostChildren(fiberParent, &desired)

	changed := len(desired) != len(hostParent.Children)
	if !changed {
		for i := range desired {
			if desired[i] != hostParent.Children[i] {
				changed = true
				break
			}
		}
	}
	if changed {
		for _, old := range hostParent.Children {
			old.Parent = nil
		}
		hostParent.Children = desired
		for _, ch := range desired {
			ch.Parent = hostParent
		}
		hostParent.MarkDirty()
	}

	// Recurse into child host fibers (and portals).
	syncDescendantHostFibers(r, fiberParent)
}

func syncDescendantHostFibers(r *Reconciler, f *Fiber) {
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		if ch.Tag == OffscreenComponent && ch.Hidden {
			continue
		}
		switch ch.Tag {
		case HostComponent, HostText, HostCanvas, Portal:
			if hn, ok := ch.StateNode.(*layout.Node); ok {
				r.syncHostTree(hn, ch)
			}
		default:
			syncDescendantHostFibers(r, ch)
		}
	}
}

func collectDirectHostChildren(f *Fiber, out *[]*layout.Node) {
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		if ch.Tag == OffscreenComponent && ch.Hidden {
			continue
		}
		switch ch.Tag {
		case HostComponent, HostText, HostCanvas:
			if hn, ok := ch.StateNode.(*layout.Node); ok {
				*out = append(*out, hn)
			}
		case Portal:
			// Portals mount into their own overlay layer, not the parent host node!
			continue
		default:
			collectDirectHostChildren(ch, out)
		}
	}
}

func collectPortals(f *Fiber, out *[]*layout.Node) {
	if f == nil {
		return
	}
	if f.Tag == OffscreenComponent && f.Hidden {
		return
	}
	if f.Tag == Portal {
		if pn, ok := f.StateNode.(*layout.Node); ok {
			*out = append(*out, pn)
		}
	}
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		collectPortals(ch, out)
	}
}

func appendInitialHostChildren(parent *layout.Node, f *Fiber) {
	var children []*layout.Node
	collectDirectHostChildren(f, &children)
	for _, ch := range children {
		parent.AppendChild(ch)
	}
}

func applyHostProps(n *layout.Node, p vdom.HostProps) {
	n.Style = p.Style
	n.Text = p.Text
	n.CanvasDraw = p.CanvasDraw
	n.ScrollX = p.ScrollX
	n.ScrollY = p.ScrollY
	n.Handlers = p.Handlers
	n.Cursor = p.Cursor
	n.FocusID = p.FocusID
	n.Focusable = p.Focusable
	n.FocusTabIndex = p.FocusTabIndex
	n.FocusTrap = p.FocusTrap
	n.TestID = p.TestID
	n.OnLayout = p.OnLayout
}

func hostPropsEqual(a, b vdom.HostProps) bool {
	if a.Text != b.Text ||
		a.ScrollX != b.ScrollX ||
		a.ScrollY != b.ScrollY ||
		a.FocusID != b.FocusID ||
		a.Focusable != b.Focusable ||
		a.FocusTabIndex != b.FocusTabIndex ||
		a.FocusTrap != b.FocusTrap ||
		a.TestID != b.TestID ||
		a.Cursor != b.Cursor {
		return false
	}
	if a.CanvasDraw != nil || b.CanvasDraw != nil {
		// Canvas callbacks may capture fresh state; always repaint canvas nodes.
		return false
	}
	// If handlers are present, always update function pointers (fast, avoids stale closures).
	if hasHandlers(a.Handlers) || hasHandlers(b.Handlers) || a.OnLayout != nil || b.OnLayout != nil {
		return false
	}
	return a.Style.Equal(b.Style)
}

func hostPropsOnlyPositionChanged(a, b vdom.HostProps) bool {
	if a.Text != b.Text ||
		a.ScrollX != b.ScrollX ||
		a.ScrollY != b.ScrollY ||
		a.FocusID != b.FocusID ||
		a.Focusable != b.Focusable ||
		a.FocusTabIndex != b.FocusTabIndex ||
		a.FocusTrap != b.FocusTrap ||
		a.TestID != b.TestID ||
		a.Cursor != b.Cursor ||
		a.CanvasDraw != nil || b.CanvasDraw != nil {
		return false
	}
	sa, sb := a.Style, b.Style
	sa.Top, sb.Top = nil, nil
	sa.Right, sb.Right = nil, nil
	sa.Bottom, sb.Bottom = nil, nil
	sa.Left, sb.Left = nil, nil
	return sa.Equal(sb)
}

func hasHandlers(h layout.EventHandlers) bool {
	return h.OnClick != nil || h.OnMouseDown != nil || h.OnMouseUp != nil ||
		h.OnMouseMove != nil || h.OnMouseEnter != nil || h.OnMouseLeave != nil ||
		h.OnWheel != nil || h.OnKeyDown != nil || h.OnPaste != nil
}

func (r *Reconciler) readContext(id uint64) (any, bool) {
	for i := len(r.contextStack) - 1; i >= 0; i-- {
		if r.contextStack[i].id == id {
			return r.contextStack[i].value, true
		}
	}
	return nil, false
}

// propagateContextChange walks descendants of a ContextProvider whose value changed,
// scheduling renderLanes on every consumer Fiber (and ChildLanes up to provider) so
// context updates pierce Memo and early-bailout subtrees (mirrors ReactFiberNewContext.js).
func propagateContextChange(provider *Fiber, contextID uint64, renderLanes Lanes) {
	var walk func(node *Fiber)
	walk = func(node *Fiber) {
		for f := node; f != nil; f = f.Sibling {
			// Stop descending if a nested Provider shadows the same contextID.
			if f.Tag == ContextProvider {
				if p, ok := f.PendingProps.(vdom.ContextProviderProps); ok && p.ContextID == contextID {
					continue
				}
			}
			for _, dep := range f.ContextDeps {
				if dep == contextID {
					f.Lanes = MergeLanes(f.Lanes, renderLanes)
					if f.Alternate != nil {
						f.Alternate.Lanes = MergeLanes(f.Alternate.Lanes, renderLanes)
					}
					for anc := f.Return; anc != nil && anc != provider; anc = anc.Return {
						anc.ChildLanes = MergeLanes(anc.ChildLanes, renderLanes)
						if anc.Alternate != nil {
							anc.Alternate.ChildLanes = MergeLanes(anc.Alternate.ChildLanes, renderLanes)
						}
					}
					break
				}
			}
			if f.Child != nil {
				walk(f.Child)
			}
		}
	}
	if provider.Child != nil {
		walk(provider.Child)
	}
	if provider.Alternate != nil && provider.Alternate.Child != nil && provider.Alternate.Child != provider.Child {
		walk(provider.Alternate.Child)
	}
}

// unwindToBoundary locates the nearest eligible ancestor boundary (ErrorBoundary or
// Suspense), unwinds any intermediate ContextProvider entries pushed on the way down
// (since completeWork will be skipped for them), and resets the boundary's WIP state so
// re-entering beginWork in DidCapture mode cannot bail out or leak stale deletions.
func (r *Reconciler) unwindToBoundary(wip *Fiber, tag WorkTag) *Fiber {
	var target *Fiber
	for cur := wip.Return; cur != nil; cur = cur.Return {
		if cur.Tag != tag || cur.Flags&DidCapture != 0 {
			continue
		}
		if tag == ErrorBoundary && cur.CapturedError != nil {
			continue
		}
		if tag == Suspense && cur.Suspended {
			continue
		}
		target = cur
		break
	}
	if target == nil {
		return nil
	}

	for cur := wip.Return; cur != nil && cur != target; cur = cur.Return {
		if cur.Tag == ContextProvider {
			if _, ok := cur.PendingProps.(vdom.ContextProviderProps); ok && len(r.contextStack) > 0 {
				r.contextStack = r.contextStack[:len(r.contextStack)-1]
			}
		}
	}

	target.ClonedWithoutUpdate = false
	target.Deletions = target.Deletions[:0]
	target.Flags &^= ChildDeletion
	target.Flags |= DidCapture
	return target
}

func childOf(f *Fiber) *Fiber {
	if f == nil {
		return nil
	}
	return f.Child
}

func safeCallEffect(fn func() Cleanup) (cl Cleanup) {
	defer func() {
		_ = recover()
	}()
	return fn()
}

func safeCallCleanup(fn Cleanup) {
	defer func() {
		_ = recover()
	}()
	fn()
}

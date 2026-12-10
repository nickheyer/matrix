package fiber

import (
	"errors"
	"fmt"
	"math/bits"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/nickheyer/matrix/internal/vdom"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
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
	// suspendedLanes are pending lanes whose render is waiting for data (a transition that
	// suspended on already visible content). They are not rendered again until woken.
	suspendedLanes Lanes
}

type contextEntry struct {
	id    uint64
	value any
}

type scheduledUpdate struct {
	fiber *Fiber
	lane  Lanes
	// force makes the fiber render even though neither its props nor its state changed.
	force bool
	// resetBoundary clears the error an ErrorBoundary fiber has captured, so that the update
	// renders its children again.
	resetBoundary bool
}

// lanesFrame remembers the render lanes in effect outside a subtree that is rendered with
// AllLanes (see Reconciler.pushSubtreeLanes).
type lanesFrame struct {
	fiber *Fiber
	prev  Lanes
}

// ownedCleanup is an effect teardown queued for execution together with the component it
// belongs to, so a panic inside it can be reported to the right ErrorBoundary.
type ownedCleanup struct {
	fn    Cleanup
	owner *Fiber
}

// effectError is a panic raised by an effect callback or cleanup, waiting to be routed to the
// nearest ErrorBoundary on the reconciler goroutine.
type effectError struct {
	owner *Fiber
	err   error
	stack string
}

// sliceClockStride is how many units of work a time-sliced render may process between clock
// readings when none of them rendered a component (host fibers cost well under a microsecond
// each, so the deadline overshoot this allows is negligible).
const sliceClockStride = 16

const (
	// Internal element types of the two children of a Suspense boundary. The primary child is
	// an Activity-like boundary holding the real content: while the boundary is suspended it is
	// hidden instead of unmounted, which is what preserves the state of everything inside.
	suspensePrimaryType  = "suspense-primary"
	suspenseFallbackType = "suspense-fallback"
)

// Reconciler executes the React Fiber concurrent work loop, lane scheduling,
// double-buffered commits, and post-paint passive effect flushing.
type Reconciler struct {
	mu sync.Mutex

	root *fiberRoot
	// Services is the runtime the hooks talk to. It is fixed when the Reconciler is created
	// and must not be reassigned afterwards: renders and effects read it without locking.
	Services RuntimeServices
	// Callbacks and settings that may be changed while other goroutines schedule updates or
	// the work loop runs; set through SetOnSchedule, SetShouldYield, SetStrictMode and
	// SetSlowThreshold. onSchedule, shouldYield and strictMode are guarded by mu.
	onSchedule    func(Lanes)
	shouldYield   func() bool
	strictMode    bool
	slowThreshold atomic.Int64 // time.Duration; a component render slower than this is reported

	// Thread-safe inbox of updates dispatched from any goroutine; drained on the reconciler goroutine
	// so Fiber structs are NEVER mutated concurrently across goroutines!
	pendingSchedules []scheduledUpdate
	scheduleSpare    []scheduledUpdate
	pendingErrors    []effectError

	// Active concurrent WIP state (preserved across time slices!)
	// pendingMirror mirrors root.pendingLanes (which is guarded by mu) so the concurrent work
	// loop can look for urgent work before every unit without taking the lock.
	pendingMirror atomic.Uint32
	// sliceNow is the most recent clock reading taken during the slice in progress. A component
	// render refreshes it for free (it is timed anyway); the work loop otherwise samples the
	// clock once every sliceClockStride units instead of once per fiber.
	sliceNow time.Time

	wipRoot        *Fiber
	wip            *Fiber
	wipRenderLanes Lanes
	// subtreeLanes are the lanes the unit of work in progress is rendered with: wipRenderLanes,
	// or AllLanes inside a hidden Activity's background pass and inside content being revealed.
	subtreeLanes Lanes
	lanesStack   []lanesFrame
	// passSeq identifies the render pass in progress; it changes whenever a pass (re)starts.
	passSeq uint64
	// passQueues lists the update queues the pass in progress consumed updates from. Only they
	// need attention at commit, which keeps the commit proportional to what actually changed.
	passQueues []*updateQueue
	// passAborted is set when the pass must be abandoned without committing.
	passAborted bool
	// updateSeq numbers state updates in dispatch order. passStartSeq is its value when the
	// pass in progress started, and laneCommitSeq[i] the passStartSeq of the last committed
	// pass that rendered lane i: an update on lane i numbered at most that was committed by
	// the rest of the tree, even when hidden content deferred it. Lanes are recycled, so the
	// lane alone cannot tell such an update from new work that is still pending.
	updateSeq     atomic.Uint64
	passStartSeq  uint64
	laneCommitSeq [32]uint64
	updateScratch []stateUpdate
	oneChild      [1]vdom.Node

	// Lane scopes opened by RunWithUrgentLane and StartTransition, innermost last. A scope is
	// removed by identity rather than popped, so scopes opened from different goroutines may
	// close in any order without leaving a stale lane behind. scopeLane mirrors the lane of the
	// innermost open scope (NoLanes when none is open) for the lock-free RequestUpdateLane.
	scopeMu          sync.Mutex
	scopes           []laneScope
	scopeSeq         uint64
	scopeLane        atomic.Uint32
	nextTransLaneBit uint32

	// Context stack during render phase
	contextStack []contextEntry

	// Queued effects from last commit
	pendingLayoutDestroys []ownedCleanup
	pendingLayoutEffects  []*effect
	pendingPassiveEffects []*effect
	pendingPassiveMarks   []int // End of each commit's effects within pendingPassiveEffects
	pendingDestroyEffects []ownedCleanup
	// stagedPassives collects the passive effects of the commit in progress (reconciler-goroutine
	// owned); they are handed to FlushPassiveEffects as one batch when the commit is complete.
	stagedPassives []*effect

	// Commit scratch (reconciler-goroutine owned).
	hostSync      []*Fiber
	hostScratch   []*layout.Node
	portalScratch []*layout.Node
	// layoutNotify lists the host nodes whose OnLayout closure was replaced by this commit
	// without the node being invalidated.
	layoutNotify []*layout.Node

	// fatal is an effect error no ErrorBoundary could take; it is raised from PerformWork.
	fatal      *effectError
	unmounting atomic.Bool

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

	r := &Reconciler{
		root:     root,
		Services: services,
	}
	r.slowThreshold.Store(int64(8 * time.Millisecond))
	return r
}

// SetOnSchedule installs the callback that is told the lane of every update as it is
// scheduled (from whichever goroutine scheduled it), typically to wake the frame loop.
// Safe to call from any goroutine, at any time.
func (r *Reconciler) SetOnSchedule(fn func(Lanes)) {
	r.mu.Lock()
	r.onSchedule = fn
	r.mu.Unlock()
}

// SetShouldYield installs the predicate a time-sliced render asks before every unit of work
// whether it should give its slice up (pending input, say). It takes effect with the next
// PerformWork call. Safe to call from any goroutine, at any time.
func (r *Reconciler) SetShouldYield(fn func() bool) {
	r.mu.Lock()
	r.shouldYield = fn
	r.mu.Unlock()
}

// SetStrictMode turns StrictMode for the whole tree on or off: pure render functions are
// invoked twice and effects mounted twice. It takes effect with the next render pass, for
// whatever that pass renders. Safe to call from any goroutine, at any time.
func (r *Reconciler) SetStrictMode(on bool) {
	r.mu.Lock()
	r.strictMode = on
	r.mu.Unlock()
}

// SetSlowThreshold sets the duration above which a component render is reported in
// RenderStats.SlowComponents (default 8ms); zero or less turns the report off. Safe to call
// from any goroutine, at any time.
func (r *Reconciler) SetSlowThreshold(d time.Duration) {
	r.slowThreshold.Store(int64(d))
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

// Snapshot returns a read-only [Snapshot] of the currently committed Fiber tree.
//
// Reconciler goroutine only: building the snapshot walks live fibers, hook state and layout
// nodes, all of which PerformWork, layout and effects mutate without locking. A caller on
// another goroutine cannot be serialized against that work by a mutex here (the render phase
// deliberately runs lock-free); it must be handed a snapshot taken by the goroutine that
// drives the reconciler, as runtime.Engine.FiberTreeSnapshot does. The snapshot returned is
// an immutable deep copy and may then be shared freely.
func (r *Reconciler) Snapshot() *Snapshot {
	r.mu.Lock()
	cur := r.root.current
	seq := r.commitSeq
	r.mu.Unlock()
	return snapshotTreeWithSeq(cur, seq)
}

// VisitHostNodes calls fn with the live layout node of every committed host fiber (elements,
// text, canvases and Portal roots) in Fiber tree order - the order Snapshot lists them -
// skipping hidden Activity content, until fn returns false. Reconciler goroutine only: the
// nodes are the live layout tree.
func (r *Reconciler) VisitHostNodes(fn func(*layout.Node) bool) {
	r.mu.Lock()
	cur := r.root.current
	r.mu.Unlock()
	visitHostNodes(cur, fn)
}

func visitHostNodes(f *Fiber, fn func(*layout.Node) bool) bool {
	if f == nil || f.Hidden {
		return true
	}
	if hn, ok := f.StateNode.(*layout.Node); ok && hn != nil {
		if !fn(hn) {
			return false
		}
	}
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		if !visitHostNodes(ch, fn) {
			return false
		}
	}
	return true
}

// Render schedules a root VDOM element update on SyncLane.
func (r *Reconciler) Render(el vdom.Node) {
	r.mu.Lock()
	r.root.rootElement = el
	r.pendingSchedules = append(r.pendingSchedules, scheduledUpdate{fiber: nil, lane: SyncLane})
	r.markRootUpdated(SyncLane)
	cb := r.onSchedule
	r.mu.Unlock()
	if cb != nil {
		cb(SyncLane)
	}
}

// RunWithUrgentLane executes fn so any SetState calls inside use SyncLane, unless fn opens a
// narrower scope of its own with StartTransition.
func (r *Reconciler) RunWithUrgentLane(fn func()) {
	id := r.pushLaneScope(SyncLane, false)
	defer r.popLaneScope(id)
	fn()
}

// StartTransition executes fn so any SetState calls inside use an interruptible TransitionLane.
// Every update made inside one StartTransition call shares a single lane, so they are rendered
// and committed together: the screen never shows a transition half applied. A transition
// started inside another one joins it.
//
// The innermost scope decides: a transition started from an event handler (which the runtime
// runs inside RunWithUrgentLane) is a transition, and an urgent scope opened inside a
// transition is urgent.
func (r *Reconciler) StartTransition(fn func()) {
	id := r.pushLaneScope(NoLanes, true)
	defer r.popLaneScope(id)
	fn()
}

// laneScope is one open RunWithUrgentLane or StartTransition call.
type laneScope struct {
	id         uint64
	lane       Lanes
	transition bool
}

// pushLaneScope opens a scope and returns its identity for popLaneScope. A transition scope
// takes the lane of the nearest transition scope that is still open, or the next transition
// lane in rotation when there is none.
func (r *Reconciler) pushLaneScope(lane Lanes, transition bool) uint64 {
	r.scopeMu.Lock()
	defer r.scopeMu.Unlock()
	if transition {
		for i := len(r.scopes) - 1; i >= 0; i-- {
			if r.scopes[i].transition {
				lane = r.scopes[i].lane
				break
			}
		}
		if lane == NoLanes {
			lane = TransitionLane1 << (r.nextTransLaneBit % 4)
			r.nextTransLaneBit++
		}
	}
	r.scopeSeq++
	id := r.scopeSeq
	r.scopes = append(r.scopes, laneScope{id: id, lane: lane, transition: transition})
	r.scopeLane.Store(uint32(lane))
	return id
}

func (r *Reconciler) popLaneScope(id uint64) {
	r.scopeMu.Lock()
	defer r.scopeMu.Unlock()
	for i := len(r.scopes) - 1; i >= 0; i-- {
		if r.scopes[i].id == id {
			r.scopes = append(r.scopes[:i], r.scopes[i+1:]...)
			break
		}
	}
	top := NoLanes
	if n := len(r.scopes); n > 0 {
		top = r.scopes[n-1].lane
	}
	r.scopeLane.Store(uint32(top))
}

// RequestUpdateLane determines the priority lane for a newly dispatched state update: the lane
// of the innermost open RunWithUrgentLane/StartTransition scope, or DefaultLane outside any.
func (r *Reconciler) RequestUpdateLane() Lanes {
	if lane := Lanes(r.scopeLane.Load()); lane != NoLanes {
		return lane
	}
	return DefaultLane
}

// ScheduleUpdateOnFiber enqueues a lane update on f safely from any goroutine.
// Actual Fiber lane propagation runs exclusively on the reconciler goroutine in drainScheduledUpdates.
func (r *Reconciler) ScheduleUpdateOnFiber(f *Fiber, lane Lanes) {
	r.schedule(f, lane, false)
}

func (r *Reconciler) schedule(f *Fiber, lane Lanes, force bool) {
	r.mu.Lock()
	r.pendingSchedules = append(r.pendingSchedules, scheduledUpdate{fiber: f, lane: lane, force: force})
	r.markRootUpdated(lane)
	cb := r.onSchedule
	r.mu.Unlock()

	if cb != nil {
		cb(lane)
	}
}

// markRootUpdated records a newly scheduled lane (React's markRootUpdated). Any update other
// than idle work may unblock a transition that suspended: it can change or remove the content
// the transition was waiting for, so the suspended lanes are tried again together with it.
// Caller must hold r.mu.
func (r *Reconciler) markRootUpdated(lane Lanes) {
	r.root.pendingLanes = MergeLanes(r.root.pendingLanes, lane)
	r.pendingMirror.Store(uint32(r.root.pendingLanes))
	if lane != IdleLane {
		r.root.suspendedLanes = NoLanes
	}
}

// resumeLanes wakes lanes whose render was suspended waiting for data.
func (r *Reconciler) resumeLanes(lanes Lanes) {
	r.mu.Lock()
	r.root.suspendedLanes = RemoveLanes(r.root.suspendedLanes, lanes)
	cb := r.onSchedule
	r.mu.Unlock()
	if cb != nil {
		cb(lanes)
	}
}

func (r *Reconciler) drainScheduledUpdates() {
	r.mu.Lock()
	if len(r.pendingSchedules) == 0 && len(r.pendingErrors) == 0 {
		r.mu.Unlock()
		return
	}
	batch := r.pendingSchedules
	r.pendingSchedules = r.scheduleSpare[:0]
	errs := r.pendingErrors
	r.pendingErrors = nil
	r.mu.Unlock()

	for _, s := range batch {
		if s.fiber == nil {
			r.root.current.Lanes = MergeLanes(r.root.current.Lanes, s.lane)
			continue
		}
		if s.force {
			s.fiber.mustRender = true
			if s.fiber.Alternate != nil {
				s.fiber.Alternate.mustRender = true
			}
		}
		if s.resetBoundary {
			s.fiber.CapturedError, s.fiber.CapturedStack = nil, ""
			if alt := s.fiber.Alternate; alt != nil {
				alt.CapturedError, alt.CapturedStack = nil, ""
			}
		}
		markUpdateLaneFromFiberToRoot(s.fiber, s.lane)
	}
	clear(batch)
	r.scheduleSpare = batch[:0]

	for i := range errs {
		r.routeEffectError(errs[i])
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
// Lanes suspended on data do not count: there is nothing to do for them until they are woken.
func (r *Reconciler) HasPendingWork() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RemoveLanes(r.root.pendingLanes, r.root.suspendedLanes) != NoLanes
}

// HasPendingUrgentWork reports whether a synchronous (urgent) lane is awaiting reconciliation.
func (r *Reconciler) HasPendingUrgentWork() bool {
	return IsUrgent(Lanes(r.pendingMirror.Load()))
}

// HasYieldedWork reports whether a time-sliced render is paused part-way and can be continued
// right away by calling PerformWork again. Reconciler goroutine only.
func (r *Reconciler) HasYieldedWork() bool {
	return r.wip != nil
}

// HasOnlyBackgroundWork reports whether work is pending and all of it is low priority
// (transitions, idle work, hidden Activity pre-rendering): work a frame loop may get on with
// in the time it would otherwise spend waiting for its next tick.
func (r *Reconciler) HasOnlyBackgroundWork() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	pending := RemoveLanes(r.root.pendingLanes, r.root.suspendedLanes)
	return pending != NoLanes && !IncludesSomeLane(pending, UrgentLanes|DefaultLane)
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

// markStarvedLanesAsExpired assigns expiration deadlines to the given pending lanes and promotes
// any lane whose deadline has elapsed so low-priority work can never starve under continuous input.
// Caller must hold r.mu.
func (r *Reconciler) markStarvedLanesAsExpired(lanes Lanes, now time.Time) {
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
	if fatal := r.fatal; fatal != nil {
		r.fatal = nil
		name := "<unknown>"
		if fatal.owner != nil {
			name = fatal.owner.Name
		}
		panic(fmt.Sprintf("matrix: uncaught error in effect of component %s: %v\n%s", name, fatal.err, fatal.stack))
	}

	r.mu.Lock()
	pending := RemoveLanes(r.root.pendingLanes, r.root.suspendedLanes)
	if pending == NoLanes {
		r.mu.Unlock()
		return false, false
	}
	r.markStarvedLanesAsExpired(pending, r.now())

	expired := r.root.expiredLanes & pending
	nextLane := GetHighestPriorityLane(pending)
	if IncludesSomeLane(nextLane, AllTransitionLanes) {
		// Transitions are rendered as one batch: a burst of them costs a single pass over the
		// latest state instead of one stale pass per transition.
		nextLane = pending & AllTransitionLanes
	}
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
	shouldYield := r.shouldYield
	r.mu.Unlock()

	renderStart := time.Now()
	deadline := renderStart.Add(timeSlice)
	r.sliceNow = renderStart
	stats := RenderStats{Lanes: nextLane, ExpiredLanes: expired}

	// Work loop (synchronous for UrgentLanes, time-sliced interruptible for Concurrent lanes!)
	for r.wip != nil {
		if !urgent && timeSlice > 0 {
			// Input or urgent work preempts before any more rendering. The time budget is only
			// checked once the slice has made progress, so even a slice shorter than a single
			// unit of work moves the render forward instead of spinning in place.
			if shouldYield != nil && shouldYield() {
				stats.Interrupted = true
				break
			}
			if IsUrgent(Lanes(r.pendingMirror.Load())) {
				stats.Interrupted = true
				break
			}
			if stats.UnitsProcessed > 0 {
				if stats.UnitsProcessed%sliceClockStride == 0 {
					r.sliceNow = time.Now()
				}
				if r.sliceNow.After(deadline) {
					stats.Interrupted = true
					break
				}
			}
		}

		r.performUnitOfWork(r.wip, &stats)
		stats.UnitsProcessed++
	}

	stats.RenderDuration = time.Since(renderStart)

	if r.passAborted {
		// The pass suspended on data without anything to show for it: drop it. Its lanes stay
		// pending but suspended, and are rendered again once the data arrives.
		r.discardPass()
		r.mu.Lock()
		r.lastStats = stats
		more := RemoveLanes(r.root.pendingLanes, r.root.suspendedLanes) != NoLanes
		r.mu.Unlock()
		return false, more
	}

	if r.wip != nil {
		// Yielded mid-render; we will resume on the next frame slice (or after urgent work commits).
		r.mu.Lock()
		r.lastStats = stats
		more := RemoveLanes(r.root.pendingLanes, r.root.suspendedLanes) != NoLanes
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
	more := RemoveLanes(r.root.pendingLanes, r.root.suspendedLanes) != NoLanes
	r.mu.Unlock()

	return true, more
}

func (r *Reconciler) discardPass() {
	r.passAborted = false
	r.wipRoot = nil
	r.wip = nil
	r.wipRenderLanes = NoLanes
	r.subtreeLanes = NoLanes
	r.lanesStack = r.lanesStack[:0]
	r.contextStack = r.contextStack[:0]
	r.truncatePassQueues(0)
}

// FlushPassiveEffects runs all queued UseEffect cleanups and callbacks off the paint path.
func (r *Reconciler) FlushPassiveEffects() {
	r.mu.Lock()
	destroys := r.pendingDestroyEffects
	r.pendingDestroyEffects = nil
	passives := r.pendingPassiveEffects
	r.pendingPassiveEffects = nil
	marks := r.pendingPassiveMarks
	r.pendingPassiveMarks = nil
	r.mu.Unlock()

	for _, d := range destroys {
		r.callCleanup(d.owner, d.fn)
	}
	// Several commits may have happened since the last flush; each one's effects are a batch
	// of their own, in commit order.
	start := 0
	for _, end := range marks {
		r.runEffects(passives[start:end])
		start = end
	}
}

// runEffects re-runs the effects of one commit the way React does: first the cleanup of every
// effect's previous run, then every new effect callback. An effect therefore never observes -
// and its cleanup never undoes - what another effect of the same commit just set up: two
// components that exchange a subscription key, a registry name or a focus id in one render
// each release the old one before either takes the new one.
func (r *Reconciler) runEffects(effs []*effect) {
	for _, eff := range effs {
		r.destroyEffect(eff)
	}
	for _, eff := range effs {
		r.createEffect(eff)
	}
}

// destroyEffect runs the cleanup of eff's previous run, if there is one.
func (r *Reconciler) destroyEffect(eff *effect) {
	if eff == nil || eff.state == nil {
		return
	}
	eff.state.mu.Lock()
	prevDestroy := eff.state.destroy
	eff.state.destroy = nil
	eff.state.active = false
	eff.state.mu.Unlock()

	if prevDestroy != nil {
		r.callCleanup(eff.fiber, prevDestroy)
	}
}

// createEffect runs eff's callback and keeps its cleanup, unless the effect's component was
// unmounted (or hidden) in the meantime.
func (r *Reconciler) createEffect(eff *effect) {
	if eff == nil || eff.state == nil {
		return
	}
	eff.state.mu.Lock()
	wasCleaned := eff.state.cleaned
	eff.state.mu.Unlock()
	if wasCleaned || eff.create == nil {
		return
	}
	if eff.strictDoubleMount {
		if d1, ok := r.callCreate(eff); ok && d1 != nil {
			r.callCleanup(eff.fiber, d1)
		}
		eff.strictDoubleMount = false
	}
	newDestroy, ok := r.callCreate(eff)
	if !ok {
		return
	}
	eff.state.mu.Lock()
	if eff.state.cleaned {
		eff.state.mu.Unlock()
		if newDestroy != nil {
			r.callCleanup(eff.fiber, newDestroy)
		}
		return
	}
	eff.state.destroy = newDestroy
	eff.state.active = true
	eff.state.mu.Unlock()
}

// callCreate runs an effect callback. A panic is reported to the nearest ErrorBoundary above
// the owning component and ok is false.
func (r *Reconciler) callCreate(eff *effect) (cl Cleanup, ok bool) {
	defer func() {
		if rec := recover(); rec != nil {
			cl, ok = nil, false
			r.captureEffectError(eff.fiber, rec)
		}
	}()
	return eff.create(), true
}

// callCleanup runs an effect teardown, reporting a panic like callCreate does.
func (r *Reconciler) callCleanup(owner *Fiber, fn Cleanup) {
	defer func() {
		if rec := recover(); rec != nil {
			r.captureEffectError(owner, rec)
		}
	}()
	fn()
}

// captureEffectError records a panic raised by effect code. Effects run after the commit, and
// passive ones on another goroutine, so the error is queued and routed to an ErrorBoundary by
// the reconciler goroutine at the start of its next pass. Safe to call from any goroutine.
func (r *Reconciler) captureEffectError(owner *Fiber, rec any) {
	if r.unmounting.Load() {
		// The application is exiting: there is no tree left to show a fallback in.
		return
	}
	err, ok := rec.(error)
	if !ok {
		err = fmt.Errorf("%v", rec)
	}
	stack := string(debug.Stack())

	r.mu.Lock()
	r.pendingErrors = append(r.pendingErrors, effectError{owner: owner, err: err, stack: stack})
	r.markRootUpdated(SyncLane)
	cb := r.onSchedule
	r.mu.Unlock()
	if cb != nil {
		cb(SyncLane)
	}
}

// routeEffectError hands an effect error to the nearest mounted ErrorBoundary above its component.
// Runs on the reconciler goroutine. Unlike a render error, an effect error never comes from a
// render in progress, so it cannot loop through the boundary's fallback: a boundary that is
// already handling an error (an effect cleanup of the content it is unmounting for that error
// failed too, say) reports it and keeps its fallback, as React's captureCommitPhaseError does.
func (r *Reconciler) routeEffectError(e effectError) {
	for cur := e.owner; cur != nil; cur = cur.Return {
		if cur.Tag != ErrorBoundary || cur.unmounted {
			// A boundary that was unmounted together with the failing component (the error
			// comes from a cleanup of the subtree being deleted) can neither show a fallback
			// nor be retried: the error belongs to the nearest boundary that is still mounted
			// (React's nearestMountedAncestor).
			continue
		}
		if cur.CapturedError != nil || (cur.Alternate != nil && cur.Alternate.CapturedError != nil) {
			if props, ok := cur.PendingProps.(vdom.ErrorBoundaryProps); ok && props.OnError != nil {
				props.OnError(e.err, e.stack)
			}
			return
		}
		cur.CapturedError = e.err
		cur.CapturedStack = e.stack
		if cur.Alternate != nil {
			cur.Alternate.CapturedError = e.err
			cur.Alternate.CapturedStack = e.stack
		}
		if props, ok := cur.PendingProps.(vdom.ErrorBoundaryProps); ok && props.OnError != nil {
			props.OnError(e.err, e.stack)
		}
		markUpdateLaneFromFiberToRoot(cur, SyncLane)
		return
	}
	if r.fatal == nil {
		r.fatal = &e
	}
}

// Unmount cleans up every mounted component's effects cleanly when the application exits.
func (r *Reconciler) Unmount() {
	r.unmounting.Store(true)
	r.mu.Lock()
	cur := r.root.current
	r.mu.Unlock()
	if cur != nil {
		r.collectSubtreeCleanups(cur, true)
	}
	for _, d := range r.pendingLayoutDestroys {
		safeCallCleanup(d.fn)
	}
	clear(r.pendingLayoutDestroys)
	r.pendingLayoutDestroys = r.pendingLayoutDestroys[:0]
	r.FlushPassiveEffects()
}

// prepareFreshStack starts a new render pass for lanes. Caller must hold r.mu.
func (r *Reconciler) prepareFreshStack(lanes Lanes) {
	r.contextStack = r.contextStack[:0]
	r.lanesStack = r.lanesStack[:0]
	r.truncatePassQueues(0)
	r.passSeq++
	r.passAborted = false
	r.passStartSeq = r.updateSeq.Load()
	r.wipRenderLanes = lanes
	r.subtreeLanes = lanes
	r.renderSeq = r.commitSeq + 1
	r.wipRoot = createWorkInProgress(r.root.current, nil)
	if r.strictMode {
		r.wipRoot.Mode |= ModeStrict
	} else {
		r.wipRoot.Mode &^= ModeStrict
	}
	r.wip = r.wipRoot
}

// truncatePassQueues forgets the update queues recorded after position n: the fibers that
// consumed them are not going to be committed by this pass, so their updates must stay queued.
func (r *Reconciler) truncatePassQueues(n int) {
	if n >= len(r.passQueues) {
		return
	}
	for _, q := range r.passQueues[n:] {
		q.passSeq = 0
		q.processedN = 0
	}
	clear(r.passQueues[n:])
	r.passQueues = r.passQueues[:n]
}

// pushSubtreeLanes renders the subtree below f with AllLanes until f completes. While a frame
// is pushed, the unit of work in progress is inside hidden content being caught up.
func (r *Reconciler) pushSubtreeLanes(f *Fiber) {
	r.lanesStack = append(r.lanesStack, lanesFrame{fiber: f, prev: r.subtreeLanes})
	r.subtreeLanes = AllLanes
}

func (r *Reconciler) popSubtreeLanes(f *Fiber) {
	if n := len(r.lanesStack); n > 0 && r.lanesStack[n-1].fiber == f {
		r.subtreeLanes = r.lanesStack[n-1].prev
		r.lanesStack = r.lanesStack[:n-1]
	}
}

func (r *Reconciler) performUnitOfWork(unit *Fiber, stats *RenderStats) {
	next := r.beginWork(unit.Alternate, unit, r.subtreeLanes, stats)
	if r.passAborted {
		r.wip = nil
		return
	}
	unit.MemoizedProps = unit.PendingProps

	if next != nil {
		r.wip = next
		return
	}
	r.completeUnitOfWork(unit)
}

func (r *Reconciler) beginWork(current, wip *Fiber, renderLanes Lanes, stats *RenderStats) *Fiber {
	if (wip.Tag == ErrorBoundary || wip.Tag == Suspense) && wip.Flags&DidCapture == 0 {
		wip.queueMark = len(r.passQueues)
	}

	// Activity boundaries decide for themselves whether to render, park or flush their subtree.
	if wip.Tag == OffscreenComponent {
		return r.updateOffscreenComponent(current, wip, renderLanes, stats)
	}

	hasWork := IncludesSomeLane(wip.Lanes, renderLanes)

	// A Suspense boundary that is showing its fallback retries its content whenever there is
	// work inside it (React's attemptEarlyBailoutIfNoUpdate): that work may be exactly what
	// un-suspends it. If the content suspends again, the boundary goes back to its fallback.
	if wip.Tag == Suspense && current != nil && current.Suspended && wip.Flags&DidCapture == 0 && !hasWork {
		if p := current.Child; p != nil && IncludesSomeLane(MergeLanes(p.Lanes, p.ChildLanes), renderLanes) {
			hasWork = true
		}
	}

	// Fast early bailout (ReactFiberBeginWork.js):
	// 1. HostRoot with no own lanes (update came from a descendant SetState) skips root reconciliation.
	if current != nil && wip.Tag == HostRoot && current.Child != nil && !hasWork {
		stats.FibersBailed++
		return r.bailoutOnAlreadyFinishedWork(current, wip, renderLanes)
	}

	// 2. Any fiber reached via parent bailout (ClonedWithoutUpdate), or a Memo component whose
	//    props compare equal, skips rendering when it has no scheduled lanes of its own and
	//    descends ONLY down dirty ChildLanes paths!
	//    A boundary re-entering beginWork after capturing an error/suspension (DidCapture)
	//    must never bail out, or it would re-clone already-cloned WIP children.
	propsSame := false
	if current != nil && wip.Tag != HostRoot && wip.Flags&DidCapture == 0 {
		propsSame = wip.ClonedWithoutUpdate
		if !propsSame && wip.Tag == MemoComponent {
			if wip.CompareFn != nil {
				propsSame = wip.CompareFn(current.MemoizedProps, wip.PendingProps)
			} else {
				propsSame = valuesEqual(current.MemoizedProps, wip.PendingProps)
			}
		}
		if propsSame && !hasWork {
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

	if wip.Flags&DidCapture == 0 {
		// A boundary re-entering beginWork after capturing already consumed its lanes the first
		// time; lanes it has now were scheduled since (a Suspense woken by its data while the
		// pass was paused) and belong to the next render.
		wip.Lanes = RemoveLanes(wip.Lanes, renderLanes)
	}

	switch wip.Tag {
	case HostRoot:
		r.mu.Lock()
		rootEl := r.root.rootElement
		r.mu.Unlock()
		wip.Child = r.reconcileOnlyChild(wip, childOf(current), rootEl, renderLanes)
		return wip.Child

	case HostComponent, HostText, HostCanvas, Fragment, Portal:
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
				// Like a state setter, reset may be called from any goroutine (a retry timer,
				// an effect): it only schedules. The boundary's fibers are cleared by the
				// reconciler goroutine when it picks the update up.
				reset := func() {
					lane := r.RequestUpdateLane()
					r.mu.Lock()
					r.pendingSchedules = append(r.pendingSchedules, scheduledUpdate{fiber: wip, lane: lane, resetBoundary: true})
					r.markRootUpdated(lane)
					cb := r.onSchedule
					r.mu.Unlock()
					if cb != nil {
						cb(lane)
					}
				}
				fallbackNode = props.Fallback(wip.CapturedError, wip.CapturedStack, reset)
			}
			wip.Child = r.reconcileOnlyChild(wip, childOf(current), fallbackNode, renderLanes)
			return wip.Child
		}
		wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, renderLanes)
		return wip.Child

	case Suspense:
		return r.updateSuspenseComponent(current, wip, renderLanes)

	case StrictMode:
		wip.Mode |= ModeStrict
		wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, renderLanes)
		return wip.Child

	case FunctionComponent, MemoComponent:
		return r.updateFunctionComponent(current, wip, renderLanes, propsSame, stats)
	}

	return nil
}

// reconcileOnlyChild reconciles a parent that renders at most one child node, without
// allocating a child slice for it.
func (r *Reconciler) reconcileOnlyChild(wip, currentFirstChild *Fiber, child vdom.Node, renderLanes Lanes) *Fiber {
	if child == nil {
		return reconcileChildFibers(wip, currentFirstChild, nil, renderLanes)
	}
	r.oneChild[0] = child
	res := reconcileChildFibers(wip, currentFirstChild, r.oneChild[:], renderLanes)
	r.oneChild[0] = nil
	return res
}

// updateSuspenseComponent renders a Suspense boundary as two children: the content, wrapped in
// an internal Activity-like boundary, and - only while suspended - the fallback. Suspending
// hides the content instead of unmounting it, so everything inside keeps its Hook state, and
// the content's effects are torn down and re-run exactly as for a hidden Activity.
func (r *Reconciler) updateSuspenseComponent(current, wip *Fiber, renderLanes Lanes) *Fiber {
	props, _ := wip.PendingProps.(vdom.SuspenseProps)
	// DidCapture: a descendant suspended in this very pass, so show the fallback. Otherwise
	// this is a fresh attempt at the real content.
	suspended := wip.Flags&DidCapture != 0
	wip.Suspended = suspended

	mode := vdom.ActivityVisible
	if suspended {
		mode = vdom.ActivityHidden
	}
	primary := &vdom.Element{
		Kind:     vdom.KindOffscreen,
		TypeID:   suspensePrimaryType,
		Name:     "Suspense.Content",
		Props:    vdom.ActivityProps{Mode: mode},
		Children: wip.PendingChild,
	}
	if !suspended {
		wip.Child = r.reconcileOnlyChild(wip, childOf(current), primary, renderLanes)
		return wip.Child
	}
	fallback := &vdom.Element{
		Kind:   vdom.KindFragment,
		TypeID: suspenseFallbackType,
		Name:   "Suspense.Fallback",
	}
	if props.Fallback != nil {
		fallback.Children = []vdom.Node{props.Fallback}
	}
	wip.Child = reconcileChildFibers(wip, childOf(current), []vdom.Node{primary, fallback}, renderLanes)
	return wip.Child
}

// updateOffscreenComponent renders an Activity boundary (and the content boundary of a
// Suspense). Visible content renders like a Fragment. Hidden content is parked: its fibers,
// Hook state and host nodes are kept but taken off screen, and work inside it is deferred to a
// background pass on OffscreenLane (a hidden Activity) or until the boundary retries (suspended
// content). The background pass and the reveal catch the subtree up: they visit it with
// AllLanes and apply every update the rest of the tree has already committed while the
// subtree was hidden (see Ctx.processQueue) - but nothing that is still pending elsewhere, so
// a parked transition is never committed in part.
func (r *Reconciler) updateOffscreenComponent(current, wip *Fiber, renderLanes Lanes, stats *RenderStats) *Fiber {
	props, _ := wip.PendingProps.(vdom.ActivityProps)
	nextHidden := props.Mode == vdom.ActivityHidden
	wasHidden := current != nil && current.Hidden
	wip.Hidden = nextHidden
	suspended := wip.TypeID == suspensePrimaryType
	wip.deferredLanes = NoLanes

	// ownWork: the boundary's own child list must be reconciled - it is new, its parent
	// re-rendered it with new children, or such children were deferred earlier.
	ownWork := current == nil || !wip.ClonedWithoutUpdate || IncludesSomeLane(wip.Lanes, renderLanes)
	wip.Lanes = RemoveLanes(wip.Lanes, renderLanes)

	if nextHidden {
		if current != nil && !wasHidden {
			// Visible -> Hidden transition: tear down effects & detach host nodes on commit,
			// preserving all child Fibers, Hook state, and scroll offsets intact!
			wip.Flags |= Visibility
		}
		if suspended || !IncludesSomeLane(renderLanes, OffscreenLane) {
			// Park. A hidden Activity defers its new children to OffscreenLane so hidden tabs
			// never steal frame budget from visible UI; suspended content simply waits for
			// its boundary to retry.
			if ownWork && !suspended {
				wip.Lanes = MergeLanes(wip.Lanes, OffscreenLane)
			}
			// The work deferred is that of the pass's lanes (inside hidden content being caught
			// up renderLanes is AllLanes, which only says what to visit).
			wip.deferredLanes = r.wipRenderLanes
			wip.Child = childOf(current)
			return nil
		}
		// Background pass: bring the hidden subtree up to date (effects stay suspended).
		r.pushSubtreeLanes(wip)
		if ownWork {
			wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, AllLanes)
			return wip.Child
		}
		stats.FibersBailed++
		return r.bailoutOnAlreadyFinishedWork(current, wip, AllLanes)
	}

	if current != nil && wasHidden {
		// Hidden -> Visible transition: re-attach host nodes, re-mount suspended effects, and
		// render everything that was parked inside so the reveal shows fresh state.
		wip.Flags |= Visibility
		r.pushSubtreeLanes(wip)
		wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, AllLanes)
		return wip.Child
	}
	if !ownWork {
		stats.FibersBailed++
		return r.bailoutOnAlreadyFinishedWork(current, wip, renderLanes)
	}
	wip.Child = reconcileChildFibers(wip, childOf(current), wip.PendingChild, renderLanes)
	return wip.Child
}

var errFewerHooks = errors.New("matrix/fiber: rendered fewer hooks than during the previous render (hooks must be called unconditionally in the same order)")

// renderWithHooks runs the component function once, converting a panic into either a captured
// error or a suspension signal.
func (r *Reconciler) renderWithHooks(current, wip *Fiber, renderLanes Lanes, isMount bool) (ctx *Ctx, rendered vdom.Node, caughtStack string, suspended bool, suspSig suspenseSignal, caughtErr error) {
	ctx = &Ctx{
		reconciler:     r,
		current:        current,
		workInProgress: wip,
		renderLanes:    renderLanes,
		isMount:        isMount,
		catchUp:        len(r.lanesStack) > 0,
	}
	wip.ContextDeps = nil
	clear(wip.effects)
	wip.effects = wip.effects[:0]
	wip.Flags &^= Passive | Layout
	if isMount {
		wip.memoizedState = nil
	}

	defer func() {
		if rec := recover(); rec != nil {
			rendered = nil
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
	if !isMount {
		// Every hook of the previous render must have been called again.
		next := current.memoizedState
		if ctx.currentHook != nil {
			next = ctx.currentHook.next
		}
		if next != nil {
			panic(errFewerHooks)
		}
	}
	return
}

func (r *Reconciler) updateFunctionComponent(current, wip *Fiber, renderLanes Lanes, propsSame bool, stats *RenderStats) *Fiber {
	start := time.Now()
	strict := wip.Mode&ModeStrict != 0
	isMount := current == nil || current.memoizedState == nil
	mustRender := wip.mustRender
	wip.mustRender = false
	queueMark := len(r.passQueues)
	wip.RenderCount++
	wip.LastCommitSeq = r.renderSeq

	ctx, rendered, caughtStack, suspended, suspSig, caughtErr := r.renderWithHooks(current, wip, renderLanes, isMount)
	if strict && !suspended && caughtErr == nil {
		// StrictMode: double-invoke pure render function to surface impure side effects.
		if isMount {
			// The first invocation's state hooks are discarded: make setters it leaked inert.
			for hk := wip.memoizedState; hk != nil; hk = hk.next {
				if hk.queue != nil {
					hk.queue.kill()
				}
			}
		}
		ctx, rendered, caughtStack, suspended, suspSig, caughtErr = r.renderWithHooks(current, wip, renderLanes, isMount)
	}

	// The end of a component render doubles as the work loop's clock reading: components are
	// where a slice spends its time, so the deadline is still noticed right after a slow one.
	r.sliceNow = time.Now()
	dur := r.sliceNow.Sub(start)
	wip.ActualDuration = dur
	if slow := time.Duration(r.slowThreshold.Load()); slow > 0 && dur > slow {
		stats.SlowComponents = append(stats.SlowComponents, SlowRenderRecord{Name: wip.Name, Duration: dur})
	}

	if suspended {
		return r.handleSuspension(current, wip, queueMark, suspSig)
	}

	if caughtErr != nil {
		// Unwind to nearest eligible ErrorBoundary!
		if eb := r.findBoundary(wip, ErrorBoundary); eb != nil {
			r.unwindTo(wip, eb)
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

	if !isMount && propsSame && !mustRender && !ctx.stateChanged {
		// Nothing this component renders from has changed (a state update that arrived at the
		// same value): keep its previous output and only descend into dirty descendants.
		// Effects queued by this render are dropped, exactly as if it had not happened.
		for cur, w := current.memoizedState, wip.memoizedState; cur != nil && w != nil; cur, w = cur.next, w.next {
			if w.kind == hookEffect || w.kind == hookLayoutEffect {
				w.memoizedState = cur.memoizedState
			}
		}
		clear(wip.effects)
		wip.effects = wip.effects[:0]
		wip.Flags &^= Passive | Layout
		stats.FibersBailed++
		return r.bailoutOnAlreadyFinishedWork(current, wip, renderLanes)
	}

	wip.Child = r.reconcileOnlyChild(wip, childOf(current), rendered, renderLanes)
	return wip.Child
}

// handleSuspension deals with a component that suspended on a pending Resource.
func (r *Reconciler) handleSuspension(current, wip *Fiber, queueMark int, sig suspenseSignal) *Fiber {
	sb := r.findBoundary(wip, Suspense)

	if sb != nil && sb.Alternate != nil && !sb.Alternate.Suspended &&
		r.wipRenderLanes != NoLanes && IsSubsetOfLanes(AllTransitionLanes, r.wipRenderLanes) {
		// A transition must never replace content that is already on screen with a fallback
		// (that is what transitions are for). Abandon the pass, keep showing what is there,
		// and render the transition again once the data has arrived.
		lanes := r.wipRenderLanes
		r.mu.Lock()
		r.root.suspendedLanes = MergeLanes(r.root.suspendedLanes, lanes)
		r.mu.Unlock()
		r.passAborted = true
		if sig.subscribe != nil {
			sig.subscribe(suspenseWaiter{rec: r, kind: waitTransition, lanes: lanes}, func() { r.resumeLanes(lanes) })
		}
		return nil
	}

	if sb != nil {
		// Unwind to the boundary, which re-renders showing its fallback, and wake it when ready.
		r.unwindTo(wip, sb)
		sb.Suspended = true
		if sig.subscribe != nil {
			target := sb
			sig.subscribe(suspenseWaiter{rec: r, kind: waitBoundary, fiber: sb.ID}, func() {
				r.ScheduleUpdateOnFiber(target, DefaultLane)
			})
		}
		r.wip = sb
		return sb
	}

	// No Suspense boundary above: the component renders nothing new until its data arrives,
	// then renders again. The updates it consumed stay queued, and it keeps its previous
	// hooks and output (or stays empty if it never rendered).
	r.truncatePassQueues(queueMark)
	clear(wip.effects)
	wip.effects = wip.effects[:0]
	wip.Flags &^= Passive | Layout
	if current != nil {
		wip.memoizedState = current.memoizedState
		wip.Child = current.Child
	} else {
		wip.memoizedState = nil
		wip.Child = nil
	}
	if sig.subscribe != nil {
		target := wip
		sig.subscribe(suspenseWaiter{rec: r, kind: waitComponent, fiber: wip.ID}, func() {
			r.schedule(target, DefaultLane, true)
		})
	}
	return nil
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
	inheritMode(newChild, wip)

	for curChild.Sibling != nil {
		curChild = curChild.Sibling
		next := createWorkInProgress(curChild, curChild.PendingProps)
		next.ClonedWithoutUpdate = true
		next.Return = wip
		inheritMode(next, wip)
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

	case OffscreenComponent:
		r.popSubtreeLanes(wip)

	case HostComponent, HostText, HostCanvas:
		if current != nil && wip.StateNode != nil {
			// Existing host node: skip prop diff completely on bailed-out fibers!
			if !wip.ClonedWithoutUpdate {
				props, _ := hostPropsView(wip.PendingProps)
				prevProps, _ := hostPropsView(current.MemoizedProps)
				wip.Flags |= diffHostProps(prevProps, props)
			}
		} else {
			props, _ := wip.PendingProps.(vdom.HostProps)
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
			applyPortalProps(pNode, props)
			wip.StateNode = pNode
			appendInitialHostChildren(pNode, wip)
		} else if current != nil && !wip.ClonedWithoutUpdate {
			// The live overlay node is only touched at commit: a render that is interrupted
			// and discarded must not leave its z-order or focus trap behind.
			if prev, _ := current.MemoizedProps.(vdom.PortalProps); prev != props {
				wip.Flags |= Update
			}
		}
	}

	// Bubble SubtreeFlags, ChildLanes, and profiler TreeBaseDuration. When this fiber kept the
	// committed child list (it bailed out, or is a parked hidden boundary) the children were
	// not part of this pass, and whatever flags they still carry describe an older commit: only
	// their static flags apply.
	didBailout := current != nil && current.Child == wip.Child
	var subtreeFlags Flags
	var childLanes Lanes
	treeDur := wip.ActualDuration
	for ch := wip.Child; ch != nil; ch = ch.Sibling {
		if didBailout {
			subtreeFlags |= (ch.SubtreeFlags | ch.Flags) & StaticMask
		} else {
			subtreeFlags |= ch.SubtreeFlags | ch.Flags
		}
		childLanes = MergeLanes(childLanes, MergeLanes(ch.Lanes, ch.ChildLanes))
		treeDur += ch.TreeBaseDuration
	}
	wip.SubtreeFlags = subtreeFlags
	if wip.Tag == OffscreenComponent && wip.Hidden && wip.deferredLanes != NoLanes {
		// Parked by this pass: its children were not rendered, so the work left below it is
		// what it had before minus what this pass deferred (React's
		// getRemainingWorkInPrimaryTree). Work on lanes this pass did not render stays on its
		// own lane: that lane's pass parks it in turn, or, for suspended content, retries the
		// boundary.
		childLanes = wip.ChildLanes
		if deferred := childLanes & wip.deferredLanes; deferred != NoLanes {
			childLanes = RemoveLanes(childLanes, deferred)
			if wip.TypeID != suspensePrimaryType {
				// A hidden Activity renders deferred work in a background pass on
				// OffscreenLane, so hidden-tab updates never keep higher-priority lanes
				// spinning at the root. Suspended content waits for its boundary to retry.
				childLanes = MergeLanes(childLanes, OffscreenLane)
			}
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
//
// Every step is proportional to what the pass changed, never to the size of the tree.
func (r *Reconciler) commitRoot(finishedWork *Fiber, committedLanes Lanes) {
	clear(r.pendingLayoutDestroys)
	r.pendingLayoutDestroys = r.pendingLayoutDestroys[:0]
	clear(r.pendingLayoutEffects)
	r.pendingLayoutEffects = r.pendingLayoutEffects[:0]

	// 1. Drop the state updates this pass applied, apply deletions and host updates, collect
	//    effects, and resynchronize the child lists of the host parents whose children moved.
	for _, q := range r.passQueues {
		q.commitProcessed()
	}
	clear(r.passQueues)
	r.passQueues = r.passQueues[:0]
	for lanes := committedLanes; lanes != NoLanes; {
		idx := bits.TrailingZeros32(uint32(lanes))
		lanes &^= 1 << idx
		r.laneCommitSeq[idx] = r.passStartSeq
	}

	r.hostSync = r.hostSync[:0]
	r.commitMutationEffects(finishedWork, false)
	for _, hp := range r.hostSync {
		r.syncHostChildren(hp)
	}
	clear(r.hostSync)
	r.hostSync = r.hostSync[:0]

	// Collect mounted Portal roots (excluding portals inside hidden Activity boundaries).
	r.portalScratch = r.portalScratch[:0]
	collectPortals(finishedWork, &r.portalScratch)

	// 2. Swap current pointer atomically and preserve any lanes queued concurrently during render!
	r.mu.Lock()
	r.commitSeq = r.renderSeq
	r.root.current = finishedWork
	if !slices.Equal(r.root.portals, r.portalScratch) {
		// Readers hold the previous slice without the lock: publish a new one, never mutate.
		r.root.portals = slices.Clone(r.portalScratch)
	}
	remaining := MergeLanes(finishedWork.Lanes, finishedWork.ChildLanes)
	for _, s := range r.pendingSchedules {
		remaining = MergeLanes(remaining, s.lane)
	}
	if len(r.pendingErrors) > 0 {
		remaining = MergeLanes(remaining, SyncLane)
	}
	r.root.pendingLanes = remaining
	r.pendingMirror.Store(uint32(remaining))
	r.root.suspendedLanes &= remaining
	r.root.expiredLanes = RemoveLanes(r.root.expiredLanes, committedLanes) & remaining
	// Clear expiration deadlines for any lanes no longer pending.
	for i := 0; i < 32; i++ {
		if !IncludesSomeLane(remaining, Lanes(1<<i)) {
			r.root.expirationTimes[i] = time.Time{}
		}
	}
	r.mu.Unlock()
	clear(r.portalScratch)

	// An element that was re-rendered carries a new OnLayout closure, and that closure is told
	// the node's geometry even though nothing invalidated its layout. A node that is dirty is
	// reported by the layout pass itself, with its new geometry.
	for _, n := range r.layoutNotify {
		if n.OnLayout != nil && !n.Dirty {
			n.OnLayout(n.Rect)
		}
	}
	clear(r.layoutNotify)
	r.layoutNotify = r.layoutNotify[:0]

	// 3. Execute synchronous Layout cleanups (from unmounts / Activity hide) and Layout effects.
	for _, d := range r.pendingLayoutDestroys {
		r.callCleanup(d.owner, d.fn)
	}
	clear(r.pendingLayoutDestroys)
	r.pendingLayoutDestroys = r.pendingLayoutDestroys[:0]
	r.runEffects(r.pendingLayoutEffects)
	clear(r.pendingLayoutEffects)
	r.pendingLayoutEffects = r.pendingLayoutEffects[:0]

	// 4. Hand this commit's passive effects over as one batch, now that its layout effects have
	//    run: a flush never sees half a commit, and never runs a passive effect ahead of a
	//    layout effect of the same commit.
	if len(r.stagedPassives) > 0 {
		r.mu.Lock()
		r.pendingPassiveEffects = append(r.pendingPassiveEffects, r.stagedPassives...)
		r.pendingPassiveMarks = append(r.pendingPassiveMarks, len(r.pendingPassiveEffects))
		r.mu.Unlock()
		clear(r.stagedPassives)
		r.stagedPassives = r.stagedPassives[:0]
	}
}

func (r *Reconciler) commitMutationEffects(f *Fiber, inHidden bool) {
	if f == nil {
		return
	}

	// Process deletions first (runs component unmount cleanups!).
	if f.Flags&ChildDeletion != 0 {
		for _, del := range f.Deletions {
			r.collectSubtreeCleanups(del, true)
		}
		clear(f.Deletions)
		f.Deletions = f.Deletions[:0]
		r.markHostSync(f)
	}
	if f.Flags&Placement != 0 {
		r.markHostSync(f.Return)
	}

	// Handle Activity/Offscreen visibility transitions!
	if f.Tag == OffscreenComponent {
		if f.Flags&Visibility != 0 {
			r.markHostSync(f.Return)
		}
		if f.Hidden {
			if f.Flags&Visibility != 0 && !inHidden {
				// Visible -> Hidden: run effect cleanups without unmounting Fibers or Hook state.
				r.collectSubtreeCleanups(f, false)
			}
			// Suppress effect execution inside hidden subtrees, while still committing deletions/host updates.
			if f.SubtreeFlags&^StaticMask != NoFlags {
				r.commitMutationEffectsChildren(f, true)
			}
			return
		}
		if f.Flags&Visibility != 0 && !inHidden {
			// Hidden -> Visible: commit normal child updates first, then reappear any suspended effects.
			if f.SubtreeFlags&^StaticMask != NoFlags {
				r.commitMutationEffectsChildren(f, false)
			}
			r.reappearSubtreeEffects(f)
			return
		}
	}

	// Descend only if subtree actually has flags.
	if f.SubtreeFlags&^StaticMask != NoFlags {
		r.commitMutationEffectsChildren(f, inHidden)
	}

	// Apply host property mutations.
	if f.Flags&(Update|Callbacks|Repaint) != 0 {
		r.commitHostUpdate(f, inHidden)
	}

	// Queue Layout and Passive effects discovered on this fiber (suppressed while inside hidden Activity).
	if len(f.effects) > 0 {
		if !inHidden {
			r.mu.Lock()
			for _, eff := range f.effects {
				if eff.state != nil {
					eff.state.mu.Lock()
					eff.state.cleaned = false
					eff.state.mu.Unlock()
				}
				eff.queuedPass = r.passSeq
				if eff.kind == effectLayout {
					r.pendingLayoutEffects = append(r.pendingLayoutEffects, eff)
				} else {
					r.stagedPassives = append(r.stagedPassives, eff)
				}
			}
			r.mu.Unlock()
		}
		clear(f.effects)
		f.effects = f.effects[:0]
	}
}

func (r *Reconciler) commitHostUpdate(f *Fiber, inHidden bool) {
	node, ok := f.StateNode.(*layout.Node)
	if !ok || node == nil {
		return
	}
	switch props := f.PendingProps.(type) {
	case vdom.PortalProps:
		if f.Flags&Update != 0 {
			applyPortalProps(node, props)
			node.MarkDirty()
		}
	case vdom.HostProps:
		if f.Flags&Update == 0 {
			// Only closures changed: swap them in place. Layout and cached paint surfaces stay
			// valid, apart from a canvas whose new draw callback has to run.
			node.Handlers = props.Handlers
			node.OnLayout = props.OnLayout
			node.CanvasDraw = props.CanvasDraw
			node.CanvasOcclude = props.CanvasOcclude
			if f.Flags&Repaint != 0 {
				node.MarkPaintDirty()
			}
			if props.OnLayout != nil && !inHidden {
				r.layoutNotify = append(r.layoutNotify, node)
			}
			return
		}
		posOnly := false
		if node.Style.Layer && props.Style.Layer && f.Alternate != nil {
			if prevProps, ok := hostPropsView(f.Alternate.MemoizedProps); ok {
				posOnly = hostPropsOnlyPositionChanged(prevProps, &props)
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
	for hk := f.memoizedState; hk != nil; hk = hk.next {
		eff, ok := hk.memoizedState.(*effect)
		if !ok || eff == nil || eff.create == nil || eff.state == nil {
			continue
		}
		eff.state.mu.Lock()
		eff.state.cleaned = false
		active := eff.state.active
		eff.state.mu.Unlock()
		// Skip effects that are running, or that this commit's render pass already queued.
		if active || eff.queuedPass == r.passSeq {
			continue
		}
		eff.queuedPass = r.passSeq
		r.mu.Lock()
		if eff.kind == effectLayout {
			r.pendingLayoutEffects = append(r.pendingLayoutEffects, eff)
		} else {
			r.stagedPassives = append(r.stagedPassives, eff)
		}
		r.mu.Unlock()
	}
}

// collectSubtreeCleanups queues the teardown of every effect in the subtree. With unmount set
// the subtree is being deleted for good: its state setters become inert as well.
func (r *Reconciler) collectSubtreeCleanups(f *Fiber, unmount bool) {
	if f == nil {
		return
	}
	if unmount {
		f.unmounted = true
		if f.Alternate != nil {
			f.Alternate.unmounted = true
		}
	}
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		r.collectSubtreeCleanups(ch, unmount)
	}
	for hk := f.memoizedState; hk != nil; hk = hk.next {
		if unmount && hk.queue != nil {
			hk.queue.kill()
		}
		if eff, ok := hk.memoizedState.(*effect); ok && eff != nil && eff.state != nil {
			eff.state.mu.Lock()
			eff.state.active = false
			eff.state.cleaned = true
			destroy := eff.state.destroy
			eff.state.destroy = nil
			eff.state.mu.Unlock()
			if destroy != nil {
				if eff.kind == effectLayout {
					r.pendingLayoutDestroys = append(r.pendingLayoutDestroys, ownedCleanup{fn: destroy, owner: f})
				} else {
					r.mu.Lock()
					r.pendingDestroyEffects = append(r.pendingDestroyEffects, ownedCleanup{fn: destroy, owner: f})
					r.mu.Unlock()
				}
			}
		}
	}
}

// markHostSync queues the host parent that owns f's host children (f itself when it is a host
// parent) for a child-list resynchronization at the end of the mutation pass.
func (r *Reconciler) markHostSync(f *Fiber) {
	for cur := f; cur != nil; cur = cur.Return {
		switch cur.Tag {
		case HostComponent, Portal, HostRoot:
			if cur.hostSyncSeq != r.passSeq {
				cur.hostSyncSeq = r.passSeq
				r.hostSync = append(r.hostSync, cur)
			}
			return
		}
	}
}

// syncHostChildren makes a host parent's Children match the committed Fiber order, marking it
// dirty only when its child list actually changed.
func (r *Reconciler) syncHostChildren(parent *Fiber) {
	var node *layout.Node
	if parent.Tag == HostRoot {
		node = r.root.container
	} else {
		node, _ = parent.StateNode.(*layout.Node)
	}
	if node == nil {
		return
	}
	r.hostScratch = r.hostScratch[:0]
	collectDirectHostChildren(parent, &r.hostScratch)
	node.SetChildren(r.hostScratch)
	clear(r.hostScratch)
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

// collectPortals gathers the visible Portal roots below f in tree order, following only the
// branches that are known (through the PortalStatic subtree flag) to contain one.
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
	if f.SubtreeFlags&PortalStatic == 0 {
		return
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
	n.CanvasOcclude = p.CanvasOcclude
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

func applyPortalProps(n *layout.Node, p vdom.PortalProps) {
	n.Style.ZIndex = p.ZIndex
	n.Style.PointerEvents = style.PointerNone
	n.FocusTrap = p.FocusTrap
}

// diffHostProps classifies what changed between two renders of a host element:
//   - Update: something layout or paint depends on - the node is invalidated.
//   - Callbacks: only closures (event handlers, OnLayout, canvas callbacks) - they are swapped
//     in place and nothing is invalidated, so re-rendering an interactive element with the same
//     look keeps its layout and cached paint.
//   - Repaint (with Callbacks): a canvas, whose draw callback may have captured new state.
//
// hostPropsType is the type word of an interface value that holds a vdom.HostProps.
var (
	hostPropsSample any = vdom.HostProps{}
	hostPropsType       = (*[2]unsafe.Pointer)(unsafe.Pointer(&hostPropsSample))[0]
	noHostProps     vdom.HostProps
)

// hostPropsView returns the vdom.HostProps that v holds without copying them out of the
// interface: the struct is several hundred bytes, and the props of every host fiber are compared
// on every render. ok is false, and the view is of empty props, when v holds anything else. The
// view is for reading only; a value inside an interface is shared by everyone who holds it.
func hostPropsView(v any) (props *vdom.HostProps, ok bool) {
	words := (*[2]unsafe.Pointer)(unsafe.Pointer(&v))
	if words[0] != hostPropsType {
		return &noHostProps, false
	}
	return (*vdom.HostProps)(words[1]), true
}

func diffHostProps(a, b *vdom.HostProps) Flags {
	if a.Text != b.Text ||
		a.ScrollX != b.ScrollX ||
		a.ScrollY != b.ScrollY ||
		a.FocusID != b.FocusID ||
		a.Focusable != b.Focusable ||
		a.FocusTabIndex != b.FocusTabIndex ||
		a.FocusTrap != b.FocusTrap ||
		a.TestID != b.TestID ||
		a.Cursor != b.Cursor ||
		!a.Style.Equal(b.Style) {
		return Update
	}
	if a.OnLayout == nil && b.OnLayout != nil {
		// A newly attached OnLayout has to be told the current geometry.
		return Update
	}
	var flags Flags
	if a.CanvasDraw != nil || b.CanvasDraw != nil {
		flags |= Callbacks | Repaint
	}
	if hasHandlers(a.Handlers) || hasHandlers(b.Handlers) ||
		a.OnLayout != nil || b.OnLayout != nil ||
		a.CanvasOcclude != nil || b.CanvasOcclude != nil {
		flags |= Callbacks
	}
	return flags
}

func hostPropsOnlyPositionChanged(a, b *vdom.HostProps) bool {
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
	sa.Top, sb.Top = style.OptInt{}, style.OptInt{}
	sa.Right, sb.Right = style.OptInt{}, style.OptInt{}
	sa.Bottom, sb.Bottom = style.OptInt{}, style.OptInt{}
	sa.Left, sb.Left = style.OptInt{}, style.OptInt{}
	sa.ZIndex, sb.ZIndex = 0, 0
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
// Consumers are also marked mustRender: their props and state did not change, the value they
// read did.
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
					f.mustRender = true
					if f.Alternate != nil {
						f.Alternate.Lanes = MergeLanes(f.Alternate.Lanes, renderLanes)
						f.Alternate.mustRender = true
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

// findBoundary locates the nearest ancestor boundary (ErrorBoundary or Suspense) able to take
// an error or suspension raised by wip: one that is not already showing its fallback.
func (r *Reconciler) findBoundary(wip *Fiber, tag WorkTag) *Fiber {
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
		return cur
	}
	return nil
}

// unwindTo abandons the work in progress between wip and the boundary target: it unwinds the
// ContextProvider entries and subtree lanes pushed on the way down (completeWork will be
// skipped for them), forgets the update queues the abandoned fibers consumed, and resets the
// boundary's WIP state so re-entering beginWork in DidCapture mode cannot bail out or leak
// stale deletions.
func (r *Reconciler) unwindTo(wip, target *Fiber) {
	for cur := wip.Return; cur != nil && cur != target; cur = cur.Return {
		switch cur.Tag {
		case ContextProvider:
			if _, ok := cur.PendingProps.(vdom.ContextProviderProps); ok && len(r.contextStack) > 0 {
				r.contextStack = r.contextStack[:len(r.contextStack)-1]
			}
		case OffscreenComponent:
			r.popSubtreeLanes(cur)
		}
	}
	r.truncatePassQueues(target.queueMark)

	target.ClonedWithoutUpdate = false
	clear(target.Deletions)
	target.Deletions = target.Deletions[:0]
	target.Flags &^= ChildDeletion
	target.Flags |= DidCapture
}

func childOf(f *Fiber) *Fiber {
	if f == nil {
		return nil
	}
	return f.Child
}

func safeCallCleanup(fn Cleanup) {
	defer func() {
		_ = recover()
	}()
	fn()
}

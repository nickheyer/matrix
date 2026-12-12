package matrix

import (
	"math/bits"
	"sync/atomic"
	"time"
)

// Lanes is a 32-bit priority bitmask modeled directly on React's ReactFiberLane.js.
// Lower bit index = higher priority.
type laneMask uint32

// Lanes priority bitmask constants ordered from highest (syncLane) to lowest (offscreenLane).
const (
	noLanes             laneMask = 0
	syncLane            laneMask = 1 << 0 // Urgent discrete user input (keypress, click, focus)
	inputContinuousLane laneMask = 1 << 1 // Continuous pointer gestures (drag, hover, wheel)
	defaultLane         laneMask = 1 << 2 // Standard async updates, timers, channel streams
	transitionLane1     laneMask = 1 << 3 // Concurrent startTransition work (interruptible!)
	transitionLane2     laneMask = 1 << 4
	transitionLane3     laneMask = 1 << 5
	transitionLane4     laneMask = 1 << 6
	idleLane            laneMask = 1 << 7 // Background / low-priority telemetry
	offscreenLane       laneMask = 1 << 8 // Hidden Activity/Offscreen background pre-render
	allTransitionLanes  laneMask = transitionLane1 | transitionLane2 | transitionLane3 | transitionLane4
	urgentLanes         laneMask = syncLane | inputContinuousLane
	// allLanes is every defined lane. A subtree rendered with allLanes flushes all work parked
	// inside it: the background pass of a hidden Activity, and the reveal of hidden content.
	allLanes laneMask = urgentLanes | defaultLane | allTransitionLanes | idleLane | offscreenLane
)

// mergeLanes combines two lane masks.
func mergeLanes(a, b laneMask) laneMask { return a | b }

// removeLanes clears bits in subset from set.
func removeLanes(set, subset laneMask) laneMask { return set &^ subset }

// includesSomeLane reports whether a and b share at least one lane bit.
func includesSomeLane(a, b laneMask) bool { return (a & b) != noLanes }

// isSubsetOfLanes reports whether all bits in subset are contained in set.
func isSubsetOfLanes(set, subset laneMask) bool { return (set & subset) == subset }

// highestPriorityLane extracts the lowest-index (highest-priority) set bit.
func highestPriorityLane(lanes laneMask) laneMask {
	if lanes == noLanes {
		return noLanes
	}
	return laneMask(1 << bits.TrailingZeros32(uint32(lanes)))
}

// isUrgent reports whether any urgent (non-interruptible) lane is active.
func isUrgent(lanes laneMask) bool {
	return includesSomeLane(lanes, urgentLanes)
}

// laneIndex returns the bit index (0..31) of the highest-priority set lane, or -1 if noLanes.
func laneIndex(lane laneMask) int {
	if lane == noLanes {
		return -1
	}
	return bits.TrailingZeros32(uint32(lane))
}

// laneExpirationTimeout returns the starvation deadline for a single priority lane.
// A zero duration means the lane either never starves (syncLane) or never forces expiration (offscreenLane).
func laneExpirationTimeout(lane laneMask) time.Duration {
	switch lane {
	case syncLane:
		return 0
	case inputContinuousLane:
		return 250 * time.Millisecond
	case defaultLane:
		return 500 * time.Millisecond
	case transitionLane1, transitionLane2, transitionLane3, transitionLane4:
		return 3 * time.Second
	case idleLane:
		return 10 * time.Second
	case offscreenLane:
		return 0
	default:
		return 5 * time.Second
	}
}

// Flags tracks side effects discovered during the render phase (ReactFiberFlags.js).
type fiberFlags uint32

// Flags constants mark fiber commit-phase side effects.
const (
	flagNone          fiberFlags = 0
	flagPlacement     fiberFlags = 1 << 0 // Insert or move host node
	flagUpdate        fiberFlags = 1 << 1 // Mutate host node props/style/text
	flagChildDeletion fiberFlags = 1 << 2 // Unmount deleted child fibers
	flagPassive       fiberFlags = 1 << 3 // Run UseEffect asynchronously after paint
	flagLayout        fiberFlags = 1 << 4 // Run UseLayoutEffect synchronously during commit
	flagDidCapture    fiberFlags = 1 << 5 // ErrorBoundary or Suspense caught a signal
	flagVisibility    fiberFlags = 1 << 6 // Activity/Offscreen transitioned visible <-> hidden
	// Callbacks refreshes a host node's event handlers and layout/canvas callbacks. Closures
	// are replaced on every render, which changes nothing a layout or a cached paint depends on.
	flagCallbacks fiberFlags = 1 << 7
	// Repaint invalidates cached paint surfaces above a host node without touching its layout
	// (a canvas whose draw callback may have captured new state).
	flagRepaint fiberFlags = 1 << 8
	// PortalStatic marks a Portal fiber. It is a static flag: it describes the fiber itself, so
	// it survives bailouts and bubbles through SubtreeFlags from children that were not cloned.
	flagPortalStatic fiberFlags = 1 << 9
	// Insertion marks a fiber with UseInsertionEffect effects, which run before host mutations.
	flagInsertion fiberFlags = 1 << 10
	// Ref marks a host fiber whose ref has to be detached and attached again by this commit.
	flagRef fiberFlags = 1 << 11
	// Profile marks a Profiler fiber that rendered something in this commit; Profile mount
	// says it is the commit that mounted it.
	flagProfile      fiberFlags = 1 << 12
	flagProfileMount fiberFlags = 1 << 13
	// StaticMask is the set of flags that outlive the render pass which set them.
	flagStaticMask fiberFlags = flagPortalStatic
)

var nextFiberID atomic.Uint64

// workTag identifies the kind of work a fiber represents (mirrors ReactWorkTags.js).
type workTag uint8

// workTag constants classify the reconciler node types mirroring ReactWorkTags.
const (
	tagHostRoot workTag = iota
	tagHostComponent
	tagHostText
	tagHostCanvas
	tagFunction
	tagMemo
	tagFragment
	tagContextProvider
	tagPortal
	tagErrorBoundary
	tagSuspense
	tagOffscreen
	tagStrictMode
	tagProfiler
	tagSuspenseList
)

// Mode is a bitmask of behavioral flags inherited down a fiber subtree.
type fiberMode uint8

// Mode flags control subtree execution checks such as StrictMode.
const (
	modeNone    fiberMode = 0
	modeStrict  fiberMode = 1 << 0
	modeProfile fiberMode = 1 << 1
)

// fiber is a single unit of work in the double-buffered Virtual DOM tree (ReactFiber.js).
type fiber struct {
	ID     uint64
	Tag    workTag
	Key    string
	TypeID any
	Name   string

	// Instance / Host Node (*HostNode for Host/Portal, *fiberRoot for HostRoot)
	StateNode any

	// Tree links (parent / first child / next sibling)
	Return  *fiber
	Child   *fiber
	Sibling *fiber
	Index   int

	// Double buffering: current <-> workInProgress
	Alternate *fiber

	// Props & State
	PendingProps       any
	MemoizedProps      any
	memoizedState      *hook
	hookBuf            []hook
	hookCount          int
	ContextDeps        []uint64 // ContextIDs consumed via UseContext (for piercing Memo bailouts)
	contextMask        uint64
	subtreeContextMask uint64
	RenderFn           func(ctx any, props any) Node
	CompareFn          func(prev, next any) bool
	PendingChild       []Node // Element.Children for container elements

	// Effects & Deletions
	effects   []*effect
	Deletions []*fiber

	// ErrorBoundary / Suspense / Activity state
	CapturedError error
	CapturedStack string
	Suspended     bool
	// forceFallback makes a Suspense boundary show its fallback although its content is ready,
	// because a SuspenseList is holding its reveal back.
	forceFallback bool
	Hidden        bool
	Mode          fiberMode

	// Scheduling Lanes
	Lanes               laneMask
	ChildLanes          laneMask
	ClonedWithoutUpdate bool

	// mustRender forces the next render of this fiber to run to completion instead of bailing
	// out on unchanged props and state: a context it reads changed, or it was woken explicitly.
	mustRender bool
	// unmounted is set on both fibers of a pair when a commit deletes them. A deleted fiber is
	// never reused; the mark keeps an effect error from being routed to a boundary that is gone.
	unmounted bool
	// queueMark is the length of the render pass's processed-update-queue list when this
	// boundary began work, so unwinding to it can forget the queues of the abandoned subtree.
	queueMark int
	// hostSyncSeq is the render pass that last queued this host parent for a child-list sync.
	hostSyncSeq uint64
	// deferredLanes (hidden Offscreen boundaries) are the render lanes of the pass that parked
	// the hidden subtree, i.e. the work this pass left inside it for later.
	deferredLanes laneMask

	// Side-Effect Flags
	Flags        fiberFlags
	SubtreeFlags fiberFlags

	// Profiler telemetry
	ActualDuration   time.Duration
	TreeBaseDuration time.Duration
	// passDuration is the time the pass that last completed this fiber spent rendering it and
	// its descendants.
	passDuration  time.Duration
	RenderCount   uint64
	LastCommitSeq uint64
}

// newFiber creates a fresh fiber node.
func newFiber(tag workTag, pendingProps any, key string) *fiber {
	return &fiber{
		ID:           nextFiberID.Add(1),
		Tag:          tag,
		Key:          key,
		PendingProps: pendingProps,
	}
}

// createFiberFromElement allocates a fiber from a Element.
func createFiberFromElement(el *Element, lanes laneMask) *fiber {
	var tag workTag
	switch el.kind {
	case kindHostBox:
		tag = tagHostComponent
	case kindHostText:
		tag = tagHostText
	case kindHostCanvas:
		tag = tagHostCanvas
	case kindFunction:
		tag = tagFunction
	case kindMemo:
		tag = tagMemo
	case kindFragment:
		tag = tagFragment
	case kindContextProvider:
		tag = tagContextProvider
	case kindPortal:
		tag = tagPortal
	case kindErrorBoundary:
		tag = tagErrorBoundary
	case kindSuspense:
		tag = tagSuspense
	case kindOffscreen:
		tag = tagOffscreen
	case kindStrictMode:
		tag = tagStrictMode
	case kindProfiler:
		tag = tagProfiler
	case kindSuspenseList:
		tag = tagSuspenseList
	}
	f := newFiber(tag, el.props, el.key)
	if tag == tagPortal {
		f.Flags |= flagPortalStatic
	}
	f.TypeID = el.typeID
	f.Name = el.name
	f.RenderFn = el.render
	f.CompareFn = el.compare
	f.PendingChild = el.children
	f.Lanes = lanes
	return f
}

// createWorkInProgress implements React's double-buffered fiber reuse:
// it reuses current.Alternate when present so steady-state renders allocate almost zero Fibers!
func createWorkInProgress(current *fiber, pendingProps any) *fiber {
	wip := current.Alternate
	if wip == nil {
		wip = &fiber{
			ID:        current.ID,
			Tag:       current.Tag,
			Key:       current.Key,
			TypeID:    current.TypeID,
			Name:      current.Name,
			StateNode: current.StateNode,
			Alternate: current,
		}
		current.Alternate = wip
	} else {
		clear(wip.Deletions)
		wip.Deletions = wip.Deletions[:0]
		clear(wip.effects)
		wip.effects = wip.effects[:0]
	}

	// Only static flags describe the fiber itself; everything else is recomputed by this pass.
	wip.Flags = current.Flags & flagStaticMask
	wip.SubtreeFlags = flagNone
	wip.ClonedWithoutUpdate = false
	wip.mustRender = current.mustRender
	wip.deferredLanes = current.deferredLanes
	wip.PendingProps = pendingProps
	wip.TypeID = current.TypeID
	wip.Name = current.Name
	wip.RenderFn = current.RenderFn
	wip.CompareFn = current.CompareFn
	wip.PendingChild = current.PendingChild
	wip.Child = current.Child
	wip.MemoizedProps = current.MemoizedProps
	wip.memoizedState = current.memoizedState
	wip.hookCount = current.hookCount
	wip.ContextDeps = current.ContextDeps
	wip.contextMask = current.contextMask
	wip.subtreeContextMask = current.subtreeContextMask
	wip.Lanes = current.Lanes
	wip.ChildLanes = current.ChildLanes
	wip.CapturedError = current.CapturedError
	wip.CapturedStack = current.CapturedStack
	wip.Suspended = current.Suspended
	wip.forceFallback = current.forceFallback
	wip.Hidden = current.Hidden
	wip.Mode = current.Mode
	wip.Index = current.Index
	wip.RenderCount = current.RenderCount
	wip.ActualDuration = current.ActualDuration
	wip.TreeBaseDuration = current.TreeBaseDuration
	wip.LastCommitSeq = current.LastCommitSeq
	return wip
}

// reconcileChildFibers implements React's ReactChildFiber.js two-pass keyed reconciliation algorithm.
// It preserves component instances and Hook state when children are reordered, inserted, or removed.
func reconcileChildFibers(returnFiber, currentFirstChild *fiber, newChildren []Node, lanes laneMask) *fiber {
	if len(newChildren) == 0 {
		deleteRemainingChildren(returnFiber, currentFirstChild)
		return nil
	}

	if len(newChildren) == 1 {
		if el, ok := newChildren[0].(*Element); ok && el != nil {
			child := reconcileSingleElement(returnFiber, currentFirstChild, el, lanes)
			if child != nil {
				child.Return = returnFiber
				child.Index = 0
			}
			return child
		}
		deleteRemainingChildren(returnFiber, currentFirstChild)
		return nil
	}

	return reconcileChildrenArray(returnFiber, currentFirstChild, newChildren, lanes)
}

func reconcileSingleElement(returnFiber, currentFirstChild *fiber, el *Element, lanes laneMask) *fiber {
	key := el.key
	child := currentFirstChild
	for child != nil {
		if child.Key == key {
			if sameElementType(child, el) {
				deleteRemainingChildren(returnFiber, child.Sibling)
				existing := useFiber(child, el)
				existing.Return = returnFiber
				inheritMode(existing, returnFiber)
				return existing
			}
			// Key matched but type changed — delete old and remaining siblings.
			deleteRemainingChildren(returnFiber, child)
			break
		} else {
			deleteChild(returnFiber, child)
		}
		child = child.Sibling
	}

	created := createFiberFromElement(el, lanes)
	created.Return = returnFiber
	inheritMode(created, returnFiber)
	created.Flags |= flagPlacement
	return created
}

func reconcileChildrenArray(returnFiber, currentFirstChild *fiber, newChildren []Node, lanes laneMask) *fiber {
	var resultingFirstChild *fiber
	var previousNewFiber *fiber

	oldFiber := currentFirstChild
	lastPlacedIndex := 0
	newIdx := 0
	var nextOldFiber *fiber

	// Pass 1: Fast linear scan while keys match.
	for ; oldFiber != nil && newIdx < len(newChildren); newIdx++ {
		if oldFiber.Index > newIdx {
			nextOldFiber = oldFiber
			oldFiber = nil
		} else {
			nextOldFiber = oldFiber.Sibling
		}

		el, _ := newChildren[newIdx].(*Element)
		newFiber := updateSlot(returnFiber, oldFiber, el, lanes)
		if newFiber == nil {
			// Key mismatch -> drop out of fast pass into Pass 2 map lookup.
			if oldFiber == nil {
				oldFiber = nextOldFiber
			}
			break
		}
		if oldFiber != nil && newFiber.Alternate == nil {
			// We matched key but replaced type; delete old fiber.
			deleteChild(returnFiber, oldFiber)
		}
		lastPlacedIndex = placeChild(newFiber, lastPlacedIndex, newIdx)
		if previousNewFiber == nil {
			resultingFirstChild = newFiber
		} else {
			previousNewFiber.Sibling = newFiber
		}
		previousNewFiber = newFiber
		oldFiber = nextOldFiber
	}

	// Fast exit 1: New children exhausted -> delete leftover old children.
	if newIdx == len(newChildren) {
		deleteRemainingChildren(returnFiber, oldFiber)
		return resultingFirstChild
	}

	// Fast exit 2: Old children exhausted -> mount remaining new children.
	if oldFiber == nil {
		for ; newIdx < len(newChildren); newIdx++ {
			el, _ := newChildren[newIdx].(*Element)
			if el == nil {
				continue
			}
			newFiber := createFiberFromElement(el, lanes)
			newFiber.Return = returnFiber
			inheritMode(newFiber, returnFiber)
			lastPlacedIndex = placeChild(newFiber, lastPlacedIndex, newIdx)
			if previousNewFiber == nil {
				resultingFirstChild = newFiber
			} else {
				previousNewFiber.Sibling = newFiber
			}
			previousNewFiber = newFiber
		}
		return resultingFirstChild
	}

	// Pass 2: Build O(1) lookup map of remaining old fibers keyed by Key (or Index if unkeyed).
	remainingOld := oldFiber
	existingChildren := mapRemainingChildren(returnFiber, remainingOld)
	for ; newIdx < len(newChildren); newIdx++ {
		el, _ := newChildren[newIdx].(*Element)
		if el == nil {
			continue
		}
		newFiber := updateFromMap(existingChildren, returnFiber, newIdx, el, lanes)
		if newFiber != nil {
			if newFiber.Alternate != nil {
				// Matched an existing fiber; remove from deletion map.
				if el.key != "" {
					delete(existingChildren, el.key)
				} else {
					delete(existingChildren, newIdx)
				}
			}
			lastPlacedIndex = placeChild(newFiber, lastPlacedIndex, newIdx)
			if previousNewFiber == nil {
				resultingFirstChild = newFiber
			} else {
				previousNewFiber.Sibling = newFiber
			}
			previousNewFiber = newFiber
		}
	}

	// Any old fibers still in the map were removed. They are deleted in sibling order, never in
	// map iteration order: the order of Deletions is the order their cleanups run in, and it
	// must be the same on every run.
	if len(existingChildren) > 0 {
		for ch := remainingOld; ch != nil; ch = ch.Sibling {
			if existingChildren[childMapKey(ch)] == ch {
				deleteChild(returnFiber, ch)
			}
		}
	}

	return resultingFirstChild
}

func updateSlot(returnFiber, oldFiber *fiber, el *Element, lanes laneMask) *fiber {
	if el == nil {
		return nil
	}
	var key string
	if oldFiber != nil {
		key = oldFiber.Key
	}
	if el.key != key {
		return nil
	}
	return updateElement(returnFiber, oldFiber, el, lanes)
}

func updateFromMap(existing map[any]*fiber, returnFiber *fiber, newIdx int, el *Element, lanes laneMask) *fiber {
	var matched *fiber
	if el.key != "" {
		matched = existing[el.key]
	} else {
		matched = existing[newIdx]
	}
	return updateElement(returnFiber, matched, el, lanes)
}

func updateElement(returnFiber, current *fiber, el *Element, lanes laneMask) *fiber {
	if current != nil && sameElementType(current, el) {
		existing := useFiber(current, el)
		existing.Return = returnFiber
		inheritMode(existing, returnFiber)
		return existing
	}
	created := createFiberFromElement(el, lanes)
	created.Return = returnFiber
	inheritMode(created, returnFiber)
	return created
}

func useFiber(current *fiber, el *Element) *fiber {
	clone := createWorkInProgress(current, el.props)
	clone.Index = 0
	clone.Sibling = nil
	clone.RenderFn = el.render
	clone.CompareFn = el.compare
	clone.PendingChild = el.children
	clone.Name = el.name
	return clone
}

func placeChild(newFiber *fiber, lastPlacedIndex, newIndex int) int {
	newFiber.Index = newIndex
	current := newFiber.Alternate
	if current != nil {
		oldIndex := current.Index
		if oldIndex < lastPlacedIndex {
			// fiber moved right relative to previous matched sibling.
			newFiber.Flags |= flagPlacement
			return lastPlacedIndex
		}
		return oldIndex
	}
	// Newly mounted fiber.
	newFiber.Flags |= flagPlacement
	return lastPlacedIndex
}

func deleteChild(returnFiber, childToDelete *fiber) {
	returnFiber.Deletions = append(returnFiber.Deletions, childToDelete)
	returnFiber.Flags |= flagChildDeletion
}

func deleteRemainingChildren(returnFiber, currentFirstChild *fiber) {
	for ch := currentFirstChild; ch != nil; ch = ch.Sibling {
		deleteChild(returnFiber, ch)
	}
}

// mapRemainingChildren indexes the old fibers that the linear pass did not consume by key (or
// by index when unkeyed). Of two old siblings sharing a key only the later one can be found
// again; the earlier one is deleted here and now, or it would be neither matched nor deleted
// and its effects and state would leak.
func mapRemainingChildren(returnFiber, currentFirstChild *fiber) map[any]*fiber {
	m := make(map[any]*fiber)
	for ch := currentFirstChild; ch != nil; ch = ch.Sibling {
		k := childMapKey(ch)
		if prev, dup := m[k]; dup {
			deleteChild(returnFiber, prev)
		}
		m[k] = ch
	}
	return m
}

func childMapKey(f *fiber) any {
	if f.Key != "" {
		return f.Key
	}
	return f.Index
}

// inheritMode gives child the mode of the parent it is being rendered under. Every path that
// hands a fiber to the work loop goes through here, so a mode change at the root (StrictMode
// toggled on a mounted tree) reaches whatever renders next.
func inheritMode(child, parent *fiber) {
	child.Mode = parent.Mode
	if child.Tag == tagStrictMode {
		child.Mode |= modeStrict
	}
	if child.Tag == tagProfiler {
		child.Mode |= modeProfile
	}
}

func sameElementType(f *fiber, el *Element) bool {
	if f == nil || el == nil {
		return false
	}
	return f.TypeID == el.typeID && tagMatchesKind(f.Tag, el.kind)
}

func tagMatchesKind(tag workTag, kind elementKind) bool {
	switch kind {
	case kindHostBox:
		return tag == tagHostComponent
	case kindHostText:
		return tag == tagHostText
	case kindHostCanvas:
		return tag == tagHostCanvas
	case kindFunction:
		return tag == tagFunction
	case kindMemo:
		return tag == tagMemo
	case kindFragment:
		return tag == tagFragment
	case kindContextProvider:
		return tag == tagContextProvider
	case kindPortal:
		return tag == tagPortal
	case kindErrorBoundary:
		return tag == tagErrorBoundary
	case kindSuspense:
		return tag == tagSuspense
	case kindOffscreen:
		return tag == tagOffscreen
	case kindStrictMode:
		return tag == tagStrictMode
	case kindProfiler:
		return tag == tagProfiler
	case kindSuspenseList:
		return tag == tagSuspenseList
	default:
		return false
	}
}

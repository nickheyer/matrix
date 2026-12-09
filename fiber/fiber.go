package fiber

import (
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/vdom"
)

var nextFiberID atomic.Uint64

// WorkTag identifies the kind of work a Fiber represents (mirrors ReactWorkTags.js).
type WorkTag uint8

// WorkTag constants classify the reconciler node types mirroring ReactWorkTags.
const (
	HostRoot WorkTag = iota
	HostComponent
	HostText
	HostCanvas
	FunctionComponent
	MemoComponent
	Fragment
	ContextProvider
	Portal
	ErrorBoundary
	Suspense
	OffscreenComponent
	StrictMode
)

// FiberMode is a bitmask of behavioral flags inherited down a Fiber subtree.
type FiberMode uint8

// FiberMode flags control subtree execution checks such as StrictMode.
const (
	ModeNone   FiberMode = 0
	ModeStrict FiberMode = 1 << 0
)

// Fiber is a single unit of work in the double-buffered Virtual DOM tree (ReactFiber.js).
type Fiber struct {
	ID     uint64
	Tag    WorkTag
	Key    string
	TypeID any
	Name   string

	// Instance / Host Node (*layout.Node for Host/Portal, *FiberRoot for HostRoot)
	StateNode any

	// Tree links (parent / first child / next sibling)
	Return  *Fiber
	Child   *Fiber
	Sibling *Fiber
	Index   int

	// Double buffering: current <-> workInProgress
	Alternate *Fiber

	// Props & State
	PendingProps  any
	MemoizedProps any
	MemoizedState *hook
	ContextDeps   []uint64 // ContextIDs consumed via UseContext (for piercing Memo bailouts)
	RenderFn      func(ctx any, props any) vdom.Node
	CompareFn     func(prev, next any) bool
	PendingChild  []vdom.Node // Element.Children for container elements

	// Effects & Deletions
	Effects   []*effect
	Deletions []*Fiber

	// ErrorBoundary / Suspense / Activity state
	CapturedError error
	CapturedStack string
	Suspended     bool
	Hidden        bool
	Mode          FiberMode

	// Scheduling Lanes
	Lanes               Lanes
	ChildLanes          Lanes
	ClonedWithoutUpdate bool

	// mustRender forces the next render of this fiber to run to completion instead of bailing
	// out on unchanged props and state: a context it reads changed, or it was woken explicitly.
	mustRender bool
	// queueMark is the length of the render pass's processed-update-queue list when this
	// boundary began work, so unwinding to it can forget the queues of the abandoned subtree.
	queueMark int
	// hostSyncSeq is the render pass that last queued this host parent for a child-list sync.
	hostSyncSeq uint64
	// deferredLanes (hidden Offscreen boundaries) are the render lanes of the pass that parked
	// the hidden subtree, i.e. the work this pass left inside it for later.
	deferredLanes Lanes

	// Side-Effect Flags
	Flags        Flags
	SubtreeFlags Flags

	// Profiler telemetry (exposed in DevTools)
	ActualDuration   time.Duration
	TreeBaseDuration time.Duration
	RenderCount      uint64
	LastCommitSeq    uint64
}

// newFiber creates a fresh Fiber node.
func newFiber(tag WorkTag, pendingProps any, key string) *Fiber {
	return &Fiber{
		ID:           nextFiberID.Add(1),
		Tag:          tag,
		Key:          key,
		PendingProps: pendingProps,
	}
}

// createFiberFromElement allocates a Fiber from a vdom.Element.
func createFiberFromElement(el *vdom.Element, lanes Lanes) *Fiber {
	var tag WorkTag
	switch el.Kind {
	case vdom.KindHostBox:
		tag = HostComponent
	case vdom.KindHostText:
		tag = HostText
	case vdom.KindHostCanvas:
		tag = HostCanvas
	case vdom.KindFunction:
		tag = FunctionComponent
	case vdom.KindMemo:
		tag = MemoComponent
	case vdom.KindFragment:
		tag = Fragment
	case vdom.KindContextProvider:
		tag = ContextProvider
	case vdom.KindPortal:
		tag = Portal
	case vdom.KindErrorBoundary:
		tag = ErrorBoundary
	case vdom.KindSuspense:
		tag = Suspense
	case vdom.KindOffscreen:
		tag = OffscreenComponent
	case vdom.KindStrictMode:
		tag = StrictMode
	}
	f := newFiber(tag, el.Props, el.Key)
	if tag == Portal {
		f.Flags |= PortalStatic
	}
	f.TypeID = el.TypeID
	f.Name = el.Name
	f.RenderFn = el.Render
	f.CompareFn = el.Compare
	f.PendingChild = el.Children
	f.Lanes = lanes
	return f
}

// createWorkInProgress implements React's double-buffered fiber reuse:
// it reuses current.Alternate when present so steady-state renders allocate almost zero Fibers!
func createWorkInProgress(current *Fiber, pendingProps any) *Fiber {
	wip := current.Alternate
	if wip == nil {
		wip = &Fiber{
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
		clear(wip.Effects)
		wip.Effects = wip.Effects[:0]
	}

	// Only static flags describe the fiber itself; everything else is recomputed by this pass.
	wip.Flags = current.Flags & StaticMask
	wip.SubtreeFlags = NoFlags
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
	wip.MemoizedState = current.MemoizedState
	wip.ContextDeps = current.ContextDeps
	wip.Lanes = current.Lanes
	wip.ChildLanes = current.ChildLanes
	wip.CapturedError = current.CapturedError
	wip.CapturedStack = current.CapturedStack
	wip.Suspended = current.Suspended
	wip.Hidden = current.Hidden
	wip.Mode = current.Mode
	wip.Index = current.Index
	wip.RenderCount = current.RenderCount
	wip.ActualDuration = current.ActualDuration
	wip.TreeBaseDuration = current.TreeBaseDuration
	wip.LastCommitSeq = current.LastCommitSeq
	return wip
}

// HookSnapshot captures a read-only representation of a single Hook slot for DevTools inspection.
type HookSnapshot struct {
	Index int
	Kind  string
	Value string
}

// FiberSnapshot is a lightweight, thread-safe snapshot of a Fiber tree node for DevTools inspection.
type FiberSnapshot struct {
	ID               uint64
	Name             string
	Key              string
	Tag              WorkTag
	Hidden           bool
	Strict           bool
	DidRender        bool
	HookCount        int
	Hooks            []HookSnapshot
	RenderCount      uint64
	ActualDuration   time.Duration
	TreeBaseDuration time.Duration
	Rect             *layout.Node
	Bounds           term.Rect
	HasBounds        bool
	Children         []*FiberSnapshot
}

// SnapshotTree builds a read-only inspection tree from a committed Fiber root.
func SnapshotTree(root *Fiber) *FiberSnapshot {
	return snapshotTreeWithSeq(root, 0)
}

func snapshotTreeWithSeq(root *Fiber, commitSeq uint64) *FiberSnapshot {
	if root == nil {
		return nil
	}
	var hookSnaps []HookSnapshot
	hooks := 0
	for h := root.MemoizedState; h != nil; h = h.next {
		hookSnaps = append(hookSnaps, HookSnapshot{
			Index: hooks,
			Kind:  h.kind.String(),
			Value: formatHookValue(h),
		})
		hooks++
	}
	var hostNode *layout.Node
	var bounds term.Rect
	var hasBounds bool
	if hn, ok := root.StateNode.(*layout.Node); ok && hn != nil {
		hostNode = hn
		bounds = hn.Rect
		hasBounds = true
	}
	didRender := commitSeq > 0 && root.LastCommitSeq == commitSeq
	actualDur := root.ActualDuration
	if commitSeq > 0 && !didRender {
		actualDur = 0
	}
	snap := &FiberSnapshot{
		ID:               root.ID,
		Name:             root.Name,
		Key:              root.Key,
		Tag:              root.Tag,
		Hidden:           root.Hidden,
		Strict:           root.Mode&ModeStrict != 0,
		DidRender:        didRender,
		HookCount:        hooks,
		Hooks:            hookSnaps,
		RenderCount:      root.RenderCount,
		ActualDuration:   actualDur,
		TreeBaseDuration: root.TreeBaseDuration,
		Rect:             hostNode,
		Bounds:           bounds,
		HasBounds:        hasBounds,
	}
	for ch := root.Child; ch != nil; ch = ch.Sibling {
		snap.Children = append(snap.Children, snapshotTreeWithSeq(ch, commitSeq))
	}
	return snap
}

package fiber

import (
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/vdom"
)

var nextFiberID atomic.Uint64

// WorkTag identifies the kind of work a Fiber represents (mirrors ReactWorkTags.js).
type WorkTag uint8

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
	MemoizedState *Hook
	ContextDeps   []uint64 // ContextIDs consumed via UseContext (for piercing Memo bailouts)
	RenderFn      func(ctx any, props any) vdom.Node
	CompareFn     func(prev, next any) bool
	PendingChild  []vdom.Node // Element.Children for container elements

	// Effects & Deletions
	Effects   []*Effect
	Deletions []*Fiber

	// ErrorBoundary / Suspense state
	CapturedError error
	CapturedStack string
	Suspended     bool

	// Scheduling Lanes
	Lanes               Lanes
	ChildLanes          Lanes
	ClonedWithoutUpdate bool

	// Side-Effect Flags
	Flags        Flags
	SubtreeFlags Flags

	// Profiler telemetry (exposed in DevTools)
	ActualDuration   time.Duration
	TreeBaseDuration time.Duration
	RenderCount      uint64
}

// NewFiber creates a fresh Fiber node.
func NewFiber(tag WorkTag, pendingProps any, key string) *Fiber {
	return &Fiber{
		ID:           nextFiberID.Add(1),
		Tag:          tag,
		Key:          key,
		PendingProps: pendingProps,
	}
}

// CreateFiberFromElement allocates a Fiber from a vdom.Element.
func CreateFiberFromElement(el *vdom.Element, lanes Lanes) *Fiber {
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
	}
	f := NewFiber(tag, el.Props, el.Key)
	f.TypeID = el.TypeID
	f.Name = el.Name
	f.RenderFn = el.Render
	f.CompareFn = el.Compare
	f.PendingChild = el.Children
	f.Lanes = lanes
	return f
}

// CreateWorkInProgress implements React's double-buffered fiber reuse:
// it reuses current.Alternate when present so steady-state renders allocate almost zero Fibers!
func CreateWorkInProgress(current *Fiber, pendingProps any) *Fiber {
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
		wip.Flags = NoFlags
		wip.SubtreeFlags = NoFlags
		wip.Deletions = wip.Deletions[:0]
		wip.Effects = wip.Effects[:0]
	}

	wip.Flags = NoFlags
	wip.SubtreeFlags = NoFlags
	wip.ClonedWithoutUpdate = false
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
	wip.Index = current.Index
	wip.RenderCount = current.RenderCount
	wip.ActualDuration = current.ActualDuration
	wip.TreeBaseDuration = current.TreeBaseDuration
	return wip
}

// FiberSnapshot is a lightweight, thread-safe snapshot of a Fiber tree node for DevTools inspection.
type FiberSnapshot struct {
	ID               uint64
	Name             string
	Key              string
	Tag              WorkTag
	HookCount        int
	RenderCount      uint64
	ActualDuration   time.Duration
	TreeBaseDuration time.Duration
	Rect             *layout.Node
	Children         []*FiberSnapshot
}

// SnapshotTree builds a read-only inspection tree from a committed Fiber root.
func SnapshotTree(root *Fiber) *FiberSnapshot {
	if root == nil {
		return nil
	}
	hooks := 0
	for h := root.MemoizedState; h != nil; h = h.Next {
		hooks++
	}
	var hostNode *layout.Node
	if hn, ok := root.StateNode.(*layout.Node); ok {
		hostNode = hn
	}
	snap := &FiberSnapshot{
		ID:               root.ID,
		Name:             root.Name,
		Key:              root.Key,
		Tag:              root.Tag,
		HookCount:        hooks,
		RenderCount:      root.RenderCount,
		ActualDuration:   root.ActualDuration,
		TreeBaseDuration: root.TreeBaseDuration,
		Rect:             hostNode,
	}
	for ch := root.Child; ch != nil; ch = ch.Sibling {
		snap.Children = append(snap.Children, SnapshotTree(ch))
	}
	return snap
}

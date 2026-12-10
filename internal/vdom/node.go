package vdom

import (
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Node is the interface implemented by all Virtual DOM elements (nil is allowed and ignored).
type Node interface {
	isVNode()
}

// ElementKind classifies each VDOM Element.
type ElementKind uint8

// ElementKind constants identify each VDOM [Element] variant.
const (
	KindHostBox ElementKind = iota + 1
	KindHostText
	KindHostCanvas
	KindFunction
	KindMemo
	KindFragment
	KindContextProvider
	KindPortal
	KindErrorBoundary
	KindSuspense
	KindOffscreen
	KindStrictMode
)

// HostProps carries all properties for intrinsic host elements (box, text, canvas).
type HostProps struct {
	Style         style.Style
	Text          string
	CanvasDraw    func(buf *term.Buffer, rect term.Rect)
	CanvasOcclude func(buf *term.Buffer, rect term.Rect) term.Rect // See layout.Node.CanvasOcclude
	ScrollX       int
	ScrollY       int
	Handlers      layout.EventHandlers
	Cursor        layout.CursorRequest
	FocusID       string
	Focusable     bool
	// FocusTabIndex places a focusable element in the Tab order: elements with a positive
	// index come first, in ascending order, then those with 0 (the default) in tree order.
	// A negative index takes the element out of the Tab order; it can still be focused by a
	// click, programmatically, or by spatial navigation.
	FocusTabIndex int
	// FocusTrap confines keyboard focus movement (Tab, Shift+Tab, spatial navigation) to this
	// element's subtree while it is mounted, the way PortalProps.FocusTrap does for a Portal.
	// The topmost trap wins: Portals from the highest ZIndex down, then the main tree; within
	// a tree the last trap in tree order, a nested one before the one around it.
	FocusTrap bool
	TestID    string
	OnLayout  func(term.Rect)
}

// Element is a lightweight, immutable Virtual DOM descriptor (analogous to ReactElement).
type Element struct {
	Kind     ElementKind
	Key      string
	TypeID   any
	Name     string
	Props    any
	Render   func(ctx any, props any) Node
	Compare  func(prev, next any) bool
	Children []Node
}

func (*Element) isVNode() {}

// WithKey attaches a reconciliation key to the freshly created Element in place.
func (e *Element) WithKey(key string) *Element {
	if e == nil {
		return nil
	}
	e.Key = key
	return e
}

// ContextKey is a strongly-typed key for React-style Context propagation.
type ContextKey[T any] struct {
	id           uint64
	name         string
	defaultValue T
}

var nextContextID atomic.Uint64

// NewContext creates a new typed ContextKey with a default fallback value.
func NewContext[T any](name string, defaultValue T) ContextKey[T] {
	return ContextKey[T]{
		id:           nextContextID.Add(1),
		name:         name,
		defaultValue: defaultValue,
	}
}

// ID returns the unique numeric identifier for this ContextKey.
func (k ContextKey[T]) ID() uint64 { return k.id }

// Name returns the debug display name of this ContextKey.
func (k ContextKey[T]) Name() string { return k.name }

// DefaultValue returns the fallback value used when no matching Provider is mounted.
func (k ContextKey[T]) DefaultValue() T { return k.defaultValue }

// ContextProviderProps holds the erased context identity and provided value.
type ContextProviderProps struct {
	ContextID uint64
	Name      string
	Value     any
}

// PortalProps configures a Portal overlay container.
type PortalProps struct {
	ZIndex int
	// FocusTrap confines keyboard focus movement to the Portal while it is mounted (see
	// HostProps.FocusTrap). A trap with nothing focusable inside still holds: Tab does not
	// reach what is behind it.
	FocusTrap bool
	// DevTools marks the Portal as developer tooling drawn over the application (the runtime
	// sets it on the DevTools overlay). Profilers and tree inspectors leave such a subtree out,
	// so the tooling never measures or lists itself.
	DevTools bool
}

// ErrorBoundaryProps configures panic recovery for a component subtree.
type ErrorBoundaryProps struct {
	Fallback func(err error, stack string, reset func()) Node
	OnError  func(err error, stack string)
}

// SuspenseProps configures an async loading fallback boundary.
type SuspenseProps struct {
	Fallback Node
}

// ActivityMode controls whether an Activity / Offscreen boundary is visible or hidden.
type ActivityMode uint8

// ActivityMode constants configure visibility for an [Activity] / [Offscreen] boundary.
const (
	ActivityVisible ActivityMode = iota
	ActivityHidden
)

// ActivityProps configures an Activity / Offscreen Fiber boundary.
type ActivityProps struct {
	Mode ActivityMode
}

// Box constructs a container host element with the given HostProps and children.
//
// Like every element constructor taking children, it keeps the slice it is given instead of
// copying it: when spreading a slice of your own (Box(props, kids...)), do not modify its
// elements afterwards - build a new slice for the next element or the next render.
func Box(props HostProps, children ...Node) *Element {
	return &Element{
		Kind:     KindHostBox,
		TypeID:   "box",
		Name:     "Box",
		Props:    props,
		Children: flattenChildren(children),
	}
}

// Text constructs a host text element displaying content with the given HostProps.
func Text(content string, props HostProps) *Element {
	props.Text = content
	return &Element{
		Kind:   KindHostText,
		TypeID: "text",
		Name:   "Text",
		Props:  props,
	}
}

// Canvas constructs a host canvas element rendered via draw inside its laid-out Rect.
func Canvas(draw func(buf *term.Buffer, rect term.Rect), props HostProps) *Element {
	props.CanvasDraw = draw
	return &Element{
		Kind:   KindHostCanvas,
		TypeID: "canvas",
		Name:   "Canvas",
		Props:  props,
	}
}

// Fragment groups children without introducing an extra host layout node.
func Fragment(children ...Node) *Element {
	return &Element{
		Kind:     KindFragment,
		TypeID:   "fragment",
		Name:     "Fragment",
		Children: flattenChildren(children),
	}
}

// Provider supplies value for key to all descendants in its subtree, including through Portals.
func Provider[T any](key ContextKey[T], value T, children ...Node) *Element {
	return &Element{
		Kind:   KindContextProvider,
		TypeID: key.ID(),
		Name:   "Provider(" + key.Name() + ")",
		Props: ContextProviderProps{
			ContextID: key.ID(),
			Name:      key.Name(),
			Value:     value,
		},
		Children: flattenChildren(children),
	}
}

// Portal renders children into a top-level z-ordered overlay layer.
func Portal(props PortalProps, children ...Node) *Element {
	if props.ZIndex == 0 {
		props.ZIndex = 100
	}
	return &Element{
		Kind:     KindPortal,
		TypeID:   "portal",
		Name:     "Portal",
		Props:    props,
		Children: flattenChildren(children),
	}
}

// ErrorBoundary catches panics from descendant components and renders props.Fallback.
func ErrorBoundary(props ErrorBoundaryProps, children ...Node) *Element {
	return &Element{
		Kind:     KindErrorBoundary,
		TypeID:   "error-boundary",
		Name:     "ErrorBoundary",
		Props:    props,
		Children: flattenChildren(children),
	}
}

// Suspense renders fallback while any descendant Resource is pending.
func Suspense(fallback Node, children ...Node) *Element {
	return &Element{
		Kind:     KindSuspense,
		TypeID:   "suspense",
		Name:     "Suspense",
		Props:    SuspenseProps{Fallback: fallback},
		Children: flattenChildren(children),
	}
}

// Activity renders children visibly or hides them offscreen while preserving
// component Fiber instances, Hook state, and scroll offsets, suspending effects while hidden.
func Activity(mode ActivityMode, children ...Node) *Element {
	return &Element{
		Kind:     KindOffscreen,
		TypeID:   "activity",
		Name:     "Activity",
		Props:    ActivityProps{Mode: mode},
		Children: flattenChildren(children),
	}
}

// Offscreen is an alias for Activity.
func Offscreen(mode ActivityMode, children ...Node) *Element {
	return Activity(mode, children...)
}

// StrictMode enables development correctness checks (double-invoking pure render functions
// and running mount -> cleanup -> remount effect verification) for its subtree.
func StrictMode(children ...Node) *Element {
	return &Element{
		Kind:     KindStrictMode,
		TypeID:   "strict-mode",
		Name:     "StrictMode",
		Children: flattenChildren(children),
	}
}

var (
	funcNameCache     sync.Map // uintptr -> string
	memoFuncNameCache sync.Map // uintptr -> string
)

// FuncNameFromPC returns the cached short display name for a Go function PC.
func FuncNameFromPC(pc uintptr) string {
	if pc == 0 {
		return "Component"
	}
	if cached, ok := funcNameCache.Load(pc); ok {
		return cached.(string)
	}
	name := "Component"
	if f := runtime.FuncForPC(pc); f != nil {
		full := f.Name()
		if idx := strings.LastIndex(full, "/"); idx >= 0 {
			full = full[idx+1:]
		}
		name = full
	}
	funcNameCache.Store(pc, name)
	return name
}

// MemoFuncNameFromPC returns the cached "Memo(<name>)" display name for a Go function PC.
func MemoFuncNameFromPC(pc uintptr) string {
	if cached, ok := memoFuncNameCache.Load(pc); ok {
		return cached.(string)
	}
	name := "Memo(" + FuncNameFromPC(pc) + ")"
	memoFuncNameCache.Store(pc, name)
	return name
}

// FuncName extracts a clean short function name for DevTools inspection.
func FuncName(fn any) string {
	return FuncNameFromPC(FuncPointer(fn))
}

// FuncPointer returns the unique code pointer for a Go function, used as its Fiber TypeID.
func FuncPointer(fn any) uintptr {
	v := reflect.ValueOf(fn)
	if !v.IsValid() || v.Kind() != reflect.Func {
		return 0
	}
	return v.Pointer()
}

// flattenChildren normalizes a child list for reconciliation. A nil child renders nothing but
// still occupies its position (exactly like `cond && <A/>` in React), so the unkeyed siblings
// after a conditional child keep their identity - and with it their Hook state - when that
// child appears or disappears. Typed nil *Element values are normalized to plain nil holes, and
// trailing holes are dropped since nothing follows them.
//
// The list is only copied when it has to be changed (it holds a typed nil): otherwise the
// element keeps the slice it was given - for the usual call with the children spelled out,
// the argument slice the compiler built for that call. An element therefore owns the children
// slice passed to its constructor; a caller that spreads a slice of its own (kids...) must not
// modify that slice's elements afterwards. The slice kept is capped at its length, so appending
// to either side never writes into the other.
func flattenChildren(children []Node) []Node {
	n := len(children)
	for n > 0 && isNilNode(children[n-1]) {
		n--
	}
	if n == 0 {
		return nil
	}
	for i, ch := range children[:n] {
		if el, ok := ch.(*Element); ok && el == nil {
			out := make([]Node, n)
			copy(out, children[:i])
			for j := i + 1; j < n; j++ {
				if !isNilNode(children[j]) {
					out[j] = children[j]
				}
			}
			return out
		}
	}
	return children[:n:n]
}

func isNilNode(n Node) bool {
	if n == nil {
		return true
	}
	el, ok := n.(*Element)
	return ok && el == nil
}

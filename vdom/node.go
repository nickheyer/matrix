package vdom

import (
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Node is the interface implemented by all Virtual DOM elements (nil is allowed and ignored).
type Node interface {
	isVNode()
}

// ElementKind classifies each VDOM Element.
type ElementKind uint8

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
	ScrollX       int
	ScrollY       int
	Handlers      layout.EventHandlers
	Cursor        layout.CursorRequest
	FocusID       string
	Focusable     bool
	FocusTabIndex int
	FocusTrap     bool
	TestID        string
	OnLayout      func(term.Rect)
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
	ZIndex    int
	FocusTrap bool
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

const (
	ActivityVisible ActivityMode = iota
	ActivityHidden
)

// ActivityProps configures an Activity / Offscreen Fiber boundary.
type ActivityProps struct {
	Mode ActivityMode
}

// Host element constructors.

func Box(props HostProps, children ...Node) *Element {
	return &Element{
		Kind:     KindHostBox,
		TypeID:   "box",
		Name:     "Box",
		Props:    props,
		Children: flattenChildren(children),
	}
}

func Text(content string, props HostProps) *Element {
	props.Text = content
	return &Element{
		Kind:   KindHostText,
		TypeID: "text",
		Name:   "Text",
		Props:  props,
	}
}

func Canvas(draw func(buf *term.Buffer, rect term.Rect), props HostProps) *Element {
	props.CanvasDraw = draw
	return &Element{
		Kind:   KindHostCanvas,
		TypeID: "canvas",
		Name:   "Canvas",
		Props:  props,
	}
}

func Fragment(children ...Node) *Element {
	return &Element{
		Kind:     KindFragment,
		TypeID:   "fragment",
		Name:     "Fragment",
		Children: flattenChildren(children),
	}
}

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

func ErrorBoundary(props ErrorBoundaryProps, children ...Node) *Element {
	return &Element{
		Kind:     KindErrorBoundary,
		TypeID:   "error-boundary",
		Name:     "ErrorBoundary",
		Props:    props,
		Children: flattenChildren(children),
	}
}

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

// flattenChildren strips nil nodes cleanly so conditional rendering works idiomatically.
func flattenChildren(children []Node) []Node {
	if len(children) == 0 {
		return nil
	}
	out := make([]Node, 0, len(children))
	for _, ch := range children {
		if ch == nil {
			continue
		}
		// Guard against typed nil *Element stored in Node interface.
		if el, ok := ch.(*Element); ok && el == nil {
			continue
		}
		out = append(out, ch)
	}
	return out
}

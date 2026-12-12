package matrix

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Node is anything a component can return: an [*Element], or nil to render nothing.
type Node interface {
	isVNode()
}

type elementKind uint8

const (
	kindHostBox elementKind = iota + 1
	kindHostText
	kindHostCanvas
	kindFunction
	kindMemo
	kindFragment
	kindContextProvider
	kindPortal
	kindErrorBoundary
	kindSuspense
	kindSuspenseList
	kindOffscreen
	kindStrictMode
	kindProfiler
)

// Props are the properties of a host element ([Box], [Row], [Col], [Grid], [TextProps], [Canvas], [PixelCanvas]).
type Props struct {
	// Key identifies the element among its siblings across renders.
	Key   string
	Style Style
	// Text is the content of a text element; Text, Textf, and TextProps set it.
	Text string
	// Ref receives the retained host node once it is mounted: a *Ref[*HostNode] (Current is set,
	// and cleared on unmount), a func(*HostNode) (called with the node, then with nil), or a
	// func(*HostNode) Cleanup whose Cleanup runs instead of the nil call.
	Ref any

	// ID names the element for [Root.SetFocus] and [UseFocus].
	ID        string
	Focusable bool
	// TabIndex places a focusable element in the Tab order: positive indexes come first in
	// ascending order, then 0 (the default) in tree order. A negative index omits the element
	// from Tab cycling while still allowing focus via click, SetFocus, or spatial navigation.
	TabIndex int
	// FocusTrap confines focus movement to this element's subtree while it is mounted.
	FocusTrap bool

	ScrollX int
	ScrollY int
	Cursor  CursorRequest

	CanvasDraw    func(buf *Buffer, rect Rect)
	CanvasOcclude func(buf *Buffer, rect Rect) Rect
	// CanvasVersion controls canvas repaint invalidation across parent re-renders. When zero
	// (the default), the canvas repaints on every parent re-render because CanvasDraw may
	// capture updated state. When non-zero, the canvas only repaints when CanvasVersion
	// changes (or via imperative invalidation), avoiding redundant repaints on unrelated
	// parent updates.
	CanvasVersion uint64
	// BlitQuality overrides the root's [BlitQuality] for a [PixelCanvas] when non-zero.
	BlitQuality BlitQuality

	// OnLayout is called with the element's final border-box geometry after each layout pass.
	OnLayout func(Rect)

	// Handlers named "...Capture" run on the capture pass down from the root; the others run
	// on the bubble pass back up. OnMouseEnter and OnMouseLeave do not bubble.
	OnClick            func(*MouseEvent)
	OnClickCapture     func(*MouseEvent)
	OnMouseDown        func(*MouseEvent)
	OnMouseDownCapture func(*MouseEvent)
	OnMouseUp          func(*MouseEvent)
	OnMouseUpCapture   func(*MouseEvent)
	OnMouseMove        func(*MouseEvent)
	OnMouseMoveCapture func(*MouseEvent)
	OnMouseEnter       func(*MouseEvent)
	OnMouseLeave       func(*MouseEvent)
	OnWheel            func(*MouseEvent)
	OnWheelCapture     func(*MouseEvent)
	OnKeyDown          func(*KeyEvent)
	OnKeyDownCapture   func(*KeyEvent)
	OnKeyUp            func(*KeyEvent)
	OnKeyUpCapture     func(*KeyEvent)
	OnFocus            func(*FocusEvent)
	OnFocusCapture     func(*FocusEvent)
	OnBlur             func(*FocusEvent)
	OnBlurCapture      func(*FocusEvent)
	// OnPaste receives pasted text on the focused element (or its nearest ancestor, or the first
	// top-level handler inside the active focus scope when nothing is focused).
	OnPaste        func(*PasteEvent)
	OnPasteCapture func(*PasteEvent)
}

func (p *Props) eventHandlers() eventHandlers {
	return eventHandlers{
		OnClick:            p.OnClick,
		OnClickCapture:     p.OnClickCapture,
		OnMouseDown:        p.OnMouseDown,
		OnMouseDownCapture: p.OnMouseDownCapture,
		OnMouseUp:          p.OnMouseUp,
		OnMouseUpCapture:   p.OnMouseUpCapture,
		OnMouseMove:        p.OnMouseMove,
		OnMouseMoveCapture: p.OnMouseMoveCapture,
		OnMouseEnter:       p.OnMouseEnter,
		OnMouseLeave:       p.OnMouseLeave,
		OnWheel:            p.OnWheel,
		OnWheelCapture:     p.OnWheelCapture,
		OnKeyDown:          p.OnKeyDown,
		OnKeyDownCapture:   p.OnKeyDownCapture,
		OnKeyUp:            p.OnKeyUp,
		OnKeyUpCapture:     p.OnKeyUpCapture,
		OnFocus:            p.OnFocus,
		OnFocusCapture:     p.OnFocusCapture,
		OnBlur:             p.OnBlur,
		OnBlurCapture:      p.OnBlurCapture,
		OnPaste:            p.OnPaste,
		OnPasteCapture:     p.OnPasteCapture,
	}
}

func (p *Props) hasHandlers() bool {
	return p.OnClick != nil || p.OnClickCapture != nil ||
		p.OnMouseDown != nil || p.OnMouseDownCapture != nil ||
		p.OnMouseUp != nil || p.OnMouseUpCapture != nil ||
		p.OnMouseMove != nil || p.OnMouseMoveCapture != nil ||
		p.OnMouseEnter != nil || p.OnMouseLeave != nil ||
		p.OnWheel != nil || p.OnWheelCapture != nil ||
		p.OnKeyDown != nil || p.OnKeyDownCapture != nil ||
		p.OnKeyUp != nil || p.OnKeyUpCapture != nil ||
		p.OnFocus != nil || p.OnFocusCapture != nil ||
		p.OnBlur != nil || p.OnBlurCapture != nil ||
		p.OnPaste != nil || p.OnPasteCapture != nil
}

// Element is an immutable virtual DOM description of a component or host node.
type Element struct {
	kind     elementKind
	key      string
	typeID   any
	name     string
	props    any
	render   func(ctx any, props any) Node
	compare  func(prev, next any) bool
	children []Node
}

func (*Element) isVNode() {}

// Key sets the reconciliation key of the element and returns it.
func (e *Element) Key(key string) *Element {
	if e == nil {
		return nil
	}
	e.key = key
	return e
}

// Keyed sets the reconciliation key on n when n is a non-nil [*Element] and returns n.
func Keyed(key string, n Node) Node {
	if el, ok := n.(*Element); ok && el != nil {
		return el.Key(key)
	}
	return n
}

var nextID atomic.Uint64

// Context carries a typed value down the component tree without threading props through every level.
type Context[T any] struct {
	id           uint64
	defaultValue T
}

// CreateContext returns a [Context] whose consumers see defaultValue when no Provider is above them.
func CreateContext[T any](defaultValue T) Context[T] {
	return Context[T]{id: nextID.Add(1), defaultValue: defaultValue}
}

// DefaultValue returns the fallback value consumers read when no Provider is mounted above them.
func (k Context[T]) DefaultValue() T { return k.defaultValue }

// Provider supplies value to every descendant consumer, including across [Portal] boundaries.
func (k Context[T]) Provider(value T, children ...Node) *Element {
	return &Element{
		kind:     kindContextProvider,
		typeID:   k.id,
		name:     "Context.Provider",
		props:    contextProviderProps{ContextID: k.id, Value: value},
		children: flattenChildren(children),
	}
}

type contextProviderProps struct {
	ContextID uint64
	Value     any
}

// PortalProps configures a [Portal] overlay layer.
type PortalProps struct {
	ZIndex int
	// FocusTrap confines focus movement to the Portal while it is mounted.
	FocusTrap bool
}

// ErrorBoundaryProps configures panic recovery for an [ErrorBoundary] subtree.
type ErrorBoundaryProps struct {
	Fallback func(err error, stack string, reset func()) Node
	OnError  func(err error, stack string)
}

type suspenseProps struct {
	Fallback Node
}

// RevealOrder specifies how a [SuspenseList] reveals the [Suspense] boundaries it coordinates.
type RevealOrder uint8

// RevealOrder constants configure [SuspenseListProps.RevealOrder].
const (
	// RevealTogether shows every fallback until every coordinated boundary has resolved.
	RevealTogether RevealOrder = iota
	// RevealForwards reveals boundaries in tree order from first to last.
	RevealForwards
	// RevealBackwards reveals boundaries in reverse tree order from last to first.
	RevealBackwards
)

// SuspenseListProps configures a [SuspenseList].
type SuspenseListProps struct {
	RevealOrder RevealOrder
}

// ActivityMode controls whether an [Activity] boundary displays or parks its subtree.
type ActivityMode uint8

// ActivityMode constants configure [Activity].
const (
	ActivityVisible ActivityMode = iota
	ActivityHidden
)

type activityProps struct {
	Mode ActivityMode
}

// ProfilerProps configures a [Profiler] subtree telemetry boundary.
type ProfilerProps struct {
	ID string
	// OnRender is called after every commit that rendered inside the Profiler ("mount" or
	// "update"). actualDuration is the time the commit spent rendering components inside it;
	// baseDuration is what rendering every component inside it took the last time each rendered.
	OnRender func(id, phase string, actualDuration, baseDuration time.Duration)
}

var nextComponentID atomic.Uint64

func newComponent[P any](kind elementKind, name string, fn func(c *Ctx, props P) Node, compare func(prev, next any) bool) func(P, []Node) *Element {
	id := nextComponentID.Add(1)
	render := func(ctx any, p any) Node {
		pp, _ := p.(P)
		return fn(ctx.(*Ctx), pp)
	}
	return func(props P, children []Node) *Element {
		return &Element{kind: kind, typeID: id, name: name, props: props, render: render, compare: compare, children: flattenChildren(children)}
	}
}

// Component defines a typed functional component taking props of type P and optional children:
//
//	var Card = matrix.Component(func(c *matrix.Ctx, p CardProps) matrix.Node {
//		return matrix.Box(matrix.Props{}, c.Children()...)
//	})
func Component[P any](fn func(c *Ctx, props P) Node) func(props P, children ...Node) *Element {
	mk := newComponent(kindFunction, funcNameFromPC(funcPointer(fn)), fn, nil)
	return func(props P, children ...Node) *Element { return mk(props, children) }
}

// Component0 defines a functional component that takes no props (only optional children).
func Component0(fn func(c *Ctx) Node) func(children ...Node) *Element {
	mk := newComponent(kindFunction, funcNameFromPC(funcPointer(fn)), func(c *Ctx, _ struct{}) Node { return fn(c) }, nil)
	return func(children ...Node) *Element { return mk(struct{}{}, children) }
}

func alwaysEqualProps(_, _ any) bool { return true }

func exactEqualProps(prev, next any) bool { return prev == next }

// Memo wraps a functional component in React.memo, skipping re-renders while its props (compared
// with compare, or structurally when omitted) and children remain equal.
func Memo[P any](fn func(c *Ctx, props P) Node, compare ...func(prev, next P) bool) func(props P, children ...Node) *Element {
	var cmp func(prev, next any) bool
	if len(compare) > 0 && compare[0] != nil {
		eq := compare[0]
		cmp = func(prev, next any) bool {
			p1, ok1 := prev.(P)
			p2, ok2 := next.(P)
			return ok1 && ok2 && eq(p1, p2)
		}
	} else if plainKindOf(reflect.TypeFor[P]()) == plainExact {
		cmp = exactEqualProps
	}
	mk := newComponent(kindMemo, "Memo("+funcNameFromPC(funcPointer(fn))+")", fn, cmp)
	return func(props P, children ...Node) *Element { return mk(props, children) }
}

// Memo0 is [Memo] for a component without props.
func Memo0(fn func(c *Ctx) Node) func(children ...Node) *Element {
	mk := newComponent(kindMemo, "Memo("+funcNameFromPC(funcPointer(fn))+")", func(c *Ctx, _ struct{}) Node { return fn(c) }, alwaysEqualProps)
	return func(children ...Node) *Element { return mk(struct{}{}, children) }
}

func hostElement(kind elementKind, typeID, name string, props Props, children []Node) *Element {
	return &Element{kind: kind, key: props.Key, typeID: typeID, name: name, props: props, children: flattenChildren(children)}
}

// Box lays out its children with CSS Flexbox (a vertical column by default).
//
// Element constructors keep the children slice they are given instead of copying it: when
// spreading a slice of your own (Box(props, kids...)), do not mutate its elements afterwards.
func Box(props Props, children ...Node) *Element {
	return hostElement(kindHostBox, "box", "Box", props, children)
}

// Row is a [Box] with [Style.FlexDirection] set to [FlexRow].
func Row(props Props, children ...Node) *Element {
	props.Style.FlexDirection = FlexRow
	return Box(props, children...)
}

// Col is a [Box] with [Style.FlexDirection] set to [FlexColumn].
func Col(props Props, children ...Node) *Element {
	props.Style.FlexDirection = FlexColumn
	return Box(props, children...)
}

// Grid is a [Box] with [Style.Display] set to [DisplayGrid].
func Grid(props Props, children ...Node) *Element {
	props.Style.Display = DisplayGrid
	return Box(props, children...)
}

// Text renders styled text content.
func Text(content string, st ...Style) *Element {
	var props Props
	if len(st) > 0 {
		props.Style = st[0]
	}
	return TextProps(content, props)
}

// Textf renders `fmt.Sprintf`-formatted text with style st.
func Textf(st Style, format string, args ...any) *Element {
	return Text(fmt.Sprintf(format, args...), st)
}

// TextProps renders text with full host [Props] (event handlers, refs, IDs, and layout callbacks).
func TextProps(content string, props Props) *Element {
	props.Text = content
	return hostElement(kindHostText, "text", "Text", props, nil)
}

// Canvas renders custom terminal cells directly into buf within its laid-out rectangle.
func Canvas(draw func(buf *Buffer, rect Rect), props Props) *Element {
	props.CanvasDraw = draw
	return hostElement(kindHostCanvas, "canvas", "Canvas", props, nil)
}

// PixelCanvas draws an RGBA [PixelBuffer] sized to the canvas's rectangle, negotiating Kitty
// graphics, DEC Sixel, or Unicode half-blocks automatically under [GraphicsAuto].
//
// The PixelBuffer passed to draw is pooled and valid only during the callback.
func PixelCanvas(mode GraphicsMode, draw func(pb *PixelBuffer), props Props) *Element {
	quality := props.BlitQuality
	return Canvas(func(buf *Buffer, rect Rect) {
		if draw == nil || rect.Empty() {
			return
		}
		resolved := resolveGraphicsMode(mode, buf.Caps)
		sx, sy := subcellDimensions(resolved, buf.Caps)
		pb := buf.acquirePixels(rect.W*sx, rect.H*sy)
		defer buf.releasePixels(pb)
		draw(pb)
		if quality != BlitDefault {
			prev := buf.BlitQuality
			buf.BlitQuality = quality
			buf.DrawImage(rect, pb, resolved)
			buf.BlitQuality = prev
			return
		}
		buf.DrawImage(rect, pb, resolved)
	}, props)
}

// Spacer returns a flexible [Box] (`FlexGrow: 1`) that expands to fill free main-axis space.
func Spacer() *Element {
	return Box(Props{Style: Style{FlexGrow: 1}})
}

// Fragment groups children without introducing an intermediate host layout node.
func Fragment(children ...Node) *Element {
	return &Element{kind: kindFragment, typeID: "fragment", name: "Fragment", children: flattenChildren(children)}
}

// Portal renders children into a top-level viewport overlay layer ordered by [PortalProps.ZIndex].
func Portal(props PortalProps, children ...Node) *Element {
	if props.ZIndex == 0 {
		props.ZIndex = 100
	}
	return &Element{kind: kindPortal, typeID: "portal", name: "Portal", props: props, children: flattenChildren(children)}
}

// ErrorBoundary catches panics raised during render or effects in its subtree and renders Fallback.
func ErrorBoundary(props ErrorBoundaryProps, children ...Node) *Element {
	return &Element{kind: kindErrorBoundary, typeID: "error-boundary", name: "ErrorBoundary", props: props, children: flattenChildren(children)}
}

// Suspense renders fallback while any descendant suspends on a pending [Resource].
func Suspense(fallback Node, children ...Node) *Element {
	return &Element{kind: kindSuspense, typeID: "suspense", name: "Suspense", props: suspenseProps{Fallback: fallback}, children: flattenChildren(children)}
}

// SuspenseList coordinates the reveal order of direct [Suspense] boundaries below it.
func SuspenseList(props SuspenseListProps, children ...Node) *Element {
	return &Element{kind: kindSuspenseList, typeID: "suspense-list", name: "SuspenseList", props: props, children: flattenChildren(children)}
}

// Activity displays its children ([ActivityVisible]) or parks them off-screen ([ActivityHidden])
// while preserving component state, hook values, and scroll offsets. Layout and passive effects
// suspend while hidden; insertion effects keep running.
func Activity(mode ActivityMode, children ...Node) *Element {
	return &Element{kind: kindOffscreen, typeID: "activity", name: "Activity", props: activityProps{Mode: mode}, children: flattenChildren(children)}
}

// StrictMode double-invokes pure render functions and double-mounts effects in its subtree to
// surface impure side effects during development.
func StrictMode(children ...Node) *Element {
	return &Element{kind: kindStrictMode, typeID: "strict-mode", name: "StrictMode", children: flattenChildren(children)}
}

// Profiler measures render timing for its subtree and reports commits via [ProfilerProps.OnRender].
func Profiler(props ProfilerProps, children ...Node) *Element {
	return &Element{kind: kindProfiler, typeID: "profiler", name: "Profiler(" + props.ID + ")", props: props, children: flattenChildren(children)}
}

// CreateElement dynamically constructs an [*Element] like React.createElement from a host tag
// string ("box", "div", "col", "row", "grid", "text", "span", "canvas", "fragment"), a component
// function (`func(*Ctx) Node` or `func(*Ctx, P) Node`), or an existing [*Element].
func CreateElement(typ any, props any, children ...Node) *Element {
	switch t := typ.(type) {
	case string:
		hp := hostPropsFrom(props)
		switch strings.ToLower(t) {
		case "text", "span":
			return hostElement(kindHostText, "text", "Text", hp, nil)
		case "canvas":
			return hostElement(kindHostCanvas, "canvas", "Canvas", hp, nil)
		case "row":
			return Row(hp, children...)
		case "col", "column":
			return Col(hp, children...)
		case "grid":
			return Grid(hp, children...)
		case "fragment":
			return Fragment(children...)
		default:
			return Box(hp, children...)
		}
	case func(*Ctx) Node:
		pc := funcPointer(t)
		return &Element{
			kind:     kindFunction,
			typeID:   pc,
			name:     funcNameFromPC(pc),
			children: flattenChildren(children),
			render:   func(ctx any, _ any) Node { return t(ctx.(*Ctx)) },
		}
	case *Element:
		return CloneElement(t, props, children...)
	}
	v := reflect.ValueOf(typ)
	if v.Kind() == reflect.Func && isPropsComponent(v.Type()) {
		pc := v.Pointer()
		in := v.Type().In(1)
		var p reflect.Value
		if props == nil {
			p = reflect.Zero(in)
		} else {
			p = reflect.ValueOf(props)
		}
		return &Element{
			kind:     kindFunction,
			typeID:   pc,
			name:     funcNameFromPC(pc),
			props:    p.Interface(),
			children: flattenChildren(children),
			render: func(ctx any, pr any) Node {
				arg := reflect.ValueOf(pr)
				if !arg.IsValid() {
					arg = reflect.Zero(in)
				}
				out := v.Call([]reflect.Value{reflect.ValueOf(ctx), arg})
				n, _ := out[0].Interface().(Node)
				return n
			},
		}
	}
	panic(fmt.Sprintf("matrix: CreateElement: unsupported element type %T", typ))
}

// isPropsComponent reports whether t is a func(*Ctx, P) Node for some props type P.
func isPropsComponent(t reflect.Type) bool {
	return t.NumIn() == 2 && t.NumOut() == 1 &&
		t.In(0) == reflect.TypeFor[*Ctx]() && t.Out(0).AssignableTo(reflect.TypeFor[Node]())
}

func hostPropsFrom(props any) Props {
	switch p := props.(type) {
	case Props:
		return p
	case *Props:
		if p != nil {
			return *p
		}
	}
	return Props{}
}

// CloneElement returns a shallow copy of el with overrideProps applied and, when children are
// provided, replacing its children.
func CloneElement(el *Element, overrideProps any, children ...Node) *Element {
	if el == nil {
		return nil
	}
	cp := *el
	if overrideProps != nil {
		switch el.kind {
		case kindHostBox, kindHostText, kindHostCanvas:
			base, _ := el.props.(Props)
			ov := hostPropsFrom(overrideProps)
			if ov.Text == "" {
				ov.Text = base.Text
			}
			if ov.Key != "" {
				cp.key = ov.Key
			}
			cp.props = ov
		default:
			cp.props = overrideProps
		}
	}
	if len(children) > 0 {
		cp.children = flattenChildren(children)
	}
	return &cp
}

var funcNameCache sync.Map

func funcNameFromPC(pc uintptr) string {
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

func funcPointer(fn any) uintptr {
	v := reflect.ValueOf(fn)
	if !v.IsValid() || v.Kind() != reflect.Func {
		return 0
	}
	return v.Pointer()
}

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

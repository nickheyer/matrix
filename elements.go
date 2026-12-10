package matrix

import (
	"fmt"
	"image"

	"github.com/nickheyer/matrix/graphics"
	ifiber "github.com/nickheyer/matrix/internal/fiber"
	ivdom "github.com/nickheyer/matrix/internal/vdom"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Core type aliases for ergonomic single-import usage.
type (
	// Node is the interface implemented by all Virtual DOM elements (nil is allowed and ignored).
	Node = ivdom.Node
	// Element is a lightweight, immutable Virtual DOM descriptor.
	Element = ivdom.Element
	// ContextKey is a strongly-typed key for React-style Context propagation.
	ContextKey[T any] = ivdom.ContextKey[T]
	// ActivityMode controls whether an [Activity] / [Offscreen] boundary is visible or hidden.
	ActivityMode = ivdom.ActivityMode

	// Style configures Flexbox/CSS Grid layout, borders, colors, and typography.
	Style = style.Style
	// Color represents a terminal color in None, ANSI16, ANSI256, or TrueColor RGB form.
	Color = style.Color
	// Theme defines the cohesive color palette and border presets for an application.
	Theme = style.Theme
	// Edges specifies top, right, bottom, and left spacing in terminal cells.
	Edges = style.Edges
	// Dimension represents a CSS-style layout length (Auto, Cells, or Pct).
	Dimension = style.Dimension
	// GridTrack defines a CSS Grid column or row track sizing rule.
	GridTrack = style.GridTrack

	// EventHandlers holds optional DOM-style mouse, keyboard, and paste callbacks for a host element.
	EventHandlers = layout.EventHandlers
	// CursorRequest positions the hardware terminal cursor for a focused input element.
	CursorRequest = layout.CursorRequest
	// SyntheticKeyEvent wraps a terminal KeyEvent with propagation control.
	SyntheticKeyEvent = layout.SyntheticKeyEvent
	// SyntheticMouseEvent wraps a terminal MouseEvent with local coordinates and propagation control.
	SyntheticMouseEvent = layout.SyntheticMouseEvent

	// Rect is a cell rectangle (X, Y, W, H).
	Rect = term.Rect
	// KeyEvent represents a parsed keyboard input event.
	KeyEvent = term.KeyEvent
	// MouseEvent represents a parsed SGR mouse input event.
	MouseEvent = term.MouseEvent
	// PasteEvent represents a bracketed paste or dropped-file payload.
	PasteEvent = term.PasteEvent
	// ResizeEvent represents a terminal viewport size change.
	ResizeEvent = term.ResizeEvent
	// FocusEvent represents terminal focus gained/lost notifications.
	FocusEvent = term.FocusEvent
	// ColorSchemeEvent reports a live terminal light/dark preference change (DEC Mode 2031).
	ColorSchemeEvent = term.ColorSchemeEvent
	// BackgroundColorEvent reports the terminal background color from OSC 11.
	BackgroundColorEvent = term.BackgroundColorEvent
	// Capabilities summarizes probed terminal graphics, keyboard, and color support.
	Capabilities = term.Capabilities
	// Buffer is the cell grid a [Canvas] draws into.
	Buffer = term.Buffer
	// Terminal is the backend interface accepted by [WithTerminal].
	Terminal = term.Terminal

	// PixelBuffer is a compact RGBA software framebuffer.
	PixelBuffer = graphics.PixelBuffer
	// GraphicsMode selects how a [PixelBuffer] or image is rasterized to the terminal.
	GraphicsMode = graphics.Mode
)

// HostProps carries all properties for intrinsic host elements ([Box], [Row], [Col], [Grid], [TextProps], [Canvas]).
type HostProps struct {
	Style         style.Style
	Text          string
	CanvasDraw    func(buf *term.Buffer, rect term.Rect)
	CanvasOcclude func(buf *term.Buffer, rect term.Rect) term.Rect
	ScrollX       int
	ScrollY       int
	Handlers      EventHandlers
	Cursor        CursorRequest
	FocusID       string
	Focusable     bool
	FocusTabIndex int
	FocusTrap     bool
	TestID        string
	OnLayout      func(term.Rect)
}

func (p HostProps) toInternal() ivdom.HostProps {
	return ivdom.HostProps{
		Style:         p.Style,
		Text:          p.Text,
		CanvasDraw:    p.CanvasDraw,
		CanvasOcclude: p.CanvasOcclude,
		ScrollX:       p.ScrollX,
		ScrollY:       p.ScrollY,
		Handlers:      p.Handlers,
		Cursor:        p.Cursor,
		FocusID:       p.FocusID,
		Focusable:     p.Focusable,
		FocusTabIndex: p.FocusTabIndex,
		FocusTrap:     p.FocusTrap,
		TestID:        p.TestID,
		OnLayout:      p.OnLayout,
	}
}

// PortalProps configures a [Portal] overlay container.
type PortalProps struct {
	ZIndex    int
	FocusTrap bool
	DevTools  bool
}

// ErrorBoundaryProps configures panic recovery for a component subtree via [ErrorBoundary].
type ErrorBoundaryProps struct {
	Fallback func(err error, stack string, reset func()) Node
	OnError  func(err error, stack string)
}

// ActivityProps configures an [Activity] / [Offscreen] boundary.
type ActivityProps struct {
	Mode ActivityMode
}

// GraphicsMode constants for [PixelCanvas], Buffer.DrawImage, and ui.Image.
const (
	// GraphicsAuto selects the highest fidelity protocol supported by the terminal.
	GraphicsAuto = graphics.ModeAuto
	// GraphicsHalfBlock renders 1x2 RGBA subpixels per cell using Unicode half blocks.
	GraphicsHalfBlock = graphics.ModeHalfBlock
	// GraphicsQuadrant renders 2x2 subpixels per cell using Unicode block quadrants.
	GraphicsQuadrant = graphics.ModeQuadrant
	// GraphicsSextant renders 2x3 subpixels per cell using Unicode legacy sextants.
	GraphicsSextant = graphics.ModeSextant
	// GraphicsBraille renders 2x4 subpixels per cell using Unicode Braille patterns.
	GraphicsBraille = graphics.ModeBraille
	// GraphicsSixel renders native DEC Sixel graphics.
	GraphicsSixel = graphics.ModeSixel
	// GraphicsKitty renders native Kitty Graphics Protocol RGBA images.
	GraphicsKitty = graphics.ModeKitty
)

// NewPixelBuffer allocates a width x height RGBA software framebuffer.
func NewPixelBuffer(w, h int) *PixelBuffer {
	return graphics.NewPixelBuffer(w, h)
}

// PixelBufferFromImage converts any Go image.Image into a Matrix PixelBuffer.
func PixelBufferFromImage(img image.Image) *PixelBuffer {
	return graphics.PixelBufferFromImage(img)
}

// ActivityMode constants for [Activity] / [Offscreen] Fiber boundaries.
const (
	// ActivityVisible mounts and displays the boundary's subtree normally.
	ActivityVisible = ivdom.ActivityVisible
	// ActivityHidden hides the subtree while preserving Fiber state and hooks.
	ActivityHidden = ivdom.ActivityHidden
)

// Box creates a Flexbox layout container (default Column direction).
//
// Element constructors keep the children slice they are given rather than copying it. When
// spreading a slice of your own (Box(props, kids...)), do not modify its elements afterwards.
func Box(props HostProps, children ...Node) *Element {
	return ivdom.Box(props.toInternal(), children...)
}

// Row creates a horizontal Flexbox container (FlexDirection: style.Row).
func Row(props HostProps, children ...Node) *Element {
	props.Style.FlexDirection = style.Row
	return ivdom.Box(props.toInternal(), children...)
}

// Col creates a vertical Flexbox container (FlexDirection: style.Column).
func Col(props HostProps, children ...Node) *Element {
	props.Style.FlexDirection = style.Column
	return ivdom.Box(props.toInternal(), children...)
}

// Grid creates a 2D CSS Grid container (Display: style.DisplayGrid).
func Grid(props HostProps, children ...Node) *Element {
	props.Style.Display = style.DisplayGrid
	return ivdom.Box(props.toInternal(), children...)
}

// Text renders styled text (wraps/truncates according to Style.TextWrap).
func Text(content string, st ...Style) *Element {
	var hp ivdom.HostProps
	if len(st) > 0 {
		hp.Style = st[0]
	}
	return ivdom.Text(content, hp)
}

// Textf renders formatted styled text using fmt.Sprintf.
func Textf(st Style, format string, args ...any) *Element {
	return ivdom.Text(fmt.Sprintf(format, args...), ivdom.HostProps{Style: st})
}

// TextProps renders text with full [HostProps] (event handlers, test ID, etc.).
func TextProps(content string, props HostProps) *Element {
	return ivdom.Text(content, props.toInternal())
}

// Canvas renders custom cell-level graphics (charts, Braille plots, heatmaps).
func Canvas(draw func(buf *Buffer, rect Rect), props HostProps) *Element {
	return ivdom.Canvas(draw, props.toInternal())
}

// PixelCanvas renders an RGBA PixelBuffer automatically sized to the target rect and resolved
// GraphicsMode (Kitty -> Sixel -> HalfBlock under GraphicsAuto), then blits it to the terminal.
//
// The PixelBuffer handed to draw is transparent, and it is only draw's for the duration of the
// call: buffers are pooled by size and recycled between paints (as soon as the terminal no
// longer shows their pixels), so a canvas that repaints every frame does not allocate a
// framebuffer per frame. Do not keep the buffer; copy what you need out of it.
func PixelCanvas(mode GraphicsMode, draw func(pb *PixelBuffer), props HostProps) *Element {
	return ivdom.Canvas(func(buf *term.Buffer, rect term.Rect) {
		if draw == nil || rect.Empty() {
			return
		}
		gcaps := buf.Caps.GraphicsCaps()
		resolved := graphics.ResolveMode(mode, gcaps)
		sx, sy := graphics.SubcellDimensions(resolved, gcaps)
		pb := buf.AcquirePixels(rect.W*sx, rect.H*sy)
		defer buf.ReleasePixels(pb)
		draw(pb)
		buf.DrawImage(rect, pb, resolved)
	}, props.toInternal())
}

// Keyed gives a node the reconciliation key that identifies it among its siblings, and returns
// it. Widgets return a Node rather than an *Element, so this is how one of them is keyed
// (ui.Button(...) in a list, an editor per open tab) without a type assertion; a nil node, or
// one that is not an element, is returned as it is.
func Keyed(key string, n Node) Node {
	if el, ok := n.(*Element); ok && el != nil {
		return el.WithKey(key)
	}
	return n
}

// Spacer expands to consume available FlexGrow space between siblings.
func Spacer() *Element {
	return ivdom.Box(ivdom.HostProps{Style: Style{FlexGrow: 1}})
}

// Fragment groups children without introducing an extra host layout node.
func Fragment(children ...Node) *Element {
	return ivdom.Fragment(children...)
}

// FC mounts a strongly-typed functional component.
// Pass a named package-level function so the Fiber TypeID remains stable across renders.
func FC[P any](fn func(c *Ctx, props P) Node, props P) *Element {
	return ifiber.FC(fn, props)
}

// FC0 mounts a zero-prop functional component.
// Pass a named package-level function so the Fiber TypeID remains stable across renders.
func FC0(fn func(c *Ctx) Node) *Element {
	return ifiber.FC0(fn)
}

// Memo wraps a functional component with React.memo prop-equality bailout.
// Pass a named package-level function so the Fiber TypeID remains stable across renders.
func Memo[P any](fn func(c *Ctx, props P) Node, props P, compare func(prev, next P) bool) *Element {
	return ifiber.Memo(fn, props, compare)
}

// NewContext creates a typed ContextKey for [Provider] and [UseContext].
func NewContext[T any](name string, defaultValue T) ContextKey[T] {
	return ivdom.NewContext(name, defaultValue)
}

// Provider supplies a Context value to all descendants (including through Portals).
func Provider[T any](key ContextKey[T], value T, children ...Node) *Element {
	return ivdom.Provider(key, value, children...)
}

// Portal renders children into a top-level z-index overlay layer (modals, palettes, tooltips).
func Portal(props PortalProps, children ...Node) *Element {
	return ivdom.Portal(ivdom.PortalProps{
		ZIndex:    props.ZIndex,
		FocusTrap: props.FocusTrap,
		DevTools:  props.DevTools,
	}, children...)
}

// ErrorBoundary catches component panics in its subtree and renders Fallback instead of crashing the TUI.
func ErrorBoundary(props ErrorBoundaryProps, children ...Node) *Element {
	return ivdom.ErrorBoundary(ivdom.ErrorBoundaryProps{
		Fallback: props.Fallback,
		OnError:  props.OnError,
	}, children...)
}

// Suspense shows fallback while any descendant [UseResource] is pending.
func Suspense(fallback Node, children ...Node) *Element {
	return ivdom.Suspense(fallback, children...)
}

// Activity renders children visibly or hides them offscreen while preserving
// component Fiber state, Hook values, and scroll offsets cleanly.
func Activity(mode ActivityMode, children ...Node) *Element {
	return ivdom.Activity(mode, children...)
}

// Offscreen is an alias for [Activity].
func Offscreen(mode ActivityMode, children ...Node) *Element {
	return ivdom.Offscreen(mode, children...)
}

// StrictMode enables React StrictMode dev checks (double-invoking pure render functions
// and running mount -> cleanup -> remount effect verification) for its subtree.
func StrictMode(children ...Node) *Element {
	return ivdom.StrictMode(children...)
}

package layout

import (
	"sync/atomic"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

var nextNodeID atomic.Uint64

// NodeKind identifies the primitive host node type.
type NodeKind uint8

const (
	KindBox NodeKind = iota
	KindText
	KindCanvas
)

// SyntheticMouseEvent wraps a terminal MouseEvent with propagation control and local coordinates.
type SyntheticMouseEvent struct {
	term.MouseEvent
	LocalX, LocalY int
	Target         *Node
	CurrentTarget  *Node
	stopped        bool
}

// StopPropagation prevents the event from bubbling to ancestor nodes.
func (e *SyntheticMouseEvent) StopPropagation() { e.stopped = true }

// PropagationStopped reports whether StopPropagation was called.
func (e *SyntheticMouseEvent) PropagationStopped() bool { return e.stopped }

// SyntheticKeyEvent wraps a terminal KeyEvent with propagation control.
type SyntheticKeyEvent struct {
	term.KeyEvent
	Target  *Node
	stopped bool
}

// StopPropagation prevents the key event from bubbling further.
func (e *SyntheticKeyEvent) StopPropagation() { e.stopped = true }

// PropagationStopped reports whether StopPropagation was called.
func (e *SyntheticKeyEvent) PropagationStopped() bool { return e.stopped }

// EventHandlers holds optional DOM-style event callbacks attached to a host Node.
type EventHandlers struct {
	OnClick      func(*SyntheticMouseEvent)
	OnMouseDown  func(*SyntheticMouseEvent)
	OnMouseUp    func(*SyntheticMouseEvent)
	OnMouseMove  func(*SyntheticMouseEvent)
	OnMouseEnter func(*SyntheticMouseEvent)
	OnMouseLeave func(*SyntheticMouseEvent)
	OnWheel      func(*SyntheticMouseEvent)
	OnKeyDown    func(*SyntheticKeyEvent)
	OnPaste      func(term.PasteEvent)
}

// CursorRequest lets a focused input component position the hardware terminal cursor.
type CursorRequest struct {
	Active bool
	X, Y   int // Relative to ContentRect
	Shape  term.CursorShape
}

// Node is a retained host layout/render node attached to a Fiber's StateNode.
type Node struct {
	ID         uint64
	Kind       NodeKind
	Tag        string
	TestID     string
	Style      style.Style
	Text       string
	CanvasDraw func(buf *term.Buffer, rect term.Rect)
	ScrollX    int
	ScrollY    int
	Handlers   EventHandlers
	Cursor     CursorRequest

	// Focus metadata
	FocusID       string
	Focusable     bool
	FocusTabIndex int
	FocusTrap     bool

	// Tree pointers
	Parent   *Node
	Children []*Node

	// Computed geometry (screen coordinates)
	Rect        term.Rect
	ContentRect term.Rect
	ClipRect    term.Rect
	ContentW    int
	ContentH    int
	Truncated   bool // True when KindText clipped horizontally or vertically during Paint

	// Callback for UseMeasure / layout refs
	OnLayout func(term.Rect)

	// Dirty-subtree caching & sticky offset state
	Dirty            bool
	PaintDirty       bool
	lastAvailW       int
	lastAvailH       int
	lastX            int
	lastY            int
	lastClip         term.Rect
	lastScrollX      int
	lastScrollY      int
	stickyOffX       int
	stickyOffY       int
	intrinsicValid   bool
	cachedMaxW       int
	cachedIntrinsicW int
	cachedIntrinsicH int

	// Composited offscreen layer cache (populated when Style.Layer is true or for root behind Portals)
	layerBuf         *term.Buffer
	layerW           int
	layerH           int
	layerBaseBG      style.Color
	layerCursor      term.CursorState
	lastCompositeBuf *term.Buffer
	lastOverlayRects []term.Rect
}

// NewNode constructs a dirty host Node of the given kind.
func NewNode(kind NodeKind, tag string) *Node {
	return &Node{
		ID:         nextNodeID.Add(1),
		Kind:       kind,
		Tag:        tag,
		Dirty:      true,
		PaintDirty: true,
	}
}

// MarkDirty invalidates this node's cached layout and offscreen paint surface up to the root.
func (n *Node) MarkDirty() {
	for cur := n; cur != nil; cur = cur.Parent {
		cur.Dirty = true
		cur.PaintDirty = true
		cur.intrinsicValid = false
	}
}

// MarkLayoutOnlyDirty invalidates layout positioning up to the root without discarding
// this node's cached offscreen layer surface (used when a floating window only moves X/Y).
func (n *Node) MarkLayoutOnlyDirty() {
	n.Dirty = true
	n.intrinsicValid = false
	for cur := n.Parent; cur != nil; cur = cur.Parent {
		cur.Dirty = true
		cur.PaintDirty = true
		cur.intrinsicValid = false
	}
}

// AppendChild attaches child at the end of n's children list.
func (n *Node) AppendChild(child *Node) {
	if child == nil {
		return
	}
	if child.Parent != nil {
		child.Parent.RemoveChild(child)
	}
	child.Parent = n
	n.Children = append(n.Children, child)
	n.MarkDirty()
}

// InsertBefore inserts child right before anchor (or appends if anchor is nil/missing).
func (n *Node) InsertBefore(child, anchor *Node) {
	if child == nil {
		return
	}
	if child.Parent != nil {
		child.Parent.RemoveChild(child)
	}
	child.Parent = n
	if anchor != nil {
		for i, c := range n.Children {
			if c == anchor {
				n.Children = append(n.Children, nil)
				copy(n.Children[i+1:], n.Children[i:])
				n.Children[i] = child
				n.MarkDirty()
				return
			}
		}
	}
	n.Children = append(n.Children, child)
	n.MarkDirty()
}

// RemoveChild detaches child from n's children list.
func (n *Node) RemoveChild(child *Node) {
	for i, c := range n.Children {
		if c == child {
			copy(n.Children[i:], n.Children[i+1:])
			n.Children[len(n.Children)-1] = nil
			n.Children = n.Children[:len(n.Children)-1]
			child.Parent = nil
			n.MarkDirty()
			return
		}
	}
}

// ClearChildren detaches all children from n.
func (n *Node) ClearChildren() {
	for _, c := range n.Children {
		c.Parent = nil
	}
	n.Children = n.Children[:0]
	n.MarkDirty()
}

package layout

import (
	"slices"
	"strings"
	"sync/atomic"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

var nextNodeID atomic.Uint64

// NodeKind identifies the primitive host node type.
type NodeKind uint8

// NodeKind constants enumerate the primitive host node variants.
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
	// OnPaste receives pasted text (and the paths of files dropped on the terminal): the
	// focused element's handler, or else the nearest ancestor's. While nothing is focused the
	// paste goes to the first top-level element with a handler, inside the active focus trap
	// when there is one.
	OnPaste func(term.PasteEvent)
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
	// CanvasOcclude optionally narrows which native pixel images a canvas hides when it floats
	// in a Portal overlay. Terminals composite Kitty/Sixel images above the cell grid, so an
	// overlay cuts them away wherever its own cells must stay visible: by default the canvas's
	// whole rect. A canvas that paints translucent pixels around an opaque core (a soft shadow
	// margin, rounded corners) returns just the cells it covers opaquely, and whatever lies
	// under the rest keeps blending through. An empty Rect cuts nothing.
	CanvasOcclude func(buf *term.Buffer, rect term.Rect) term.Rect
	ScrollX       int
	ScrollY       int
	Handlers      EventHandlers
	Cursor        CursorRequest

	// Focus metadata (see vdom.HostProps for FocusTabIndex and FocusTrap).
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
	Dirty           bool
	PaintDirty      bool
	lastAvailW      int
	lastAvailH      int
	lastX           int
	lastY           int
	lastClip        term.Rect
	lastScrollX     int
	lastScrollY     int
	stickyOffX      int
	stickyOffY      int
	wasScrollport   bool    // laid out as an overflow (sticky-clamping) container last pass
	childOverflow   bool    // a descendant (overflow-visible chain) draws outside this node's rect
	layoutGen       uint64  // layout pass that last queued this node's OnLayout
	pendingOnLayout []*Node // reusable OnLayout queue when this node is a ComputeLayout root
	intrinsicValid  bool    // measureCache holds measurements of the current subtree
	measureN        uint8
	measureNext     uint8
	measureCache    [measureCacheSize]measureEntry
	measureSpill    []measureEntry // entries evicted from measureCache during pass measureSpillGen
	measureSpillGen uint64

	// Composited offscreen layer cache (populated when Style.Layer is true or for root behind Portals)
	layerBuf         *term.Buffer
	layerW           int
	layerH           int
	layerBaseBG      style.Color
	layerCursor      term.CursorState
	lastCompositeBuf *term.Buffer
	lastOverlayRects []term.Rect

	// Damage tracking (see damage.go): what may look different from the frame the last Paint
	// left behind, and where this node drew in that frame.
	paintPending bool        // this node or a descendant changed, or was laid out, since the last Paint
	paintState   paintState  // what happened to this node itself since the last Paint
	paintedRect  term.Rect   // Rect at the last Paint
	paintedOwn   term.Rect   // cells this node itself drew into at the last Paint (empty if it draws nothing)
	paintOrphans []term.Rect // on a tree root: cells last drawn by subtrees that have since been detached
	frame        *paintFrame // on a tree root: the frame the last Paint left in its buffer

	// Tab-expanded copy of Text (see DisplayText), valid while tabSource == Text.
	tabSource   string
	tabExpanded string
}

// measureCacheSize is how many intrinsic measurements a node keeps per layout generation. A node is
// typically measured under 2-3 distinct constraints per frame (its parent's own measurement, the
// parent's flex base sizing, and cross sizing at the flexed width); a single entry made those evict
// each other, re-measuring whole clean subtrees on every frame.
const measureCacheSize = 4

// measureEntry is one cached intrinsic measurement: the size before the node's own min/max clamp,
// keyed on the width argument (and its kind) and on maxH when the measurement reads it. lo..hi is
// the range of width arguments the measurement holds for (just the width for exact ones; the
// int32 extremes stand for open ends). Cell counts are stored as int32 to keep the per-node cache
// small; a measurement outside that range is not cached.
type measureEntry struct {
	lo, hi   int32
	maxH     int32
	w, h     int32
	exactW   bool
	dependsH bool
}

// TextTabWidth is the distance between tab stops in the text of a KindText node, in cells.
const TextTabWidth = 4

// DisplayText returns the node's Text as it is measured and painted: with each tab expanded to
// the spaces that reach the next tab stop of its line. A cell grid has no tab character, and
// dropping it would glue tab-separated columns together.
func (n *Node) DisplayText() string {
	if strings.IndexByte(n.Text, '\t') < 0 {
		return n.Text
	}
	if n.tabSource != n.Text || n.tabExpanded == "" {
		n.tabSource = n.Text
		n.tabExpanded = term.ExpandTabs(n.Text, TextTabWidth)
	}
	return n.tabExpanded
}

// NewNode constructs a dirty host Node of the given kind.
func NewNode(kind NodeKind, tag string) *Node {
	return &Node{
		ID:           nextNodeID.Add(1),
		Kind:         kind,
		Tag:          tag,
		Dirty:        true,
		PaintDirty:   true,
		paintPending: true,
		paintState:   paintFresh,
	}
}

// MarkDirty invalidates this node's cached layout and offscreen paint surface up to the root.
// Call it after changing anything the node is laid out or painted from (Style, Text, scroll
// offsets, the cursor request, its children): the next Paint repaints the node.
func (n *Node) MarkDirty() {
	n.markPaintChanged()
	for cur := n; cur != nil; cur = cur.Parent {
		cur.Dirty = true
		cur.PaintDirty = true
		cur.paintPending = true
		cur.intrinsicValid = false
	}
}

// MarkPaintDirty makes the next Paint draw this node again without invalidating its layout. It
// is for a change of what the node draws that cannot change its size or position, such as a
// canvas whose draw callback has new state to show.
func (n *Node) MarkPaintDirty() {
	n.markPaintChanged()
	for cur := n; cur != nil; cur = cur.Parent {
		cur.PaintDirty = true
		cur.paintPending = true
	}
}

// markChildrenDirty is MarkDirty for a change of n's child list that leaves n's own appearance
// and the order of the children it keeps alone: layout and layer caches are invalidated, but a
// repaint is asked for only where the children that came, went or moved draw.
func (n *Node) markChildrenDirty() {
	for cur := n; cur != nil; cur = cur.Parent {
		cur.Dirty = true
		cur.PaintDirty = true
		cur.paintPending = true
		cur.intrinsicValid = false
	}
}

// MarkLayoutOnlyDirty invalidates layout positioning up to the root without discarding
// this node's cached offscreen layer surface (used when a floating window only moves X/Y).
func (n *Node) MarkLayoutOnlyDirty() {
	n.Dirty = true
	n.paintPending = true
	n.intrinsicValid = false
	for cur := n.Parent; cur != nil; cur = cur.Parent {
		cur.Dirty = true
		cur.PaintDirty = true
		cur.paintPending = true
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
	n.markChildrenDirty()
}

// InsertBefore inserts child right before anchor (or appends if anchor is nil/missing).
// Inserting a node before itself leaves the tree as it is.
func (n *Node) InsertBefore(child, anchor *Node) {
	if child == nil || child == anchor {
		// Before itself: detaching child first would take the anchor away with it, and the
		// node would end up moved to the end of the list (or adopted from another parent).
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
				n.markChildrenDirty()
				return
			}
		}
	}
	n.Children = append(n.Children, child)
	n.markChildrenDirty()
}

// RemoveChild detaches child from n's children list.
func (n *Node) RemoveChild(child *Node) {
	for i, c := range n.Children {
		if c == child {
			copy(n.Children[i:], n.Children[i+1:])
			n.Children[len(n.Children)-1] = nil
			n.Children = n.Children[:len(n.Children)-1]
			child.Parent = nil
			child.releaseSticky()
			n.forgetPainted(child)
			n.markChildrenDirty()
			return
		}
	}
}

// releaseSticky makes a detached node that its scrollport had stuck (its Rect still carries that
// offset) be laid out again wherever it is attached next, instead of being served from the layout
// cache at its old flow position with the offset applied.
func (n *Node) releaseSticky() {
	if n.stickyOffX != 0 || n.stickyOffY != 0 {
		n.Dirty = true
	}
}

// ClearChildren detaches all children from n.
func (n *Node) ClearChildren() {
	for _, c := range n.Children {
		c.Parent = nil
		c.releaseSticky()
		n.forgetPainted(c)
	}
	clear(n.Children)
	n.Children = n.Children[:0]
	n.markChildrenDirty()
}

// SetChildren makes children n's child list, in that order, and reports whether the list
// changed. Children that are no longer listed are detached; listed nodes are adopted from
// whatever parent they had (that parent's own list is not edited: its owner is expected to set
// it as well). The slice is copied, so the caller may reuse it. Nil entries are skipped.
func (n *Node) SetChildren(children []*Node) bool {
	if slices.Contains(children, nil) {
		// A hole is nothing to lay out or paint; every loop over Children relies on there
		// being none.
		filtered := make([]*Node, 0, len(children))
		for _, ch := range children {
			if ch != nil {
				filtered = append(filtered, ch)
			}
		}
		children = filtered
	}
	if slices.Equal(n.Children, children) {
		return false
	}
	// The children that stay are drawn in a different order unless they appear in the new list
	// in the order they had: only then does everything n holds have to be painted again.
	reordered := false
	next := 0
	for _, ch := range children {
		if ch.Parent != n {
			continue
		}
		for next < len(n.Children) && n.Children[next] != ch {
			next++
		}
		if next == len(n.Children) {
			reordered = true
			break
		}
		next++
	}
	for _, old := range n.Children {
		if old.Parent == n {
			old.Parent = nil
		}
	}
	for _, ch := range children {
		ch.Parent = n
	}
	for _, old := range n.Children {
		if old.Parent != n {
			old.releaseSticky()
			n.forgetPainted(old)
		}
	}
	prev := len(n.Children)
	n.Children = append(n.Children[:0], children...)
	if kept := len(n.Children); kept < prev {
		clear(n.Children[kept:prev])
	}
	if reordered {
		n.markPaintChanged()
	}
	n.markChildrenDirty()
	return true
}

package matrix

import (
	"cmp"
	"slices"
	"strings"
	"sync/atomic"
)

var nextNodeID atomic.Uint64

type nodeKind uint8

const (
	kindBox nodeKind = iota
	kindText
	kindCanvas
)

// CursorShape selects the hardware terminal cursor glyph shape.
type CursorShape uint8

// CursorShape constants select the hardware terminal cursor glyph shape.
const (
	CursorBlock CursorShape = iota
	CursorBar
	CursorUnderline
)

// CursorRequest lets a focused input component position and shape the hardware terminal cursor
// relative to its element's content box.
type CursorRequest struct {
	Active bool
	X, Y   int // Relative to ContentRect
	Shape  CursorShape
}

type eventHandlers struct {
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
	OnPaste            func(*PasteEvent)
	OnPasteCapture     func(*PasteEvent)
}

// HostNode is a read-only handle to a mounted host element's computed layout geometry,
// scroll metrics, and truncation state (obtained via [Props.Ref] or synthetic event Target fields).
type HostNode struct {
	id            uint64
	kind          nodeKind
	tag           string
	style         Style
	text          string
	canvasDraw    func(buf *Buffer, rect Rect)
	canvasOcclude func(buf *Buffer, rect Rect) Rect
	scrollX       int
	scrollY       int
	handlers      eventHandlers
	cursor        CursorRequest

	focusID       string
	focusable     bool
	focusTabIndex int
	focusTrap     bool

	parent   *HostNode
	children []*HostNode
	tree     *hostTree

	rect        Rect
	contentRect Rect
	clipRect    Rect
	contentW    int
	contentH    int
	truncated   bool

	onLayout func(Rect)

	dirty           bool
	paintDirty      bool
	lastAvailW      int
	lastAvailH      int
	lastX           int
	lastY           int
	lastClip        Rect
	lastScrollX     int
	lastScrollY     int
	stickyOffX      int
	stickyOffY      int
	wasScrollport   bool
	childOverflow   bool
	layoutGen       uint64
	pendingOnLayout []*HostNode
	intrinsicValid  bool
	measureN        uint8
	measureNext     uint8
	measureCache    [measureCacheSize]measureEntry
	measureSpill    []measureEntry
	measureSpillGen uint64

	layerBuf         *Buffer
	layerW           int
	layerH           int
	layerBaseBG      Color
	layerCursor      cursorState
	lastCompositeBuf *Buffer
	lastOverlayRects []Rect

	paintPending bool
	paintState   paintState
	paintedRect  Rect
	paintedOwn   Rect
	paintOrphans []Rect
	frame        *paintFrame

	tabSource   string
	tabExpanded string
}

// ID returns the element's [Props.ID], or "" if unset or nil.
func (n *HostNode) ID() string {
	if n == nil {
		return ""
	}
	return n.focusID
}

// Tag returns the host element tag: "Box" (Row, Col, and Grid are boxes with a layout style),
// "Text", or "Canvas"; the root of the main tree is "Viewport" and the root of an overlay layer
// is "Portal".
func (n *HostNode) Tag() string {
	if n == nil {
		return ""
	}
	return n.tag
}

// Style returns a value copy of the node's committed [Style].
func (n *HostNode) Style() Style {
	if n == nil {
		return Style{}
	}
	return n.style
}

// Text returns the committed text content of a text host node.
func (n *HostNode) Text() string {
	if n == nil {
		return ""
	}
	return n.text
}

// Rect returns the node's computed border-box rectangle in terminal cell coordinates.
func (n *HostNode) Rect() Rect {
	if n == nil {
		return Rect{}
	}
	return n.rect
}

// ContentRect returns the node's inner content rectangle (inside borders and padding).
func (n *HostNode) ContentRect() Rect {
	if n == nil {
		return Rect{}
	}
	return n.contentRect
}

// ClipRect returns the visible intersection of [HostNode.Rect] with enclosing overflow clip containers.
func (n *HostNode) ClipRect() Rect {
	if n == nil {
		return Rect{}
	}
	return n.clipRect
}

// ScrollX returns the horizontal scroll offset applied to the node's children.
func (n *HostNode) ScrollX() int {
	if n == nil {
		return 0
	}
	return n.scrollX
}

// ScrollY returns the vertical scroll offset applied to the node's children.
func (n *HostNode) ScrollY() int {
	if n == nil {
		return 0
	}
	return n.scrollY
}

// ContentWidth returns the total intrinsic content width inside the node's scrollport.
func (n *HostNode) ContentWidth() int {
	if n == nil {
		return 0
	}
	return n.contentW
}

// ContentHeight returns the total intrinsic content height inside the node's scrollport.
func (n *HostNode) ContentHeight() int {
	if n == nil {
		return 0
	}
	return n.contentH
}

// MaxScrollX returns max(0, ContentWidth() - ContentRect().W).
func (n *HostNode) MaxScrollX() int {
	if n == nil {
		return 0
	}
	return max(0, n.contentW-n.contentRect.W)
}

// MaxScrollY returns max(0, ContentHeight() - ContentRect().H).
func (n *HostNode) MaxScrollY() int {
	if n == nil {
		return 0
	}
	return max(0, n.contentH-n.contentRect.H)
}

// Truncated reports whether a text node's content was clipped horizontally or vertically during paint.
func (n *HostNode) Truncated() bool {
	if n == nil {
		return false
	}
	return n.truncated
}

// Parent returns the enclosing host node in the retained layout tree, or nil at a tree root.
func (n *HostNode) Parent() *HostNode {
	if n == nil {
		return nil
	}
	return n.parent
}

// Invalidate marks the host node (such as a Canvas) as needing repaint on the next frame
// without triggering React reconciliation or layout. It is safe to call from any goroutine.
func (n *HostNode) Invalidate() {
	if n == nil || n.tree == nil {
		return
	}
	if fn := n.tree.onInvalidate; fn != nil {
		fn(n)
	}
}

const measureCacheSize = 4

type measureEntry struct {
	lo, hi   int32
	maxH     int32
	w, h     int32
	exactW   bool
	dependsH bool
}

const textTabWidth = 4

func (n *HostNode) displayText() string {
	if strings.IndexByte(n.text, '\t') < 0 {
		return n.text
	}
	if n.tabSource != n.text || n.tabExpanded == "" {
		n.tabSource = n.text
		n.tabExpanded = ExpandTabs(n.text, textTabWidth)
	}
	return n.tabExpanded
}

func newHostNode(kind nodeKind, tag string) *HostNode {
	return &HostNode{
		id:           nextNodeID.Add(1),
		kind:         kind,
		tag:          tag,
		dirty:        true,
		paintDirty:   true,
		paintPending: true,
		paintState:   paintFresh,
	}
}

func (n *HostNode) markDirty() {
	n.markPaintChanged()
	for cur := n; cur != nil; cur = cur.parent {
		cur.dirty = true
		cur.paintDirty = true
		cur.paintPending = true
		cur.intrinsicValid = false
	}
}

func (n *HostNode) markPaintDirty() {
	n.markPaintChanged()
	for cur := n; cur != nil; cur = cur.parent {
		cur.paintDirty = true
		cur.paintPending = true
	}
}

func (n *HostNode) markChildrenDirty() {
	for cur := n; cur != nil; cur = cur.parent {
		cur.dirty = true
		cur.paintDirty = true
		cur.paintPending = true
		cur.intrinsicValid = false
	}
}

func (n *HostNode) markLayoutOnlyDirty() {
	n.dirty = true
	n.paintPending = true
	n.intrinsicValid = false
	for cur := n.parent; cur != nil; cur = cur.parent {
		cur.dirty = true
		cur.paintDirty = true
		cur.paintPending = true
		cur.intrinsicValid = false
	}
}

func (n *HostNode) appendChild(child *HostNode) {
	if child == nil {
		return
	}
	if child.parent != nil {
		child.parent.removeChild(child)
	}
	child.parent = n
	n.children = append(n.children, child)
	n.markChildrenDirty()
}

func (n *HostNode) removeChild(child *HostNode) {
	for i, c := range n.children {
		if c == child {
			copy(n.children[i:], n.children[i+1:])
			n.children[len(n.children)-1] = nil
			n.children = n.children[:len(n.children)-1]
			child.parent = nil
			child.releaseSticky()
			n.forgetPainted(child)
			n.markChildrenDirty()
			return
		}
	}
}

func (n *HostNode) releaseSticky() {
	if n.stickyOffX != 0 || n.stickyOffY != 0 {
		n.dirty = true
	}
}

func (n *HostNode) setChildren(children []*HostNode) bool {
	if slices.Contains(children, nil) {
		filtered := make([]*HostNode, 0, len(children))
		for _, ch := range children {
			if ch != nil {
				filtered = append(filtered, ch)
			}
		}
		children = filtered
	}
	if slices.Equal(n.children, children) {
		return false
	}
	reordered := false
	next := 0
	for _, ch := range children {
		if ch.parent != n {
			continue
		}
		for next < len(n.children) && n.children[next] != ch {
			next++
		}
		if next == len(n.children) {
			reordered = true
			break
		}
		next++
	}
	for _, old := range n.children {
		if old.parent == n {
			old.parent = nil
		}
	}
	for _, ch := range children {
		ch.parent = n
	}
	for _, old := range n.children {
		if old.parent != n {
			old.releaseSticky()
			n.forgetPainted(old)
		}
	}
	prev := len(n.children)
	n.children = append(n.children[:0], children...)
	if kept := len(n.children); kept < prev {
		clear(n.children[kept:prev])
	}
	if reordered {
		n.markPaintChanged()
	}
	n.markChildrenDirty()
	return true
}

// orderPortals appends non-nil portal overlay roots to dst sorted stably by ascending ZIndex.
func orderPortals(dst, portals []*HostNode) []*HostNode {
	for _, p := range portals {
		if p != nil {
			dst = append(dst, p)
		}
	}
	slices.SortStableFunc(dst, func(a, b *HostNode) int {
		return cmp.Compare(a.style.ZIndex, b.style.ZIndex)
	})
	return dst
}

type hostTree struct {
	Root    *HostNode
	Portals []*HostNode

	onInvalidate func(*HostNode)
	layoutNotify []*HostNode
	// focusTargetsChanged records a commit that may have removed the node an ID names: the
	// children of a node or the set of overlay layers changed, or a node was given another ID.
	focusTargetsChanged bool
}

func newHostTree() *hostTree {
	h := &hostTree{}
	root := newHostNode(kindBox, "Viewport")
	root.style.FlexDirection = FlexColumn
	root.tree = h
	h.Root = root
	return h
}

func applyHostProps(n *HostNode, p *Props) {
	n.style = p.Style
	n.text = p.Text
	n.canvasDraw = p.CanvasDraw
	n.canvasOcclude = p.CanvasOcclude
	n.scrollX = p.ScrollX
	n.scrollY = p.ScrollY
	n.handlers = p.eventHandlers()
	n.cursor = p.Cursor
	n.focusID = p.ID
	n.focusable = p.Focusable
	n.focusTabIndex = p.TabIndex
	n.focusTrap = p.FocusTrap
	n.onLayout = p.OnLayout
}

func applyPortalProps(n *HostNode, p PortalProps) {
	n.style.ZIndex = p.ZIndex
	n.style.PointerEvents = PointerNone
	n.focusTrap = p.FocusTrap
}

func (h *hostTree) createInstance(typ string, props Props) *HostNode {
	kind := kindBox
	switch strings.ToLower(typ) {
	case "text", "span":
		kind = kindText
	case "canvas":
		kind = kindCanvas
	case "row":
		props.Style.FlexDirection = FlexRow
	case "grid":
		props.Style.Display = DisplayGrid
	}
	n := newHostNode(kind, typ)
	n.tree = h
	applyHostProps(n, &props)
	return n
}

func (h *hostTree) syncChildren(parent *HostNode, children []*HostNode) bool {
	changed := parent.setChildren(children)
	h.focusTargetsChanged = h.focusTargetsChanged || changed
	return changed
}

// takeFocusTargetsChanged reports whether a commit since the last call may have removed the
// node an ID names.
func (h *hostTree) takeFocusTargetsChanged() bool {
	changed := h.focusTargetsChanged
	h.focusTargetsChanged = false
	return changed
}

func (h *hostTree) commitUpdate(node *HostNode, prev, next *Props, flags fiberFlags, notify bool) {
	if flags&(flagUpdate|flagCallbacks|flagRepaint) == 0 {
		return
	}
	if flags&flagUpdate == 0 {
		node.handlers = next.eventHandlers()
		node.onLayout = next.OnLayout
		node.canvasDraw = next.CanvasDraw
		node.canvasOcclude = next.CanvasOcclude
		if flags&flagRepaint != 0 {
			node.markPaintDirty()
		}
		if next.OnLayout != nil && notify {
			h.layoutNotify = append(h.layoutNotify, node)
		}
		return
	}
	posOnly := prev != nil && node.style.Layer && next.Style.Layer && hostPropsOnlyPositionChanged(prev, next)
	h.focusTargetsChanged = h.focusTargetsChanged || node.focusID != next.ID
	applyHostProps(node, next)
	if posOnly {
		node.markLayoutOnlyDirty()
	} else {
		node.markDirty()
	}
}

func (h *hostTree) resetAfterCommit() {
	for _, n := range h.layoutNotify {
		if n.onLayout != nil && !n.dirty {
			n.onLayout(n.rect)
		}
	}
	clear(h.layoutNotify)
	h.layoutNotify = h.layoutNotify[:0]
}

func (h *hostTree) createPortal(props PortalProps) *HostNode {
	n := newHostNode(kindBox, "Portal")
	n.tree = h
	applyPortalProps(n, props)
	return n
}

func (h *hostTree) updatePortal(node *HostNode, props PortalProps) {
	applyPortalProps(node, props)
	node.markDirty()
}

func (h *hostTree) setPortals(portals []*HostNode) {
	if !slices.Equal(h.Portals, portals) {
		h.Portals = slices.Clone(portals)
		h.focusTargetsChanged = true
	}
}

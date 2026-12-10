package layout

import (
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// applyStickyOffsets clamps every PositionSticky descendant inside scrollport (an OverflowScroll
// or OverflowHidden container) against scrollport.ContentRect while keeping each sticky element
// bounded within its parent containing block (CSS Positioned Layout Level 3).
func applyStickyOffsets(scrollport *Node, lp *layoutPass) {
	if scrollport == nil || len(scrollport.Children) == 0 {
		return
	}
	vp := scrollport.ContentRect
	// Full scrollable content bounds when a sticky node is a direct child of scrollport.
	scrollContent := term.Rect{
		X: vp.X - scrollport.ScrollX,
		Y: vp.Y - scrollport.ScrollY,
		W: max(vp.W, scrollport.ContentW),
		H: max(vp.H, scrollport.ContentH),
	}
	walkSticky(scrollport, scrollport, vp, scrollContent, lp)
}

func walkSticky(cur, scrollport *Node, vp, scrollContent term.Rect, lp *layoutPass) {
	for _, ch := range cur.Children {
		if ch == nil {
			continue
		}
		if ch.Style.Position == style.PositionSticky {
			clampStickyNode(ch, scrollport, vp, scrollContent, lp)
		}
		// Nested scroll/clip containers act as their own scrollport (already processed bottom-up).
		if ch.Style.Overflow == style.OverflowScroll || ch.Style.Overflow == style.OverflowHidden {
			continue
		}
		if len(ch.Children) > 0 {
			walkSticky(ch, scrollport, vp, scrollContent, lp)
		}
	}
}

func clampStickyNode(n, scrollport *Node, vp, scrollContent term.Rect, lp *layoutPass) {
	// Recover original unshifted flow position so dirty-subtree cached nodes still re-clamp accurately.
	flowX := n.Rect.X - n.stickyOffX
	flowY := n.Rect.Y - n.stickyOffY
	w := n.Rect.W
	h := n.Rect.H

	var cb term.Rect
	if n.Parent == nil || n.Parent == scrollport {
		cb = scrollContent
	} else {
		cb = n.Parent.ContentRect
	}

	targetX := flowX
	targetY := flowY

	if n.Style.Top.Set {
		minY := vp.Y + n.Style.Top.Val
		maxY := cb.Y + cb.H - h
		if targetY < minY {
			clamped := min(minY, maxY)
			if clamped > targetY {
				targetY = clamped
			}
		}
	}
	if n.Style.Bottom.Set {
		maxAllowedY := vp.Y + vp.H - h - n.Style.Bottom.Val
		minAllowedY := cb.Y
		if targetY > maxAllowedY {
			clamped := max(maxAllowedY, minAllowedY)
			if clamped < targetY {
				targetY = clamped
			}
		}
	}
	if n.Style.Left.Set {
		minX := vp.X + n.Style.Left.Val
		maxX := cb.X + cb.W - w
		if targetX < minX {
			clamped := min(minX, maxX)
			if clamped > targetX {
				targetX = clamped
			}
		}
	}
	if n.Style.Right.Set {
		maxAllowedX := vp.X + vp.W - w - n.Style.Right.Val
		minAllowedX := cb.X
		if targetX > maxAllowedX {
			clamped := max(maxAllowedX, minAllowedX)
			if clamped < targetX {
				targetX = clamped
			}
		}
	}

	newOffX := targetX - flowX
	newOffY := targetY - flowY
	dx := newOffX - n.stickyOffX
	dy := newOffY - n.stickyOffY
	if dx == 0 && dy == 0 {
		return
	}

	n.stickyOffX = newOffX
	n.stickyOffY = newOffY
	invalidateAncestorLayers(n)
	// n's ancestors up to the scrollport do not move, so its own clip is the one it was laid out with.
	translateSubtree(n, dx, dy, n.lastClip, lp)
	updateAncestorOverflow(n, scrollport)
}

// invalidateAncestorLayers marks the cached offscreen layers that contain n stale, and the path
// down to n as needing a look by the next Paint: a sticky offset moves n relative to its
// ancestors without any of them being marked dirty.
func invalidateAncestorLayers(n *Node) {
	for p := n.Parent; p != nil; p = p.Parent {
		p.PaintDirty = true
		p.paintPending = true
	}
}

// updateAncestorOverflow recomputes the childOverflow flags of n's ancestors below scrollport after
// a sticky offset moved n relative to them (layout computed those flags before the shift).
func updateAncestorOverflow(n, scrollport *Node) {
	for p := n.Parent; p != nil && p != scrollport; p = p.Parent {
		updateChildOverflow(p)
	}
}

// unshiftStickyChildren moves n's descendants back to their flow positions before n is laid out
// again, so children served from the layout cache match the flow geometry their cache key
// describes; the scrollport re-applies the sticky offset afterwards.
func unshiftStickyChildren(n *Node, lp *layoutPass) {
	if n.stickyOffX == 0 && n.stickyOffY == 0 {
		return
	}
	invalidateAncestorLayers(n) // the offset is re-applied (or not) by the scrollport
	for _, ch := range n.Children {
		if ch != nil {
			translateSubtree(ch, -n.stickyOffX, -n.stickyOffY, ch.lastClip, lp)
		}
	}
	n.stickyOffX = 0
	n.stickyOffY = 0
}

// resetStickyOffsets returns every sticky descendant that scrollport governed to its flow
// position; used when a node stops being a scroll container, since its sticky descendants may be
// served from the layout cache with the offset it last applied.
func resetStickyOffsets(scrollport *Node, lp *layoutPass) {
	for _, ch := range scrollport.Children {
		resetStickyWalk(ch, scrollport, lp)
	}
}

func resetStickyWalk(n, scrollport *Node, lp *layoutPass) {
	if n == nil {
		return
	}
	if n.Style.Position == style.PositionSticky && (n.stickyOffX != 0 || n.stickyOffY != 0) {
		invalidateAncestorLayers(n)
		translateSubtree(n, -n.stickyOffX, -n.stickyOffY, n.lastClip, lp)
		n.stickyOffX = 0
		n.stickyOffY = 0
		updateAncestorOverflow(n, scrollport)
	}
	if n.Style.Overflow == style.OverflowScroll || n.Style.Overflow == style.OverflowHidden {
		return
	}
	for _, ch := range n.Children {
		resetStickyWalk(ch, scrollport, lp)
	}
}

// translateSubtree moves n and its descendants by (dx, dy), recomputing clip rects the same way
// layout does (overflow containers clip their children), and queues their OnLayout callbacks
// for the end of the pass.
func translateSubtree(n *Node, dx, dy int, parentClip term.Rect, lp *layoutPass) {
	if n == nil {
		return
	}
	n.Rect.X += dx
	n.Rect.Y += dy
	n.ContentRect.X += dx
	n.ContentRect.Y += dy
	n.ClipRect = n.Rect.Intersect(parentClip)
	n.paintPending = true

	childClip := parentClip
	if n.Style.Overflow == style.OverflowHidden || n.Style.Overflow == style.OverflowScroll {
		childClip = n.ContentRect.Intersect(parentClip)
	}
	for _, ch := range n.Children {
		translateSubtree(ch, dx, dy, childClip, lp)
	}
	lp.notify(n)
}

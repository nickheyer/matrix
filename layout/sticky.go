package layout

import (
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// applyStickyOffsets clamps every PositionSticky descendant inside scrollport (an OverflowScroll
// or OverflowHidden container) against scrollport.ContentRect while keeping each sticky element
// bounded within its parent containing block (CSS Positioned Layout Level 3).
func applyStickyOffsets(scrollport *Node, scrollClip term.Rect) {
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
	walkSticky(scrollport, scrollport, vp, scrollContent, scrollClip)
}

func walkSticky(cur, scrollport *Node, vp, scrollContent, scrollClip term.Rect) {
	for _, ch := range cur.Children {
		if ch == nil {
			continue
		}
		if ch.Style.Position == style.PositionSticky {
			clampStickyNode(ch, scrollport, vp, scrollContent, scrollClip)
		}
		// Nested scroll/clip containers act as their own scrollport (already processed bottom-up).
		if ch.Style.Overflow == style.OverflowScroll || ch.Style.Overflow == style.OverflowHidden {
			continue
		}
		if len(ch.Children) > 0 {
			walkSticky(ch, scrollport, vp, scrollContent, scrollClip)
		}
	}
}

func clampStickyNode(n, scrollport *Node, vp, scrollContent, scrollClip term.Rect) {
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

	if n.Style.Top != nil {
		minY := vp.Y + *n.Style.Top
		maxY := cb.Y + cb.H - h
		if targetY < minY {
			clamped := min(minY, maxY)
			if clamped > targetY {
				targetY = clamped
			}
		}
	}
	if n.Style.Bottom != nil {
		maxAllowedY := vp.Y + vp.H - h - *n.Style.Bottom
		minAllowedY := cb.Y
		if targetY > maxAllowedY {
			clamped := max(maxAllowedY, minAllowedY)
			if clamped < targetY {
				targetY = clamped
			}
		}
	}
	if n.Style.Left != nil {
		minX := vp.X + *n.Style.Left
		maxX := cb.X + cb.W - w
		if targetX < minX {
			clamped := min(minX, maxX)
			if clamped > targetX {
				targetX = clamped
			}
		}
	}
	if n.Style.Right != nil {
		maxAllowedX := vp.X + vp.W - w - *n.Style.Right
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
	shiftSubtree(n, dx, dy, scrollClip)
	if n.OnLayout != nil {
		n.OnLayout(n.Rect)
	}
}

func shiftSubtree(n *Node, dx, dy int, parentClip term.Rect) {
	if n == nil {
		return
	}
	n.Rect.X += dx
	n.Rect.Y += dy
	n.ContentRect.X += dx
	n.ContentRect.Y += dy
	n.ClipRect = n.Rect.Intersect(parentClip)

	childClip := parentClip
	if n.Style.Overflow == style.OverflowHidden || n.Style.Overflow == style.OverflowScroll {
		childClip = n.ContentRect.Intersect(parentClip)
	}
	for _, ch := range n.Children {
		shiftSubtree(ch, dx, dy, childClip)
	}
}

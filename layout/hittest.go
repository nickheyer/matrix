package layout

import (
	"cmp"
	"slices"

	"github.com/nickheyer/matrix/style"
)

// HitTest finds the topmost visible Node covering terminal coordinate (x, y),
// checking Portal overlays in descending ZIndex order before the primary tree.
func HitTest(root *Node, portals []*Node, x, y int) *Node {
	if len(portals) > 0 {
		ordered := make([]*Node, len(portals))
		copy(ordered, portals)
		slices.SortStableFunc(ordered, func(a, b *Node) int {
			az, bz := 0, 0
			if a != nil {
				az = a.Style.ZIndex
			}
			if b != nil {
				bz = b.Style.ZIndex
			}
			return cmp.Compare(az, bz)
		})
		for i := len(ordered) - 1; i >= 0; i-- {
			if hit := hitTestNode(ordered[i], x, y); hit != nil {
				return hit
			}
		}
	}
	return hitTestNode(root, x, y)
}

func hitTestNode(n *Node, x, y int) *Node {
	if n == nil {
		return nil
	}
	inSelf := n.ClipRect.Contains(x, y)
	// Children are hit outside n only where they are painted: a node composited through an
	// offscreen layer (paintLayerSurface) draws nothing outside its own rect.
	layered := n.Style.Layer && (!n.Style.BG.IsSet() || n.Style.BG.IsOpaque())
	if !inSelf && (!n.childOverflow || layered) {
		return nil
	}

	if len(n.Children) > 0 {
		needsSort := false
		for _, ch := range n.Children {
			if ch.Style.ZIndex != 0 || ch.Style.Position == style.PositionSticky {
				needsSort = true
				break
			}
		}
		children := n.Children
		if needsSort {
			children = make([]*Node, len(n.Children))
			copy(children, n.Children)
			slices.SortStableFunc(children, compareStackOrder)
		}
		// Reverse paint order: topmost child wins.
		for i := len(children) - 1; i >= 0; i-- {
			if hit := hitTestNode(children[i], x, y); hit != nil {
				return hit
			}
		}
	}

	if !inSelf || n.Style.PointerEvents == style.PointerNone {
		return nil
	}
	return n
}

// DispatchMouseEvent bubbles a mouse event from target up to the root, respecting StopPropagation.
func DispatchMouseEvent(target *Node, ev *SyntheticMouseEvent, pick func(EventHandlers) func(*SyntheticMouseEvent)) {
	for cur := target; cur != nil; cur = cur.Parent {
		ev.CurrentTarget = cur
		ev.LocalX = ev.X - cur.ContentRect.X
		ev.LocalY = ev.Y - cur.ContentRect.Y
		if fn := pick(cur.Handlers); fn != nil {
			fn(ev)
			if ev.PropagationStopped() {
				return
			}
		}
	}
}

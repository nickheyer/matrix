package layout

import (
	"fmt"
	"os"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Damage-tracked painting.
//
// Paint leaves a complete frame in its buffer. When the same tree is painted into the same
// buffer again, most of that frame is usually still right: a keystroke changes one input, a
// timer one label. Instead of clearing the buffer and drawing every node again, Paint then works
// out which cells can differ (the damage), blanks just those, and draws the frame as usual with
// drawing clipped to them. Rows outside the damage are never marked dirty, so the diff renderer
// does not look at them either: paint and diff cost follow what changed on screen, not the
// size of the screen.
//
// A cell can only differ where a node that changed draws, or drew. So every node records
// where it drew in the last frame (paintedRect, paintedOwn), and three things mark a node as
// changed:
//
//   - MarkDirty / MarkPaintDirty: its own appearance, its scroll offset or the order of its
//     children changed (paintChanged). Everything inside its rect is repainted, because its
//     place in the paint order may have changed with it;
//   - layout: its geometry or clip may have changed. It is compared with its record, and what
//     it draws itself is repainted where it was and where it is now;
//   - detaching it: the cells its subtree drew are remembered on the tree root (paintOrphans)
//     and its records are dropped (paintFresh), so it is drawn from scratch wherever it is
//     attached next.
//
// The damage is the union of these rectangles. Repainting one draws every node that intersects
// it, in paint order, so overlap, z-order and translucency come out exactly as in a full paint;
// nodes that do not intersect it are pruned by the clip. The paintPending flag leads from each
// root down to the changed nodes, so finding them costs no more than the layout pass that came
// before.
//
// Two things reach across the edge of a damage rectangle, and term.Buffer reports both when the
// rectangle has been repainted (EndRegion): a wide glyph drawn across it, and a canvas that read
// cells outside it. The rectangle is then repainted larger.

// paintFrame describes the frame the last Paint of a tree root left in a buffer.
type paintFrame struct {
	buf    *term.Buffer
	token  uint64 // buf.Retain token of that frame
	w, h   int
	baseBG style.Color
	caps   term.Capabilities
	cursor term.CursorState
	// cursorRequests is how many nodes asked for the hardware cursor in that frame where it
	// could be seen (cursor is the one drawn last).
	cursorRequests int
	overlays       []*Node   // overlay roots painted, in paint order
	highlight      term.Rect // DevTools highlight painted on top

	ordered []*Node     // scratch: this frame's overlays in paint order
	damage  []term.Rect // scratch: the cells this frame has to repaint
}

const (
	// maxDamageRects bounds the damage list while it is collected; beyond it the list is
	// collapsed into its bounding box.
	maxDamageRects = 24
	// maxRegionAttempts is how often one damage rectangle is repainted larger (see
	// term.Buffer.EndRegion) before the frame is painted in full instead.
	maxRegionAttempts = 4
	// maxDamagePasses is the number of separate rectangles a frame repaints at most. Every
	// pass walks the tree (pruned by the clip) and calls the canvases it touches, so a frame
	// with more scattered changes than this merges the nearest ones.
	maxDamagePasses = 12
	// damagePassCost is what one more repaint pass is taken to cost, in cells of painting.
	damagePassCost = 48
)

// paintState says what happened to a node itself since it was last painted.
type paintState uint8

const (
	paintClean   paintState = iota // nothing, as far as the node itself knows
	paintChanged                   // its appearance, scroll offset or the order of its children changed
	paintFresh                     // it has not been painted where it is now: new, or detached since
)

func (n *Node) markPaintChanged() {
	if n.paintState == paintClean {
		n.paintState = paintChanged
	}
}

// The MATRIX_PAINT environment variable overrides how frames are painted, for tracking down a
// suspected stale cell without rebuilding the application:
//
//	MATRIX_PAINT=full    every frame is painted from scratch, as if nothing were retained
//	MATRIX_PAINT=verify  every incrementally painted frame is compared with a paint from scratch
//	                     of the same tree; the first cell that differs panics with the damage
//	                     that was repainted (useful for a whole test run)
var (
	paintAlwaysFull = os.Getenv("MATRIX_PAINT") == "full"
	paintVerify     = os.Getenv("MATRIX_PAINT") == "verify"
)

// isLayer reports whether n is drawn through an offscreen surface of its own.
func isLayer(n *Node) bool {
	return n.Style.Layer && (!n.Style.BG.IsSet() || n.Style.BG.IsOpaque())
}

func clipsChildren(n *Node) bool {
	return n.Style.Overflow == style.OverflowHidden || n.Style.Overflow == style.OverflowScroll
}

// drawsItself reports whether paintNode draws anything for n itself, as opposed to only for its
// children: a plain container without background, border or shadow does not. A node that asks
// for the hardware cursor counts as drawing, so that it is visited whenever its place is
// repainted.
func drawsItself(n *Node) bool {
	return n.Kind != KindBox || n.Style.BG.IsSet() || n.Style.Border != style.BorderNone ||
		n.Style.Shadow || n.Style.Layer || n.Cursor.Active
}

// forgetPainted is called when child leaves n. The cells its subtree drew in the last frame are
// handed to the root of n's tree, which repaints them with whatever is there now; and the
// subtree forgets where it drew, so that it is drawn from scratch wherever it is attached next.
func (n *Node) forgetPainted(child *Node) {
	root := n
	for root.Parent != nil {
		root = root.Parent
	}
	root.paintOrphans = forgetSubtree(child, root.paintOrphans)
	if len(root.paintOrphans) > maxDamageRects {
		root.paintOrphans = append(root.paintOrphans[:0], boundingRect(root.paintOrphans))
	}
}

func forgetSubtree(n *Node, out []term.Rect) []term.Rect {
	if n == nil {
		return out
	}
	if !n.paintedOwn.Empty() {
		out = append(out, n.paintedOwn)
	}
	n.paintedOwn, n.paintedRect = term.Rect{}, term.Rect{}
	n.paintPending, n.paintState = true, paintFresh
	if len(n.paintOrphans) > 0 {
		out = append(out, n.paintOrphans...)
		n.paintOrphans = n.paintOrphans[:0]
	}
	for _, ch := range n.Children {
		out = forgetSubtree(ch, out)
	}
	return out
}

func boundingRect(rects []term.Rect) term.Rect {
	var u term.Rect
	for _, r := range rects {
		u = unionRect(u, r)
	}
	return u
}

func unionRect(a, b term.Rect) term.Rect {
	if a.Empty() {
		return b
	}
	if b.Empty() {
		return a
	}
	x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
	x1, y1 := max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
	return term.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// damageList collects the cells a frame has to repaint.
type damageList struct {
	rects []term.Rect
}

func (d *damageList) add(r term.Rect) {
	if r.Empty() {
		return
	}
	if k := len(d.rects); k > 0 {
		// Most rectangles come in runs that belong together: a child inside its changed
		// parent, the rows of a list one below the other. Fold those into the rectangle added
		// just before, which keeps the list short without any search.
		last := &d.rects[k-1]
		u := unionRect(*last, r)
		if u == *last {
			return
		}
		if u.W*u.H <= last.W*last.H+r.W*r.H {
			*last = u // one contains the other, or they tile their bounding box exactly
			return
		}
	}
	if len(d.rects) >= maxDamageRects {
		d.rects = append(d.rects[:0], boundingRect(d.rects))
	}
	d.rects = append(d.rects, r)
}

func (d *damageList) addAll(rects []term.Rect) {
	for _, r := range rects {
		d.add(r)
	}
}

// forget adds everything the subtree under n drew in the last frame and drops its records.
func (d *damageList) forget(n *Node) {
	d.rects = forgetSubtree(n, d.rects)
	if len(d.rects) > maxDamageRects {
		d.rects = append(d.rects[:0], boundingRect(d.rects))
	}
}

// collectTree brings the paint records of the tree under root up to date and adds the cells
// that have to be repainted because of what changed in it.
func (d *damageList) collectTree(root *Node, viewport term.Rect) {
	if root == nil {
		return
	}
	if len(root.paintOrphans) > 0 {
		d.addAll(root.paintOrphans)
		root.paintOrphans = root.paintOrphans[:0]
	}
	if root.paintPending {
		d.visit(root, viewport)
	}
}

// visit compares n with the record of where it drew in the last frame, adds the difference to
// the damage, and descends into the children that are flagged. clip is the clip paintNode
// draws n under.
func (d *damageList) visit(n *Node, clip term.Rect) {
	n.paintPending = false
	state := n.paintState
	n.paintState = paintClean

	// full is every cell n's rect (and shadow) covers; drawn is what n itself draws there.
	full := paintExtent(n).Intersect(clip)
	drawn := full
	if !drawsItself(n) {
		drawn = term.Rect{}
	}
	layer := isLayer(n)
	switch {
	case state == paintFresh:
		// Never painted where it is now: nothing to erase, and its descendants are as new as
		// it is, so each adds what it draws.
		d.add(drawn)
	case state == paintChanged || (layer && n.PaintDirty):
		// Its look changed, or its place in the paint order (its z-index, the order of its
		// children): everything it holds is drawn again, and what it used to draw is erased.
		d.add(n.paintedOwn)
		d.add(full)
	case n.Rect != n.paintedRect || drawn != n.paintedOwn:
		// Moved, resized or clipped differently. A container that draws nothing itself changes
		// no cell by moving: its descendants moved with it and are compared one by one.
		d.add(n.paintedOwn)
		d.add(drawn)
	}
	n.paintedRect, n.paintedOwn = n.Rect, drawn
	if layer {
		// Drawn as one unit from its own surface, which also clips its content to the node's
		// rect: what is inside has no screen record. If the node has only just become a layer,
		// whatever its descendants drew themselves (possibly outside it) is given up.
		if state == paintChanged {
			for _, ch := range n.Children {
				d.forget(ch)
			}
		}
		return
	}

	childClip := clip
	if clipsChildren(n) {
		childClip = clip.Intersect(n.ContentRect)
	}
	for _, ch := range n.Children {
		if ch != nil && ch.paintPending {
			d.visit(ch, childClip)
		}
	}
	if state == paintChanged && n.childOverflow {
		// n's own extent covers the descendants inside it; the ones that draw outside it are
		// added here, since their place in the paint order may have changed with n.
		for _, ch := range n.Children {
			d.addOverflowing(ch)
		}
	}
}

// addOverflowing adds what the subtree under n drew in the last frame, stopping at nodes whose
// own extent bounds everything below them.
func (d *damageList) addOverflowing(n *Node) {
	if n == nil {
		return
	}
	d.add(n.paintedOwn)
	if isLayer(n) || clipsChildren(n) || !n.childOverflow {
		return
	}
	for _, ch := range n.Children {
		d.addOverflowing(ch)
	}
}

// mergeDamage clips the collected rectangles to the viewport and merges the ones that are
// cheaper to repaint together than apart, down to at most maxDamagePasses. Repainting a
// rectangle costs its area plus a walk of the tree (damagePassCost, in cells), so two
// rectangles are merged when their bounding box is no larger than the two together plus one
// such walk: overlapping ones always, distant ones never.
func mergeDamage(rects []term.Rect, viewport term.Rect) []term.Rect {
	out := rects[:0]
	for _, r := range rects {
		if r = r.Intersect(viewport); !r.Empty() {
			out = append(out, r)
		}
	}
	area := func(r term.Rect) int { return r.W * r.H }
	// A few sweeps settle everything that is worth merging; the list is short (maxDamageRects).
	for sweep := 0; sweep < 4; sweep++ {
		merged := false
		for i := 0; i < len(out); i++ {
			for j := i + 1; j < len(out); {
				if u := unionRect(out[i], out[j]); area(u) <= area(out[i])+area(out[j])+damagePassCost {
					out[i] = u
					out[j] = out[len(out)-1]
					out = out[:len(out)-1]
					merged = true
					continue
				}
				j++
			}
		}
		if !merged {
			break
		}
	}
	for len(out) > maxDamagePasses {
		bi, bj, best := 0, 1, -1
		for i := 0; i < len(out); i++ {
			for j := i + 1; j < len(out); j++ {
				if extra := area(unionRect(out[i], out[j])) - area(out[i]) - area(out[j]); best < 0 || extra < best {
					bi, bj, best = i, j, extra
				}
			}
		}
		out[bi] = unionRect(out[bi], out[bj])
		out[bj] = out[len(out)-1]
		out = out[:len(out)-1]
	}
	return out
}

// paintDamage repaints the damaged cells of the retained frame in buf. It returns false when the
// frame is better (or has to be) painted in full: most of the screen changed, a canvas placed a
// native image, or the hardware cursor cannot be decided from the repainted regions alone.
func paintDamage(root *Node, overlays []*Node, buf *term.Buffer, baseBG style.Color, highlight term.Rect, fr *paintFrame, res *PaintResult) bool {
	viewport := term.Rect{W: buf.Width, H: buf.Height}
	fr.damage = mergeDamage(fr.damage, viewport)
	rects := fr.damage
	if len(rects) == 0 {
		// Nothing on screen changed: the frame in buf is this frame.
		res.Cursor, res.cursorRequests = fr.cursor, fr.cursorRequests
		return true
	}
	total := 0
	for _, r := range rects {
		total += r.W * r.H
	}
	if total*2 > viewport.W*viewport.H {
		return false
	}

	if fr.cursorRequests > 1 {
		// More than one node asks for the hardware cursor, and all but the one drawn last are
		// hidden behind it: which of them shows after a change is a question of paint order,
		// which only a full paint answers.
		return false
	}
	prev := fr.cursor
	prevRepainted := false
	var found term.CursorState
	requests, regionsWithCursor := 0, 0
	for i := range rects {
		r := rects[i]
		for attempt := 0; ; attempt++ {
			r = buf.BeginRegion(r, baseBG)
			var pass PaintResult
			paintNode(root, buf, &pass, false)
			for _, p := range overlays {
				paintNode(p, buf, &pass, false)
			}
			paintHighlight(buf, highlight)
			grow := buf.EndRegion()
			if len(buf.Images) > 0 {
				return false
			}
			if grow.Empty() {
				res.LayerHits += pass.LayerHits
				res.LayerRepaints += pass.LayerRepaints
				if pass.cursorRequests > 0 {
					found = pass.Cursor
					requests += pass.cursorRequests
					regionsWithCursor++
				}
				break
			}
			// The region could not be repainted on its own: a wide glyph crosses its edge, or a
			// canvas looked at cells outside it. Repaint the larger region the buffer asks for;
			// should that keep growing, give the frame to a full paint.
			if attempt == maxRegionAttempts {
				return false
			}
			r = grow
		}
		rects[i] = r
		res.CellsPainted += r.W * r.H
		if prev.Visible && r.Contains(prev.X, prev.Y) {
			prevRepainted = true
		}
	}

	// At most one node asked for the cursor in the last frame (prev, if it is visible). Every
	// request that is new, moved or gone belongs to a node that changed, and so lies in a
	// repainted region.
	switch {
	case regionsWithCursor > 1:
		return false // requests in separate regions: their paint order is not known here
	case !prev.Visible || prevRepainted:
		// Every request there is was drawn in this frame's one region with requests; the last
		// one drawn wins, as in a full paint.
		res.Cursor = found
		res.cursorRequests = requests
	case requests == 0:
		res.Cursor = prev
		res.cursorRequests = 1
	default:
		// The node that had the cursor was not drawn and another one asks for it now.
		return false
	}
	return true
}

// verifyRetainedPaint checks an incrementally painted frame against a full paint of the same
// tree and panics on the first difference (see paintVerify).
func verifyRetainedPaint(root *Node, overlays []*Node, buf *term.Buffer, baseBG style.Color, highlight term.Rect, got PaintResult, damage []term.Rect) {
	ref := term.NewBuffer(buf.Width, buf.Height)
	ref.Caps = buf.Caps
	ref.Clear(baseBG)
	var want PaintResult
	paintNode(root, ref, &want, false)
	for _, p := range overlays {
		paintNode(p, ref, &want, false)
	}
	paintHighlight(ref, highlight)
	if len(ref.Images) > 0 {
		return // image frames are never painted incrementally
	}
	for i := range ref.Cells {
		a, b := buf.Cells[i], ref.Cells[i]
		linkA, linkB := buf.LinkURL(a.LinkID), ref.LinkURL(b.LinkID)
		a.LinkID, b.LinkID = 0, 0
		if !a.Equal(b) || linkA != linkB {
			panic(fmt.Sprintf("layout: incremental paint differs from a full paint at cell (%d,%d): have %+v link %q, want %+v link %q; damage %v",
				i%buf.Width, i/buf.Width, a, linkA, b, linkB, damage))
		}
	}
	if got.Cursor != want.Cursor {
		panic(fmt.Sprintf("layout: incremental paint places the cursor at %+v, a full paint at %+v; damage %v", got.Cursor, want.Cursor, damage))
	}
}

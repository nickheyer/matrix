package layout

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// PaintResult carries auxiliary info discovered during painting (such as hardware cursor placement
// and composited offscreen layer cache statistics).
type PaintResult struct {
	Cursor        term.CursorState
	LayerHits     int
	LayerRepaints int
	// Incremental reports that the frame was produced by repainting the damaged regions of the
	// previous frame instead of painting from scratch.
	Incremental bool
	// CellsPainted is the number of cells the frame repainted: every cell of the buffer for a
	// paint from scratch, the area of the damaged regions for an incremental one (0 when nothing
	// on screen changed).
	CellsPainted int

	cursorRequests int // nodes that asked for the hardware cursor where it can be seen
}

// Paint renders the root layout tree and all Portal overlay trees into buf, respecting z-index,
// overflow clipping, alpha compositing, offscreen layer surfaces, borders, drop shadows, and gradients.
//
// buf is left holding the complete frame. When the same root is painted into the same buffer
// again and nobody has cleared, resized or (ExternalDirty) scribbled all over it in between,
// Paint repaints only the cells that can have changed and marks only their rows dirty; see
// damage.go. Rectangles that were drawn over the frame and declared with
// [term.Buffer.Invalidate] count as changed. The frame it produces is always the one a paint
// from scratch would produce.
func Paint(root *Node, portals []*Node, buf *term.Buffer, baseBG style.Color, highlight *term.Rect) PaintResult {
	var res PaintResult
	var hl term.Rect
	if highlight != nil {
		hl = *highlight
	}
	if root == nil {
		buf.Clear(baseBG)
		paintOverlays(nil, orderOverlays(nil, portals), buf, &res)
		paintHighlight(buf, hl)
		return res
	}

	fr := root.frame
	if fr == nil {
		fr = &paintFrame{}
		root.frame = fr
	}
	fr.ordered = orderOverlays(fr.ordered[:0], portals)
	overlays := fr.ordered

	// Bring the record of where every node draws up to date and collect what changed since
	// the last frame. This happens whether or not the frame can be painted incrementally: the
	// records describe the tree, not the buffer.
	viewport := term.Rect{W: buf.Width, H: buf.Height}
	d := damageList{rects: fr.damage[:0]}
	d.collectTree(root, viewport)
	if !slices.Equal(fr.overlays, overlays) {
		// Overlays came, went or changed their order: everything the previous ones drew is
		// repainted, and each current one is drawn from scratch.
		for _, p := range fr.overlays {
			d.forget(p)
		}
	}
	for _, p := range overlays {
		d.collectTree(p, viewport)
	}
	if hl != fr.highlight {
		d.add(fr.highlight)
		d.add(hl)
	}
	// What was drawn over the finished frame since (the overflow tooltip) is painted over.
	d.addAll(buf.Invalidated())
	fr.damage = d.rects

	incremental := !paintAlwaysFull && fr.buf == buf && buf.Retained(fr.token) && !buf.ExternalDirty &&
		fr.w == buf.Width && fr.h == buf.Height && fr.baseBG == baseBG && fr.caps == buf.Caps &&
		len(buf.Images) == 0 && !root.Style.Layer
	if incremental {
		incremental = paintDamage(root, overlays, buf, baseBG, hl, fr, &res)
	}
	if incremental {
		res.Incremental = true
		// The root layer and its overlay bookkeeping describe an older frame now.
		root.lastCompositeBuf = nil
		root.lastOverlayRects = root.lastOverlayRects[:0]
		root.layerBuf = nil
		if paintVerify {
			verifyRetainedPaint(root, overlays, buf, baseBG, hl, res, fr.damage)
		}
	} else {
		res = PaintResult{CellsPainted: buf.Width * buf.Height}
		paintFull(root, overlays, buf, baseBG, hl, &res)
	}

	fr.buf, fr.w, fr.h, fr.baseBG, fr.caps = buf, buf.Width, buf.Height, baseBG, buf.Caps
	fr.cursor, fr.cursorRequests = res.Cursor, res.cursorRequests
	fr.highlight = hl
	kept := len(fr.overlays)
	fr.overlays = append(fr.overlays[:0], overlays...)
	if len(fr.overlays) < kept {
		clear(fr.overlays[len(fr.overlays):kept])
	}
	clear(fr.ordered)
	fr.token = buf.Retain()
	return res
}

// orderOverlays appends the overlay roots to dst in paint order: by z-index, ties in tree order.
func orderOverlays(dst, portals []*Node) []*Node {
	for _, p := range portals {
		if p != nil {
			dst = append(dst, p)
		}
	}
	slices.SortStableFunc(dst, func(a, b *Node) int {
		return cmp.Compare(a.Style.ZIndex, b.Style.ZIndex)
	})
	return dst
}

// paintFull paints the whole frame from scratch.
func paintFull(root *Node, overlays []*Node, buf *term.Buffer, baseBG style.Color, highlight term.Rect, res *PaintResult) {
	// With native pixel images on screen the root tree is composited through its offscreen
	// layer below floating overlays (or when Style.Layer opts in): an overlay that moves or
	// changes then never makes the images underneath be drawn or uploaded again. Frames
	// without images do not need it; they repaint only their damage.
	images := len(buf.Images) > 0 || (root.layerBuf != nil && len(root.layerBuf.Images) > 0)
	rootLayer := (root.Style.Layer || (len(overlays) > 0 && images)) &&
		root.Rect.W == buf.Width && root.Rect.H == buf.Height && root.Rect.X == 0 && root.Rect.Y == 0
	if rootLayer {
		paintRootLayerSurface(root, buf, res, baseBG)
	} else {
		root.lastCompositeBuf = nil
		root.lastOverlayRects = root.lastOverlayRects[:0]
		if !root.Style.Layer {
			root.layerBuf = nil
		}
		buf.Clear(baseBG)
		paintNode(root, buf, res, false)
	}

	var curOverlays []term.Rect
	if rootLayer {
		curOverlays = root.lastOverlayRects[:0]
	}
	paintOverlays(&curOverlays, overlays, buf, res)
	if !highlight.Empty() {
		paintHighlight(buf, highlight)
		curOverlays = append(curOverlays, highlight)
	}
	if rootLayer {
		root.lastOverlayRects = curOverlays
	}
}

// paintOverlays paints the overlay roots (already in paint order) over what is in buf. When
// bounds is not nil the cells each one draws are appended to it.
func paintOverlays(bounds *[]term.Rect, overlays []*Node, buf *term.Buffer, res *PaintResult) {
	for _, p := range overlays {
		if len(buf.Images) > 0 {
			occludeOverlayTree(buf, p)
		}
		paintNode(p, buf, res, false)
		if bounds != nil {
			collectOverlayBounds(p, buf.Clip(), term.Rect{}, bounds)
		}
	}
}

// paintHighlight draws the DevTools live bounding-box highlight.
func paintHighlight(buf *term.Buffer, r term.Rect) {
	if r.Empty() {
		return
	}
	hlBG := style.RGBA(122, 162, 247, 70)
	hlFG := style.RGB(122, 162, 247)
	buf.FillRect(r, hlBG, 0)
	occludeBorderEdges(buf, r, style.BorderAll, buf.Clip())
	buf.DrawBorder(r, style.BorderSingle, style.BorderAll, hlFG, style.NoColor, "", style.TextLeft, hlFG)
}

// collectOverlayBounds appends rects covering every cell paintNode draws for the overlay subtree n
// (each drawing node's rect plus its drop shadow, clipped exactly as paint clips it), so the next
// frame can restore all of them from the root layer. A rect already inside the enclosing drawn
// rect (covered) is skipped, which keeps the list to one rect per overlay in the common case.
func collectOverlayBounds(n *Node, clip, covered term.Rect, out *[]term.Rect) {
	if n == nil || (n.Rect.Empty() && !n.childOverflow) {
		return
	}
	if paintExtent(n).Intersect(clip).Empty() && !n.childOverflow {
		return // paintNode skips the whole subtree
	}
	layer := n.Style.Layer && (!n.Style.BG.IsSet() || n.Style.BG.IsOpaque())
	if layer || n.Style.BG.IsSet() || n.Style.Border != style.BorderNone || n.Style.Shadow || n.Kind != KindBox {
		if vis := paintExtent(n).Intersect(clip); !vis.Empty() && vis.Intersect(covered) != vis {
			*out = append(*out, vis)
			covered = vis
		}
	}
	if layer || n.Kind != KindBox {
		return // an offscreen layer (and text/canvas content) never draws outside n.Rect
	}
	if n.Style.Overflow == style.OverflowHidden || n.Style.Overflow == style.OverflowScroll {
		clip = clip.Intersect(n.ContentRect)
	}
	for _, ch := range n.Children {
		collectOverlayBounds(ch, clip, covered, out)
	}
}

func paintRootLayerSurface(root *Node, buf *term.Buffer, res *PaintResult, baseBG style.Color) bool {
	// Discard previous frame's native image placements (e.g. from Portal overlays)
	// before compositing the clean root layer; root's own images are re-blitted below.
	if len(buf.Images) > 0 {
		clear(buf.Images)
		buf.Images = buf.Images[:0]
	}

	valid := !root.PaintDirty &&
		root.layerBuf != nil &&
		root.layerW == root.Rect.W &&
		root.layerH == root.Rect.H &&
		root.layerBuf.Caps == buf.Caps &&
		root.layerBaseBG == baseBG

	// Incremental damage-rect path: root is clean and buf already holds root.layerBuf from the
	// previous frame -> restore ONLY the rects covered by previous overlays and leave all other
	// rows clean so DiffEncode skips them in O(1)!
	if valid && !buf.ExternalDirty && root.lastCompositeBuf == buf && len(root.layerBuf.Images) == 0 {
		res.LayerHits++
		for _, r := range root.lastOverlayRects {
			buf.BlitRect(root.layerBuf, r)
		}
		for _, r := range buf.Invalidated() {
			buf.BlitRect(root.layerBuf, r)
		}
		if root.layerCursor.Visible && buf.Clip().Contains(root.layerCursor.X, root.layerCursor.Y) {
			res.Cursor = root.layerCursor
			res.cursorRequests++
		}
		return true
	}

	// Full root composite (either root repainted or buf had external mutations like PaintFlashing/Resize).
	paintLayerSurface(root, buf, res, true, baseBG)
	buf.ExternalDirty = false
	root.lastCompositeBuf = buf
	return true
}

// occludeOverlayTree clips underlying native Kitty/Sixel placements around opaque boxes,
// border edges, non-empty text, and canvases in a Portal overlay while skipping translucent
// backdrop scrims (which alpha-tint underlying native pixel images in-place via FillRect).
// A canvas with a CanvasOcclude callback narrows the clipped region to the cells it reports.
func occludeOverlayTree(buf *term.Buffer, n *Node) {
	if n == nil || len(buf.Images) == 0 || (n.Rect.Empty() && !n.childOverflow) {
		return
	}
	vis := n.Rect.Intersect(n.ClipRect)
	if !vis.Empty() {
		opaqueBG := n.Style.BG.IsSet() && n.Style.BG.IsOpaque()
		switch {
		case n.Kind == KindCanvas && n.CanvasOcclude != nil && !opaqueBG:
			// The canvas knows which of its cells are opaque (e.g. everything inside a soft
			// translucent shadow margin): only those hide the Kitty images beneath, which blend
			// per pixel under the margin. Sixel pixels cannot blend and are emitted after the
			// cells, so they would paint over the margin: cut them under the whole rect.
			own := n.CanvasOcclude(buf, n.ContentRect).Intersect(vis)
			buf.OccludeProtocolImagesInRect(vis, graphics.ModeSixel)
			if !own.Empty() {
				buf.OccludeProtocolImagesInRect(own, graphics.ModeKitty)
			}
		case opaqueBG || n.Kind == KindCanvas || (n.Kind == KindText && n.Text != ""):
			buf.OccludeImagesInRect(vis)
		case n.Style.Border != style.BorderNone:
			occludeBorderEdges(buf, n.Rect, n.Style.BorderSides, vis)
		}
	}
	for _, ch := range n.Children {
		occludeOverlayTree(buf, ch)
	}
}

// occludeBorderEdges cuts native image placements out from under the border glyphs of the box
// r, as far as they lie inside clip. The cells are exactly those term.Buffer.DrawBorder draws
// into: the top row, the bottom row of a box more than one row high, and the vertical edges
// over the rows in between - which reach the first or last row of the box where it has no top
// or bottom border, and exist in a box of one or two rows as well. r is the whole box: its
// edges are where the border is, also when only part of the box is visible.
func occludeBorderEdges(buf *term.Buffer, r term.Rect, sides style.BorderSides, clip term.Rect) {
	if buf == nil || len(buf.Images) == 0 || r.Empty() {
		return
	}
	cut := func(e term.Rect) {
		if e = e.Intersect(clip); !e.Empty() {
			buf.OccludeImagesInRect(e)
		}
	}
	x1, y1 := r.X+r.W-1, r.Y+r.H-1
	startY, endY := r.Y, y1
	if sides.HasTop() {
		cut(term.Rect{X: r.X, Y: r.Y, W: r.W, H: 1})
		startY++
	}
	if sides.HasBottom() {
		if y1 > r.Y {
			cut(term.Rect{X: r.X, Y: y1, W: r.W, H: 1})
		}
		endY--
	}
	if endY < startY {
		return
	}
	if sides.HasLeft() {
		cut(term.Rect{X: r.X, Y: startY, W: 1, H: endY - startY + 1})
	}
	if sides.HasRight() && x1 > r.X {
		cut(term.Rect{X: x1, Y: startY, W: 1, H: endY - startY + 1})
	}
}

func paintLayerSurface(n *Node, buf *term.Buffer, res *PaintResult, isRoot bool, baseBG style.Color) {
	if n == nil || n.Rect.Empty() {
		return
	}
	// Nothing of the layer lies inside the clip (a layer draws nothing outside its own rect
	// and shadow): neither its surface nor the blit is needed. A z-index makes no difference
	// to that - it orders a node among its siblings, it does not move it.
	if !isRoot && paintExtent(n).Intersect(buf.Clip()).Empty() {
		return
	}

	// Draw drop shadow onto destination buffer before blitting so it alpha-blends with the live backdrop.
	if !isRoot && n.Style.Shadow {
		sc := n.Style.ShadowColor
		if !sc.IsSet() {
			sc = style.RGBA(0, 0, 0, 140)
		}
		buf.DrawShadow(n.Rect, sc)
	}

	valid := !n.PaintDirty &&
		n.layerBuf != nil &&
		n.layerW == n.Rect.W &&
		n.layerH == n.Rect.H &&
		n.layerBuf.Caps == buf.Caps &&
		(!isRoot || n.layerBaseBG == baseBG)

	if valid {
		res.LayerHits++
	} else {
		res.LayerRepaints++
		if n.layerBuf == nil {
			n.layerBuf = term.NewBuffer(n.Rect.W, n.Rect.H)
		} else if n.layerBuf.Width != n.Rect.W || n.layerBuf.Height != n.Rect.H {
			n.layerBuf.Resize(n.Rect.W, n.Rect.H)
		}
		n.layerBuf.Caps = buf.Caps
		if isRoot {
			n.layerBuf.Clear(baseBG)
		} else {
			n.layerBuf.ClearTransparent()
		}

		ox, oy := n.Rect.X, n.Rect.Y
		if ox != 0 || oy != 0 {
			offsetSubtreeGeometry(n, -ox, -oy)
		}
		var layerRes PaintResult
		paintNode(n, n.layerBuf, &layerRes, true)
		if ox != 0 || oy != 0 {
			offsetSubtreeGeometry(n, ox, oy)
		}
		res.LayerHits += layerRes.LayerHits
		res.LayerRepaints += layerRes.LayerRepaints

		n.layerW = n.Rect.W
		n.layerH = n.Rect.H
		n.layerBaseBG = baseBG
		n.layerCursor = layerRes.Cursor
		n.PaintDirty = false
	}

	buf.Blit(n.layerBuf, n.Rect.X, n.Rect.Y)

	if n.layerCursor.Visible {
		cx := n.layerCursor.X + n.Rect.X
		cy := n.layerCursor.Y + n.Rect.Y
		if buf.Clip().Contains(cx, cy) {
			res.Cursor = term.CursorState{
				X:       cx,
				Y:       cy,
				Visible: true,
				Shape:   n.layerCursor.Shape,
			}
			res.cursorRequests++
		}
	}
}

// paintExtent is the box paintNode may draw n itself into: its rect plus the drop shadow
// (DrawShadow covers the column right of and the row below the rect).
func paintExtent(n *Node) term.Rect {
	r := n.Rect
	if n.Style.Shadow && !r.Empty() {
		r.W++
		r.H++
	}
	return r
}

// updateChildOverflow recomputes n.childOverflow from n's children. Paint and hit-testing prune a
// subtree on n's own rect unless a descendant draws outside it, which only an overflow-visible
// node allows. Relative geometry only, so the flag (and every offscreen layer painted with it)
// does not depend on where n sits on screen; anything that moves a child relative to n (layout,
// a sticky offset) must call it again.
func updateChildOverflow(n *Node) {
	n.childOverflow = false
	if n.Style.Overflow == style.OverflowHidden || n.Style.Overflow == style.OverflowScroll {
		return
	}
	for _, ch := range n.Children {
		if ext := paintExtent(ch); ch.childOverflow || (!ext.Empty() && ext.Intersect(n.Rect) != ext) {
			n.childOverflow = true
			return
		}
	}
}

func offsetSubtreeGeometry(n *Node, dx, dy int) {
	if n == nil {
		return
	}
	n.Rect.X += dx
	n.Rect.Y += dy
	n.ContentRect.X += dx
	n.ContentRect.Y += dy
	n.ClipRect.X += dx
	n.ClipRect.Y += dy
	for _, ch := range n.Children {
		offsetSubtreeGeometry(ch, dx, dy)
	}
}

func paintNode(n *Node, buf *term.Buffer, res *PaintResult, skipLayer bool) {
	if n == nil {
		return
	}
	// A node that is empty or entirely clipped draws nothing itself, but children overflowing it
	// (childOverflow) can still be visible.
	if n.Rect.Empty() && !n.childOverflow {
		return
	}
	if !skipLayer && n.Style.Layer && (!n.Style.BG.IsSet() || n.Style.BG.IsOpaque()) {
		paintLayerSurface(n, buf, res, false, style.NoColor)
		return
	}
	// Entirely outside the clip, with no descendant drawing outside n: nothing to paint. This
	// is what keeps an incremental paint proportional to its damage, so it must hold for every
	// node - one with a z-index included (its canvas would otherwise be drawn again by every
	// paint of any region of the screen).
	if paintExtent(n).Intersect(buf.Clip()).Empty() && !n.childOverflow {
		return
	}

	// Draw drop shadow beneath elevated box if requested (already drawn on parent when skipLayer).
	if n.Style.Shadow && !skipLayer {
		sc := n.Style.ShadowColor
		if !sc.IsSet() {
			sc = style.RGBA(0, 0, 0, 140)
		}
		buf.DrawShadow(n.Rect, sc)
	}

	// Fill background (supports translucent alpha overlays!).
	if n.Style.BG.IsSet() {
		if !n.Style.BG.IsOpaque() {
			buf.FillRect(n.Rect, n.Style.BG, 0)
		} else {
			buf.FillRect(n.Rect, n.Style.BG, ' ')
		}
	}

	// Draw border + embedded border title.
	if n.Style.Border != style.BorderNone {
		bfg := n.Style.BorderColor
		if !bfg.IsSet() {
			bfg = n.Style.FG
		}
		if !bfg.IsSet() {
			bfg = style.Default
		}
		titleFG := n.Style.FG
		if !titleFG.IsSet() {
			titleFG = bfg
		}
		buf.DrawBorder(
			n.Rect,
			n.Style.Border,
			n.Style.BorderSides,
			bfg,
			style.NoColor,
			n.Style.BorderTitle,
			n.Style.BorderTitleAlign,
			titleFG,
		)
	}

	// Record hardware cursor request if active on this node.
	if n.Cursor.Active {
		cx := n.ContentRect.X + n.Cursor.X
		cy := n.ContentRect.Y + n.Cursor.Y
		if buf.Clip().Contains(cx, cy) && n.ContentRect.Contains(cx, cy) {
			res.Cursor = term.CursorState{
				X:       cx,
				Y:       cy,
				Visible: true,
				Shape:   n.Cursor.Shape,
			}
			res.cursorRequests++
		}
	}

	// Push clip for content area when Overflow is Hidden/Scroll or for Text/Canvas.
	pushedClip := false
	if n.Style.Overflow == style.OverflowHidden || n.Style.Overflow == style.OverflowScroll || n.Kind != KindBox {
		buf.PushClip(n.ContentRect)
		pushedClip = true
	}

	switch n.Kind {
	case KindText:
		paintText(n, buf)
	case KindCanvas:
		if n.CanvasDraw != nil && !n.ContentRect.Empty() {
			n.CanvasDraw(buf, n.ContentRect)
		}
	case KindBox:
		paintChildren(n, buf, res)
	}

	if pushedClip {
		buf.PopClip()
	}
}

func paintText(n *Node, buf *term.Buffer) {
	n.Truncated = false
	cr := n.ContentRect
	if cr.Empty() || n.Text == "" {
		return
	}
	text := n.DisplayText()
	fg := n.Style.FG
	if !fg.IsSet() {
		fg = style.Default
	}
	hasGrad := n.Style.GradientFrom.IsSet() && n.Style.GradientTo.IsSet()

	drawLine := func(y int, line string, lw int) {
		x := cr.X
		switch n.Style.TextAlign {
		case style.TextCenter:
			if lw < cr.W {
				x = cr.X + (cr.W-lw)/2
			}
		case style.TextRight:
			if lw < cr.W {
				x = cr.X + (cr.W - lw)
			}
		}
		if hasGrad {
			buf.DrawGradientText(x, y, cr.W, line, n.Style.GradientFrom, n.Style.GradientTo, style.NoColor, n.Style.UnderlineColor, n.Style.Attrs, n.Style.LinkURL)
		} else {
			buf.DrawText(x, y, cr.W, line, fg, style.NoColor, n.Style.UnderlineColor, n.Style.Attrs, n.Style.LinkURL)
		}
	}

	// Zero-allocation fast path for single-line text without newlines.
	if !strings.ContainsRune(text, '\n') {
		tw := term.StringWidth(text)
		if tw <= cr.W {
			drawLine(cr.Y, text, tw)
			return
		}
		if n.Style.TextWrap == style.WrapNone {
			n.Truncated = true
			drawLine(cr.Y, text, tw)
			return
		}
		if n.Style.TextWrap == style.WrapTruncate {
			n.Truncated = true
			line := term.Truncate(text, cr.W, "…")
			drawLine(cr.Y, line, term.StringWidth(line))
			return
		}
	}

	if (n.Style.TextWrap == style.WrapNone || n.Style.TextWrap == style.WrapTruncate) && widestLine(text) > cr.W {
		n.Truncated = true
	}

	lines := term.WrapText(text, cr.W, n.Style.TextWrap)
	vertClipped := len(lines) > cr.H
	if vertClipped {
		n.Truncated = true
	}
	for i, line := range lines {
		y := cr.Y + i
		if y >= cr.Y+cr.H {
			break
		}
		// Never silently chop vertically overflowing wrapped text: mark the final visible line with "…".
		if vertClipped && i == cr.H-1 && n.Style.TextWrap != style.WrapNone {
			line = appendEllipsis(line, cr.W)
		}
		drawLine(y, line, term.StringWidth(line))
	}
}

func appendEllipsis(line string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if maxW == 1 {
		return "…"
	}
	if term.StringWidth(line)+1 <= maxW {
		return line + "…"
	}
	return term.Truncate(line, maxW, "…")
}

// PaintOverflowTooltip renders a viewport-clamped, word-wrapped floating card showing the full
// text of a truncated KindText node anchored near anchor. It is drawn over a frame that [Paint]
// has finished and tells the buffer which cells it covered ([term.Buffer.Invalidate]), so the
// next Paint repaints just those.
func PaintOverflowTooltip(buf *term.Buffer, anchor term.Rect, text string, th *style.Theme) {
	if buf == nil || buf.Width < 10 || buf.Height < 4 || strings.TrimSpace(text) == "" {
		return
	}
	if th == nil {
		th = &style.TokyoNight
	}

	maxInnerW := min(64, max(8, buf.Width-6))
	lines := term.WrapText(text, maxInnerW, style.WrapWord)
	if len(lines) == 0 {
		return
	}
	maxInnerH := max(1, buf.Height-4)
	if len(lines) > maxInnerH {
		lines = lines[:maxInnerH]
		lines[maxInnerH-1] = appendEllipsis(lines[maxInnerH-1], maxInnerW)
	}

	contentW := 0
	for _, l := range lines {
		if w := term.StringWidth(l); w > contentW {
			contentW = w
		}
	}
	// Minimum width enough for crisp border title ("Full Text").
	boxW := min(buf.Width-2, max(contentW+4, 15))
	boxH := min(buf.Height-1, len(lines)+2)

	x := anchor.X
	if x+boxW > buf.Width-1 {
		x = buf.Width - 1 - boxW
	}
	if x < 1 {
		x = 1
	}

	// Prefer placing right below the truncated text; flip above if near the bottom edge.
	y := anchor.Y + max(1, anchor.H)
	if y+boxH > buf.Height-1 {
		above := anchor.Y - boxH
		if above >= 0 {
			y = above
		} else {
			y = max(0, buf.Height-boxH)
		}
	}

	box := term.Rect{X: x, Y: y, W: boxW, H: boxH}
	// The card is drawn over a finished frame: the next Paint repaints what it covers, the
	// shadow's column and row included.
	buf.Invalidate(term.Rect{X: box.X, Y: box.Y, W: box.W + 1, H: box.H + 1})
	buf.OccludeImagesInRect(box)
	buf.DrawShadow(box, th.Shadow)
	buf.FillRect(box, th.SurfaceOverlay, ' ')
	buf.DrawBorder(box, style.BorderRounded, style.BorderAll, th.BorderFocused, style.NoColor, "Full Text", style.TextLeft, th.Accent)

	innerW := max(1, boxW-4)
	for i, l := range lines {
		buf.DrawText(box.X+2, box.Y+1+i, innerW, l, th.TextPrimary, style.NoColor, style.NoColor, style.AttrNone, "")
	}
}

func paintChildren(parent *Node, buf *term.Buffer, res *PaintResult) {
	if len(parent.Children) == 0 {
		return
	}
	if !needsStackOrder(parent.Children) {
		for _, ch := range parent.Children {
			paintNode(ch, buf, res, false)
		}
		return
	}
	var backing [stackOrderInline]*Node
	for _, ch := range stackOrdered(parent.Children, &backing) {
		paintNode(ch, buf, res, false)
	}
}

// needsStackOrder reports whether children are painted in an order other than tree order:
// one of them has a z-index or is sticky.
func needsStackOrder(children []*Node) bool {
	for _, ch := range children {
		if ch.Style.ZIndex != 0 || ch.Style.Position == style.PositionSticky {
			return true
		}
	}
	return false
}

// stackOrderInline is the number of children that are put into paint order without
// allocating. Paint and hit-testing recurse, so the array lives once per level of the tree.
const stackOrderInline = 16

// stackOrdered returns children in paint order (compareStackOrder, ties in tree order) without
// touching the child list itself. Up to stackOrderInline children are ordered in backing, an
// array on the caller's stack, by insertion - stable, and with no closure or generic sort to
// make the array escape; longer lists are copied to the heap and sorted there.
func stackOrdered(children []*Node, backing *[stackOrderInline]*Node) []*Node {
	if len(children) > len(backing) {
		ordered := make([]*Node, len(children))
		copy(ordered, children)
		slices.SortStableFunc(ordered, compareStackOrder)
		return ordered
	}
	ordered := backing[:len(children)]
	for i, ch := range children {
		j := i
		for j > 0 && compareStackOrder(ordered[j-1], ch) > 0 {
			ordered[j] = ordered[j-1]
			j--
		}
		ordered[j] = ch
	}
	return ordered
}

func compareStackOrder(a, b *Node) int {
	if c := cmp.Compare(a.Style.ZIndex, b.Style.ZIndex); c != 0 {
		return c
	}
	// Per CSS Positioned Layout, PositionSticky paints above non-positioned normal-flow siblings.
	sa, sb := 0, 0
	if a.Style.Position == style.PositionSticky {
		sa = 1
	}
	if b.Style.Position == style.PositionSticky {
		sb = 1
	}
	return sa - sb
}

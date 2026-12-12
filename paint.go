package matrix

import (
	"cmp"
	"slices"
	"strings"
)

type paintResult struct {
	Cursor         cursorState
	LayerHits      int
	LayerRepaints  int
	Incremental    bool
	CanvasOnly     bool
	CellsPainted   int
	cursorRequests int
}

func paintTree(root *HostNode, portals []*HostNode, buf *Buffer, baseBG Color, highlight *Rect) paintResult {
	var res paintResult
	var hl Rect
	if highlight != nil {
		hl = *highlight
	}
	if root == nil {
		buf.Clear(baseBG)
		paintOverlays(nil, orderPortals(nil, portals), buf, &res)
		paintHighlight(buf, hl)
		return res
	}

	fr := root.frame
	if fr == nil {
		fr = &paintFrame{}
		root.frame = fr
	}
	fr.ordered = orderPortals(fr.ordered[:0], portals)
	overlays := fr.ordered

	viewport := Rect{W: buf.Width, H: buf.Height}
	d := damageList{rects: fr.damage[:0]}
	d.collectTree(root, viewport)
	if !slices.Equal(fr.overlays, overlays) {
		for _, p := range fr.overlays {
			d.forget(p)
		}
	}
	for _, p := range overlays {
		d.collectTree(p, viewport)
	}
	if hl != fr.highlight {
		if d.add(fr.highlight) {
			d.nonCanvas = true
		}
		if d.add(hl) {
			d.nonCanvas = true
		}
	}
	if inv := buf.invalidated(); len(inv) > 0 {
		d.addAll(inv)
		d.nonCanvas = true
	}
	fr.damage = d.rects

	incremental := fr.buf == buf && buf.retained(fr.token) && !buf.externalDirty &&
		fr.w == buf.Width && fr.h == buf.Height && fr.baseBG == baseBG && fr.caps == buf.Caps &&
		len(buf.images) == 0 && !root.style.Layer
	if incremental {
		canvasOnly := !d.nonCanvas && len(fr.damage) > 0
		incremental = paintDamage(root, overlays, buf, baseBG, hl, fr, canvasOnly, &res)
	}
	if incremental {
		res.Incremental = true
		root.lastCompositeBuf = nil
		root.lastOverlayRects = root.lastOverlayRects[:0]
		root.layerBuf = nil
	} else {
		res = paintResult{CellsPainted: buf.Width * buf.Height}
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
	fr.token = buf.retain()
	return res
}

func paintFull(root *HostNode, overlays []*HostNode, buf *Buffer, baseBG Color, highlight Rect, res *paintResult) {
	images := len(buf.images) > 0 || (root.layerBuf != nil && len(root.layerBuf.images) > 0)
	rootLayer := (root.style.Layer || (len(overlays) > 0 && images)) &&
		root.rect.W == buf.Width && root.rect.H == buf.Height && root.rect.X == 0 && root.rect.Y == 0
	if rootLayer {
		paintRootLayerSurface(root, buf, res, baseBG)
	} else {
		root.lastCompositeBuf = nil
		root.lastOverlayRects = root.lastOverlayRects[:0]
		if !root.style.Layer {
			root.layerBuf = nil
		}
		buf.Clear(baseBG)
		paintNode(root, buf, res, false)
	}

	var curOverlays []Rect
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

func paintOverlays(bounds *[]Rect, overlays []*HostNode, buf *Buffer, res *paintResult) {
	for _, p := range overlays {
		if len(buf.images) > 0 {
			occludeOverlayTree(buf, p)
		}
		paintNode(p, buf, res, false)
		if bounds != nil {
			collectOverlayBounds(p, buf.Clip(), Rect{}, bounds)
		}
	}
}

func paintHighlight(buf *Buffer, r Rect) {
	if r.Empty() {
		return
	}
	hlBG := RGBA(122, 162, 247, 70)
	hlFG := RGB(122, 162, 247)
	buf.FillRect(r, hlBG, 0)
	occludeBorderEdges(buf, r, BorderAll, buf.Clip())
	buf.DrawBorder(r, BorderSingle, BorderAll, hlFG, NoColor, "", TextLeft, hlFG)
}

func collectOverlayBounds(n *HostNode, clip, covered Rect, out *[]Rect) {
	if n == nil || (n.rect.Empty() && !n.childOverflow) {
		return
	}
	if paintExtent(n).Intersect(clip).Empty() && !n.childOverflow {
		return
	}
	layer := n.style.Layer && (!n.style.BG.IsSet() || n.style.BG.IsOpaque())
	if layer || n.style.BG.IsSet() || n.style.Border != BorderNone || n.style.Shadow || n.kind != kindBox {
		if vis := paintExtent(n).Intersect(clip); !vis.Empty() && vis.Intersect(covered) != vis {
			*out = append(*out, vis)
			covered = vis
		}
	}
	if layer || n.kind != kindBox {
		return
	}
	if n.style.Overflow == OverflowHidden || n.style.Overflow == OverflowScroll {
		clip = clip.Intersect(n.contentRect)
	}
	for _, ch := range n.children {
		collectOverlayBounds(ch, clip, covered, out)
	}
}

func paintRootLayerSurface(root *HostNode, buf *Buffer, res *paintResult, baseBG Color) bool {
	if len(buf.images) > 0 {
		clear(buf.images)
		buf.images = buf.images[:0]
	}

	valid := !root.paintDirty &&
		root.layerBuf != nil &&
		root.layerW == root.rect.W &&
		root.layerH == root.rect.H &&
		root.layerBuf.Caps == buf.Caps &&
		root.layerBaseBG == baseBG

	if valid && !buf.externalDirty && root.lastCompositeBuf == buf && len(root.layerBuf.images) == 0 {
		res.LayerHits++
		for _, r := range root.lastOverlayRects {
			buf.BlitRect(root.layerBuf, r)
		}
		for _, r := range buf.invalidated() {
			buf.BlitRect(root.layerBuf, r)
		}
		if root.layerCursor.Visible && buf.Clip().Contains(root.layerCursor.X, root.layerCursor.Y) {
			res.Cursor = root.layerCursor
			res.cursorRequests++
		}
		return true
	}

	paintLayerSurface(root, buf, res, true, baseBG)
	buf.externalDirty = false
	root.lastCompositeBuf = buf
	return true
}

func occludeOverlayTree(buf *Buffer, n *HostNode) {
	if n == nil || len(buf.images) == 0 || (n.rect.Empty() && !n.childOverflow) {
		return
	}
	vis := n.rect.Intersect(n.clipRect)
	if !vis.Empty() {
		opaqueBG := n.style.BG.IsSet() && n.style.BG.IsOpaque()
		switch {
		case n.kind == kindCanvas && n.canvasOcclude != nil && !opaqueBG:
			own := n.canvasOcclude(buf, n.contentRect).Intersect(vis)
			buf.occludeProtocolImagesInRect(vis, GraphicsSixel)
			if !own.Empty() {
				buf.occludeProtocolImagesInRect(own, GraphicsKitty)
			}
		case opaqueBG || n.kind == kindCanvas || (n.kind == kindText && n.text != ""):
			buf.occludeImagesInRect(vis)
		case n.style.Border != BorderNone:
			occludeBorderEdges(buf, n.rect, n.style.BorderSides, vis)
		}
	}
	for _, ch := range n.children {
		occludeOverlayTree(buf, ch)
	}
}

func occludeBorderEdges(buf *Buffer, r Rect, sides BorderSides, clip Rect) {
	if buf == nil || len(buf.images) == 0 || r.Empty() {
		return
	}
	cut := func(e Rect) {
		if e = e.Intersect(clip); !e.Empty() {
			buf.occludeImagesInRect(e)
		}
	}
	x1, y1 := r.X+r.W-1, r.Y+r.H-1
	startY, endY := r.Y, y1
	if sides.HasTop() {
		cut(Rect{X: r.X, Y: r.Y, W: r.W, H: 1})
		startY++
	}
	if sides.HasBottom() {
		if y1 > r.Y {
			cut(Rect{X: r.X, Y: y1, W: r.W, H: 1})
		}
		endY--
	}
	if endY < startY {
		return
	}
	if sides.HasLeft() {
		cut(Rect{X: r.X, Y: startY, W: 1, H: endY - startY + 1})
	}
	if sides.HasRight() && x1 > r.X {
		cut(Rect{X: x1, Y: startY, W: 1, H: endY - startY + 1})
	}
}

func paintLayerSurface(n *HostNode, buf *Buffer, res *paintResult, isRoot bool, baseBG Color) {
	if n == nil || n.rect.Empty() {
		return
	}
	if !isRoot && paintExtent(n).Intersect(buf.Clip()).Empty() {
		return
	}

	if !isRoot && n.style.Shadow {
		sc := n.style.ShadowColor
		if !sc.IsSet() {
			sc = RGBA(0, 0, 0, 140)
		}
		buf.DrawShadow(n.rect, sc)
	}

	valid := !n.paintDirty &&
		n.layerBuf != nil &&
		n.layerW == n.rect.W &&
		n.layerH == n.rect.H &&
		n.layerBuf.Caps == buf.Caps &&
		(!isRoot || n.layerBaseBG == baseBG)

	if valid {
		res.LayerHits++
	} else {
		res.LayerRepaints++
		if n.layerBuf == nil {
			n.layerBuf = NewBuffer(n.rect.W, n.rect.H)
		} else if n.layerBuf.Width != n.rect.W || n.layerBuf.Height != n.rect.H {
			n.layerBuf.Resize(n.rect.W, n.rect.H)
		}
		n.layerBuf.Caps = buf.Caps
		if isRoot {
			n.layerBuf.Clear(baseBG)
		} else {
			n.layerBuf.ClearTransparent()
		}

		ox, oy := n.rect.X, n.rect.Y
		if ox != 0 || oy != 0 {
			offsetSubtreeGeometry(n, -ox, -oy)
		}
		var layerRes paintResult
		paintNode(n, n.layerBuf, &layerRes, true)
		if ox != 0 || oy != 0 {
			offsetSubtreeGeometry(n, ox, oy)
		}
		res.LayerHits += layerRes.LayerHits
		res.LayerRepaints += layerRes.LayerRepaints

		n.layerW = n.rect.W
		n.layerH = n.rect.H
		n.layerBaseBG = baseBG
		n.layerCursor = layerRes.Cursor
		n.paintDirty = false
	}

	buf.Blit(n.layerBuf, n.rect.X, n.rect.Y)

	if n.layerCursor.Visible {
		cx := n.layerCursor.X + n.rect.X
		cy := n.layerCursor.Y + n.rect.Y
		if buf.Clip().Contains(cx, cy) {
			res.Cursor = cursorState{
				X:       cx,
				Y:       cy,
				Visible: true,
				Shape:   n.layerCursor.Shape,
			}
			res.cursorRequests++
		}
	}
}

func paintExtent(n *HostNode) Rect {
	r := n.rect
	if n.style.Shadow && !r.Empty() {
		r.W++
		r.H++
	}
	return r
}

func updateChildOverflow(n *HostNode) {
	n.childOverflow = false
	if n.style.Overflow == OverflowHidden || n.style.Overflow == OverflowScroll {
		return
	}
	for _, ch := range n.children {
		if ext := paintExtent(ch); ch.childOverflow || (!ext.Empty() && ext.Intersect(n.rect) != ext) {
			n.childOverflow = true
			return
		}
	}
}

func offsetSubtreeGeometry(n *HostNode, dx, dy int) {
	if n == nil {
		return
	}
	n.rect.X += dx
	n.rect.Y += dy
	n.contentRect.X += dx
	n.contentRect.Y += dy
	n.clipRect.X += dx
	n.clipRect.Y += dy
	for _, ch := range n.children {
		offsetSubtreeGeometry(ch, dx, dy)
	}
}

func paintNode(n *HostNode, buf *Buffer, res *paintResult, skipLayer bool) {
	if n == nil {
		return
	}
	if n.rect.Empty() && !n.childOverflow {
		return
	}
	if !skipLayer && n.style.Layer && (!n.style.BG.IsSet() || n.style.BG.IsOpaque()) {
		paintLayerSurface(n, buf, res, false, NoColor)
		return
	}
	if paintExtent(n).Intersect(buf.Clip()).Empty() && !n.childOverflow {
		return
	}

	if n.style.Shadow && !skipLayer {
		sc := n.style.ShadowColor
		if !sc.IsSet() {
			sc = RGBA(0, 0, 0, 140)
		}
		buf.DrawShadow(n.rect, sc)
	}

	if n.style.BG.IsSet() {
		if !n.style.BG.IsOpaque() {
			buf.FillRect(n.rect, n.style.BG, 0)
		} else {
			buf.FillRect(n.rect, n.style.BG, ' ')
		}
	}

	if n.style.Border != BorderNone {
		bfg := n.style.BorderColor
		if !bfg.IsSet() {
			bfg = n.style.FG
		}
		if !bfg.IsSet() {
			bfg = DefaultColor
		}
		titleFG := n.style.FG
		if !titleFG.IsSet() {
			titleFG = bfg
		}
		buf.DrawBorder(
			n.rect,
			n.style.Border,
			n.style.BorderSides,
			bfg,
			NoColor,
			n.style.BorderTitle,
			n.style.BorderTitleAlign,
			titleFG,
		)
	}

	if n.cursor.Active {
		cx := n.contentRect.X + n.cursor.X
		cy := n.contentRect.Y + n.cursor.Y
		if buf.Clip().Contains(cx, cy) && n.contentRect.Contains(cx, cy) {
			res.Cursor = cursorState{
				X:       cx,
				Y:       cy,
				Visible: true,
				Shape:   n.cursor.Shape,
			}
			res.cursorRequests++
		}
	}

	pushedClip := false
	if n.style.Overflow == OverflowHidden || n.style.Overflow == OverflowScroll || n.kind != kindBox {
		buf.PushClip(n.contentRect)
		pushedClip = true
	}

	switch n.kind {
	case kindText:
		paintText(n, buf)
	case kindCanvas:
		if n.canvasDraw != nil && !n.contentRect.Empty() {
			n.canvasDraw(buf, n.contentRect)
		}
	case kindBox:
		paintChildren(n, buf, res)
	}

	if pushedClip {
		buf.PopClip()
	}
}

func paintText(n *HostNode, buf *Buffer) {
	n.truncated = false
	cr := n.contentRect
	if cr.Empty() || n.text == "" {
		return
	}
	text := n.displayText()
	fg := n.style.FG
	if !fg.IsSet() {
		fg = DefaultColor
	}
	hasGrad := n.style.GradientFrom.IsSet() && n.style.GradientTo.IsSet()

	drawLine := func(y int, line string, lw int) {
		x := cr.X
		switch n.style.TextAlign {
		case TextCenter:
			if lw < cr.W {
				x = cr.X + (cr.W-lw)/2
			}
		case TextRight:
			if lw < cr.W {
				x = cr.X + (cr.W - lw)
			}
		}
		if hasGrad {
			buf.DrawGradientText(x, y, cr.W, line, n.style.GradientFrom, n.style.GradientTo, NoColor, n.style.UnderlineColor, n.style.Attrs, n.style.LinkURL)
		} else {
			buf.DrawText(x, y, cr.W, line, fg, NoColor, n.style.UnderlineColor, n.style.Attrs, n.style.LinkURL)
		}
	}

	if !strings.ContainsRune(text, '\n') {
		tw := StringWidth(text)
		if tw <= cr.W {
			drawLine(cr.Y, text, tw)
			return
		}
		if n.style.TextWrap == WrapNone {
			n.truncated = true
			drawLine(cr.Y, text, tw)
			return
		}
		if n.style.TextWrap == WrapTruncate {
			n.truncated = true
			line := Truncate(text, cr.W, "…")
			drawLine(cr.Y, line, StringWidth(line))
			return
		}
	}

	if (n.style.TextWrap == WrapNone || n.style.TextWrap == WrapTruncate) && widestLine(text) > cr.W {
		n.truncated = true
	}

	lines := WrapText(text, cr.W, n.style.TextWrap)
	vertClipped := len(lines) > cr.H
	if vertClipped {
		n.truncated = true
	}
	for i, line := range lines {
		y := cr.Y + i
		if y >= cr.Y+cr.H {
			break
		}
		if vertClipped && i == cr.H-1 && n.style.TextWrap != WrapNone {
			line = appendEllipsis(line, cr.W)
		}
		drawLine(y, line, StringWidth(line))
	}
}

func appendEllipsis(line string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if maxW == 1 {
		return "…"
	}
	if StringWidth(line)+1 <= maxW {
		return line + "…"
	}
	return Truncate(line, maxW-1, "") + "…"
}

func paintOverflowTooltip(buf *Buffer, anchor Rect, text string, th *Theme) {
	if buf == nil || buf.Width < 10 || buf.Height < 4 || strings.TrimSpace(text) == "" {
		return
	}
	if th == nil {
		th = &TokyoNight
	}

	maxInnerW := min(64, max(8, buf.Width-6))
	lines := WrapText(text, maxInnerW, WrapWord)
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
		if w := StringWidth(l); w > contentW {
			contentW = w
		}
	}
	boxW := min(buf.Width-2, max(contentW+4, 15))
	boxH := min(buf.Height-1, len(lines)+2)

	x := anchor.X
	if x+boxW > buf.Width-1 {
		x = buf.Width - 1 - boxW
	}
	if x < 1 {
		x = 1
	}

	y := anchor.Y + max(1, anchor.H)
	if y+boxH > buf.Height-1 {
		above := anchor.Y - boxH
		if above >= 0 {
			y = above
		} else {
			y = max(0, buf.Height-boxH)
		}
	}

	box := Rect{X: x, Y: y, W: boxW, H: boxH}
	buf.invalidate(Rect{X: box.X, Y: box.Y, W: box.W + 1, H: box.H + 1})
	buf.occludeImagesInRect(box)
	buf.DrawShadow(box, th.Shadow)
	buf.FillRect(box, th.SurfaceOverlay, ' ')
	buf.DrawBorder(box, BorderRounded, BorderAll, th.BorderFocused, NoColor, "Full Text", TextLeft, th.Accent)

	innerW := max(1, boxW-4)
	for i, l := range lines {
		buf.DrawText(box.X+2, box.Y+1+i, innerW, l, th.TextPrimary, NoColor, NoColor, AttrNone, "")
	}
}

func paintChildren(parent *HostNode, buf *Buffer, res *paintResult) {
	if len(parent.children) == 0 {
		return
	}
	if !needsStackOrder(parent.children) {
		for _, ch := range parent.children {
			paintNode(ch, buf, res, false)
		}
		return
	}
	var backing [stackOrderInline]*HostNode
	for _, ch := range stackOrdered(parent.children, &backing) {
		paintNode(ch, buf, res, false)
	}
}

func needsStackOrder(children []*HostNode) bool {
	for _, ch := range children {
		if ch.style.ZIndex != 0 || ch.style.Position == PositionSticky {
			return true
		}
	}
	return false
}

const stackOrderInline = 16

func stackOrdered(children []*HostNode, backing *[stackOrderInline]*HostNode) []*HostNode {
	if len(children) > len(backing) {
		ordered := make([]*HostNode, len(children))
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

func compareStackOrder(a, b *HostNode) int {
	if c := cmp.Compare(a.style.ZIndex, b.style.ZIndex); c != 0 {
		return c
	}
	sa, sb := 0, 0
	if a.style.Position == PositionSticky {
		sa = 1
	}
	if b.style.Position == PositionSticky {
		sb = 1
	}
	return sa - sb
}

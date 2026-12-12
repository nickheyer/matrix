package matrix

type paintFrame struct {
	buf            *Buffer
	token          uint64
	w, h           int
	baseBG         Color
	caps           Capabilities
	cursor         cursorState
	cursorRequests int
	overlays       []*HostNode
	highlight      Rect

	ordered []*HostNode
	damage  []Rect
}

const (
	maxDamageRects    = 24
	maxRegionAttempts = 4
	maxDamagePasses   = 12
	damagePassCost    = 48
)

type paintState uint8

const (
	paintClean paintState = iota
	paintChanged
	paintFresh
)

func (n *HostNode) markPaintChanged() {
	if n.paintState == paintClean {
		n.paintState = paintChanged
	}
}

func isLayer(n *HostNode) bool {
	return n.style.Layer && (!n.style.BG.IsSet() || n.style.BG.IsOpaque())
}

func clipsChildren(n *HostNode) bool {
	return n.style.Overflow == OverflowHidden || n.style.Overflow == OverflowScroll
}

func drawsItself(n *HostNode) bool {
	return n.kind != kindBox || n.style.BG.IsSet() || n.style.Border != BorderNone ||
		n.style.Shadow || n.style.Layer || n.cursor.Active
}

func (n *HostNode) forgetPainted(child *HostNode) {
	root := n
	for root.parent != nil {
		root = root.parent
	}
	root.paintOrphans = forgetSubtree(child, root.paintOrphans)
	if len(root.paintOrphans) > maxDamageRects {
		root.paintOrphans = append(root.paintOrphans[:0], boundingRect(root.paintOrphans))
	}
}

func forgetSubtree(n *HostNode, out []Rect) []Rect {
	if n == nil {
		return out
	}
	if !n.paintedOwn.Empty() {
		out = append(out, n.paintedOwn)
	}
	n.paintedOwn, n.paintedRect = Rect{}, Rect{}
	n.paintPending, n.paintState = true, paintFresh
	if len(n.paintOrphans) > 0 {
		out = append(out, n.paintOrphans...)
		n.paintOrphans = n.paintOrphans[:0]
	}
	for _, ch := range n.children {
		out = forgetSubtree(ch, out)
	}
	return out
}

func boundingRect(rects []Rect) Rect {
	var u Rect
	for _, r := range rects {
		u = unionRect(u, r)
	}
	return u
}

func unionRect(a, b Rect) Rect {
	if a.Empty() {
		return b
	}
	if b.Empty() {
		return a
	}
	x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
	x1, y1 := max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
	return Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

type damageList struct {
	rects     []Rect
	nonCanvas bool
}

func (d *damageList) add(r Rect) bool {
	if r.Empty() {
		return false
	}
	if k := len(d.rects); k > 0 {
		last := &d.rects[k-1]
		u := unionRect(*last, r)
		if u == *last {
			return true
		}
		if u.W*u.H <= last.W*last.H+r.W*r.H {
			*last = u
			return true
		}
	}
	if len(d.rects) >= maxDamageRects {
		d.rects = append(d.rects[:0], boundingRect(d.rects))
	}
	d.rects = append(d.rects, r)
	return true
}

func (d *damageList) addAll(rects []Rect) {
	for _, r := range rects {
		d.add(r)
	}
}

func (d *damageList) forget(n *HostNode) {
	before := len(d.rects)
	d.rects = forgetSubtree(n, d.rects)
	if len(d.rects) > before {
		d.nonCanvas = true
	}
	if len(d.rects) > maxDamageRects {
		d.rects = append(d.rects[:0], boundingRect(d.rects))
	}
}

func (d *damageList) collectTree(root *HostNode, viewport Rect) {
	if root == nil {
		return
	}
	if len(root.paintOrphans) > 0 {
		d.addAll(root.paintOrphans)
		root.paintOrphans = root.paintOrphans[:0]
		d.nonCanvas = true
	}
	if root.paintPending {
		d.visit(root, viewport)
	}
}

func (d *damageList) visit(n *HostNode, clip Rect) {
	n.paintPending = false
	state := n.paintState
	n.paintState = paintClean

	full := paintExtent(n).Intersect(clip)
	drawn := full
	if !drawsItself(n) {
		drawn = Rect{}
	}
	layer := isLayer(n)
	damaged := false
	switch {
	case state == paintFresh:
		damaged = d.add(drawn)
	case state == paintChanged || (layer && n.paintDirty):
		damaged = d.add(n.paintedOwn)
		if d.add(full) {
			damaged = true
		}
	case n.rect != n.paintedRect || drawn != n.paintedOwn:
		damaged = d.add(n.paintedOwn)
		if d.add(drawn) {
			damaged = true
		}
	}
	if damaged && n.kind != kindCanvas {
		d.nonCanvas = true
	}
	n.paintedRect, n.paintedOwn = n.rect, drawn
	if layer {
		if state == paintChanged {
			for _, ch := range n.children {
				d.forget(ch)
			}
		}
		return
	}

	childClip := clip
	if clipsChildren(n) {
		childClip = clip.Intersect(n.contentRect)
	}
	for _, ch := range n.children {
		if ch != nil && ch.paintPending {
			d.visit(ch, childClip)
		}
	}
	if state == paintChanged && n.childOverflow {
		for _, ch := range n.children {
			d.addOverflowing(ch)
		}
	}
}

func (d *damageList) addOverflowing(n *HostNode) {
	if n == nil {
		return
	}
	if d.add(n.paintedOwn) && n.kind != kindCanvas {
		d.nonCanvas = true
	}
	if isLayer(n) || clipsChildren(n) || !n.childOverflow {
		return
	}
	for _, ch := range n.children {
		d.addOverflowing(ch)
	}
}

func mergeDamage(rects []Rect, viewport Rect) []Rect {
	out := rects[:0]
	for _, r := range rects {
		if r = r.Intersect(viewport); !r.Empty() {
			out = append(out, r)
		}
	}
	area := func(r Rect) int { return r.W * r.H }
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

func paintDamage(root *HostNode, overlays []*HostNode, buf *Buffer, baseBG Color, highlight Rect, fr *paintFrame, canvasOnly bool, res *paintResult) bool {
	viewport := Rect{W: buf.Width, H: buf.Height}
	fr.damage = mergeDamage(fr.damage, viewport)
	rects := fr.damage
	if len(rects) == 0 {
		res.Cursor, res.cursorRequests = fr.cursor, fr.cursorRequests
		return true
	}
	total := 0
	for _, r := range rects {
		total += r.W * r.H
	}
	if !canvasOnly && total*2 > viewport.W*viewport.H {
		return false
	}

	if fr.cursorRequests > 1 {
		return false
	}
	prev := fr.cursor
	prevRepainted := false
	var found cursorState
	requests, regionsWithCursor := 0, 0
	for i := range rects {
		r := rects[i]
		for attempt := 0; ; attempt++ {
			r = buf.beginRegion(r, baseBG)
			var pass paintResult
			paintNode(root, buf, &pass, false)
			for _, p := range overlays {
				paintNode(p, buf, &pass, false)
			}
			paintHighlight(buf, highlight)
			grow := buf.endRegion()
			if len(buf.images) > 0 {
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

	switch {
	case regionsWithCursor > 1:
		return false
	case !prev.Visible || prevRepainted:
		res.Cursor = found
		res.cursorRequests = requests
	case requests == 0:
		res.Cursor = prev
		res.cursorRequests = 1
	default:
		return false
	}
	res.CanvasOnly = canvasOnly
	return true
}

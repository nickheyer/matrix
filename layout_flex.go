package matrix

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

type layoutStats struct {
	NodesVisited int
	NodesSkipped int
}

func computeLayout(root *HostNode, width, height int) layoutStats {
	if root == nil || width <= 0 || height <= 0 {
		return layoutStats{}
	}
	lp := layoutPass{gen: layoutGen.Add(1), pending: root.pendingOnLayout[:0]}
	root.pendingOnLayout = nil
	viewport := Rect{X: 0, Y: 0, W: width, H: height}
	layoutNode(root, 0, 0, width, height, viewport, &lp)
	for i, n := range lp.pending {
		lp.pending[i] = nil
		if n.onLayout != nil {
			n.onLayout(n.rect)
		}
	}
	root.pendingOnLayout = lp.pending[:0]
	return lp.stats
}

var layoutGen atomic.Uint64

type layoutPass struct {
	stats   layoutStats
	gen     uint64
	pending []*HostNode
}

func (lp *layoutPass) notify(n *HostNode) {
	if lp != nil && n.onLayout != nil && n.layoutGen != lp.gen {
		n.layoutGen = lp.gen
		lp.pending = append(lp.pending, n)
	}
}

func computePortalLayout(portal *HostNode, width, height int) layoutStats {
	return computeLayout(portal, width, height)
}

func layoutNode(n *HostNode, x, y, availW, availH int, parentClip Rect, lp *layoutPass) {
	if !n.dirty &&
		n.lastAvailW == availW && n.lastAvailH == availH &&
		n.lastX == x && n.lastY == y &&
		n.rect.X-n.stickyOffX == x && n.rect.Y-n.stickyOffY == y &&
		n.lastClip == parentClip &&
		n.lastScrollX == n.scrollX && n.lastScrollY == n.scrollY {
		lp.stats.NodesSkipped++
		return
	}

	lp.stats.NodesVisited++

	w := clampSize(availW, n.style.MinWidth, n.style.MaxWidth)
	h := clampSize(availH, n.style.MinHeight, n.style.MaxHeight)
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}

	n.rect = Rect{X: x, Y: y, W: w, H: h}
	n.clipRect = n.rect.Intersect(parentClip)
	n.paintPending = true
	unshiftStickyChildren(n, lp)

	border := n.style.borderInsets()
	pad := n.style.Padding
	innerX := x + border.Left + pad.Left
	innerY := y + border.Top + pad.Top
	innerW := max(0, w-border.Horizontal()-pad.Horizontal())
	innerH := max(0, h-border.Vertical()-pad.Vertical())
	n.contentRect = Rect{X: innerX, Y: innerY, W: innerW, H: innerH}

	isScrollport := n.style.Overflow == OverflowHidden || n.style.Overflow == OverflowScroll
	childClip := parentClip
	if isScrollport {
		childClip = n.contentRect.Intersect(parentClip)
	}

	if n.wasScrollport && !isScrollport {
		resetStickyOffsets(n, lp)
	}
	n.wasScrollport = isScrollport

	if n.kind == kindBox && len(n.children) > 0 {
		if n.style.Display == DisplayGrid {
			layoutGridChildren(n, childClip, lp)
		} else {
			layoutChildren(n, childClip, lp)
		}
		if isScrollport {
			applyStickyOffsets(n, lp)
		}
	} else {
		n.contentW = innerW
		n.contentH = innerH
	}

	updateChildOverflow(n)

	n.dirty = false
	n.lastAvailW = availW
	n.lastAvailH = availH
	n.lastX = x
	n.lastY = y
	n.lastClip = parentClip
	n.lastScrollX = n.scrollX
	n.lastScrollY = n.scrollY

	lp.notify(n)
}

type flexItem struct {
	node      *HostNode
	flexBase  int
	hypMain   int
	mainSize  int
	crossSize int
	target    float64
	violation float64
	frozen    bool
	minMain   int
	maxMain   int
	grow      float64
	shrink    float64
	marginM0  int
	marginM1  int
	marginC0  int
	marginC1  int
	fixedCros bool
}

func isStretched(parent, ch *HostNode) bool {
	align := ch.style.AlignSelf.OrDefault(parent.style.AlignItems.OrDefault(AlignStretch))
	return align == AlignStretch
}

func newFlexItem(parent, ch *HostNode, isRow, wrap bool, mainAvail, crossAvail int, it *flexItem) {
	*it = flexItem{
		node:   ch,
		grow:   ch.style.FlexGrow,
		shrink: ch.style.effectiveShrink(),
	}
	m := ch.style.Margin
	if isRow {
		it.marginM0, it.marginM1, it.marginC0, it.marginC1 = m.Left, m.Right, m.Top, m.Bottom
		it.minMain, it.maxMain = ch.style.MinWidth, ch.style.MaxWidth
	} else {
		it.marginM0, it.marginM1, it.marginC0, it.marginC1 = m.Top, m.Bottom, m.Left, m.Right
		it.minMain, it.maxMain = ch.style.MinHeight, ch.style.MaxHeight
	}
	availM := max(0, mainAvail-it.marginM0-it.marginM1)
	availC := max(0, crossAvail-it.marginC0-it.marginC1)

	if b, ok := ch.style.FlexBasis.Resolve(mainAvail); ok {
		it.flexBase = b
	} else if isRow {
		if rw, ok := ch.style.Width.Resolve(mainAvail); ok {
			it.flexBase = rw
		} else {
			it.flexBase, _, _ = measureContent(ch, availM, availC)
		}
	} else if rh, ok := ch.style.Height.Resolve(mainAvail); ok {
		it.flexBase = rh
	} else {
		it.flexBase = columnItemHeight(ch, crossAvail, availC, availM, !wrap && isStretched(parent, ch))
	}
	it.hypMain = clampSize(it.flexBase, it.minMain, it.maxMain)
}

func columnItemHeight(ch *HostNode, crossAvail, availC, availM int, stretched bool) int {
	if rw, ok := ch.style.Width.Resolve(crossAvail); ok {
		_, h, _, _ := cachedMeasure(ch, clampSize(rw, ch.style.MinWidth, ch.style.MaxWidth), availM, true)
		return h
	}
	if stretched {
		_, h, _, _ := cachedMeasure(ch, clampSize(availC, ch.style.MinWidth, ch.style.MaxWidth), availM, true)
		return h
	}
	w, h, _ := measureContent(ch, availC, availM)
	if w = clampSize(w, ch.style.MinWidth, ch.style.MaxWidth); w > availC {
		_, h, _, _ = cachedMeasure(ch, w, availM, true)
	}
	return h
}

func resolveFlexibleLengths(items []flexItem, avail, gaps int, allowShrink bool) {
	outer := gaps
	sumHyp := 0
	for i := range items {
		outer += items[i].marginM0 + items[i].marginM1
		sumHyp += items[i].hypMain
	}
	free := avail - outer - sumHyp
	if free == 0 || (free < 0 && !allowShrink) {
		for i := range items {
			items[i].mainSize = items[i].hypMain
		}
		return
	}
	growing := free > 0

	initialFree := float64(avail - outer)
	for i := range items {
		it := &items[i]
		factor := it.shrink
		if growing {
			factor = it.grow
		}
		it.frozen = factor <= 0 || (growing && it.flexBase > it.hypMain) || (!growing && it.flexBase < it.hypMain)
		if it.frozen {
			it.target = float64(it.hypMain)
		} else {
			it.target = float64(it.flexBase)
		}
		initialFree -= it.target
	}

	const eps = 1e-9
	for range len(items) + 1 {
		remaining := float64(avail - outer)
		sumFactor, sumScaled := 0.0, 0.0
		unfrozen := 0
		for i := range items {
			it := &items[i]
			if it.frozen {
				remaining -= it.target
				continue
			}
			unfrozen++
			remaining -= float64(it.flexBase)
			if growing {
				sumFactor += it.grow
			} else {
				sumFactor += it.shrink
				sumScaled += it.shrink * float64(it.flexBase)
			}
		}
		if unfrozen == 0 {
			break
		}
		if sumFactor < 1 {
			if v := initialFree * sumFactor; math.Abs(v) < math.Abs(remaining) {
				remaining = v
			}
		}
		totalViolation := 0.0
		for i := range items {
			it := &items[i]
			if it.frozen {
				continue
			}
			t := float64(it.flexBase)
			switch {
			case growing:
				t += remaining * it.grow / sumFactor
			case sumScaled > 0:
				t += remaining * it.shrink * float64(it.flexBase) / sumScaled
			}
			c := clampFloat(t, it.minMain, it.maxMain)
			it.target = c
			it.violation = c - t
			totalViolation += c - t
		}
		for i := range items {
			it := &items[i]
			if it.frozen {
				continue
			}
			switch {
			case math.Abs(totalViolation) <= eps:
				it.frozen = true
			case totalViolation > 0 && it.violation > eps:
				it.frozen = true
			case totalViolation < 0 && it.violation < -eps:
				it.frozen = true
			}
		}
	}

	total := 0.0
	floors := 0
	for i := range items {
		it := &items[i]
		f := int(math.Floor(it.target + eps))
		it.mainSize = max(0, f)
		floors += it.mainSize
		total += it.target
	}
	leftover := int(math.Round(total)) - floors
	if leftover <= 0 {
		return
	}
	rem := func(i int) int64 {
		return int64(math.Round((items[i].target - float64(items[i].mainSize)) * 1e6))
	}
	if leftover <= 8 {
		for ; leftover > 0; leftover-- {
			best, bestR := -1, int64(0)
			for i := range items {
				if r := rem(i); r > bestR {
					best, bestR = i, r
				}
			}
			if best < 0 {
				return
			}
			items[best].mainSize++
		}
		return
	}
	order := make([]int, 0, len(items))
	for i := range items {
		if rem(i) > 0 {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(rem(b), rem(a)) })
	for _, i := range order[:min(leftover, len(order))] {
		items[i].mainSize++
	}
}

func clampFloat(v float64, minV, maxV int) float64 {
	if maxV > 0 && v > float64(maxV) {
		v = float64(maxV)
	}
	if v < float64(minV) {
		v = float64(minV)
	}
	if v < 0 {
		v = 0
	}
	return v
}

func justifyOffset(j JustifyContent, rem, k, count int) int {
	switch j {
	case JustifyCenter:
		return rem / 2
	case JustifyEnd:
		return rem
	case JustifySpaceBetween:
		if count > 1 {
			return rem * k / (count - 1)
		}
	case JustifySpaceAround:
		return rem * (2*k + 1) / (2 * count)
	case JustifySpaceEvenly:
		return rem * (k + 1) / (count + 1)
	}
	return 0
}

var flexItemPool = sync.Pool{New: func() any { return new([]flexItem) }}

func getFlexItems(n int) *[]flexItem {
	p := flexItemPool.Get().(*[]flexItem)
	if cap(*p) < n {
		*p = make([]flexItem, 0, n)
	}
	*p = (*p)[:0]
	return p
}

func putFlexItems(p *[]flexItem, n int) {
	clear((*p)[:n])
	flexItemPool.Put(p)
}

type flexLine struct {
	start, end int
	crossSize  int
}

func layoutChildren(parent *HostNode, childClip Rect, lp *layoutPass) {
	dir := parent.style.FlexDirection
	isRow := dir.IsRow()
	isRev := dir.IsReverse()
	wrap := parent.style.FlexWrap == Wrap

	innerW := parent.contentRect.W
	innerH := parent.contentRect.H
	mainAvail := innerH
	crossAvail := innerW
	mainGap := parent.style.effectiveRowGap()
	crossGap := parent.style.effectiveColGap()
	if isRow {
		mainAvail = innerW
		crossAvail = innerH
		mainGap = parent.style.effectiveColGap()
		crossGap = parent.style.effectiveRowGap()
	}

	var itemsBuf [8]flexItem
	items := itemsBuf[:0]
	if len(parent.children) > len(itemsBuf) {
		pooled := getFlexItems(len(parent.children))
		defer putFlexItems(pooled, len(parent.children))
		items = *pooled
	}
	hasAbs := false
	for _, ch := range parent.children {
		if ch.style.Position == PositionAbsolute {
			hasAbs = true
			continue
		}
		items = append(items, flexItem{})
		newFlexItem(parent, ch, isRow, wrap, mainAvail, crossAvail, &items[len(items)-1])
	}

	var linesBuf [4]flexLine
	lines := linesBuf[:0]
	if wrap && len(items) > 0 && mainAvail > 0 {
		lineStart := 0
		lineMain := 0
		for i := range items {
			itemSpan := items[i].hypMain + items[i].marginM0 + items[i].marginM1
			gapAdd := 0
			if i > lineStart {
				gapAdd = mainGap
			}
			if i > lineStart && lineMain+gapAdd+itemSpan > mainAvail {
				lines = append(lines, flexLine{start: lineStart, end: i})
				lineStart = i
				lineMain = itemSpan
			} else {
				lineMain += gapAdd + itemSpan
			}
		}
		lines = append(lines, flexLine{start: lineStart, end: len(items)})
	} else if len(items) > 0 {
		lines = append(lines, flexLine{start: 0, end: len(items)})
	}

	allowShrink := parent.style.Overflow != OverflowScroll
	singleLine := len(lines) == 1

	for li := range lines {
		line := &lines[li]
		slice := items[line.start:line.end]
		resolveFlexibleLengths(slice, mainAvail, max(0, len(slice)-1)*mainGap, allowShrink)

		maxLineCross := 0
		for i := range slice {
			it := &slice[i]
			ch := it.node
			stretch := singleLine && isStretched(parent, ch)
			availC := max(0, crossAvail-it.marginC0-it.marginC1)

			if isRow {
				if rh, ok := ch.style.Height.Resolve(crossAvail); ok {
					it.crossSize = clampSize(rh, ch.style.MinHeight, ch.style.MaxHeight)
					it.fixedCros = true
				} else if stretch {
					it.crossSize = clampSize(availC, ch.style.MinHeight, ch.style.MaxHeight)
					it.fixedCros = true
				} else {
					_, ih, _, _ := flexedItemSize(it, max(0, mainAvail-it.marginM0-it.marginM1), availC)
					it.crossSize = clampSize(ih, ch.style.MinHeight, ch.style.MaxHeight)
				}
			} else {
				if rw, ok := ch.style.Width.Resolve(crossAvail); ok {
					it.crossSize = clampSize(rw, ch.style.MinWidth, ch.style.MaxWidth)
					it.fixedCros = true
				} else if stretch {
					it.crossSize = clampSize(availC, ch.style.MinWidth, ch.style.MaxWidth)
					it.fixedCros = true
				} else {
					iw, _ := measureIntrinsic(ch, availC, it.mainSize)
					it.crossSize = clampSize(iw, ch.style.MinWidth, ch.style.MaxWidth)
				}
			}
			if spanC := it.crossSize + it.marginC0 + it.marginC1; spanC > maxLineCross {
				maxLineCross = spanC
			}
		}
		if singleLine && crossAvail > maxLineCross {
			line.crossSize = crossAvail
		} else {
			line.crossSize = maxLineCross
		}
	}

	justify := parent.style.JustifyContent
	if isRev {
		switch justify {
		case JustifyStart:
			justify = JustifyEnd
		case JustifyEnd:
			justify = JustifyStart
		}
	}

	totalContentMain := 0
	crossCursor := 0
	for li, line := range lines {
		if li > 0 {
			crossCursor += crossGap
		}
		slice := items[line.start:line.end]
		count := len(slice)
		sumMain := 0
		for i := range slice {
			sumMain += slice[i].mainSize + slice[i].marginM0 + slice[i].marginM1
		}
		gaps := max(0, count-1) * mainGap
		rem := max(0, mainAvail-sumMain-gaps)

		mainCursor := 0
		for k := range count {
			idx := k
			if isRev {
				idx = count - 1 - k
			}
			it := &slice[idx]
			ch := it.node
			align := ch.style.AlignSelf.OrDefault(parent.style.AlignItems.OrDefault(AlignStretch))

			itemCross := it.crossSize
			if align == AlignStretch && !it.fixedCros {
				itemCross = max(0, line.crossSize-it.marginC0-it.marginC1)
			}

			crossOffset := it.marginC0
			switch align {
			case AlignCenter:
				crossOffset = it.marginC0 + (line.crossSize-itemCross-it.marginC0-it.marginC1)/2
			case AlignEnd:
				crossOffset = line.crossSize - itemCross - it.marginC1
			}

			mainPos := mainCursor + justifyOffset(justify, rem, k, count) + it.marginM0
			var cx, cy, cw, chH int
			if isRow {
				cx = parent.contentRect.X + mainPos - parent.scrollX
				cy = parent.contentRect.Y + crossCursor + crossOffset - parent.scrollY
				cw = it.mainSize
				chH = itemCross
			} else {
				cx = parent.contentRect.X + crossCursor + crossOffset - parent.scrollX
				cy = parent.contentRect.Y + mainPos - parent.scrollY
				cw = itemCross
				chH = it.mainSize
			}

			layoutNode(ch, cx, cy, cw, chH, childClip, lp)

			mainCursor += it.marginM0 + it.mainSize + it.marginM1 + mainGap
		}

		if lineSpan := sumMain + gaps; lineSpan > totalContentMain {
			totalContentMain = lineSpan
		}
		crossCursor += line.crossSize
	}
	totalContentCross := crossCursor

	if isRow {
		parent.contentW = totalContentMain
		parent.contentH = totalContentCross
	} else {
		parent.contentW = totalContentCross
		parent.contentH = totalContentMain
	}

	if hasAbs {
		layoutAbsoluteChildren(parent, childClip, lp)
	}
}

func layoutAbsoluteChildren(parent *HostNode, childClip Rect, lp *layoutPass) {
	for _, abs := range parent.children {
		if abs.style.Position != PositionAbsolute {
			continue
		}
		box := parent.rect
		var w, h int
		hasW := false
		hasH := false

		if rw, ok := abs.style.Width.Resolve(box.W); ok {
			w = rw
			hasW = true
		} else if abs.style.Left.Set && abs.style.Right.Set {
			w = max(0, box.W-abs.style.Left.Val-abs.style.Right.Val)
			hasW = true
		}
		if rh, ok := abs.style.Height.Resolve(box.H); ok {
			h = rh
			hasH = true
		} else if abs.style.Top.Set && abs.style.Bottom.Set {
			h = max(0, box.H-abs.style.Top.Val-abs.style.Bottom.Val)
			hasH = true
		}

		if !hasW || !hasH {
			var ih int
			if hasW {
				_, ih, _ = measureAtWidth(abs, clampSize(w, abs.style.MinWidth, abs.style.MaxWidth), box.H)
			} else if w, ih = measureIntrinsic(abs, box.W, box.H); w > box.W {
				_, ih, _ = measureAtWidth(abs, w, box.H)
			}
			if !hasH {
				h = ih
			}
		}
		w = clampSize(w, abs.style.MinWidth, abs.style.MaxWidth)
		h = clampSize(h, abs.style.MinHeight, abs.style.MaxHeight)

		ax := box.X
		ay := box.Y
		if abs.style.Left.Set {
			ax = box.X + abs.style.Left.Val
		} else if abs.style.Right.Set {
			ax = box.X + box.W - w - abs.style.Right.Val
		}
		if abs.style.Top.Set {
			ay = box.Y + abs.style.Top.Val
		} else if abs.style.Bottom.Set {
			ay = box.Y + box.H - h - abs.style.Bottom.Val
		}

		layoutNode(abs, ax, ay, w, h, childClip, lp)
	}
}

func measureIntrinsic(n *HostNode, maxW, maxH int) (int, int) {
	w, h, _ := measure(n, maxW, maxH)
	return w, h
}

func measure(n *HostNode, maxW, maxH int) (int, int, bool) {
	w, h, d, _ := measureR(n, maxW, maxH)
	return w, h, d
}

func measureR(n *HostNode, maxW, maxH int) (int, int, bool, widthRange) {
	w, h, d, r := cachedMeasure(n, maxW, maxH, false)
	return clampSize(w, n.style.MinWidth, n.style.MaxWidth), clampSize(h, n.style.MinHeight, n.style.MaxHeight), d, r
}

func measureContent(n *HostNode, maxW, maxH int) (int, int, bool) {
	w, h, d, _ := cachedMeasure(n, maxW, maxH, false)
	return w, h, d
}

func measureAtWidth(n *HostNode, w, maxH int) (int, int, bool) {
	_, h, d, _ := cachedMeasure(n, w, maxH, true)
	return w, clampSize(h, n.style.MinHeight, n.style.MaxHeight), d
}

type widthRange struct{ lo, hi int }

var anyWidth = widthRange{math.MinInt, math.MaxInt}

func onlyWidth(w int) widthRange { return widthRange{w, w} }

func (r widthRange) intersect(o widthRange) widthRange {
	return widthRange{max(r.lo, o.lo), min(r.hi, o.hi)}
}

func (r widthRange) side(w, t int) widthRange {
	if w >= t {
		return r.intersect(widthRange{t, math.MaxInt})
	}
	return r.intersect(widthRange{math.MinInt, t - 1})
}

func (r widthRange) shift(d int) widthRange {
	if r.lo != math.MinInt {
		r.lo += d
	}
	if r.hi != math.MaxInt {
		r.hi += d
	}
	return r
}

func cachedMeasure(n *HostNode, maxW, maxH int, exactW bool) (int, int, bool, widthRange) {
	if !n.intrinsicValid {
		n.measureN, n.measureNext = 0, 0
		n.measureSpill = n.measureSpill[:0]
		n.intrinsicValid = true
	}
	for i := range n.measureN {
		if e := &n.measureCache[i]; e.matches(maxW, maxH, exactW) {
			return int(e.w), int(e.h), e.dependsH, e.widths()
		}
	}
	for i := range n.measureSpill {
		if e := &n.measureSpill[i]; e.matches(maxW, maxH, exactW) {
			return int(e.w), int(e.h), e.dependsH, e.widths()
		}
	}
	w, h, dependsH, rng := computeMeasure(n, maxW, maxH, exactW)
	entry, ok := newMeasureEntry(maxW, maxH, w, h, exactW, dependsH, rng)
	if !ok {
		return w, h, dependsH, onlyWidth(maxW)
	}
	slot := n.measureN
	if slot < measureCacheSize {
		n.measureN++
	} else {
		slot = n.measureNext
		n.measureNext = (n.measureNext + 1) % measureCacheSize
		if gen := layoutGen.Load(); n.measureSpillGen != gen {
			n.measureSpillGen = gen
			n.measureSpill = n.measureSpill[:0]
		}
		n.measureSpill = append(n.measureSpill, n.measureCache[slot])
	}
	n.measureCache[slot] = entry
	return w, h, dependsH, entry.widths()
}

func newMeasureEntry(maxW, maxH, w, h int, exactW, dependsH bool, rng widthRange) (measureEntry, bool) {
	fits := func(v int) bool { return v > math.MinInt32 && v < math.MaxInt32 }
	if !fits(maxW) || !fits(maxH) || !fits(w) || !fits(h) {
		return measureEntry{}, false
	}
	lo, hi := int32(math.MinInt32), int32(math.MaxInt32)
	if rng.lo != math.MinInt {
		lo = int32(min(max(rng.lo, math.MinInt32+1), maxW))
	}
	if rng.hi != math.MaxInt {
		hi = int32(max(min(rng.hi, math.MaxInt32-1), maxW))
	}
	return measureEntry{lo: lo, hi: hi, maxH: int32(maxH), w: int32(w), h: int32(h), exactW: exactW, dependsH: dependsH}, true
}

func (e *measureEntry) widths() widthRange {
	r := widthRange{int(e.lo), int(e.hi)}
	if e.lo == math.MinInt32 {
		r.lo = math.MinInt
	}
	if e.hi == math.MaxInt32 {
		r.hi = math.MaxInt
	}
	return r
}

func (e *measureEntry) matches(maxW, maxH int, exactW bool) bool {
	return e.exactW == exactW && int(e.lo) <= maxW && maxW <= int(e.hi) &&
		maxW > math.MinInt32 && maxW < math.MaxInt32 && (!e.dependsH || int(e.maxH) == maxH)
}

func computeMeasure(n *HostNode, maxW, maxH int, exactW bool) (int, int, bool, widthRange) {
	s := &n.style
	border := s.borderInsets()
	extraW := border.Horizontal() + s.Padding.Horizontal()
	extraH := border.Vertical() + s.Padding.Vertical()

	hasW := exactW
	boundW := maxW
	rng := onlyWidth(maxW)
	if !exactW {
		if rw, ok := s.Width.Resolve(maxW); ok {
			boundW = clampSize(rw, s.MinWidth, s.MaxWidth)
			hasW = true
			if s.Width.unit == unitCells {
				rng = anyWidth
			}
		} else {
			boundW = clampSize(maxW, s.MinWidth, s.MaxWidth)
		}
	}
	boundH := clampSize(maxH, s.MinHeight, s.MaxHeight)
	rh, hasH := s.Height.Resolve(maxH)
	if hasH {
		boundH = clampSize(rh, s.MinHeight, s.MaxHeight)
	}
	dependsH := s.Height.unit == unitPercent
	innerDependsH := !hasH || dependsH
	innerMaxW := max(0, boundW-extraW)
	innerMaxH := max(0, boundH-extraH)

	cr := onlyWidth(innerMaxW)
	var w, h int
	switch n.kind {
	case kindText:
		availTextW := max(1, innerMaxW)
		text := n.displayText()
		if !strings.ContainsRune(text, '\n') {
			tw := StringWidth(text)
			if s.TextWrap == WrapNone || s.TextWrap == WrapTruncate || tw <= availTextW {
				switch {
				case s.TextWrap == WrapNone:
					cr = anyWidth
				case tw <= availTextW:
					cr = widthRange{tw, math.MaxInt}
				default:
					tw = availTextW
				}
				w = tw + extraW
				h = 1 + extraH
				break
			}
		}
		lines := WrapText(text, availTextW, s.TextWrap)
		maxLineW := 0
		for _, line := range lines {
			if lw := StringWidth(line); lw > maxLineW {
				maxLineW = lw
			}
		}
		w = maxLineW + extraW
		h = max(1, len(lines)) + extraH
		if s.TextWrap == WrapNone {
			cr = anyWidth
		} else if rawW := widestLine(text); rawW <= availTextW {
			cr = widthRange{rawW, math.MaxInt}
		}

	case kindCanvas:
		w = extraW
		h = extraH
		cr = anyWidth

	case kindBox:
		var cw, ch int
		var contentDependsH bool
		if s.Display == DisplayGrid {
			cw, ch, contentDependsH = measureGridIntrinsic(n, innerMaxW, innerMaxH)
		} else {
			cw, ch, contentDependsH, cr = measureFlexContent(n, innerMaxW, innerMaxH, extraW, hasW)
		}
		w = cw + extraW
		h = ch + extraH
		dependsH = dependsH || (contentDependsH && innerDependsH)
	}

	if hasW {
		w = boundW
	} else if s.MinWidth == 0 && s.MaxWidth == 0 && maxW >= extraW {
		rng = cr.shift(extraW).intersect(widthRange{extraW, math.MaxInt})
	}
	if hasH {
		h = boundH
	}
	return w, h, dependsH, rng
}

func widestLine(s string) int {
	widest := 0
	for {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			return max(widest, StringWidth(s))
		}
		widest = max(widest, StringWidth(s[:i]))
		s = s[i+1:]
	}
}

func measureFlexContent(n *HostNode, innerMaxW, innerMaxH, extraW int, definiteW bool) (int, int, bool, widthRange) {
	isRow := n.style.FlexDirection.IsRow()
	wrap := n.style.FlexWrap == Wrap
	mainGap := n.style.effectiveRowGap()
	crossGap := n.style.effectiveColGap()
	mainAvail := innerMaxH
	if isRow {
		mainGap, crossGap = crossGap, mainGap
		mainAvail = innerMaxW
	}

	cr := anyWidth
	if wrap {
		cr = onlyWidth(innerMaxW)
	}
	dependsH := false
	count := 0
	sumMain := 0
	sumHyp := 0
	maxCross := 0
	anyGrow := false
	anyFlexBase := false
	lineMain, lineHyp, lineCross, lineCount := 0, 0, 0, 0
	widestLineW, stackedCross := 0, 0
	for _, ch := range n.children {
		if ch.style.Position == PositionAbsolute {
			continue
		}
		mH := ch.style.Margin.Horizontal()
		mV := ch.style.Margin.Vertical()
		availW := max(0, innerMaxW-mH)
		availH := max(0, innerMaxH-mV)
		if innerMaxW-mH < 0 {
			cr = onlyWidth(innerMaxW)
		}

		var cw, chH int
		var d bool
		var r widthRange
		var hyp int
		if rw, ok := ch.style.Width.Resolve(innerMaxW); ok {
			cw, chH, d = measureAtWidth(ch, clampSize(rw, ch.style.MinWidth, ch.style.MaxWidth), availH)
			if ch.style.Width.unit == unitPercent {
				cr = onlyWidth(innerMaxW)
			}
		} else if !isRow && definiteW && !wrap && isStretched(n, ch) {
			cw, chH, d = measureAtWidth(ch, clampSize(availW, ch.style.MinWidth, ch.style.MaxWidth), availH)
		} else {
			cw, chH, d, r = measureR(ch, availW, availH)
			cr = cr.intersect(r.shift(mH))
			if !isRow && (wrap || !isStretched(n, ch)) {
				if cw > availW {
					natH := chH
					var d2 bool
					_, chH, d2 = measureAtWidth(ch, cw, availH)
					d = d || d2
					if chH != natH {
						cr = cr.side(innerMaxW, cw+mH)
					}
				} else {
					cr = cr.side(innerMaxW, cw+mH)
				}
			}
		}
		if isRow {
			base := cw
			if b, ok := ch.style.FlexBasis.Resolve(innerMaxW); ok {
				base = b
				anyFlexBase = true
				if ch.style.FlexBasis.unit == unitPercent {
					cr = onlyWidth(innerMaxW)
				}
			}
			hyp = clampSize(base, ch.style.MinWidth, ch.style.MaxWidth)
		} else {
			base := chH
			if b, ok := ch.style.FlexBasis.Resolve(innerMaxH); ok {
				base = b
				anyFlexBase = true
				d = d || ch.style.FlexBasis.unit == unitPercent
			}
			hyp = clampSize(base, ch.style.MinHeight, ch.style.MaxHeight)
		}
		dependsH = dependsH || d
		anyGrow = anyGrow || ch.style.FlexGrow > 0

		outerMain, outerCross, outerHyp := cw+mH, chH+mV, hyp+mH
		if !isRow {
			outerMain, outerCross, outerHyp = chH+mV, cw+mH, hyp+mV
		}
		count++
		sumMain += outerMain
		sumHyp += outerHyp
		maxCross = max(maxCross, outerCross)

		if wrap {
			if lineCount > 0 && lineHyp+mainGap+outerHyp > mainAvail {
				widestLineW = max(widestLineW, lineMain)
				stackedCross += lineCross + crossGap
				lineMain, lineHyp, lineCross, lineCount = 0, 0, 0, 0
			}
			if lineCount > 0 {
				lineMain += mainGap
				lineHyp += mainGap
			}
			lineMain += outerMain
			lineHyp += outerHyp
			lineCross = max(lineCross, outerCross)
			lineCount++
		}
	}
	if count == 0 {
		return 0, 0, false, anyWidth
	}
	if cr.lo > innerMaxW || cr.hi < innerMaxW {
		cr = onlyWidth(innerMaxW)
	}

	if wrap && !isRow {
		dependsH = true
	}
	if !isRow && !wrap {
		lineW := innerMaxW
		if !definiteW {
			lineW = clampSize(maxCross+extraW, n.style.MinWidth, n.style.MaxWidth) - extraW
			d, varies := false, false
			if sumMain, d, varies = stretchColumnItems(n, lineW, innerMaxW, innerMaxH, sumMain); varies {
				cr = cr.side(innerMaxW, lineW)
			}
			dependsH = dependsH || d
		}
		if anyFlexBase {
			d := false
			sumMain, d = columnFlexBasisHeight(n, lineW, innerMaxW, innerMaxH)
			dependsH = dependsH || d
		}
	}
	gaps := (count - 1) * mainGap
	var mainSize, crossSize int
	switch {
	case wrap && mainAvail > 0:
		mainSize = max(widestLineW, lineMain)
		crossSize = stackedCross + lineCross
		lineW := innerMaxW
		if isRow && !definiteW {
			lineW = clampSize(mainSize+extraW, n.style.MinWidth, n.style.MaxWidth) - extraW
		}
		if isRow && lineW <= innerMaxW && (anyGrow || anyFlexBase || widestLineW > lineW || lineMain > lineW) {
			var flexedDependsH bool
			var r widthRange
			crossSize, flexedDependsH, r = measureShrunkRowHeight(n, lineW, innerMaxW, innerMaxH, mainGap, crossGap, true)
			dependsH = dependsH || flexedDependsH
			cr = cr.intersect(r)
		}
	case isRow:
		mainSize = sumMain + gaps
		crossSize = maxCross
		lineW := innerMaxW
		if !definiteW {
			lineW = clampSize(mainSize+extraW, n.style.MinWidth, n.style.MaxWidth) - extraW
		}
		free := lineW - sumHyp - gaps
		if anyFlexBase || free < 0 && n.style.Overflow != OverflowScroll || free > 0 && anyGrow {
			cr = cr.side(innerMaxW, lineW)
			if lineW <= innerMaxW {
				var flexedDependsH bool
				var r widthRange
				crossSize, flexedDependsH, r = measureShrunkRowHeight(n, lineW, innerMaxW, innerMaxH, mainGap, crossGap, false)
				dependsH = dependsH || flexedDependsH
				cr = cr.intersect(r)
			}
		}
	default:
		mainSize = sumMain + gaps
		crossSize = maxCross
	}
	if isRow {
		return mainSize, crossSize, dependsH, cr
	}
	return crossSize, mainSize, dependsH, cr
}

func columnFlexBasisHeight(n *HostNode, lineW, innerMaxW, innerMaxH int) (int, bool) {
	type colItem struct {
		base, outer, minH, maxH int
		grow, scaledShrink      float64
	}
	var buf [8]colItem
	items := buf[:0]
	dependsH := false
	sumGrow, sumShrink := 0.0, 0.0
	frac := math.Inf(-1)
	for _, ch := range n.children {
		if ch.style.Position == PositionAbsolute {
			continue
		}
		cs := &ch.style
		mH, mV := cs.Margin.Horizontal(), cs.Margin.Vertical()
		availW, availH := max(0, innerMaxW-mH), max(0, innerMaxH-mV)
		var h int
		var d bool
		hasBase := false
		if rh, ok := cs.Height.Resolve(innerMaxH); ok {
			h, hasBase = clampSize(rh, cs.MinHeight, cs.MaxHeight), true
			d = cs.Height.unit == unitPercent
		} else if rw, ok := cs.Width.Resolve(innerMaxW); ok {
			_, h, d = measureAtWidth(ch, clampSize(rw, cs.MinWidth, cs.MaxWidth), availH)
		} else if isStretched(n, ch) {
			_, h, d = measureAtWidth(ch, clampSize(max(0, lineW-mH), cs.MinWidth, cs.MaxWidth), availH)
		} else {
			var cw int
			if cw, h, d = measure(ch, availW, availH); cw > availW {
				_, h, d = measureAtWidth(ch, cw, availH)
			}
		}
		base := h
		if hasBase {
			base, _ = cs.Height.Resolve(innerMaxH)
		}
		if b, ok := cs.FlexBasis.Resolve(innerMaxH); ok {
			base = b
			d = d || cs.FlexBasis.unit == unitPercent
		}
		dependsH = dependsH || d
		it := colItem{base: base, outer: mV, minH: cs.MinHeight, maxH: cs.MaxHeight,
			grow: cs.FlexGrow, scaledShrink: cs.effectiveShrink() * float64(base)}
		var f float64
		switch diff := float64(h - base); {
		case diff > 0 && it.grow >= 1:
			f = diff / it.grow
		case diff > 0:
			f = diff * it.grow
		case diff < 0 && it.scaledShrink > 0:
			f = diff / it.scaledShrink
		case diff < 0:
			f = math.Inf(-1)
		}
		frac = max(frac, f)
		sumGrow += it.grow
		sumShrink += cs.effectiveShrink()
		items = append(items, it)
	}
	switch {
	case math.IsInf(frac, -1):
		frac = 0
	case frac > 0 && sumGrow < 1:
		frac /= sumGrow
	case frac < 0 && sumShrink < 1:
		frac *= sumShrink
	}
	sum := 0
	for _, it := range items {
		size := float64(it.base)
		if frac > 0 {
			size += it.grow * frac
		} else {
			size += it.scaledShrink * frac
		}
		sum += clampSize(max(0, int(math.Round(size))), it.minH, it.maxH) + it.outer
	}
	return sum, dependsH
}

func stretchColumnItems(n *HostNode, lineW, innerMaxW, innerMaxH, sumMain int) (int, bool, bool) {
	fits := lineW <= innerMaxW
	dependsH := false
	sum := sumMain
	for _, ch := range n.children {
		if ch.style.Position == PositionAbsolute || !ch.style.Width.IsAuto() || !isStretched(n, ch) {
			continue
		}
		mH, mV := ch.style.Margin.Horizontal(), ch.style.Margin.Vertical()
		availW, availH := max(0, innerMaxW-mH), max(0, innerMaxH-mV)
		sw := clampSize(max(0, lineW-mH), ch.style.MinWidth, ch.style.MaxWidth)
		cw, chH, _ := measure(ch, availW, availH)
		if sw == cw && (cw <= availW || !fits) {
			continue
		}
		if !fits {
			return sumMain, false, true
		}
		_, h, d := measureAtWidth(ch, sw, availH)
		sum += h - chH
		dependsH = dependsH || d
	}
	return sum, dependsH, sum != sumMain
}

func measureShrunkRowHeight(n *HostNode, lineW, innerMaxW, innerMaxH, mainGap, crossGap int, wrap bool) (int, bool, widthRange) {
	var itemsBuf [8]flexItem
	items := itemsBuf[:0]
	if len(n.children) > len(itemsBuf) {
		pooled := getFlexItems(len(n.children))
		defer putFlexItems(pooled, len(n.children))
		items = *pooled
	}
	for _, ch := range n.children {
		if ch.style.Position != PositionAbsolute {
			items = append(items, flexItem{})
			newFlexItem(n, ch, true, wrap, innerMaxW, innerMaxH, &items[len(items)-1])
		}
	}
	allowShrink := n.style.Overflow != OverflowScroll
	total := 0
	dependsH := false
	rng := anyWidth
	for start := 0; start < len(items); {
		end := len(items)
		if wrap && lineW > 0 {
			lineMain := 0
			for i := start; i < len(items); i++ {
				span := items[i].hypMain + items[i].marginM0 + items[i].marginM1
				if i > start && lineMain+mainGap+span > lineW {
					end = i
					break
				}
				if i > start {
					lineMain += mainGap
				}
				lineMain += span
			}
		}
		line := items[start:end]
		resolveFlexibleLengths(line, lineW, max(0, len(line)-1)*mainGap, allowShrink)
		lineCross := 0
		for i := range line {
			it := &line[i]
			availC := max(0, innerMaxH-it.marginC0-it.marginC1)
			_, h, d, r := flexedItemSize(it, max(0, innerMaxW-it.marginM0-it.marginM1), availC)
			lineCross = max(lineCross, h+it.marginC0+it.marginC1)
			dependsH = dependsH || d
			rng = rng.intersect(r.shift(it.marginM0 + it.marginM1))
		}
		if start > 0 {
			total += crossGap
		}
		total += lineCross
		start = end
	}
	if rng.lo > innerMaxW || rng.hi < innerMaxW {
		rng = onlyWidth(innerMaxW)
	}
	return total, dependsH, rng
}

func flexedItemSize(it *flexItem, availM, availC int) (int, int, bool, widthRange) {
	ch := it.node
	rng := anyWidth
	if it.mainSize == it.hypMain && ch.style.Width.IsAuto() && ch.style.FlexBasis.IsAuto() {
		rng = rng.side(availM, it.mainSize)
		if it.mainSize <= availM {
			w, h, d, r := measureR(ch, availM, availC)
			if rng = rng.intersect(r); w == it.mainSize {
				return w, h, d, rng
			}
		}
	}
	w, h, d := measureAtWidth(ch, it.mainSize, availC)
	return w, h, d, rng
}

func clampSize(val, minV, maxV int) int {
	if maxV > 0 && val > maxV {
		val = maxV
	}
	if minV > 0 && val < minV {
		val = minV
	}
	return val
}

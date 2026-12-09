package layout

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Stats tracks layout pass performance and dirty-subtree cache effectiveness.
type Stats struct {
	NodesVisited int
	NodesSkipped int
}

// ComputeLayout performs a full Flexbox layout pass on root within (width, height),
// skipping clean subtrees via cached constraints.
func ComputeLayout(root *Node, width, height int) Stats {
	if root == nil || width <= 0 || height <= 0 {
		return Stats{}
	}
	lp := layoutPass{gen: layoutGen.Add(1), pending: root.pendingOnLayout[:0]}
	// The queue is this pass's until delivery ends: a callback may lay the same root out again,
	// and that pass must not write into (and nil out) entries this one has yet to deliver.
	root.pendingOnLayout = nil
	viewport := term.Rect{X: 0, Y: 0, W: width, H: height}
	layoutNode(root, 0, 0, width, height, viewport, &lp)
	// OnLayout runs once per node per pass with its final geometry: sticky clamping moves nodes
	// after they are laid out, and reporting the interim flow rect too would hand UseMeasure two
	// different values every pass.
	for i, n := range lp.pending {
		lp.pending[i] = nil
		if n.OnLayout != nil {
			n.OnLayout(n.Rect)
		}
	}
	root.pendingOnLayout = lp.pending[:0]
	return lp.stats
}

var layoutGen atomic.Uint64

// layoutPass carries per-ComputeLayout state through the recursion.
type layoutPass struct {
	stats   Stats
	gen     uint64
	pending []*Node // nodes whose OnLayout must be told their final Rect after the pass
}

// notify queues n's OnLayout (at most once per pass).
func (lp *layoutPass) notify(n *Node) {
	if lp != nil && n.OnLayout != nil && n.layoutGen != lp.gen {
		n.layoutGen = lp.gen
		lp.pending = append(lp.pending, n)
	}
}

// ComputePortalLayout lays out a Portal overlay root over the full screen viewport.
func ComputePortalLayout(portal *Node, width, height int) Stats {
	return ComputeLayout(portal, width, height)
}

func layoutNode(n *Node, x, y, availW, availH int, parentClip term.Rect, lp *layoutPass) {
	// Dirty-subtree cache check: O(1) bailout when nothing changed! The rect must also still be at
	// that origin apart from n's own sticky offset (which its scrollport re-clamps): a node that left
	// the subtree of a stuck sticky ancestor still carries that ancestor's translation.
	if !n.Dirty &&
		n.lastAvailW == availW && n.lastAvailH == availH &&
		n.lastX == x && n.lastY == y &&
		n.Rect.X-n.stickyOffX == x && n.Rect.Y-n.stickyOffY == y &&
		n.lastClip == parentClip &&
		n.lastScrollX == n.ScrollX && n.lastScrollY == n.ScrollY {
		lp.stats.NodesSkipped++
		return
	}

	lp.stats.NodesVisited++

	// The caller has resolved the node's size (availW x availH is the box it gets); only its
	// own min/max still apply.
	w := clampSize(availW, n.Style.MinWidth, n.Style.MaxWidth)
	h := clampSize(availH, n.Style.MinHeight, n.Style.MaxHeight)
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}

	n.Rect = term.Rect{X: x, Y: y, W: w, H: h}
	n.ClipRect = n.Rect.Intersect(parentClip)
	// Every node whose geometry or clip can have changed passes through here, and so do all of
	// its ancestors: that is the set of nodes the next Paint has to compare with what it drew.
	n.paintPending = true
	unshiftStickyChildren(n, lp)

	border := n.Style.BorderInsets()
	pad := n.Style.Padding
	innerX := x + border.Left + pad.Left
	innerY := y + border.Top + pad.Top
	innerW := max(0, w-border.Horizontal()-pad.Horizontal())
	innerH := max(0, h-border.Vertical()-pad.Vertical())
	n.ContentRect = term.Rect{X: innerX, Y: innerY, W: innerW, H: innerH}

	isScrollport := n.Style.Overflow == style.OverflowHidden || n.Style.Overflow == style.OverflowScroll
	childClip := parentClip
	if isScrollport {
		childClip = n.ContentRect.Intersect(parentClip)
	}

	if n.wasScrollport && !isScrollport {
		// Sticky descendants this node used to clamp may be layout-cache hits that still carry
		// the offset it applied; release them to flow (an outer scrollport re-clamps them).
		resetStickyOffsets(n, lp)
	}
	n.wasScrollport = isScrollport

	if n.Kind == KindBox && len(n.Children) > 0 {
		if n.Style.Display == style.DisplayGrid {
			layoutGridChildren(n, childClip, lp)
		} else {
			layoutChildren(n, childClip, lp)
		}
		if isScrollport {
			applyStickyOffsets(n, lp)
		}
	} else {
		n.ContentW = innerW
		n.ContentH = innerH
	}

	updateChildOverflow(n)

	// Update cache metadata.
	n.Dirty = false
	n.lastAvailW = availW
	n.lastAvailH = availH
	n.lastX = x
	n.lastY = y
	n.lastClip = parentClip
	n.lastScrollX = n.ScrollX
	n.lastScrollY = n.ScrollY

	lp.notify(n)
}

type flexItem struct {
	node      *Node
	flexBase  int     // flex base size (CSS §9.2.3), before min/max clamping
	hypMain   int     // hypothetical main size: flexBase clamped by min/max
	mainSize  int     // final integer main size
	crossSize int     // cross size before line stretching
	target    float64 // target main size while resolving flexible lengths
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

// isStretched reports whether ch's cross size stretches to its flex line (align-self/align-items).
func isStretched(parent, ch *Node) bool {
	align := parent.Style.AlignItems
	if ch.Style.HasAlignSelf {
		align = ch.Style.AlignSelf
	}
	return align == style.AlignStretch
}

// newFlexItem fills *it with a flow child's margins, flex factors, flex base size and hypothetical main
// size inside a container whose inner main/cross extents are mainAvail/crossAvail. For a column
// container the item's width is resolved first (explicit, stretched, or intrinsic) so its height
// is measured at the width it is actually laid out at.
func newFlexItem(parent, ch *Node, isRow, wrap bool, mainAvail, crossAvail int, it *flexItem) {
	*it = flexItem{
		node:   ch,
		grow:   ch.Style.FlexGrow,
		shrink: ch.Style.EffectiveShrink(),
	}
	m := ch.Style.Margin
	if isRow {
		it.marginM0, it.marginM1, it.marginC0, it.marginC1 = m.Left, m.Right, m.Top, m.Bottom
		it.minMain, it.maxMain = ch.Style.MinWidth, ch.Style.MaxWidth
	} else {
		it.marginM0, it.marginM1, it.marginC0, it.marginC1 = m.Top, m.Bottom, m.Left, m.Right
		it.minMain, it.maxMain = ch.Style.MinHeight, ch.Style.MaxHeight
	}
	availM := max(0, mainAvail-it.marginM0-it.marginM1)
	availC := max(0, crossAvail-it.marginC0-it.marginC1)

	if b, ok := ch.Style.FlexBasis.Resolve(mainAvail); ok {
		it.flexBase = b
	} else if isRow {
		if rw, ok := ch.Style.Width.Resolve(mainAvail); ok {
			it.flexBase = rw
		} else {
			it.flexBase, _, _ = measureContent(ch, availM, availC)
		}
	} else if rh, ok := ch.Style.Height.Resolve(mainAvail); ok {
		it.flexBase = rh
	} else {
		// Stretched exactly as layoutChildren stretches the cross size (single line).
		it.flexBase = columnItemHeight(ch, crossAvail, availC, availM, !wrap && isStretched(parent, ch))
	}
	it.hypMain = clampSize(it.flexBase, it.minMain, it.maxMain)
}

// columnItemHeight measures the content height of an auto-height item of a column container (its
// flex base size, before its own min/max clamp) at the width the item will be laid out at.
// crossAvail is the container's inner width (percentage basis), availC that width minus the
// item's horizontal margins.
func columnItemHeight(ch *Node, crossAvail, availC, availM int, stretched bool) int {
	if rw, ok := ch.Style.Width.Resolve(crossAvail); ok {
		_, h, _, _ := cachedMeasure(ch, clampSize(rw, ch.Style.MinWidth, ch.Style.MaxWidth), availM, true)
		return h
	}
	if stretched {
		// Laid out at exactly the stretched width, where e.g. a row's growing items get their
		// final widths (its natural width may be narrower).
		_, h, _, _ := cachedMeasure(ch, clampSize(availC, ch.Style.MinWidth, ch.Style.MaxWidth), availM, true)
		return h
	}
	w, h, _ := measureContent(ch, availC, availM)
	if w = clampSize(w, ch.Style.MinWidth, ch.Style.MaxWidth); w > availC {
		// Content wider than the container (a rigid row): the item is laid out at that width,
		// so it does not wrap or shrink the way it would at availC.
		_, h, _, _ = cachedMeasure(ch, w, availM, true)
	}
	return h
}

// resolveFlexibleLengths sizes the items of one flex line along the main axis (CSS Flexbox §9.7:
// grow or shrink with min/max violations frozen and their space redistributed), then rounds the
// fractional targets to whole cells so the line neither loses nor double-allocates any cell.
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

	// Size inflexible items and compute the initial free space.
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

	// Whole cells: floor every target, then hand the leftover cells one at a time to the items
	// that lost the largest fraction (ties in order), so every item is within one cell of its
	// target and the line is filled exactly: grow factors 1:2 in 10 cells give 3 + 7 (the edge
	// at 3.33 rounds to 3), not 4 + 6. Items with whole-cell targets (min/max/base) never move.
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
	// Remainders in millionths of a cell, so float noise between equal shares keeps them tied.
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

// justifyOffset returns how much of the free space rem precedes item k of count on a line, so
// positions stay exact in whole cells (space-between ends flush with the line's end edge).
func justifyOffset(j style.JustifyContent, rem, k, count int) int {
	switch j {
	case style.JustifyCenter:
		return rem / 2
	case style.JustifyEnd:
		return rem
	case style.JustifySpaceBetween:
		if count > 1 {
			return rem * k / (count - 1)
		}
	case style.JustifySpaceAround:
		return rem * (2*k + 1) / (2 * count)
	case style.JustifySpaceEvenly:
		return rem * (k + 1) / (count + 1)
	}
	return 0
}

// flexItemPool recycles the item lists of containers with more children than the stack buffer
// holds, so a large container (a long list) does not allocate and zero a new list every pass.
var flexItemPool = sync.Pool{New: func() any { return new([]flexItem) }}

// getFlexItems returns an empty pooled list with room for n items (appending up to n keeps it).
func getFlexItems(n int) *[]flexItem {
	p := flexItemPool.Get().(*[]flexItem)
	if cap(*p) < n {
		*p = make([]flexItem, 0, n)
	}
	*p = (*p)[:0]
	return p
}

// putFlexItems clears the first n items of a list taken with getFlexItems(n) (dropping their
// node pointers) and pools it.
func putFlexItems(p *[]flexItem, n int) {
	clear((*p)[:n])
	flexItemPool.Put(p)
}

type flexLine struct {
	start, end int
	crossSize  int
}

func layoutChildren(parent *Node, childClip term.Rect, lp *layoutPass) {
	dir := parent.Style.FlexDirection
	isRow := dir.IsRow()
	isRev := dir.IsReverse()
	wrap := parent.Style.FlexWrap == style.Wrap

	innerW := parent.ContentRect.W
	innerH := parent.ContentRect.H
	mainAvail := innerH
	crossAvail := innerW
	mainGap := parent.Style.EffectiveRowGap()
	crossGap := parent.Style.EffectiveColGap()
	if isRow {
		mainAvail = innerW
		crossAvail = innerH
		mainGap = parent.Style.EffectiveColGap()
		crossGap = parent.Style.EffectiveRowGap()
	}

	// Flex items in document order; reverse directions only flip placement within each line.
	// Small fixed buffers keep typical containers allocation-free on the per-frame path.
	var itemsBuf [8]flexItem
	items := itemsBuf[:0]
	if len(parent.Children) > len(itemsBuf) {
		pooled := getFlexItems(len(parent.Children))
		defer putFlexItems(pooled, len(parent.Children))
		items = *pooled
	}
	hasAbs := false
	for _, ch := range parent.Children {
		if ch.Style.Position == style.PositionAbsolute {
			hasAbs = true
			continue
		}
		items = append(items, flexItem{})
		newFlexItem(parent, ch, isRow, wrap, mainAvail, crossAvail, &items[len(items)-1])
	}

	// Partition into flex lines (single line unless FlexWrap == style.Wrap).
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

	allowShrink := parent.Style.Overflow != style.OverflowScroll
	singleLine := len(lines) == 1

	// Resolve flexible lengths and cross sizes per line.
	for li := range lines {
		line := &lines[li]
		slice := items[line.start:line.end]
		resolveFlexibleLengths(slice, mainAvail, max(0, len(slice)-1)*mainGap, allowShrink)

		maxLineCross := 0
		for i := range slice {
			it := &slice[i]
			ch := it.node
			// CSS Flexbox §9.8: a stretched item of a single-line container takes the container's
			// inner cross size, also when that is 0 (a collapsed container hides, not spills, it).
			stretch := singleLine && isStretched(parent, ch)
			availC := max(0, crossAvail-it.marginC0-it.marginC1)

			if isRow {
				if rh, ok := ch.Style.Height.Resolve(crossAvail); ok {
					it.crossSize = clampSize(rh, ch.Style.MinHeight, ch.Style.MaxHeight)
					it.fixedCros = true
				} else if stretch {
					it.crossSize = clampSize(availC, ch.Style.MinHeight, ch.Style.MaxHeight)
					it.fixedCros = true
				} else {
					_, ih, _, _ := flexedItemSize(it, max(0, mainAvail-it.marginM0-it.marginM1), availC)
					it.crossSize = clampSize(ih, ch.Style.MinHeight, ch.Style.MaxHeight)
				}
			} else {
				if rw, ok := ch.Style.Width.Resolve(crossAvail); ok {
					it.crossSize = clampSize(rw, ch.Style.MinWidth, ch.Style.MaxWidth)
					it.fixedCros = true
				} else if stretch {
					it.crossSize = clampSize(availC, ch.Style.MinWidth, ch.Style.MaxWidth)
					it.fixedCros = true
				} else {
					iw, _ := measureIntrinsic(ch, availC, it.mainSize)
					it.crossSize = clampSize(iw, ch.Style.MinWidth, ch.Style.MaxWidth)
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

	// In reverse directions main-start is the right/bottom edge: lay each line out physically
	// left-to-right in reverse document order with start/end justification swapped.
	justify := parent.Style.JustifyContent
	if isRev {
		switch justify {
		case style.JustifyStart:
			justify = style.JustifyEnd
		case style.JustifyEnd:
			justify = style.JustifyStart
		}
	}

	// Position items along main and cross axes, applying scroll offset.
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
			align := parent.Style.AlignItems
			if ch.Style.HasAlignSelf {
				align = ch.Style.AlignSelf
			}

			// Stretch the cross axis to the line when the item has no definite cross size.
			itemCross := it.crossSize
			if align == style.AlignStretch && !it.fixedCros {
				itemCross = max(0, line.crossSize-it.marginC0-it.marginC1)
			}

			crossOffset := it.marginC0
			switch align {
			case style.AlignCenter:
				crossOffset = it.marginC0 + (line.crossSize-itemCross-it.marginC0-it.marginC1)/2
			case style.AlignEnd:
				crossOffset = line.crossSize - itemCross - it.marginC1
			}

			mainPos := mainCursor + justifyOffset(justify, rem, k, count) + it.marginM0
			var cx, cy, cw, chH int
			if isRow {
				cx = parent.ContentRect.X + mainPos - parent.ScrollX
				cy = parent.ContentRect.Y + crossCursor + crossOffset - parent.ScrollY
				cw = it.mainSize
				chH = itemCross
			} else {
				cx = parent.ContentRect.X + crossCursor + crossOffset - parent.ScrollX
				cy = parent.ContentRect.Y + mainPos - parent.ScrollY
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
		parent.ContentW = totalContentMain
		parent.ContentH = totalContentCross
	} else {
		parent.ContentW = totalContentCross
		parent.ContentH = totalContentMain
	}

	if hasAbs {
		layoutAbsoluteChildren(parent, childClip, lp)
	}
}

// layoutAbsoluteChildren lays out PositionAbsolute children relative to parent.Rect.
func layoutAbsoluteChildren(parent *Node, childClip term.Rect, lp *layoutPass) {
	for _, abs := range parent.Children {
		if abs.Style.Position != style.PositionAbsolute {
			continue
		}
		box := parent.Rect
		var w, h int
		hasW := false
		hasH := false

		if rw, ok := abs.Style.Width.Resolve(box.W); ok {
			w = rw
			hasW = true
		} else if abs.Style.Left != nil && abs.Style.Right != nil {
			w = max(0, box.W-*abs.Style.Left-*abs.Style.Right)
			hasW = true
		}
		if rh, ok := abs.Style.Height.Resolve(box.H); ok {
			h = rh
			hasH = true
		} else if abs.Style.Top != nil && abs.Style.Bottom != nil {
			h = max(0, box.H-*abs.Style.Top-*abs.Style.Bottom)
			hasH = true
		}

		if !hasW || !hasH {
			var ih int
			if hasW {
				// Laid out at exactly that width (between Left and Right, or Width).
				_, ih, _ = measureAtWidth(abs, clampSize(w, abs.Style.MinWidth, abs.Style.MaxWidth), box.H)
			} else if w, ih = measureIntrinsic(abs, box.W, box.H); w > box.W {
				_, ih, _ = measureAtWidth(abs, w, box.H) // laid out at its own (wider) width
			}
			if !hasH {
				h = ih
			}
		}
		w = clampSize(w, abs.Style.MinWidth, abs.Style.MaxWidth)
		h = clampSize(h, abs.Style.MinHeight, abs.Style.MaxHeight)

		ax := box.X
		ay := box.Y
		if abs.Style.Left != nil {
			ax = box.X + *abs.Style.Left
		} else if abs.Style.Right != nil {
			ax = box.X + box.W - w - *abs.Style.Right
		}
		if abs.Style.Top != nil {
			ay = box.Y + *abs.Style.Top
		} else if abs.Style.Bottom != nil {
			ay = box.Y + box.H - h - *abs.Style.Bottom
		}

		// ZIndex only orders painting among siblings: paint clips elevated overlays to their
		// ancestors' overflow areas like any other node, so their ClipRect must too (hit-testing,
		// focus visibility and image occlusion read it). Escaping overlays use Portals.
		layoutNode(abs, ax, ay, w, h, childClip, lp)
	}
}

// measureIntrinsic computes the natural (width, height) of a node within (maxW, maxH).
func measureIntrinsic(n *Node, maxW, maxH int) (int, int) {
	w, h, _ := measure(n, maxW, maxH)
	return w, h
}

// measure returns n's natural border-box size when laid out within maxW x maxH, and whether that
// size depends on maxH (a percentage height or percentage grid row somewhere in the subtree).
// The natural width is n's content width limited by maxW (text wraps, a definite width wins) and
// the height is n's height when laid out at that width. A node wider than maxW (a rigid row) is
// laid out at a width measured afresh (its own, or the one it is shrunk or stretched to), so its
// height here is not meaningful: callers re-measure it there with measureAtWidth.
func measure(n *Node, maxW, maxH int) (int, int, bool) {
	w, h, d, _ := measureR(n, maxW, maxH)
	return w, h, d
}

// measureR is measure that also reports the range of maxW values giving the same result.
func measureR(n *Node, maxW, maxH int) (int, int, bool, widthRange) {
	w, h, d, r := cachedMeasure(n, maxW, maxH, false)
	return clampSize(w, n.Style.MinWidth, n.Style.MaxWidth), clampSize(h, n.Style.MinHeight, n.Style.MaxHeight), d, r
}

// measureContent is measure without n's own min/max clamping: the content-based flex base size.
func measureContent(n *Node, maxW, maxH int) (int, int, bool) {
	w, h, d, _ := cachedMeasure(n, maxW, maxH, false)
	return w, h, d
}

// measureAtWidth returns n's size when laid out at exactly border-box width w (the width it was
// flexed, stretched or explicitly sized to); Style.Width and the width bounds are not re-applied.
func measureAtWidth(n *Node, w, maxH int) (int, int, bool) {
	_, h, d, _ := cachedMeasure(n, w, maxH, true)
	return w, clampSize(h, n.Style.MinHeight, n.Style.MaxHeight), d
}

// widthRange is a closed range of width arguments for which a measurement is the same.
type widthRange struct{ lo, hi int }

var anyWidth = widthRange{math.MinInt, math.MaxInt}

func onlyWidth(w int) widthRange { return widthRange{w, w} }

func (r widthRange) intersect(o widthRange) widthRange {
	return widthRange{max(r.lo, o.lo), min(r.hi, o.hi)}
}

// side narrows r to the side of threshold t that w lies on: [t, ...] when w >= t, [..., t-1]
// otherwise. A measurement that branches on w >= t holds only on that side.
func (r widthRange) side(w, t int) widthRange {
	if w >= t {
		return r.intersect(widthRange{t, math.MaxInt})
	}
	return r.intersect(widthRange{math.MinInt, t - 1})
}

// shift moves the range by d (saturating at the open ends).
func (r widthRange) shift(d int) widthRange {
	if r.lo != math.MinInt {
		r.lo += d
	}
	if r.hi != math.MaxInt {
		r.hi += d
	}
	return r
}

// cachedMeasure serves sizes (before n's own min/max clamp) from the node's intrinsic cache.
// Entries are keyed on the width argument and its kind, and on maxH only when the measurement
// reads it, so the common height-independent case keeps hitting when the same node is measured
// under several heights. A natural (non-exact) measurement also records the range of maxW giving
// the same result (content that fits, or a definite width, does not depend on how much more room
// there is), so the many available widths a node is offered within one pass share one entry.
func cachedMeasure(n *Node, maxW, maxH int, exactW bool) (int, int, bool, widthRange) {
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
		// Keep the evicted entry until the pass ends. Nested overflowing rows ask a node for a
		// number of widths that doubles with each row above it; re-measuring evicted entries
		// (recursively) within one pass made layout exponential in nesting depth.
		if gen := layoutGen.Load(); n.measureSpillGen != gen {
			n.measureSpillGen = gen
			n.measureSpill = n.measureSpill[:0]
		}
		n.measureSpill = append(n.measureSpill, n.measureCache[slot])
	}
	n.measureCache[slot] = entry
	return w, h, dependsH, entry.widths()
}

// newMeasureEntry packs a measurement into a cache entry; ok is false when a value does not fit.
func newMeasureEntry(maxW, maxH, w, h int, exactW, dependsH bool, rng widthRange) (measureEntry, bool) {
	fits := func(v int) bool { return v > math.MinInt32 && v < math.MaxInt32 }
	if !fits(maxW) || !fits(maxH) || !fits(w) || !fits(h) {
		return measureEntry{}, false
	}
	lo, hi := int32(math.MinInt32), int32(math.MaxInt32) // open ends
	if rng.lo != math.MinInt {
		lo = int32(min(max(rng.lo, math.MinInt32+1), maxW)) // narrowing keeps it valid
	}
	if rng.hi != math.MaxInt {
		hi = int32(max(min(rng.hi, math.MaxInt32-1), maxW))
	}
	return measureEntry{lo: lo, hi: hi, maxH: int32(maxH), w: int32(w), h: int32(h), exactW: exactW, dependsH: dependsH}, true
}

// widths is the entry's range of width arguments.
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

// computeMeasure measures n (see cachedMeasure). The returned range always contains maxW; an
// exact measurement is valid for that width only.
func computeMeasure(n *Node, maxW, maxH int, exactW bool) (int, int, bool, widthRange) {
	s := &n.Style
	border := s.BorderInsets()
	extraW := border.Horizontal() + s.Padding.Horizontal()
	extraH := border.Vertical() + s.Padding.Vertical()

	// Border-box extents the content is laid out within: the final size when explicit, otherwise
	// the available size bounded by the node's own min/max (MaxWidth narrows where text wraps).
	hasW := exactW
	boundW := maxW
	rng := onlyWidth(maxW)
	if !exactW {
		if rw, ok := s.Width.Resolve(maxW); ok {
			boundW = clampSize(rw, s.MinWidth, s.MaxWidth)
			hasW = true
			if s.Width.Unit == style.UnitCells {
				rng = anyWidth // a fixed width does not read maxW at all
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
	// Only a percentage height reads maxH directly; children see maxH through innerMaxH unless
	// the height is a fixed cell count.
	dependsH := s.Height.Unit == style.UnitPercent
	innerDependsH := !hasH || dependsH
	innerMaxW := max(0, boundW-extraW)
	innerMaxH := max(0, boundH-extraH)

	// cr: the innerMaxW values for which the content measurement below is the same.
	cr := onlyWidth(innerMaxW)
	var w, h int
	switch n.Kind {
	case KindText:
		availTextW := max(1, innerMaxW)
		text := n.DisplayText()
		// Zero-allocation fast path for single-line text without newlines.
		if !strings.ContainsRune(text, '\n') {
			tw := term.StringWidth(text)
			if s.TextWrap == style.WrapNone || s.TextWrap == style.WrapTruncate || tw <= availTextW {
				switch {
				case s.TextWrap == style.WrapNone:
					cr = anyWidth
				case tw <= availTextW:
					cr = widthRange{tw, math.MaxInt} // fits: any width that still fits it
				default:
					tw = availTextW // truncated to the width
				}
				w = tw + extraW
				h = 1 + extraH
				break
			}
		}
		lines := term.WrapText(text, availTextW, s.TextWrap)
		maxLineW := 0
		for _, line := range lines {
			if lw := term.StringWidth(line); lw > maxLineW {
				maxLineW = lw
			}
		}
		w = maxLineW + extraW
		h = max(1, len(lines)) + extraH
		if s.TextWrap == style.WrapNone {
			cr = anyWidth
		} else if rawW := widestLine(text); rawW <= availTextW {
			cr = widthRange{rawW, math.MaxInt} // every line fits as it is: nothing wrapped or cut
		}

	case KindCanvas:
		w = extraW
		h = extraH
		cr = anyWidth

	case KindBox:
		var cw, ch int
		var contentDependsH bool
		if s.Display == style.DisplayGrid {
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
		// innerMaxW is maxW - extraW for every maxW >= extraW: map the content range back.
		rng = cr.shift(extraW).intersect(widthRange{extraW, math.MaxInt})
	}
	if hasH {
		h = boundH
	}
	return w, h, dependsH, rng
}

// widestLine returns the width of the widest newline-separated line of s.
func widestLine(s string) int {
	widest := 0
	for {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			return max(widest, term.StringWidth(s))
		}
		widest = max(widest, term.StringWidth(s[:i]))
		s = s[i+1:]
	}
}

// measureFlexContent returns the content size of a flex container whose content box is at most
// innerMaxW x innerMaxH (exactly innerMaxW wide when definiteW; extraW is its border and padding
// width), mirroring layoutChildren: children
// are measured at the width they are laid out at, wrapping containers stack their lines, and a row
// whose items are flexed to other widths (grown or shrunk to its definite width, or to its own
// min/max) reports the height of its flexed (re-wrapped) items. It also returns the range of
// innerMaxW giving the same result.
func measureFlexContent(n *Node, innerMaxW, innerMaxH, extraW int, definiteW bool) (int, int, bool, widthRange) {
	isRow := n.Style.FlexDirection.IsRow()
	wrap := n.Style.FlexWrap == style.Wrap
	mainGap := n.Style.EffectiveRowGap()
	crossGap := n.Style.EffectiveColGap()
	mainAvail := innerMaxH
	if isRow {
		mainGap, crossGap = crossGap, mainGap
		mainAvail = innerMaxW
	}

	cr := anyWidth
	if wrap {
		cr = onlyWidth(innerMaxW) // lines break at the available extent
	}
	dependsH := false
	count := 0
	sumMain := 0  // single line: sum of outer main sizes
	sumHyp := 0   // single line: sum of outer hypothetical main sizes
	maxCross := 0 // single line: largest outer cross size
	anyGrow := false
	anyFlexBase := false // an item whose flex base is not its natural width
	// Wrapping: lines break where layoutChildren breaks them (outer hypothetical main sizes).
	lineMain, lineHyp, lineCross, lineCount := 0, 0, 0, 0
	widestLine, stackedCross := 0, 0
	for _, ch := range n.Children {
		if ch.Style.Position == style.PositionAbsolute {
			continue
		}
		mH := ch.Style.Margin.Horizontal()
		mV := ch.Style.Margin.Vertical()
		availW := max(0, innerMaxW-mH)
		availH := max(0, innerMaxH-mV)
		if innerMaxW-mH < 0 {
			cr = onlyWidth(innerMaxW)
		}

		var cw, chH int
		var d bool
		var r widthRange
		var hyp int
		if rw, ok := ch.Style.Width.Resolve(innerMaxW); ok {
			// A percentage Width resolves against the content box, not the margin-reduced space.
			cw, chH, d = measureAtWidth(ch, clampSize(rw, ch.Style.MinWidth, ch.Style.MaxWidth), availH)
			if ch.Style.Width.Unit == style.UnitPercent {
				cr = onlyWidth(innerMaxW)
			}
		} else if !isRow && definiteW && !wrap && isStretched(n, ch) {
			// Stretched to the container's definite width (see columnItemHeight).
			cw, chH, d = measureAtWidth(ch, clampSize(availW, ch.Style.MinWidth, ch.Style.MaxWidth), availH)
		} else {
			cw, chH, d, r = measureR(ch, availW, availH)
			cr = cr.intersect(r.shift(mH))
			if !isRow && (wrap || !isStretched(n, ch)) {
				// Laid out at its own width: where that is wider than the space, its height is
				// measured there, so the result holds on the other side of cw only if both agree.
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
			if b, ok := ch.Style.FlexBasis.Resolve(innerMaxW); ok {
				base = b
				anyFlexBase = true
				if ch.Style.FlexBasis.Unit == style.UnitPercent {
					cr = onlyWidth(innerMaxW)
				}
			}
			hyp = clampSize(base, ch.Style.MinWidth, ch.Style.MaxWidth)
		} else {
			base := chH
			if b, ok := ch.Style.FlexBasis.Resolve(innerMaxH); ok {
				base = b
				anyFlexBase = true
				d = d || ch.Style.FlexBasis.Unit == style.UnitPercent
			}
			hyp = clampSize(base, ch.Style.MinHeight, ch.Style.MaxHeight)
		}
		dependsH = dependsH || d
		anyGrow = anyGrow || ch.Style.FlexGrow > 0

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
				widestLine = max(widestLine, lineMain)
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
		cr = onlyWidth(innerMaxW) // defensive: the range must contain the width measured at
	}

	if wrap && !isRow {
		// Column lines break at the available height (and wrapping at all needs it non-zero).
		dependsH = true
	}
	if !isRow && !wrap {
		// The column is laid out at its content width (unless definite), and stretched children
		// at that width.
		lineW := innerMaxW
		if !definiteW {
			lineW = clampSize(maxCross+extraW, n.Style.MinWidth, n.Style.MaxWidth) - extraW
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
		mainSize = max(widestLine, lineMain)
		crossSize = stackedCross + lineCross
		lineW := innerMaxW
		if isRow && !definiteW {
			lineW = clampSize(mainSize+extraW, n.Style.MinWidth, n.Style.MaxWidth) - extraW
		}
		// layoutChildren flexes each line on its own at the row's final width (its content width
		// unless definite): measure every line's items at their flexed widths, unless flexing
		// cannot change any of them (nothing grows, no flex basis, no line overflows).
		if isRow && lineW <= innerMaxW && (anyGrow || anyFlexBase || widestLine > lineW || lineMain > lineW) {
			var flexedDependsH bool
			var r widthRange
			crossSize, flexedDependsH, r = measureShrunkRowHeight(n, lineW, innerMaxW, innerMaxH, mainGap, crossGap, true)
			dependsH = dependsH || flexedDependsH
			cr = cr.intersect(r)
		}
	case isRow:
		mainSize = sumMain + gaps
		crossSize = maxCross
		// The width the row's items are flexed in: its definite width, otherwise its content
		// width bounded by its own min/max. Wider than innerMaxW, the row is laid out at a width
		// measured afresh (see measure), so its height here is not used.
		lineW := innerMaxW
		if !definiteW {
			lineW = clampSize(mainSize+extraW, n.Style.MinWidth, n.Style.MaxWidth) - extraW
		}
		free := lineW - sumHyp - gaps
		if anyFlexBase || free < 0 && n.Style.Overflow != style.OverflowScroll || free > 0 && anyGrow {
			// Its items are flexed, and so measured at other widths, only when the row fits.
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

// columnFlexBasisHeight returns the sum of the outer heights of the items of a single-line column
// that has an item with a flex basis, at the column's max-content height (CSS Flexbox §9.9.1): the
// smallest height at which every item reaches its content height as far as its flexibility
// allows (a basis taller than its content stays, a basis-0 grower gets its content, an inflexible
// basis below its content keeps its basis), so layoutChildren's flexing reproduces those sizes.
// lineW is the width the column lays its children out in.
func columnFlexBasisHeight(n *Node, lineW, innerMaxW, innerMaxH int) (int, bool) {
	type colItem struct {
		base, outer, minH, maxH int
		grow, scaledShrink      float64
	}
	var buf [8]colItem
	items := buf[:0]
	dependsH := false
	sumGrow, sumShrink := 0.0, 0.0
	frac := math.Inf(-1) // the largest desired flex fraction
	for _, ch := range n.Children {
		if ch.Style.Position == style.PositionAbsolute {
			continue
		}
		cs := &ch.Style
		mH, mV := cs.Margin.Horizontal(), cs.Margin.Vertical()
		availW, availH := max(0, innerMaxW-mH), max(0, innerMaxH-mV)
		// The item's content height at the width layoutChildren lays it out at.
		var h int
		var d bool
		hasBase := false
		if rh, ok := cs.Height.Resolve(innerMaxH); ok {
			h, hasBase = clampSize(rh, cs.MinHeight, cs.MaxHeight), true
			d = cs.Height.Unit == style.UnitPercent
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
			d = d || cs.FlexBasis.Unit == style.UnitPercent
		}
		dependsH = dependsH || d
		it := colItem{base: base, outer: mV, minH: cs.MinHeight, maxH: cs.MaxHeight,
			grow: cs.FlexGrow, scaledShrink: cs.EffectiveShrink() * float64(base)}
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
		sumShrink += cs.EffectiveShrink()
		items = append(items, it)
	}
	switch {
	case math.IsInf(frac, -1):
		frac = 0 // nothing can shrink toward its content: items keep their bases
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

// stretchColumnItems re-measures, at lineW, the stretched auto-width children of a single-line
// column whose content box is lineW wide (layoutChildren lays them out at exactly that width) when
// they were measured at another width, and returns the corrected sum of outer heights. It also
// reports whether the result may differ on the other side of innerMaxW == lineW, where the
// column stops (or starts) fitting the space it is measured in.
func stretchColumnItems(n *Node, lineW, innerMaxW, innerMaxH, sumMain int) (int, bool, bool) {
	// A column wider than the space it is measured in is laid out at a width measured afresh
	// (shrunk by its row, or its own width), so its height here is not used.
	fits := lineW <= innerMaxW
	dependsH := false
	sum := sumMain
	for _, ch := range n.Children {
		if ch.Style.Position == style.PositionAbsolute || !ch.Style.Width.IsAuto() || !isStretched(n, ch) {
			continue
		}
		mH, mV := ch.Style.Margin.Horizontal(), ch.Style.Margin.Vertical()
		availW, availH := max(0, innerMaxW-mH), max(0, innerMaxH-mV)
		sw := clampSize(max(0, lineW-mH), ch.Style.MinWidth, ch.Style.MaxWidth)
		cw, chH, _ := measure(ch, availW, availH)
		if sw == cw && (cw <= availW || !fits) {
			continue // laid out at its natural width: its natural height
		}
		if !fits {
			return sumMain, false, true // re-measured where the column fits
		}
		_, h, d := measureAtWidth(ch, sw, availH)
		sum += h - chH
		dependsH = dependsH || d
	}
	return sum, dependsH, sum != sumMain
}

// measureShrunkRowHeight returns the content height of a row laid out lineW wide (its definite
// width or its content width): items are broken into lines (when wrapping) and flexed exactly as
// layoutChildren does, and measured at their flexed widths, so wrapped text inside reports the
// lines it needs. Natural sizes are taken within innerMaxW, the measurement's own constraint (the
// keys its caller just measured). It also returns the range of innerMaxW giving the same result.
func measureShrunkRowHeight(n *Node, lineW, innerMaxW, innerMaxH, mainGap, crossGap int, wrap bool) (int, bool, widthRange) {
	var itemsBuf [8]flexItem
	items := itemsBuf[:0]
	if len(n.Children) > len(itemsBuf) {
		pooled := getFlexItems(len(n.Children))
		defer putFlexItems(pooled, len(n.Children))
		items = *pooled
	}
	for _, ch := range n.Children {
		if ch.Style.Position != style.PositionAbsolute {
			items = append(items, flexItem{})
			newFlexItem(n, ch, true, wrap, innerMaxW, innerMaxH, &items[len(items)-1])
		}
	}
	allowShrink := n.Style.Overflow != style.OverflowScroll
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
		rng = onlyWidth(innerMaxW) // margins wider than innerMaxW: availM was clamped to 0
	}
	return total, dependsH, rng
}

// flexedItemSize measures a row's flex item at its flexed main size (it.mainSize). An item left at
// its natural width within availM (no flex basis or explicit width, not grown or shrunk) has its
// natural measurement, which already reports the height at that width. It also returns the range
// of availM giving the same result.
func flexedItemSize(it *flexItem, availM, availC int) (int, int, bool, widthRange) {
	ch := it.node
	rng := anyWidth
	if it.mainSize == it.hypMain && ch.Style.Width.IsAuto() && ch.Style.FlexBasis.IsAuto() {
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
	// CSS: a max smaller than the min is floored by the min, so min is applied last.
	if maxV > 0 && val > maxV {
		val = maxV
	}
	if minV > 0 && val < minV {
		val = minV
	}
	return val
}

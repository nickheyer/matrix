package layout

import (
	"math"
	"strings"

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
	var st Stats
	if root == nil || width <= 0 || height <= 0 {
		return st
	}
	viewport := term.Rect{X: 0, Y: 0, W: width, H: height}
	layoutNode(root, 0, 0, width, height, true, true, viewport, &st)
	return st
}

// ComputePortalLayout lays out a Portal overlay root over the full screen viewport.
func ComputePortalLayout(portal *Node, width, height int) Stats {
	return ComputeLayout(portal, width, height)
}

func layoutNode(n *Node, x, y, availW, availH int, fixedW, fixedH bool, parentClip term.Rect, st *Stats) {
	// Dirty-subtree cache check: O(1) bailout when nothing changed!
	if !n.Dirty &&
		n.lastAvailW == availW && n.lastAvailH == availH &&
		n.lastX == x && n.lastY == y &&
		n.lastClip == parentClip &&
		n.lastScrollX == n.ScrollX && n.lastScrollY == n.ScrollY {
		st.NodesSkipped++
		return
	}

	st.NodesVisited++

	w := availW
	h := availH

	if !fixedW {
		if rw, ok := n.Style.Width.Resolve(availW); ok {
			w = rw
		} else {
			iw, _ := measureIntrinsic(n, availW, availH)
			w = iw
		}
	}
	if !fixedH {
		if rh, ok := n.Style.Height.Resolve(availH); ok {
			h = rh
		} else {
			_, ih := measureIntrinsic(n, w, availH)
			h = ih
		}
	}

	w = clampSize(w, n.Style.MinWidth, n.Style.MaxWidth)
	h = clampSize(h, n.Style.MinHeight, n.Style.MaxHeight)
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}

	n.Rect = term.Rect{X: x, Y: y, W: w, H: h}
	n.ClipRect = n.Rect.Intersect(parentClip)
	n.stickyOffX = 0
	n.stickyOffY = 0

	border := n.Style.BorderInsets()
	pad := n.Style.Padding
	innerX := x + border.Left + pad.Left
	innerY := y + border.Top + pad.Top
	innerW := max(0, w-border.Horizontal()-pad.Horizontal())
	innerH := max(0, h-border.Vertical()-pad.Vertical())
	n.ContentRect = term.Rect{X: innerX, Y: innerY, W: innerW, H: innerH}

	childClip := parentClip
	if n.Style.Overflow == style.OverflowHidden || n.Style.Overflow == style.OverflowScroll {
		childClip = n.ContentRect.Intersect(parentClip)
	}

	if n.Kind == KindBox && len(n.Children) > 0 {
		if n.Style.Display == style.DisplayGrid {
			layoutGridChildren(n, childClip, st)
		} else {
			layoutChildren(n, childClip, st)
		}
		if n.Style.Overflow == style.OverflowScroll || n.Style.Overflow == style.OverflowHidden {
			applyStickyOffsets(n, childClip)
		}
	} else {
		n.ContentW = innerW
		n.ContentH = innerH
	}

	// Update cache metadata.
	n.Dirty = false
	n.lastAvailW = availW
	n.lastAvailH = availH
	n.lastX = x
	n.lastY = y
	n.lastClip = parentClip
	n.lastScrollX = n.ScrollX
	n.lastScrollY = n.ScrollY

	if n.OnLayout != nil {
		n.OnLayout(n.Rect)
	}
}

type flexItem struct {
	node      *Node
	baseMain  int
	mainSize  int
	crossSize int
	minMain   int
	maxMain   int
	grow      float64
	shrink    float64
	marginM0  int
	marginM1  int
	marginC0  int
	marginC1  int
	fixedMain bool
	fixedCros bool
}

func layoutChildren(parent *Node, childClip term.Rect, st *Stats) {
	dir := parent.Style.FlexDirection
	isRow := dir.IsRow()
	isRev := dir.IsReverse()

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

	var flow []*Node
	var absNodes []*Node
	for _, ch := range parent.Children {
		if ch.Style.Position == style.PositionAbsolute {
			absNodes = append(absNodes, ch)
		} else {
			flow = append(flow, ch)
		}
	}

	if isRev && len(flow) > 1 {
		rev := make([]*Node, len(flow))
		for i := range flow {
			rev[i] = flow[len(flow)-1-i]
		}
		flow = rev
	}

	// Build flex items with resolved base sizes.
	items := make([]flexItem, len(flow))
	for i, ch := range flow {
		it := flexItem{
			node:   ch,
			grow:   ch.Style.FlexGrow,
			shrink: ch.Style.EffectiveShrink(),
		}
		if isRow {
			it.marginM0 = ch.Style.Margin.Left
			it.marginM1 = ch.Style.Margin.Right
			it.marginC0 = ch.Style.Margin.Top
			it.marginC1 = ch.Style.Margin.Bottom
			it.minMain = ch.Style.MinWidth
			it.maxMain = ch.Style.MaxWidth

			if b, ok := ch.Style.FlexBasis.Resolve(mainAvail); ok {
				it.baseMain = b
				it.fixedMain = true
			} else if rw, ok := ch.Style.Width.Resolve(mainAvail); ok {
				it.baseMain = rw
				it.fixedMain = true
			} else {
				iw, _ := measureIntrinsic(ch, max(0, mainAvail-it.marginM0-it.marginM1), max(0, crossAvail-it.marginC0-it.marginC1))
				it.baseMain = iw
			}
			it.baseMain = clampSize(it.baseMain, it.minMain, it.maxMain)
		} else {
			it.marginM0 = ch.Style.Margin.Top
			it.marginM1 = ch.Style.Margin.Bottom
			it.marginC0 = ch.Style.Margin.Left
			it.marginC1 = ch.Style.Margin.Right
			it.minMain = ch.Style.MinHeight
			it.maxMain = ch.Style.MaxHeight

			if b, ok := ch.Style.FlexBasis.Resolve(mainAvail); ok {
				it.baseMain = b
				it.fixedMain = true
			} else if rh, ok := ch.Style.Height.Resolve(mainAvail); ok {
				it.baseMain = rh
				it.fixedMain = true
			} else {
				_, ih := measureIntrinsic(ch, max(0, crossAvail-it.marginC0-it.marginC1), max(0, mainAvail-it.marginM0-it.marginM1))
				it.baseMain = ih
			}
			it.baseMain = clampSize(it.baseMain, it.minMain, it.maxMain)
		}
		it.mainSize = it.baseMain
		items[i] = it
	}

	// Partition into flex lines (single line unless FlexWrap == style.Wrap).
	type flexLine struct {
		start, end int
		crossSize  int
	}
	var lines []flexLine
	if parent.Style.FlexWrap == style.Wrap && len(items) > 0 && mainAvail > 0 {
		lineStart := 0
		lineMain := 0
		for i := range items {
			itemSpan := items[i].baseMain + items[i].marginM0 + items[i].marginM1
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
		lines = []flexLine{{start: 0, end: len(items)}}
	}

	totalContentMain := 0
	totalContentCross := 0

	// Resolve flex grow/shrink and cross sizing per line.
	for li := range lines {
		line := &lines[li]
		slice := items[line.start:line.end]
		count := len(slice)
		totalGaps := max(0, count-1) * mainGap

		usedMain := totalGaps
		totalGrow := 0.0
		totalShrinkWeight := 0.0
		for i := range slice {
			usedMain += slice[i].baseMain + slice[i].marginM0 + slice[i].marginM1
			totalGrow += slice[i].grow
			totalShrinkWeight += slice[i].shrink * float64(max(1, slice[i].baseMain))
		}

		freeSpace := mainAvail - usedMain
		if freeSpace > 0 && totalGrow > 0 {
			distributed := 0
			rem := float64(freeSpace)
			// Distribute proportionally, preserving exact pixel sum via remainder tracking.
			for i := range slice {
				if slice[i].grow <= 0 {
					continue
				}
				share := math.Floor(rem * (slice[i].grow / totalGrow))
				add := int(share)
				slice[i].mainSize = clampSize(slice[i].baseMain+add, slice[i].minMain, slice[i].maxMain)
				distributed += slice[i].mainSize - slice[i].baseMain
			}
			// Hand leftover rounding cells to growable items.
			leftover := freeSpace - distributed
			for i := range slice {
				if leftover <= 0 {
					break
				}
				if slice[i].grow > 0 {
					next := clampSize(slice[i].mainSize+1, slice[i].minMain, slice[i].maxMain)
					if next > slice[i].mainSize {
						slice[i].mainSize = next
						leftover--
					}
				}
			}
		} else if freeSpace < 0 && totalShrinkWeight > 0 && parent.Style.Overflow != style.OverflowScroll {
			overflow := -freeSpace
			for i := range slice {
				if slice[i].shrink <= 0 {
					continue
				}
				weight := slice[i].shrink * float64(max(1, slice[i].baseMain))
				cut := int(math.Round(float64(overflow) * (weight / totalShrinkWeight)))
				target := max(0, slice[i].baseMain-cut)
				slice[i].mainSize = clampSize(target, slice[i].minMain, slice[i].maxMain)
			}
		}

		// Compute each item's cross size and the line's cross extent.
		lineCrossAvail := crossAvail
		if len(lines) > 1 {
			lineCrossAvail = 0 // intrinsic per-line height when wrapping
		}
		maxLineCross := 0
		for i := range slice {
			ch := slice[i].node
			align := parent.Style.AlignItems
			if ch.Style.HasAlignSelf {
				align = ch.Style.AlignSelf
			}
			availC := max(0, lineCrossAvail-slice[i].marginC0-slice[i].marginC1)

			if isRow {
				if rh, ok := ch.Style.Height.Resolve(crossAvail); ok {
					slice[i].crossSize = clampSize(rh, ch.Style.MinHeight, ch.Style.MaxHeight)
					slice[i].fixedCros = true
				} else if align == style.AlignStretch && len(lines) == 1 && crossAvail > 0 {
					slice[i].crossSize = clampSize(availC, ch.Style.MinHeight, ch.Style.MaxHeight)
					slice[i].fixedCros = true
				} else {
					_, ih := measureIntrinsic(ch, slice[i].mainSize, max(0, crossAvail-slice[i].marginC0-slice[i].marginC1))
					slice[i].crossSize = clampSize(ih, ch.Style.MinHeight, ch.Style.MaxHeight)
				}
			} else {
				if rw, ok := ch.Style.Width.Resolve(crossAvail); ok {
					slice[i].crossSize = clampSize(rw, ch.Style.MinWidth, ch.Style.MaxWidth)
					slice[i].fixedCros = true
				} else if align == style.AlignStretch && len(lines) == 1 && crossAvail > 0 {
					slice[i].crossSize = clampSize(availC, ch.Style.MinWidth, ch.Style.MaxWidth)
					slice[i].fixedCros = true
				} else {
					iw, _ := measureIntrinsic(ch, max(0, crossAvail-slice[i].marginC0-slice[i].marginC1), slice[i].mainSize)
					slice[i].crossSize = clampSize(iw, ch.Style.MinWidth, ch.Style.MaxWidth)
				}
			}
			spanC := slice[i].crossSize + slice[i].marginC0 + slice[i].marginC1
			if spanC > maxLineCross {
				maxLineCross = spanC
			}
		}
		if len(lines) == 1 && crossAvail > maxLineCross {
			line.crossSize = crossAvail
		} else {
			line.crossSize = maxLineCross
		}
	}

	// Position items along main and cross axes, applying scroll offset.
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
		extraGap := 0
		switch parent.Style.JustifyContent {
		case style.JustifyCenter:
			mainCursor = rem / 2
		case style.JustifyEnd:
			mainCursor = rem
		case style.JustifySpaceBetween:
			if count > 1 {
				extraGap = rem / (count - 1)
			}
		case style.JustifySpaceAround:
			if count > 0 {
				pad := rem / (count * 2)
				mainCursor = pad
				extraGap = pad * 2
			}
		case style.JustifySpaceEvenly:
			if count > 0 {
				pad := rem / (count + 1)
				mainCursor = pad
				extraGap = pad
			}
		}

		for i := range slice {
			it := &slice[i]
			ch := it.node
			align := parent.Style.AlignItems
			if ch.Style.HasAlignSelf {
				align = ch.Style.AlignSelf
			}

			// Re-stretch cross axis if multi-line and AlignStretch
			itemCross := it.crossSize
			if align == style.AlignStretch && !it.fixedCros {
				itemCross = max(0, line.crossSize-it.marginC0-it.marginC1)
			}

			crossOffset := it.marginC0
			switch align {
			case style.AlignCenter:
				crossOffset = (line.crossSize - itemCross) / 2
			case style.AlignEnd:
				crossOffset = line.crossSize - itemCross - it.marginC1
			}

			var cx, cy, cw, chH int
			if isRow {
				cx = parent.ContentRect.X + mainCursor + it.marginM0 - parent.ScrollX
				cy = parent.ContentRect.Y + crossCursor + crossOffset - parent.ScrollY
				cw = it.mainSize
				chH = itemCross
			} else {
				cx = parent.ContentRect.X + crossCursor + crossOffset - parent.ScrollX
				cy = parent.ContentRect.Y + mainCursor + it.marginM0 - parent.ScrollY
				cw = itemCross
				chH = it.mainSize
			}

			layoutNode(ch, cx, cy, cw, chH, true, true, childClip, st)

			mainCursor += it.marginM0 + it.mainSize + it.marginM1 + mainGap + extraGap
		}

		lineSpan := sumMain + gaps
		if lineSpan > totalContentMain {
			totalContentMain = lineSpan
		}
		crossCursor += line.crossSize
	}
	totalContentCross = crossCursor

	if isRow {
		parent.ContentW = totalContentMain
		parent.ContentH = totalContentCross
	} else {
		parent.ContentW = totalContentCross
		parent.ContentH = totalContentMain
	}

	layoutAbsoluteChildren(parent, absNodes, childClip, st)
}

// layoutAbsoluteChildren lays out PositionAbsolute children relative to parent.Rect.
func layoutAbsoluteChildren(parent *Node, absNodes []*Node, childClip term.Rect, st *Stats) {
	for _, abs := range absNodes {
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
			maxW := box.W
			if hasW {
				maxW = w
			}
			iw, ih := measureIntrinsic(abs, maxW, box.H)
			if !hasW {
				w = iw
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

		absClip := childClip
		if abs.Style.ZIndex > 0 {
			// Elevated overlays escape parent overflow clipping when positioned explicitly.
			absClip = term.Rect{X: 0, Y: 0, W: 100000, H: 100000}
		}
		layoutNode(abs, ax, ay, w, h, true, true, absClip, st)
	}
}

// measureIntrinsic computes the natural (width, height) of a node within (maxW, maxH).
func measureIntrinsic(n *Node, maxW, maxH int) (int, int) {
	if n.intrinsicValid && n.cachedMaxW == maxW {
		return n.cachedIntrinsicW, n.cachedIntrinsicH
	}

	border := n.Style.BorderInsets()
	pad := n.Style.Padding
	extraW := border.Horizontal() + pad.Horizontal()
	extraH := border.Vertical() + pad.Vertical()

	explicitW, hasW := n.Style.Width.Resolve(maxW)
	explicitH, hasH := n.Style.Height.Resolve(maxH)

	var w, h int

	switch n.Kind {
	case KindText:
		availTextW := max(1, maxW-extraW)
		if hasW {
			availTextW = max(1, explicitW-extraW)
		}
		// Zero-allocation fast path for single-line text without newlines.
		if !strings.ContainsRune(n.Text, '\n') {
			tw := term.StringWidth(n.Text)
			if n.Style.TextWrap == style.WrapNone || n.Style.TextWrap == style.WrapTruncate || tw <= availTextW {
				if n.Style.TextWrap == style.WrapTruncate && tw > availTextW {
					tw = availTextW
				}
				w = tw + extraW
				h = 1 + extraH
				break
			}
		}
		lines := term.WrapText(n.Text, availTextW, n.Style.TextWrap)
		maxLineW := 0
		for _, line := range lines {
			lw := term.StringWidth(line)
			if lw > maxLineW {
				maxLineW = lw
			}
		}
		if len(lines) == 0 {
			lines = []string{""}
		}
		w = maxLineW + extraW
		h = len(lines) + extraH

	case KindCanvas:
		w = extraW
		h = extraH

	case KindBox:
		innerMaxW := max(0, maxW-extraW)
		if hasW {
			innerMaxW = max(0, explicitW-extraW)
		}
		innerMaxH := max(0, maxH-extraH)
		if hasH {
			innerMaxH = max(0, explicitH-extraH)
		}
		if n.Style.Display == style.DisplayGrid {
			gw, gh := measureGridIntrinsic(n, innerMaxW, innerMaxH)
			w = gw + extraW
			h = gh + extraH
			break
		}

		isRow := n.Style.FlexDirection.IsRow()
		mainGap := n.Style.EffectiveRowGap()
		if isRow {
			mainGap = n.Style.EffectiveColGap()
		}

		flowCount := 0
		sumMain := 0
		maxCross := 0
		for _, ch := range n.Children {
			if ch.Style.Position == style.PositionAbsolute {
				continue
			}
			cw, chH := measureIntrinsic(ch, innerMaxW, innerMaxH)
			cw += ch.Style.Margin.Horizontal()
			chH += ch.Style.Margin.Vertical()
			if isRow {
				sumMain += cw
				if chH > maxCross {
					maxCross = chH
				}
			} else {
				sumMain += chH
				if cw > maxCross {
					maxCross = cw
				}
			}
			flowCount++
		}
		if flowCount > 1 {
			sumMain += (flowCount - 1) * mainGap
		}
		if isRow {
			w = sumMain + extraW
			h = maxCross + extraH
		} else {
			w = maxCross + extraW
			h = sumMain + extraH
		}
	}

	if hasW {
		w = explicitW
	}
	if hasH {
		h = explicitH
	}
	w = clampSize(w, n.Style.MinWidth, n.Style.MaxWidth)
	h = clampSize(h, n.Style.MinHeight, n.Style.MaxHeight)

	n.cachedMaxW = maxW
	n.cachedIntrinsicW = w
	n.cachedIntrinsicH = h
	n.intrinsicValid = true
	return w, h
}

func clampSize(val, minV, maxV int) int {
	if minV > 0 && val < minV {
		val = minV
	}
	if maxV > 0 && val > maxV {
		val = maxV
	}
	return val
}

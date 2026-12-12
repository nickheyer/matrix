package matrix

import "math"

type gridPlacement struct {
	node    *HostNode
	col     int
	row     int
	colSpan int
	rowSpan int
}

type occupancyGrid struct {
	cols int
	rows int
	runs [][]colRun
}

type colRun struct{ lo, hi int }

func newOccupancyGrid(cols, rows int) *occupancyGrid {
	g := &occupancyGrid{cols: max(1, cols), rows: max(0, rows)}
	if g.rows > 0 {
		g.runs = make([][]colRun, g.rows)
	}
	return g
}

func (g *occupancyGrid) ensure(minCols, minRows int) {
	if minCols > g.cols {
		g.cols = minCols
	}
	if minRows > len(g.runs) {
		g.runs = append(g.runs, make([][]colRun, minRows-len(g.runs))...)
	}
	if len(g.runs) > g.rows {
		g.rows = len(g.runs)
	}
}

func lastRunBefore(row []colRun, col int) int {
	lo, hi := 0, len(row)
	for lo < hi {
		mid := (lo + hi) / 2
		if row[mid].lo < col {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo - 1
}

func (g *occupancyGrid) blocker(col, row, colSpan, rowSpan int) (bc, br int, ok bool) {
	end := col + colSpan
	for r := min(row+rowSpan, len(g.runs)) - 1; r >= row; r-- {
		runs := g.runs[r]
		if i := lastRunBefore(runs, end); i >= 0 && runs[i].hi > col {
			return min(runs[i].hi, end) - 1, r, true
		}
	}
	return 0, 0, false
}

func (g *occupancyGrid) mark(col, row, colSpan, rowSpan int) {
	g.ensure(col+colSpan, row+rowSpan)
	lo, hi := col, col+colSpan
	for r := row; r < row+rowSpan; r++ {
		runs := g.runs[r]
		first := lastRunBefore(runs, lo)
		if first < 0 || runs[first].hi < lo {
			first++
		}
		last := first
		nlo, nhi := lo, hi
		for last < len(runs) && runs[last].lo <= hi {
			nlo, nhi = min(nlo, runs[last].lo), max(nhi, runs[last].hi)
			last++
		}
		if last == first {
			runs = append(runs, colRun{})
			copy(runs[first+1:], runs[first:])
		} else if last > first+1 {
			runs = append(runs[:first+1], runs[last:]...)
		}
		runs[first] = colRun{nlo, nhi}
		g.runs[r] = runs
	}
}

const maxGridTracks = 10000

func clampGridSpan(span int) int {
	return min(max(1, span), maxGridTracks)
}

func clampGridArea(start, span int) (int, int) {
	if start >= maxGridTracks {
		return maxGridTracks - 1, 1
	}
	return start, min(span, maxGridTracks-start)
}

func placeGridItems(parent *HostNode, flow []*HostNode) (placements []gridPlacement, numCols, numRows int) {
	if len(flow) == 0 {
		return nil, len(parent.style.GridTemplateColumns), len(parent.style.GridTemplateRows)
	}

	expCols := len(parent.style.GridTemplateColumns)
	expRows := len(parent.style.GridTemplateRows)
	flowCol := parent.style.GridAutoFlow.IsColumn()
	dense := parent.style.GridAutoFlow.IsDense()

	if expCols == 0 && !flowCol {
		expCols = 1
	}
	if expRows == 0 && flowCol {
		expRows = 1
	}

	occ := newOccupancyGrid(max(1, expCols), expRows)
	placements = make([]gridPlacement, len(flow))
	placed := make([]bool, len(flow))

	spanOf := func(n *HostNode) (int, int) {
		return clampGridSpan(n.style.ColSpan), clampGridSpan(n.style.RowSpan)
	}

	for i, ch := range flow {
		if ch.style.GridColumn > 0 && ch.style.GridRow > 0 {
			cs, rs := spanOf(ch)
			c, cs := clampGridArea(ch.style.GridColumn-1, cs)
			r, rs := clampGridArea(ch.style.GridRow-1, rs)
			occ.mark(c, r, cs, rs)
			placements[i] = gridPlacement{node: ch, col: c, row: r, colSpan: cs, rowSpan: rs}
			placed[i] = true
		}
	}

	place := func(i, c, r, cs, rs int) (int, int, int, int) {
		c, cs = clampGridArea(c, cs)
		r, rs = clampGridArea(r, rs)
		occ.mark(c, r, cs, rs)
		placements[i] = gridPlacement{node: flow[i], col: c, row: r, colSpan: cs, rowSpan: rs}
		placed[i] = true
		return c, r, cs, rs
	}

	for i, ch := range flow {
		if placed[i] {
			continue
		}
		cs, rs := spanOf(ch)
		if !flowCol && ch.style.GridRow > 0 {
			r, rs := clampGridArea(ch.style.GridRow-1, rs)
			c := 0
			for bc, _, ok := occ.blocker(c, r, cs, rs); ok; bc, _, ok = occ.blocker(c, r, cs, rs) {
				c = bc + 1
			}
			place(i, c, r, cs, rs)
		} else if flowCol && ch.style.GridColumn > 0 {
			c, cs := clampGridArea(ch.style.GridColumn-1, cs)
			r := 0
			for _, br, ok := occ.blocker(c, r, cs, rs); ok; _, br, ok = occ.blocker(c, r, cs, rs) {
				r = br + 1
			}
			place(i, c, r, cs, rs)
		}
	}

	// The implicit grid has room, from the first item on, for the item that reaches furthest
	// across the flow axis.
	furthest := 0
	for i, ch := range flow {
		if placed[i] {
			continue
		}
		cs, rs := spanOf(ch)
		line, span := ch.style.GridColumn, cs
		if flowCol {
			line, span = ch.style.GridRow, rs
		}
		start := 0
		if line > 0 {
			start, span = clampGridArea(line-1, span)
		}
		furthest = max(furthest, start+span)
	}

	cursorRow, cursorCol := 0, 0
	for i, ch := range flow {
		if placed[i] {
			continue
		}
		cs, rs := spanOf(ch)
		if !flowCol {
			maxCols := max(occ.cols, expCols, furthest)
			if ch.style.GridColumn > 0 {
				c, cs := clampGridArea(ch.style.GridColumn-1, cs)
				r := 0
				if !dense {
					r = cursorRow
					if c < cursorCol {
						r++
					}
				}
				for _, br, ok := occ.blocker(c, r, cs, rs); ok; _, br, ok = occ.blocker(c, r, cs, rs) {
					r = br + 1
				}
				c, r, cs, _ = place(i, c, r, cs, rs)
				if !dense {
					cursorRow, cursorCol = r, c+cs
					if cursorCol >= maxCols {
						cursorRow++
						cursorCol = 0
					}
				}
				continue
			}

			r, c := cursorRow, cursorCol
			if dense {
				r, c = 0, 0
			}
			for {
				if c+cs <= maxCols {
					bc, _, ok := occ.blocker(c, r, cs, rs)
					if !ok {
						break
					}
					c = bc
				}
				c++
				if c+cs > maxCols {
					c = 0
					r++
				}
			}
			c, r, cs, _ = place(i, c, r, cs, rs)
			if !dense {
				cursorRow, cursorCol = r, c+cs
				if cursorCol >= maxCols {
					cursorRow++
					cursorCol = 0
				}
			}
		} else {
			maxRows := max(occ.rows, expRows, furthest)
			if ch.style.GridRow > 0 {
				r, rs := clampGridArea(ch.style.GridRow-1, rs)
				c := 0
				if !dense {
					c = cursorCol
					if r < cursorRow {
						c++
					}
				}
				for bc, _, ok := occ.blocker(c, r, cs, rs); ok; bc, _, ok = occ.blocker(c, r, cs, rs) {
					c = bc + 1
				}
				c, r, _, rs = place(i, c, r, cs, rs)
				if !dense {
					cursorCol, cursorRow = c, r+rs
					if cursorRow >= maxRows {
						cursorCol++
						cursorRow = 0
					}
				}
				continue
			}

			r, c := cursorRow, cursorCol
			if dense {
				r, c = 0, 0
			}
			for {
				if r+rs <= maxRows {
					_, br, ok := occ.blocker(c, r, cs, rs)
					if !ok {
						break
					}
					r = br
				}
				r++
				if r+rs > maxRows {
					r = 0
					c++
				}
			}
			c, r, _, rs = place(i, c, r, cs, rs)
			if !dense {
				cursorCol, cursorRow = c, r+rs
				if cursorRow >= maxRows {
					cursorCol++
					cursorRow = 0
				}
			}
		}
	}

	numCols = max(occ.cols, expCols)
	numRows = max(occ.rows, expRows)
	return placements, numCols, numRows
}

type resolvedTrack struct {
	base      int
	maxLimit  int
	frWeight  float64
	intrinsic bool
	autoMax   bool
}

func trackDefAt(templates []GridTrack, autoDef GridTrack, idx int) GridTrack {
	if idx < len(templates) {
		return templates[idx]
	}
	return autoDef
}

func initTracks(count int, templates []GridTrack, autoDef GridTrack, avail int) []resolvedTrack {
	tracks := make([]resolvedTrack, count)
	for i := 0; i < count; i++ {
		def := trackDefAt(templates, autoDef, i)
		var rt resolvedTrack
		rt.maxLimit = -1
		switch def.kind {
		case trackKindCells:
			sz := max(0, int(math.Round(def.value)))
			rt.base = sz
			rt.maxLimit = sz
		case trackKindPct:
			sz := 0
			if avail > 0 {
				sz = max(0, int((def.value*float64(avail))/100.0))
			}
			rt.base = sz
			rt.maxLimit = sz
		case trackKindFr:
			rt.frWeight = def.value
		case trackKindMinMax:
			switch def.minKind {
			case trackKindCells:
				rt.base = max(0, int(math.Round(def.minVal)))
			case trackKindPct:
				if avail > 0 {
					rt.base = max(0, int((def.minVal*float64(avail))/100.0))
				}
			case trackKindAuto:
				rt.intrinsic = true
			}
			switch def.maxKind {
			case trackKindCells:
				rt.maxLimit = max(rt.base, int(math.Round(def.maxVal)))
			case trackKindPct:
				lim := 0
				if avail > 0 {
					lim = max(0, int((def.maxVal*float64(avail))/100.0))
				}
				rt.maxLimit = max(rt.base, lim)
			case trackKindFr:
				rt.frWeight = def.maxVal
			case trackKindAuto:
				rt.intrinsic = true
				rt.autoMax = true
			}
		default:
			rt.intrinsic = true
			rt.autoMax = true
		}
		tracks[i] = rt
	}
	return tracks
}

type trackContrib struct {
	start int
	span  int
	need  int
}

func resolveTracks(
	tracks []resolvedTrack,
	gap int,
	avail int,
	definiteAvail bool,
	stretch bool,
	spanContributions []trackContrib,
) []int {
	n := len(tracks)
	if n == 0 {
		return nil
	}

	for _, sc := range spanContributions {
		if sc.span != 1 || sc.start < 0 || sc.start >= n {
			continue
		}
		rt := &tracks[sc.start]
		if !rt.intrinsic {
			continue
		}
		need := sc.need
		if rt.maxLimit >= 0 && need > rt.maxLimit {
			need = rt.maxLimit
		}
		if need > rt.base {
			rt.base = need
		}
	}

	for _, sc := range spanContributions {
		if sc.span <= 1 || sc.start < 0 || sc.start+sc.span > n {
			continue
		}
		curSum := (sc.span - 1) * gap
		flexCount := 0
		for i := sc.start; i < sc.start+sc.span; i++ {
			curSum += tracks[i].base
			if tracks[i].intrinsic || tracks[i].frWeight > 0 {
				flexCount++
			}
		}
		extra := sc.need - curSum
		if extra <= 0 || flexCount == 0 {
			continue
		}
		per := extra / flexCount
		rem := extra % flexCount
		for i := sc.start; i < sc.start+sc.span; i++ {
			if !tracks[i].intrinsic && tracks[i].frWeight <= 0 {
				continue
			}
			add := per
			if rem > 0 {
				add++
				rem--
			}
			next := tracks[i].base + add
			if tracks[i].maxLimit >= 0 && next > tracks[i].maxLimit {
				next = tracks[i].maxLimit
			}
			if next > tracks[i].base {
				tracks[i].base = next
			}
		}
	}

	sizes := make([]int, n)
	for i := range tracks {
		sizes[i] = tracks[i].base
	}

	free := math.MaxInt
	if definiteAvail {
		free = avail - max(0, n-1)*gap
		for _, sz := range sizes {
			free -= sz
		}
	}
	growTracks(sizes, free, func(i int) int {
		if tracks[i].frWeight > 0 || tracks[i].maxLimit < 0 {
			return sizes[i]
		}
		return tracks[i].maxLimit
	})

	if !definiteAvail || avail <= 0 {
		return sizes
	}

	expandFlexibleTracks(tracks, sizes, gap, avail)

	if stretch {
		free = avail - max(0, n-1)*gap
		for _, sz := range sizes {
			free -= sz
		}
		growTracks(sizes, free, func(i int) int {
			if tracks[i].autoMax && tracks[i].frWeight <= 0 {
				return math.MaxInt
			}
			return sizes[i]
		})
	}
	return sizes
}

func growTracks(sizes []int, free int, limit func(i int) int) {
	for free > 0 {
		growable := 0
		for i := range sizes {
			if sizes[i] < limit(i) {
				growable++
			}
		}
		if growable == 0 {
			return
		}
		per := max(1, free/growable)
		for i := range sizes {
			if free == 0 {
				return
			}
			if lim := limit(i); sizes[i] < lim {
				add := min(per, lim-sizes[i], free)
				sizes[i] += add
				free -= add
			}
		}
	}
}

func sizeFlexibleTracksToContent(tracks []resolvedTrack, sizes []int, gap int, contribs []trackContrib) {
	frac, flexible := 0.0, false
	for i, rt := range tracks {
		if rt.frWeight > 0 {
			flexible = true
			frac = max(frac, float64(sizes[i])/max(rt.frWeight, 1))
		}
	}
	if !flexible {
		return
	}
	for _, sc := range contribs {
		if sc.start >= 0 && sc.span >= 1 && sc.start+sc.span <= len(tracks) {
			frac = max(frac, frSizeForSpan(tracks, sizes, sc.start, sc.span, sc.need-(sc.span-1)*gap))
		}
	}
	for i, rt := range tracks {
		if rt.frWeight > 0 {
			sizes[i] = max(sizes[i], int(math.Ceil(frac*rt.frWeight-1e-9)))
		}
	}
}

func frSizeForSpan(tracks []resolvedTrack, sizes []int, start, span, space int) float64 {
	var inflexible []bool
	flexAt := func(i int) bool { return tracks[i].frWeight > 0 && (inflexible == nil || !inflexible[i-start]) }
	for {
		leftover, factors := float64(space), 0.0
		for i := start; i < start+span; i++ {
			if flexAt(i) {
				factors += tracks[i].frWeight
			} else {
				leftover -= float64(sizes[i])
			}
		}
		if factors == 0 {
			return 0
		}
		fr := leftover / max(factors, 1)
		restart := false
		for i := start; i < start+span; i++ {
			if flexAt(i) && fr*tracks[i].frWeight < float64(sizes[i]) {
				if inflexible == nil {
					inflexible = make([]bool, span)
				}
				inflexible[i-start] = true
				restart = true
			}
		}
		if !restart {
			return max(fr, 0)
		}
	}
}

func expandFlexibleTracks(tracks []resolvedTrack, sizes []int, gap, avail int) {
	n := len(tracks)
	totalGaps := max(0, n-1) * gap
	frozen := make([]bool, n)
	nonFlexSum := 0
	flexCount := 0
	for i, rt := range tracks {
		if rt.frWeight <= 0 {
			frozen[i] = true
			nonFlexSum += sizes[i]
		} else {
			flexCount++
		}
	}
	if flexCount == 0 {
		return
	}

	leftoverSpace := avail - totalGaps - nonFlexSum
	if leftoverSpace <= 0 {
		return
	}

	for {
		totalFr := 0.0
		for i, rt := range tracks {
			if !frozen[i] {
				totalFr += rt.frWeight
			}
		}
		if totalFr <= 0 {
			break
		}
		div := totalFr
		if div < 1.0 {
			div = 1.0
		}
		unit := float64(leftoverSpace) / div

		violated := false
		for i, rt := range tracks {
			if frozen[i] {
				continue
			}
			share := unit * rt.frWeight
			if share < float64(rt.base) {
				frozen[i] = true
				sizes[i] = rt.base
				leftoverSpace -= rt.base
				violated = true
			}
		}
		if !violated {
			distributed := 0
			for i, rt := range tracks {
				if frozen[i] {
					continue
				}
				alloc := int(math.Floor(unit * rt.frWeight))
				if alloc < rt.base {
					alloc = rt.base
				}
				sizes[i] = alloc
				distributed += alloc
			}
			if totalFr >= 1.0 {
				rem := leftoverSpace - distributed
				for i := range tracks {
					if rem <= 0 {
						break
					}
					if !frozen[i] {
						sizes[i]++
						rem--
					}
				}
			}
			break
		}
		if leftoverSpace <= 0 {
			break
		}
	}
}

func trackOffsets(sizes []int, gap int) ([]int, int) {
	if len(sizes) == 0 {
		return nil, 0
	}
	offs := make([]int, len(sizes))
	cursor := 0
	for i, sz := range sizes {
		offs[i] = cursor
		cursor += sz
		if i+1 < len(sizes) {
			cursor += gap
		}
	}
	return offs, cursor
}

func spanExtent(sizes []int, start, span, gap int) int {
	total := 0
	end := min(len(sizes), start+span)
	for i := start; i < end; i++ {
		total += sizes[i]
		if i+1 < end {
			total += gap
		}
	}
	return total
}

func layoutGridChildren(parent *HostNode, childClip Rect, lp *layoutPass) {
	var flow []*HostNode
	var absNodes []*HostNode
	for _, ch := range parent.children {
		if ch.style.Position == PositionAbsolute {
			absNodes = append(absNodes, ch)
		} else {
			flow = append(flow, ch)
		}
	}

	innerW := parent.contentRect.W
	innerH := parent.contentRect.H
	colGap := parent.style.effectiveColGap()
	rowGap := parent.style.effectiveRowGap()

	placements, numCols, numRows := placeGridItems(parent, flow)

	colTracks := initTracks(numCols, parent.style.GridTemplateColumns, parent.style.GridAutoColumns, innerW)
	colContribs := make([]trackContrib, 0, len(placements))
	for _, pl := range placements {
		ch := pl.node
		needIntrinsic := false
		for c := pl.col; c < pl.col+pl.colSpan && c < numCols; c++ {
			if colTracks[c].intrinsic || (pl.colSpan > 1 && colTracks[c].frWeight > 0) {
				needIntrinsic = true
				break
			}
		}
		if !needIntrinsic {
			continue
		}
		cw, _ := gridItemContribW(ch, innerW, innerH)
		colContribs = append(colContribs, trackContrib{start: pl.col, span: pl.colSpan, need: cw})
	}
	colSizes := resolveTracks(colTracks, colGap, innerW, innerW > 0, true, colContribs)
	colOffsets, totalW := trackOffsets(colSizes, colGap)

	rowTracks := initTracks(numRows, parent.style.GridTemplateRows, parent.style.GridAutoRows, innerH)
	rowContribs := make([]trackContrib, 0, len(placements))
	for _, pl := range placements {
		ch := pl.node
		needIntrinsic := false
		for r := pl.row; r < pl.row+pl.rowSpan && r < numRows; r++ {
			if rowTracks[r].intrinsic || (pl.rowSpan > 1 && rowTracks[r].frWeight > 0) {
				needIntrinsic = true
				break
			}
		}
		if !needIntrinsic {
			continue
		}
		cellW := max(0, spanExtent(colSizes, pl.col, pl.colSpan, colGap)-ch.style.Margin.Horizontal())
		chH, _ := gridItemContribH(parent, ch, cellW, innerH)
		rowContribs = append(rowContribs, trackContrib{start: pl.row, span: pl.rowSpan, need: chH})
	}
	rowSizes := resolveTracks(rowTracks, rowGap, innerH, innerH > 0, true, rowContribs)
	rowOffsets, totalH := trackOffsets(rowSizes, rowGap)

	for _, pl := range placements {
		ch := pl.node
		areaX := parent.contentRect.X + colOffsets[pl.col] - parent.scrollX
		areaY := parent.contentRect.Y + rowOffsets[pl.row] - parent.scrollY
		areaW := spanExtent(colSizes, pl.col, pl.colSpan, colGap)
		areaH := spanExtent(rowSizes, pl.row, pl.rowSpan, rowGap)

		availItemW := max(0, areaW-ch.style.Margin.Horizontal())
		availItemH := max(0, areaH-ch.style.Margin.Vertical())

		jAlign := ch.style.JustifySelf.OrDefault(parent.style.JustifyItems.OrDefault(AlignStretch))
		aAlign := ch.style.AlignSelf.OrDefault(parent.style.AlignItems.OrDefault(AlignStretch))

		var iw int
		if rw, ok := ch.style.Width.Resolve(availItemW); ok {
			iw = rw
		} else if jAlign == AlignStretch {
			iw = availItemW
		} else {
			iw, _ = measureIntrinsic(ch, availItemW, availItemH)
		}
		iw = clampSize(iw, ch.style.MinWidth, ch.style.MaxWidth)

		var ih int
		if rh, ok := ch.style.Height.Resolve(availItemH); ok {
			ih = rh
		} else if aAlign == AlignStretch {
			ih = availItemH
		} else {
			_, ih, _ = measureAtWidth(ch, iw, availItemH)
		}
		ih = clampSize(ih, ch.style.MinHeight, ch.style.MaxHeight)

		ix := areaX + ch.style.Margin.Left
		switch jAlign {
		case AlignCenter:
			ix = areaX + ch.style.Margin.Left + (areaW-iw-ch.style.Margin.Horizontal())/2
		case AlignEnd:
			ix = areaX + areaW - iw - ch.style.Margin.Right
		}

		iy := areaY + ch.style.Margin.Top
		switch aAlign {
		case AlignCenter:
			iy = areaY + ch.style.Margin.Top + (areaH-ih-ch.style.Margin.Vertical())/2
		case AlignEnd:
			iy = areaY + areaH - ih - ch.style.Margin.Bottom
		}

		layoutNode(ch, ix, iy, iw, ih, childClip, lp)
	}

	parent.contentW = totalW
	parent.contentH = totalH

	if len(absNodes) > 0 {
		layoutAbsoluteChildren(parent, childClip, lp)
	}
}

func gridItemContribW(ch *HostNode, availW, availH int) (int, bool) {
	var cw int
	dependsH := false
	measureIt := func() {
		cw, _, dependsH = measure(ch, max(0, availW-ch.style.Margin.Horizontal()), max(0, availH-ch.style.Margin.Vertical()))
	}
	switch ch.style.Width.unit {
	case unitCells:
		cw, _ = ch.style.Width.Resolve(availW)
	case unitPercent:
		measureWithAuto(ch, true, false, measureIt)
	default:
		measureIt()
	}
	return clampSize(cw, ch.style.MinWidth, ch.style.MaxWidth) + ch.style.Margin.Horizontal(), dependsH
}

func gridItemContribH(parent, ch *HostNode, cellW, availH int) (int, bool) {
	var chH int
	dependsH := false
	measureIt := func() {
		_, chH, dependsH = gridItemHeight(parent, ch, cellW, max(0, availH-ch.style.Margin.Vertical()))
	}
	switch ch.style.Height.unit {
	case unitCells:
		chH, _ = ch.style.Height.Resolve(availH)
	case unitPercent:
		measureWithAuto(ch, false, true, measureIt)
	default:
		measureIt()
	}
	return clampSize(chH, ch.style.MinHeight, ch.style.MaxHeight) + ch.style.Margin.Vertical(), dependsH
}

func measureWithAuto(n *HostNode, autoW, autoH bool, fn func()) {
	savedW, savedH := n.style.Width, n.style.Height
	savedValid, savedN, savedNext := n.intrinsicValid, n.measureN, n.measureNext
	savedCache, savedSpill, savedSpillGen := n.measureCache, n.measureSpill, n.measureSpillGen
	if autoW {
		n.style.Width = Auto()
	}
	if autoH {
		n.style.Height = Auto()
	}
	n.intrinsicValid = false
	n.measureSpill = nil

	fn()

	n.style.Width, n.style.Height = savedW, savedH
	n.intrinsicValid, n.measureN, n.measureNext = savedValid, savedN, savedNext
	n.measureCache, n.measureSpill, n.measureSpillGen = savedCache, savedSpill, savedSpillGen
}

func gridItemHeight(parent, ch *HostNode, cellW, maxH int) (int, int, bool) {
	jAlign := ch.style.JustifySelf.OrDefault(parent.style.JustifyItems.OrDefault(AlignStretch))
	if jAlign == AlignStretch && ch.style.Width.IsAuto() {
		return measureAtWidth(ch, clampSize(cellW, ch.style.MinWidth, ch.style.MaxWidth), maxH)
	}
	w, h, d := measure(ch, cellW, maxH)
	if w > cellW {
		return measureAtWidth(ch, w, maxH)
	}
	return w, h, d
}

func measureGridIntrinsic(parent *HostNode, maxW, maxH int) (int, int, bool) {
	var flow []*HostNode
	for _, ch := range parent.children {
		if ch.style.Position != PositionAbsolute {
			flow = append(flow, ch)
		}
	}

	colGap := parent.style.effectiveColGap()
	rowGap := parent.style.effectiveRowGap()
	placements, numCols, numRows := placeGridItems(parent, flow)
	dependsH := tracksReadAvail(parent.style.GridTemplateRows, parent.style.GridAutoRows, numRows)

	colTracks := initTracks(numCols, parent.style.GridTemplateColumns, parent.style.GridAutoColumns, maxW)
	colContribs := make([]trackContrib, 0, len(placements))
	for _, pl := range placements {
		ch := pl.node
		cw, chDependsH := gridItemContribW(ch, maxW, maxH)
		dependsH = dependsH || chDependsH
		colContribs = append(colContribs, trackContrib{start: pl.col, span: pl.colSpan, need: cw})
	}
	colSizes := resolveTracks(colTracks, colGap, maxW, maxW > 0, false, colContribs)
	if maxW <= 0 {
		sizeFlexibleTracksToContent(colTracks, colSizes, colGap, colContribs)
	}
	_, totalW := trackOffsets(colSizes, colGap)

	rowTracks := initTracks(numRows, parent.style.GridTemplateRows, parent.style.GridAutoRows, maxH)
	rowContribs := make([]trackContrib, 0, len(placements))
	for _, pl := range placements {
		ch := pl.node
		cellW := max(0, spanExtent(colSizes, pl.col, pl.colSpan, colGap)-ch.style.Margin.Horizontal())
		chH, chDependsH := gridItemContribH(parent, ch, cellW, maxH)
		dependsH = dependsH || chDependsH
		rowContribs = append(rowContribs, trackContrib{start: pl.row, span: pl.rowSpan, need: chH})
	}
	rowSizes := resolveTracks(rowTracks, rowGap, maxH, false, false, rowContribs)
	sizeFlexibleTracksToContent(rowTracks, rowSizes, rowGap, rowContribs)
	_, totalH := trackOffsets(rowSizes, rowGap)
	return totalW, totalH, dependsH
}

func tracksReadAvail(templates []GridTrack, autoDef GridTrack, count int) bool {
	isPct := func(t GridTrack) bool {
		return t.kind == trackKindPct ||
			(t.kind == trackKindMinMax && (t.minKind == trackKindPct || t.maxKind == trackKindPct))
	}
	for i := 0; i < count && i < len(templates); i++ {
		if isPct(templates[i]) {
			return true
		}
	}
	return count > len(templates) && isPct(autoDef)
}

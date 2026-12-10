package layout

import (
	"math"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

type gridPlacement struct {
	node    *Node
	col     int // 0-based
	row     int // 0-based
	colSpan int // >= 1
	rowSpan int // >= 1
}

// occupancyGrid records which cells of the grid are taken. Each row holds its occupied columns
// as sorted, disjoint, non-adjacent runs, so its size follows the number of placed areas rather
// than the number of tracks: an area spanning ten thousand columns is one run per row it covers.
type occupancyGrid struct {
	cols int
	rows int
	runs [][]colRun // runs[row]
}

// colRun is the occupied column range [lo, hi).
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

// lastRunBefore returns the index of the last run of row that starts before col, or -1.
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

// blocker returns an occupied cell of the area, or ok == false when the area is free. It scans
// from the area's bottom-right, so the cell has the area's last occupied row. Every probe position
// up to and including that row (or column) on the probed axis still overlaps the cell, so a
// placement search resumes just past it instead of re-scanning the area one track at a time.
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
		// Runs first..last-1 touch or overlap [lo, hi): they are replaced by their union with it.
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

// maxGridTracks limits explicit grid lines and spans per axis. Placement sizes its occupancy grid
// and track arrays from them, so unbounded values exhaust memory; CSS Grid §9.3 lets UAs clamp
// the implicit grid (to at least lines -10000..10000) and clamp grid areas into it.
const maxGridTracks = 10000

func clampGridSpan(span int) int {
	return min(max(1, span), maxGridTracks)
}

// clampGridArea clamps a 0-based start track and span into the limited grid: an area spanning
// past the limit ends at its last line, one starting past it moves into the last track with span 1.
func clampGridArea(start, span int) (int, int) {
	if start >= maxGridTracks {
		return maxGridTracks - 1, 1
	}
	return start, min(span, maxGridTracks-start)
}

// placeGridItems executes CSS Grid 2D auto-placement (explicit -> single-axis pinned -> auto flow).
func placeGridItems(parent *Node, flow []*Node) (placements []gridPlacement, numCols, numRows int) {
	if len(flow) == 0 {
		return nil, len(parent.Style.GridTemplateColumns), len(parent.Style.GridTemplateRows)
	}

	expCols := len(parent.Style.GridTemplateColumns)
	expRows := len(parent.Style.GridTemplateRows)
	flowCol := parent.Style.GridAutoFlow.IsColumn()
	dense := parent.Style.GridAutoFlow.IsDense()

	if expCols == 0 && !flowCol {
		expCols = 1
	}
	if expRows == 0 && flowCol {
		expRows = 1
	}

	occ := newOccupancyGrid(max(1, expCols), expRows)
	placements = make([]gridPlacement, len(flow))
	placed := make([]bool, len(flow))

	spanOf := func(n *Node) (int, int) {
		return clampGridSpan(n.Style.ColSpan), clampGridSpan(n.Style.RowSpan)
	}

	// Pass 1: Definite placement on both axes (GridColumn > 0 && GridRow > 0).
	for i, ch := range flow {
		if ch.Style.GridColumn > 0 && ch.Style.GridRow > 0 {
			cs, rs := spanOf(ch)
			c, cs := clampGridArea(ch.Style.GridColumn-1, cs)
			r, rs := clampGridArea(ch.Style.GridRow-1, rs)
			occ.mark(c, r, cs, rs)
			placements[i] = gridPlacement{node: ch, col: c, row: r, colSpan: cs, rowSpan: rs}
			placed[i] = true
		}
	}

	// place clamps an area found by auto-placement into the limited grid exactly like an explicit
	// one (it may run past the last track), then marks and records it.
	place := func(i, c, r, cs, rs int) (int, int, int, int) {
		c, cs = clampGridArea(c, cs)
		r, rs = clampGridArea(r, rs)
		occ.mark(c, r, cs, rs)
		placements[i] = gridPlacement{node: flow[i], col: c, row: r, colSpan: cs, rowSpan: rs}
		placed[i] = true
		return c, r, cs, rs
	}

	// Pass 2: Locked on the primary axis (Row in row-flow, Column in col-flow).
	for i, ch := range flow {
		if placed[i] {
			continue
		}
		cs, rs := spanOf(ch)
		if !flowCol && ch.Style.GridRow > 0 {
			r, rs := clampGridArea(ch.Style.GridRow-1, rs)
			c := 0
			for bc, _, ok := occ.blocker(c, r, cs, rs); ok; bc, _, ok = occ.blocker(c, r, cs, rs) {
				c = bc + 1
			}
			place(i, c, r, cs, rs)
		} else if flowCol && ch.Style.GridColumn > 0 {
			c, cs := clampGridArea(ch.Style.GridColumn-1, cs)
			r := 0
			for _, br, ok := occ.blocker(c, r, cs, rs); ok; _, br, ok = occ.blocker(c, r, cs, rs) {
				r = br + 1
			}
			place(i, c, r, cs, rs)
		}
	}

	// Pass 3: Remaining auto-placed items (and secondary-axis locked items).
	cursorRow, cursorCol := 0, 0
	for i, ch := range flow {
		if placed[i] {
			continue
		}
		cs, rs := spanOf(ch)
		if !flowCol {
			// Row-major placement.
			maxCols := max(occ.cols, max(1, expCols))
			if cs > maxCols {
				maxCols = cs
			}
			if ch.Style.GridColumn > 0 {
				c, cs := clampGridArea(ch.Style.GridColumn-1, cs)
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
					c = bc // resume past the occupied cell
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
			// Column-major placement.
			maxRows := max(occ.rows, max(1, expRows))
			if rs > maxRows {
				maxRows = rs
			}
			if ch.Style.GridRow > 0 {
				r, rs := clampGridArea(ch.Style.GridRow-1, rs)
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
					r = br // resume past the occupied cell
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
	maxLimit  int // -1 = unbounded
	frWeight  float64
	intrinsic bool // accepts content-based sizing
	autoMax   bool // max sizing function is auto (stretched by §12.8)
}

func trackDefAt(templates []style.GridTrack, autoDef style.GridTrack, idx int) style.GridTrack {
	if idx < len(templates) {
		return templates[idx]
	}
	return autoDef
}

func initTracks(count int, templates []style.GridTrack, autoDef style.GridTrack, avail int) []resolvedTrack {
	tracks := make([]resolvedTrack, count)
	for i := 0; i < count; i++ {
		def := trackDefAt(templates, autoDef, i)
		var rt resolvedTrack
		rt.maxLimit = -1
		switch def.Kind {
		case style.TrackKindCells:
			sz := max(0, int(math.Round(def.Value)))
			rt.base = sz
			rt.maxLimit = sz
		case style.TrackKindPct:
			sz := 0
			if avail > 0 {
				sz = max(0, int((def.Value*float64(avail))/100.0))
			}
			rt.base = sz
			rt.maxLimit = sz
		case style.TrackKindFr:
			rt.frWeight = def.Value
		case style.TrackKindMinMax:
			switch def.MinKind {
			case style.TrackKindCells:
				rt.base = max(0, int(math.Round(def.MinVal)))
			case style.TrackKindPct:
				if avail > 0 {
					rt.base = max(0, int((def.MinVal*float64(avail))/100.0))
				}
			case style.TrackKindAuto:
				rt.intrinsic = true
			}
			switch def.MaxKind {
			case style.TrackKindCells:
				rt.maxLimit = max(rt.base, int(math.Round(def.MaxVal)))
			case style.TrackKindPct:
				lim := 0
				if avail > 0 {
					lim = max(0, int((def.MaxVal*float64(avail))/100.0))
				}
				rt.maxLimit = max(rt.base, lim)
			case style.TrackKindFr:
				rt.frWeight = def.MaxVal
			case style.TrackKindAuto:
				rt.intrinsic = true
				rt.autoMax = true
			}
		default: // TrackKindAuto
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

// resolveTracks completes CSS Grid track sizing: intrinsic contribution -> multi-span growth ->
// maximize tracks (§12.6) -> iterative fr distribution (§12.7) -> stretch auto tracks (§12.8),
// all in exact whole cells. stretch is false when measuring the grid's content size, where
// auto tracks keep their content size.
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

	// 1. Single-track intrinsic contributions first.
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

	// 2. Multi-track spanning intrinsic contributions.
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

	// 3. Maximize tracks (CSS Grid §12.6): free space grows non-flexible tracks equally up to
	// their growth limits. With an indefinite extent (content measurement) the free space is
	// unbounded, so every such track reaches its limit.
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

	// 4. Distribute remaining free space across flexible (fr) tracks (CSS Grid §12.7).
	expandFlexibleTracks(tracks, sizes, gap, avail)

	// 5. Stretch auto tracks (CSS Grid §12.8, content distribution normal): auto-max tracks share
	// whatever free space is still left (none when fr tracks with total weight >= 1 took it).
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

// growTracks hands free cells out equally to tracks below their limit(i), freezing each at its
// limit and continuing with the rest, until the cells or the growable tracks run out.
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

// sizeFlexibleTracksToContent sizes the fr tracks of an axis whose extent is indefinite (a grid
// measured for its content height). CSS Grid §12.7.1 takes as the fr unit the largest of every fr
// track's base size per unit of flex factor and every item's contribution spread over the fr
// tracks it crosses, so each fr track fits the items in it in proportion to its factor (instead
// of collapsing to its base size, which hid every item in an fr row of an auto-height grid).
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

// frSizeForSpan finds the size of an fr (CSS Grid §12.7.1) at which the tracks start..start+span-1
// fill space: 0 when they cross no fr track. An fr track whose share would fall below its base
// size is treated as inflexible and the size found again.
func frSizeForSpan(tracks []resolvedTrack, sizes []int, start, span, space int) float64 {
	var inflexible []bool // allocated on the first restart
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

// expandFlexibleTracks sizes fr tracks from the space the other tracks leave (CSS Grid §12.7),
// freezing fr tracks whose share is below their base size, with exact integer rounding.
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
			// Hand exact rounding remainder to unfrozen fr tracks when totalFr >= 1.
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

func layoutGridChildren(parent *Node, childClip term.Rect, lp *layoutPass) {
	var flow []*Node
	var absNodes []*Node
	for _, ch := range parent.Children {
		if ch.Style.Position == style.PositionAbsolute {
			absNodes = append(absNodes, ch)
		} else {
			flow = append(flow, ch)
		}
	}

	innerW := parent.ContentRect.W
	innerH := parent.ContentRect.H
	colGap := parent.Style.EffectiveColGap()
	rowGap := parent.Style.EffectiveRowGap()

	placements, numCols, numRows := placeGridItems(parent, flow)

	// Phase 1: Resolve column track widths.
	colTracks := initTracks(numCols, parent.Style.GridTemplateColumns, parent.Style.GridAutoColumns, innerW)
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

	// Phase 2: Resolve row track heights using exact resolved column widths!
	rowTracks := initTracks(numRows, parent.Style.GridTemplateRows, parent.Style.GridAutoRows, innerH)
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
		cellW := max(0, spanExtent(colSizes, pl.col, pl.colSpan, colGap)-ch.Style.Margin.Horizontal())
		chH, _ := gridItemContribH(parent, ch, cellW, innerH)
		rowContribs = append(rowContribs, trackContrib{start: pl.row, span: pl.rowSpan, need: chH})
	}
	rowSizes := resolveTracks(rowTracks, rowGap, innerH, innerH > 0, true, rowContribs)
	rowOffsets, totalH := trackOffsets(rowSizes, rowGap)

	// Phase 3: Position & lay out every grid item inside its spanned cell area.
	for _, pl := range placements {
		ch := pl.node
		areaX := parent.ContentRect.X + colOffsets[pl.col] - parent.ScrollX
		areaY := parent.ContentRect.Y + rowOffsets[pl.row] - parent.ScrollY
		areaW := spanExtent(colSizes, pl.col, pl.colSpan, colGap)
		areaH := spanExtent(rowSizes, pl.row, pl.rowSpan, rowGap)

		availItemW := max(0, areaW-ch.Style.Margin.Horizontal())
		availItemH := max(0, areaH-ch.Style.Margin.Vertical())

		jAlign := parent.Style.JustifyItems
		if ch.Style.HasJustifySelf {
			jAlign = ch.Style.JustifySelf
		}
		aAlign := parent.Style.AlignItems
		if ch.Style.HasAlignSelf {
			aAlign = ch.Style.AlignSelf
		}

		var iw int
		if rw, ok := ch.Style.Width.Resolve(availItemW); ok {
			iw = rw
		} else if jAlign == style.AlignStretch {
			iw = availItemW
		} else {
			iw, _ = measureIntrinsic(ch, availItemW, availItemH)
		}
		iw = clampSize(iw, ch.Style.MinWidth, ch.Style.MaxWidth)

		var ih int
		if rh, ok := ch.Style.Height.Resolve(availItemH); ok {
			ih = rh
		} else if aAlign == style.AlignStretch {
			ih = availItemH
		} else {
			_, ih, _ = measureAtWidth(ch, iw, availItemH)
		}
		ih = clampSize(ih, ch.Style.MinHeight, ch.Style.MaxHeight)

		// Alignment positions the item's margin box inside its grid area.
		ix := areaX + ch.Style.Margin.Left
		switch jAlign {
		case style.AlignCenter:
			ix = areaX + ch.Style.Margin.Left + (areaW-iw-ch.Style.Margin.Horizontal())/2
		case style.AlignEnd:
			ix = areaX + areaW - iw - ch.Style.Margin.Right
		}

		iy := areaY + ch.Style.Margin.Top
		switch aAlign {
		case style.AlignCenter:
			iy = areaY + ch.Style.Margin.Top + (areaH-ih-ch.Style.Margin.Vertical())/2
		case style.AlignEnd:
			iy = areaY + areaH - ih - ch.Style.Margin.Bottom
		}

		layoutNode(ch, ix, iy, iw, ih, childClip, lp)
	}

	parent.ContentW = totalW
	parent.ContentH = totalH

	if len(absNodes) > 0 {
		layoutAbsoluteChildren(parent, childClip, lp)
	}
}

// gridItemContribW is what a grid item asks of the column tracks it spans: its margin-box
// width. availW and availH are the grid's inner extents. A fixed width is taken as it is. A
// percentage width is a percentage of the item's grid area, whose size is the very thing
// being worked out here, so - as CSS does for a percentage of an indefinite size - the item
// contributes its content width, exactly like an auto-width item; the percentage is applied
// once the area is known (layoutGridChildren, phase 3). The bool reports whether the
// measurement depends on availH.
func gridItemContribW(ch *Node, availW, availH int) (int, bool) {
	var cw int
	dependsH := false
	measureIt := func() {
		cw, _, dependsH = measure(ch, max(0, availW-ch.Style.Margin.Horizontal()), max(0, availH-ch.Style.Margin.Vertical()))
	}
	switch ch.Style.Width.Unit {
	case style.UnitCells:
		cw, _ = ch.Style.Width.Resolve(availW)
	case style.UnitPercent:
		measureWithAuto(ch, true, false, measureIt)
	default:
		measureIt()
	}
	return clampSize(cw, ch.Style.MinWidth, ch.Style.MaxWidth) + ch.Style.Margin.Horizontal(), dependsH
}

// gridItemContribH is gridItemContribW for the row tracks: the item's margin-box height at
// the width of its (already sized) columns, with a percentage height standing for the
// content height.
func gridItemContribH(parent, ch *Node, cellW, availH int) (int, bool) {
	var chH int
	dependsH := false
	measureIt := func() {
		_, chH, dependsH = gridItemHeight(parent, ch, cellW, max(0, availH-ch.Style.Margin.Vertical()))
	}
	switch ch.Style.Height.Unit {
	case style.UnitCells:
		chH, _ = ch.Style.Height.Resolve(availH)
	case style.UnitPercent:
		measureWithAuto(ch, false, true, measureIt)
	default:
		measureIt()
	}
	return clampSize(chH, ch.Style.MinHeight, ch.Style.MaxHeight) + ch.Style.Margin.Vertical(), dependsH
}

// measureWithAuto runs fn with n's Width and/or Height replaced by auto, and leaves no trace
// of it: the style is put back, and so is n's measurement cache, which fn's measurements of
// the altered node would otherwise poison (the cache is keyed on the arguments of a
// measurement, not on the style that was in force). Measurements of n's descendants are
// unaffected by n's own size properties and stay cached.
func measureWithAuto(n *Node, autoW, autoH bool, fn func()) {
	savedW, savedH := n.Style.Width, n.Style.Height
	savedValid, savedN, savedNext := n.intrinsicValid, n.measureN, n.measureNext
	savedCache, savedSpill, savedSpillGen := n.measureCache, n.measureSpill, n.measureSpillGen
	if autoW {
		n.Style.Width = style.Auto()
	}
	if autoH {
		n.Style.Height = style.Auto()
	}
	n.intrinsicValid = false
	n.measureSpill = nil

	fn()

	n.Style.Width, n.Style.Height = savedW, savedH
	n.intrinsicValid, n.measureN, n.measureNext = savedValid, savedN, savedNext
	n.measureCache, n.measureSpill, n.measureSpillGen = savedCache, savedSpill, savedSpillGen
}

// gridItemHeight measures an auto-height grid item for its row tracks at the width phase 3 of
// layoutGridChildren lays it out at: its area's width when stretched (Width auto), otherwise its
// natural width (which may exceed the area).
func gridItemHeight(parent, ch *Node, cellW, maxH int) (int, int, bool) {
	jAlign := parent.Style.JustifyItems
	if ch.Style.HasJustifySelf {
		jAlign = ch.Style.JustifySelf
	}
	if jAlign == style.AlignStretch && ch.Style.Width.IsAuto() {
		return measureAtWidth(ch, clampSize(cellW, ch.Style.MinWidth, ch.Style.MaxWidth), maxH)
	}
	w, h, d := measure(ch, cellW, maxH)
	if w > cellW {
		return measureAtWidth(ch, w, maxH) // laid out at its own (wider) width
	}
	return w, h, d
}

// measureGridIntrinsic returns the grid's content size and whether it depends on maxH.
func measureGridIntrinsic(parent *Node, maxW, maxH int) (int, int, bool) {
	var flow []*Node
	for _, ch := range parent.Children {
		if ch.Style.Position != style.PositionAbsolute {
			flow = append(flow, ch)
		}
	}
	if len(flow) == 0 {
		return 0, 0, false
	}

	colGap := parent.Style.EffectiveColGap()
	rowGap := parent.Style.EffectiveRowGap()
	placements, numCols, numRows := placeGridItems(parent, flow)
	dependsH := tracksReadAvail(parent.Style.GridTemplateRows, parent.Style.GridAutoRows, numRows)

	colTracks := initTracks(numCols, parent.Style.GridTemplateColumns, parent.Style.GridAutoColumns, maxW)
	colContribs := make([]trackContrib, 0, len(placements))
	for _, pl := range placements {
		ch := pl.node
		cw, chDependsH := gridItemContribW(ch, maxW, maxH)
		dependsH = dependsH || chDependsH
		colContribs = append(colContribs, trackContrib{start: pl.col, span: pl.colSpan, need: cw})
	}
	colSizes := resolveTracks(colTracks, colGap, maxW, maxW > 0, false, colContribs)
	if maxW <= 0 {
		// No width to fill: the fr columns are sized to their content, as the fr rows are
		// below. resolveTracks only distributes a definite extent over them; left alone they
		// stay at their base size, zero, and the grid would measure narrower than its items.
		sizeFlexibleTracksToContent(colTracks, colSizes, colGap, colContribs)
	}
	_, totalW := trackOffsets(colSizes, colGap)

	rowTracks := initTracks(numRows, parent.Style.GridTemplateRows, parent.Style.GridAutoRows, maxH)
	rowContribs := make([]trackContrib, 0, len(placements))
	for _, pl := range placements {
		ch := pl.node
		cellW := max(0, spanExtent(colSizes, pl.col, pl.colSpan, colGap)-ch.Style.Margin.Horizontal())
		chH, chDependsH := gridItemContribH(parent, ch, cellW, maxH)
		dependsH = dependsH || chDependsH
		rowContribs = append(rowContribs, trackContrib{start: pl.row, span: pl.rowSpan, need: chH})
	}
	rowSizes := resolveTracks(rowTracks, rowGap, maxH, false, false, rowContribs)
	sizeFlexibleTracksToContent(rowTracks, rowSizes, rowGap, rowContribs)
	_, totalH := trackOffsets(rowSizes, rowGap)
	return totalW, totalH, dependsH
}

// tracksReadAvail reports whether sizing count tracks reads the container's available extent
// (percentage tracks or minmax bounds).
func tracksReadAvail(templates []style.GridTrack, autoDef style.GridTrack, count int) bool {
	isPct := func(t style.GridTrack) bool {
		return t.Kind == style.TrackKindPct ||
			(t.Kind == style.TrackKindMinMax && (t.MinKind == style.TrackKindPct || t.MaxKind == style.TrackKindPct))
	}
	for i := 0; i < count && i < len(templates); i++ {
		if isPct(templates[i]) {
			return true
		}
	}
	return count > len(templates) && isPct(autoDef)
}

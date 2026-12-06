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

type occupancyGrid struct {
	cols  int
	rows  int
	cells [][]bool // cells[row][col]
}

func newOccupancyGrid(cols, rows int) *occupancyGrid {
	g := &occupancyGrid{cols: max(1, cols), rows: max(0, rows)}
	if g.rows > 0 {
		g.cells = make([][]bool, g.rows)
		for r := range g.cells {
			g.cells[r] = make([]bool, g.cols)
		}
	}
	return g
}

func (g *occupancyGrid) ensure(minCols, minRows int) {
	if minCols > g.cols {
		for r := range g.cells {
			grown := make([]bool, minCols)
			copy(grown, g.cells[r])
			g.cells[r] = grown
		}
		g.cols = minCols
	}
	for len(g.cells) < minRows {
		g.cells = append(g.cells, make([]bool, g.cols))
	}
	if len(g.cells) > g.rows {
		g.rows = len(g.cells)
	}
}

func (g *occupancyGrid) isFree(col, row, colSpan, rowSpan int) bool {
	for r := row; r < row+rowSpan; r++ {
		if r >= len(g.cells) {
			continue
		}
		for c := col; c < col+colSpan; c++ {
			if c < len(g.cells[r]) && g.cells[r][c] {
				return false
			}
		}
	}
	return true
}

func (g *occupancyGrid) mark(col, row, colSpan, rowSpan int) {
	g.ensure(col+colSpan, row+rowSpan)
	for r := row; r < row+rowSpan; r++ {
		for c := col; c < col+colSpan; c++ {
			g.cells[r][c] = true
		}
	}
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
		cs := n.Style.ColSpan
		if cs < 1 {
			cs = 1
		}
		rs := n.Style.RowSpan
		if rs < 1 {
			rs = 1
		}
		return cs, rs
	}

	// Pass 1: Definite placement on both axes (GridColumn > 0 && GridRow > 0).
	for i, ch := range flow {
		if ch.Style.GridColumn > 0 && ch.Style.GridRow > 0 {
			cs, rs := spanOf(ch)
			c := ch.Style.GridColumn - 1
			r := ch.Style.GridRow - 1
			occ.mark(c, r, cs, rs)
			placements[i] = gridPlacement{node: ch, col: c, row: r, colSpan: cs, rowSpan: rs}
			placed[i] = true
		}
	}

	// Pass 2: Locked on the primary axis (Row in row-flow, Column in col-flow).
	for i, ch := range flow {
		if placed[i] {
			continue
		}
		cs, rs := spanOf(ch)
		if !flowCol && ch.Style.GridRow > 0 {
			r := ch.Style.GridRow - 1
			c := 0
			for !occ.isFree(c, r, cs, rs) {
				c++
			}
			occ.mark(c, r, cs, rs)
			placements[i] = gridPlacement{node: ch, col: c, row: r, colSpan: cs, rowSpan: rs}
			placed[i] = true
		} else if flowCol && ch.Style.GridColumn > 0 {
			c := ch.Style.GridColumn - 1
			r := 0
			for !occ.isFree(c, r, cs, rs) {
				r++
			}
			occ.mark(c, r, cs, rs)
			placements[i] = gridPlacement{node: ch, col: c, row: r, colSpan: cs, rowSpan: rs}
			placed[i] = true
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
				c := ch.Style.GridColumn - 1
				r := 0
				if !dense {
					r = cursorRow
					if c < cursorCol {
						r++
					}
				}
				for !occ.isFree(c, r, cs, rs) {
					r++
				}
				occ.mark(c, r, cs, rs)
				placements[i] = gridPlacement{node: ch, col: c, row: r, colSpan: cs, rowSpan: rs}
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
				if c+cs <= maxCols && occ.isFree(c, r, cs, rs) {
					break
				}
				c++
				if c+cs > maxCols {
					c = 0
					r++
				}
			}
			occ.mark(c, r, cs, rs)
			placements[i] = gridPlacement{node: ch, col: c, row: r, colSpan: cs, rowSpan: rs}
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
				r := ch.Style.GridRow - 1
				c := 0
				if !dense {
					c = cursorCol
					if r < cursorRow {
						c++
					}
				}
				for !occ.isFree(c, r, cs, rs) {
					c++
				}
				occ.mark(c, r, cs, rs)
				placements[i] = gridPlacement{node: ch, col: c, row: r, colSpan: cs, rowSpan: rs}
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
				if r+rs <= maxRows && occ.isFree(c, r, cs, rs) {
					break
				}
				r++
				if r+rs > maxRows {
					r = 0
					c++
				}
			}
			occ.mark(c, r, cs, rs)
			placements[i] = gridPlacement{node: ch, col: c, row: r, colSpan: cs, rowSpan: rs}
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
			}
		default: // TrackKindAuto
			rt.intrinsic = true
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
// iterative CSS Grid §11.7.1 fr distribution -> exact integer rounding.
func resolveTracks(
	tracks []resolvedTrack,
	gap int,
	avail int,
	definiteAvail bool,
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

	// 3. Distribute remaining free space across flexible (fr) tracks (CSS Grid §11.7.1).
	if !definiteAvail || avail <= 0 {
		return sizes
	}

	totalGaps := max(0, n-1) * gap
	frozen := make([]bool, n)
	nonFlexSum := 0
	flexCount := 0
	for i, rt := range tracks {
		if rt.frWeight <= 0 {
			frozen[i] = true
			nonFlexSum += rt.base
		} else {
			flexCount++
		}
	}
	if flexCount == 0 {
		return sizes
	}

	leftoverSpace := avail - totalGaps - nonFlexSum
	if leftoverSpace <= 0 {
		return sizes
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
	return sizes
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

func layoutGridChildren(parent *Node, childClip term.Rect, st *Stats) {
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
		var cw int
		if rw, ok := ch.Style.Width.Resolve(innerW); ok {
			cw = rw
		} else {
			cw, _ = measureIntrinsic(ch, max(0, innerW-ch.Style.Margin.Horizontal()), max(0, innerH-ch.Style.Margin.Vertical()))
		}
		cw = clampSize(cw, ch.Style.MinWidth, ch.Style.MaxWidth) + ch.Style.Margin.Horizontal()
		colContribs = append(colContribs, trackContrib{start: pl.col, span: pl.colSpan, need: cw})
	}
	colSizes := resolveTracks(colTracks, colGap, innerW, innerW > 0, colContribs)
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
		var chH int
		if rh, ok := ch.Style.Height.Resolve(innerH); ok {
			chH = rh
		} else {
			_, chH = measureIntrinsic(ch, cellW, max(0, innerH-ch.Style.Margin.Vertical()))
		}
		chH = clampSize(chH, ch.Style.MinHeight, ch.Style.MaxHeight) + ch.Style.Margin.Vertical()
		rowContribs = append(rowContribs, trackContrib{start: pl.row, span: pl.rowSpan, need: chH})
	}
	rowSizes := resolveTracks(rowTracks, rowGap, innerH, innerH > 0, rowContribs)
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
			_, ih = measureIntrinsic(ch, iw, availItemH)
		}
		ih = clampSize(ih, ch.Style.MinHeight, ch.Style.MaxHeight)

		ix := areaX + ch.Style.Margin.Left
		switch jAlign {
		case style.AlignCenter:
			ix = areaX + (areaW-iw)/2
		case style.AlignEnd:
			ix = areaX + areaW - iw - ch.Style.Margin.Right
		}

		iy := areaY + ch.Style.Margin.Top
		switch aAlign {
		case style.AlignCenter:
			iy = areaY + (areaH-ih)/2
		case style.AlignEnd:
			iy = areaY + areaH - ih - ch.Style.Margin.Bottom
		}

		layoutNode(ch, ix, iy, iw, ih, true, true, childClip, st)
	}

	parent.ContentW = totalW
	parent.ContentH = totalH

	layoutAbsoluteChildren(parent, absNodes, childClip, st)
}

func measureGridIntrinsic(parent *Node, maxW, maxH int) (int, int) {
	var flow []*Node
	for _, ch := range parent.Children {
		if ch.Style.Position != style.PositionAbsolute {
			flow = append(flow, ch)
		}
	}
	if len(flow) == 0 {
		return 0, 0
	}

	colGap := parent.Style.EffectiveColGap()
	rowGap := parent.Style.EffectiveRowGap()
	placements, numCols, numRows := placeGridItems(parent, flow)

	colTracks := initTracks(numCols, parent.Style.GridTemplateColumns, parent.Style.GridAutoColumns, maxW)
	colContribs := make([]trackContrib, 0, len(placements))
	for _, pl := range placements {
		ch := pl.node
		var cw int
		if rw, ok := ch.Style.Width.Resolve(maxW); ok {
			cw = rw
		} else {
			cw, _ = measureIntrinsic(ch, max(0, maxW-ch.Style.Margin.Horizontal()), max(0, maxH-ch.Style.Margin.Vertical()))
		}
		cw = clampSize(cw, ch.Style.MinWidth, ch.Style.MaxWidth) + ch.Style.Margin.Horizontal()
		colContribs = append(colContribs, trackContrib{start: pl.col, span: pl.colSpan, need: cw})
	}
	colSizes := resolveTracks(colTracks, colGap, maxW, maxW > 0, colContribs)
	_, totalW := trackOffsets(colSizes, colGap)

	rowTracks := initTracks(numRows, parent.Style.GridTemplateRows, parent.Style.GridAutoRows, maxH)
	rowContribs := make([]trackContrib, 0, len(placements))
	for _, pl := range placements {
		ch := pl.node
		cellW := max(0, spanExtent(colSizes, pl.col, pl.colSpan, colGap)-ch.Style.Margin.Horizontal())
		var chH int
		if rh, ok := ch.Style.Height.Resolve(maxH); ok {
			chH = rh
		} else {
			_, chH = measureIntrinsic(ch, cellW, max(0, maxH-ch.Style.Margin.Vertical()))
		}
		chH = clampSize(chH, ch.Style.MinHeight, ch.Style.MaxHeight) + ch.Style.Margin.Vertical()
		rowContribs = append(rowContribs, trackContrib{start: pl.row, span: pl.rowSpan, need: chH})
	}
	rowSizes := resolveTracks(rowTracks, rowGap, maxH, false, rowContribs)
	_, totalH := trackOffsets(rowSizes, rowGap)
	return totalW, totalH
}

package matrix

import (
	"io"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"
)

type cursorState struct {
	X, Y    int
	Visible bool
	Shape   CursorShape
}

type diffStats struct {
	CellsChanged int
	TotalCells   int
	BytesWritten int
	DiffDuration time.Duration
	FullRedraw   bool
	RowsScrolled int
	Incomplete   bool
}

type prevSixelState struct {
	ID   uint32
	Rect Rect
	Hash uint64
	Src  pixelRect
}

type dirtyRun struct {
	x0, x1 int
}

type diffRenderer struct {
	Front            *Buffer
	Back             *Buffer
	Profile          ColorProfile
	SyncOutput       bool
	SyncHold         bool
	Cursor           cursorState
	Inline           bool
	NoScrollRegions  bool
	KittyStoreBudget int
	Now              func() time.Time

	out          []byte
	hasRender    bool
	syncHeld     bool
	cursorShown  bool
	cursorAt     cursorState
	cursorStyled bool
	kitty        kittyStore
	prevSixel    []prevSixelState
	sixelStale   bool

	inlineRows  int
	inlineRow   int
	inlineErase bool

	runs     []dirtyRun
	rowStart []int

	scrollVotes    []uint8
	scrollCost     []int32
	skipScroll     bool
	ColorTolerance uint8
	MaxFrameBytes  int
	budgetRow      int

	binds [1024]uint32

	inlineMove func(buf []byte, row, col int) []byte
}

func newDiffRenderer(w, h int, profile ColorProfile) *diffRenderer {
	return &diffRenderer{
		Front:      NewBuffer(w, h),
		Back:       NewBuffer(w, h),
		Profile:    profile,
		SyncOutput: true,
		out:        make([]byte, 0, 64*1024),
	}
}

func (d *diffRenderer) resize(w, h int) {
	d.Front.Resize(w, h)
	d.Back.Resize(w, h)
	d.hasRender = false
	d.inlineErase = d.Inline && d.inlineRows > 0
	d.invalidateGraphics()
}

func (d *diffRenderer) setInlineHeight(h int) {
	if h < 1 {
		h = 1
	}
	if h == d.Back.Height {
		return
	}
	w := d.Back.Width
	d.Front.Resize(w, h)
	d.Back.Resize(w, h)
	d.hasRender = false
}

func (d *diffRenderer) resetInline() {
	d.inlineRows, d.inlineRow, d.inlineErase = 0, 0, false
	d.hasRender = false
}

func (d *diffRenderer) appendMove(buf []byte, row, col int) []byte {
	if !d.Inline {
		return appendCursorPos(buf, row, col)
	}
	if dy := (row - 1) - d.inlineRow; dy > 0 {
		for ; dy > 0; dy-- {
			buf = append(buf, '\n')
		}
	} else if dy < 0 {
		buf = append(buf, '\x1b', '[')
		buf = strconv.AppendInt(buf, int64(-dy), 10)
		buf = append(buf, 'A')
	}
	d.inlineRow = row - 1
	if col <= 1 {
		return append(buf, '\r')
	}
	buf = append(buf, '\x1b', '[')
	buf = strconv.AppendInt(buf, int64(col), 10)
	return append(buf, 'G')
}

func (d *diffRenderer) appendInlineLayout(buf []byte, height int) []byte {
	if d.inlineErase {
		buf = append(buf, seqResetSGR...)
		buf = d.appendMove(buf, 1, 1)
		buf = append(buf, "\x1b[J"...)
		for i := 1; i < height; i++ {
			buf = append(buf, '\n')
		}
		d.inlineRow, d.inlineRows, d.inlineErase = height-1, height, false
		return buf
	}
	switch {
	case d.inlineRows == 0:
		buf = append(buf, '\r')
		for i := 1; i < height; i++ {
			buf = append(buf, '\n')
		}
		d.inlineRow = height - 1
	case height > d.inlineRows:
		buf = d.appendMove(buf, d.inlineRows, 1)
		for i := d.inlineRows; i < height; i++ {
			buf = append(buf, '\n')
		}
		d.inlineRow = height - 1
	case height < d.inlineRows:
		buf = append(buf, seqResetSGR...)
		for row := height; row < d.inlineRows; row++ {
			buf = d.appendMove(buf, row+1, 1)
			buf = append(buf, "\x1b[2K"...)
		}
	}
	d.inlineRows = height
	return buf
}

func (d *diffRenderer) invalidateGraphics() {
	d.kitty.invalidate()
	d.sixelStale = true
}

func (d *diffRenderer) reportGraphicsError(imageID uint32) bool {
	return d.kitty.reportError(imageID, d.clock())
}

func (d *diffRenderer) graphicsLossPending() bool {
	return d.kitty.lossPending
}

func (d *diffRenderer) clock() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *diffRenderer) demoteRejectedImages(now time.Time) {
	kept := d.Back.images[:0]
	for i := range d.Back.images {
		img := d.Back.images[i]
		pb := img.pixels
		validKitty := img.protocol == GraphicsKitty && pb != nil && pb.Width > 0 && pb.Height > 0 &&
			len(pb.Pix) >= pb.Width*pb.Height*4 && !img.rect.Empty()
		if validKitty && d.kitty.rejected(kittyPlanUpload(&img).Key, now) {
			d.Back.blitPlacementCells(img, img.rect)
			continue
		}
		kept = append(kept, img)
	}
	clear(d.Back.images[len(kept):])
	d.Back.images = kept
	d.Back.imgIdx.n = -1
}

func (d *diffRenderer) keepSixelOffLastRow() {
	last := d.Back.Height - 1
	if last < 0 {
		return
	}
	for i := range d.Back.images {
		if img := &d.Back.images[i]; img.protocol == GraphicsSixel && img.rect.Y+img.rect.H > last {
			d.Back.occludeProtocolImagesInRect(Rect{X: 0, Y: last, W: d.Back.Width, H: 1}, GraphicsSixel)
			return
		}
	}
}

func (d *diffRenderer) clearGraphics(w io.Writer) error {
	d.prevSixel = d.prevSixel[:0]
	buf := d.out[:0]
	if d.syncHeld {
		buf = append(buf, seqEndSyncOutput...)
		d.syncHeld = false
	}
	if d.cursorStyled && w != nil {
		buf = append(buf, "\x1b[0 q"...)
		d.cursorStyled = false
	}
	if !d.kitty.active() || w == nil {
		d.kitty.reset()
	} else {
		buf = d.kitty.free(buf)
	}
	if d.Inline && d.inlineRows > 0 && w != nil {
		buf = append(buf, seqResetSGR...)
		buf = d.appendMove(buf, d.inlineRows, 1)
		buf = append(buf, "\r\n"...)
		d.inlineRows, d.inlineRow = 0, 0
		d.hasRender = false
	}
	d.out = buf
	if len(buf) == 0 || w == nil {
		return nil
	}
	_, err := w.Write(buf)
	return err
}

func (d *diffRenderer) diffEncode(forceFull bool) ([]byte, diffStats) {
	skipScroll := d.skipScroll
	d.skipScroll = false
	start := time.Now()
	if !d.hasRender {
		forceFull = true
	}

	d.syncFrontLinks()

	buf := d.out[:0]
	width := d.Back.Width
	height := d.Back.Height
	total := width * height
	changed := 0

	hold := d.SyncOutput && d.SyncHold
	if d.SyncOutput && !hold {
		buf = append(buf, seqBeginSyncOutput...)
	}
	buf = append(buf, "\x1b[?25l"...)

	inlineRowBefore, inlineRowsBefore, inlineEraseBefore := d.inlineRow, d.inlineRows, d.inlineErase
	fullRedraw := forceFull
	if d.Inline {
		buf = d.appendInlineLayout(buf, height)
		if forceFull {
			buf = append(buf, seqResetSGR...)
			blank := Cell{Rune: ' ', Width: 1, FG: DefaultColor, BG: DefaultColor}
			for y := 0; y < height; y++ {
				buf = d.appendMove(buf, y+1, 1)
				buf = append(buf, "\x1b[2K"...)
				row := d.Front.Cells[y*width : (y+1)*width]
				for i := range row {
					row[i] = blank
				}
				d.Back.dirtyRows[y] = true
			}
			if len(d.prevSixel) > 0 {
				d.sixelStale = true
			}
			forceFull = false
		}
	} else if forceFull {
		buf = append(buf, "\x1b[0m\x1b[H"...)
	}

	now := start
	if d.Now != nil {
		now = d.Now()
	}
	if d.kitty.rejectCount() > 0 && len(d.Back.images) > 0 {
		d.demoteRejectedImages(now)
	}
	d.keepSixelOffLastRow()

	hasGraphics := len(d.Back.images) > 0 || d.kitty.pending() || len(d.prevSixel) > 0
	graphicsEmitted := false
	if hasGraphics {
		if !forceFull {
			for _, old := range d.prevSixel {
				cur, found := findSixelPlacement(d.Back.images, old.ID)
				if !found || cur.rect != old.Rect || cur.hash != old.Hash || normalizeSourceRect(cur.pixels, cur.src) != old.Src {
					d.invalidateFrontRect(old.Rect)
				}
			}
		}
		if cap(d.rowStart) < height+1 {
			d.rowStart = make([]int, height+1)
		}
		d.rowStart = d.rowStart[:height+1]
		d.runs = d.runs[:0]
	}

	rowsScrolled := 0
	if !forceFull && !d.Inline && !hasGraphics && !d.NoScrollRegions && !scrollRegionsOff && !skipScroll {
		buf, rowsScrolled = d.appendScrolls(buf)
	}

	dc := diffCursor{termX: -1, termY: -1}
	incomplete := false

	if !forceFull && !hasGraphics && d.MaxFrameBytes > 0 {
		anySubtle := false
		// Pass 1: emit all high-priority changes (glyph/attr/border/text/overlay and contrast >= 24)
		// atomically across the entire screen so moving objects never slice or tear across frames.
		for y := 0; y < height; y++ {
			if !d.Back.dirtyRows[y] {
				continue
			}
			rowBase := y * width
			back := d.Back.Cells[rowBase : rowBase+width]
			front := d.Front.Cells[rowBase : rowBase+width]
			hasSubtle := false
			for x := 0; x < width; x++ {
				nc := &back[x]
				if sameCellTol(nc, &front[x], d.ColorTolerance) {
					continue
				}
				if nc.Width == 0 {
					front[x] = *nc
					continue
				}
				if isSubtleCellChange(nc, &front[x]) {
					hasSubtle = true
					anySubtle = true
					continue
				}
				buf = dc.emitCell(d, buf, y, x, rowBase+x, back, nc, false)
			}
			if !hasSubtle {
				d.Back.dirtyRows[y] = false
			}
		}

		// Pass 2: spend remaining byte budget on subtle background drift in round-robin row order.
		if anySubtle && height > 0 {
			startY := d.budgetRow % height
			nextBudgetRow := startY
			advancedBudget := false
			for step := 0; step < height; step++ {
				y := (startY + step) % height
				if !d.Back.dirtyRows[y] {
					continue
				}
				rowBase := y * width
				back := d.Back.Cells[rowBase : rowBase+width]
				front := d.Front.Cells[rowBase : rowBase+width]
				rowDeferred := false
				for x := 0; x < width; x++ {
					nc := &back[x]
					if sameCellTol(nc, &front[x], d.ColorTolerance) {
						continue
					}
					if nc.Width == 0 {
						front[x] = *nc
						continue
					}
					if len(buf) >= d.MaxFrameBytes {
						rowDeferred = true
						break
					}
					buf = dc.emitCell(d, buf, y, x, rowBase+x, back, nc, false)
				}
				if !rowDeferred {
					d.Back.dirtyRows[y] = false
				} else {
					incomplete = true
					if !advancedBudget {
						nextBudgetRow = y
						advancedBudget = true
					}
				}
				if len(buf) >= d.MaxFrameBytes {
					break
				}
			}
			if incomplete {
				d.budgetRow = nextBudgetRow
			} else {
				d.budgetRow = 0
			}
		} else if !anySubtle {
			d.budgetRow = 0
		}
	} else {
		for y := 0; y < height; y++ {
			if hasGraphics {
				d.rowStart[y] = len(d.runs)
			}
			if !forceFull && !d.Back.dirtyRows[y] {
				continue
			}
			rowBase := y * width
			back := d.Back.Cells[rowBase : rowBase+width]
			front := d.Front.Cells[rowBase : rowBase+width]
			for x := 0; x < width; x++ {
				nc := &back[x]
				if !forceFull && sameCellTol(nc, &front[x], d.ColorTolerance) {
					continue
				}
				if nc.Width == 0 {
					front[x] = *nc
					continue
				}
				buf = dc.emitCell(d, buf, y, x, rowBase+x, back, nc, hasGraphics)
			}
			d.Back.dirtyRows[y] = false
		}
	}
	changed = dc.changed

	if dc.curLink != 0 {
		buf = append(buf, "\x1b]8;;\x1b\\"...)
	}

	if hasGraphics {
		d.rowStart[height] = len(d.runs)

		var kittyEmitted bool
		d.kitty.Move = nil
		if d.Inline {
			if d.inlineMove == nil {
				d.inlineMove = d.appendMove
			}
			d.kitty.Move = d.inlineMove
		}
		buf, kittyEmitted = d.kitty.encode(buf, d.Back.images, d.KittyStoreBudget, now, d.cellsTouched)
		graphicsEmitted = graphicsEmitted || kittyEmitted

		prevSixel := d.prevSixel
		var nextSixel []prevSixelState
		for i := range d.Back.images {
			img := &d.Back.images[i]
			if img.protocol != GraphicsSixel {
				continue
			}
			src := normalizeSourceRect(img.pixels, img.src)
			state := prevSixelState{ID: img.id, Rect: img.rect, Hash: img.hash, Src: src}
			nextSixel = append(nextSixel, state)
			if !forceFull && !d.sixelStale && slices.Contains(prevSixel, state) && !d.cellsTouched(img.rect) {
				continue
			}
			cw, ch := subcellDimensions(GraphicsSixel, d.Back.Caps)
			px := img.resolvePixels(img.rect.W*cw, img.rect.H*ch)
			if px == nil || px.Width <= 0 || px.Height <= 0 {
				continue
			}
			buf = d.appendMove(buf, img.rect.Y+1, img.rect.X+1)
			if d.Inline {
				buf = append(buf, seqSaveCursor...)
				buf = sixelAppendImage(buf, px)
				buf = append(buf, seqRestoreCursor...)
			} else {
				buf = sixelAppendImage(buf, px)
			}
			graphicsEmitted = true
		}
		d.prevSixel = append(d.prevSixel[:0], nextSixel...)
		d.sixelStale = false

		clear(d.Front.images)
		d.Front.images = append(d.Front.images[:0], d.Back.images...)
		for i := range d.Front.images {
			notePixelHolder(d.Front.images[i].pixels, d.Front)
		}
	}

	wantCursor := d.Cursor.Visible && d.Cursor.X >= 0 && d.Cursor.Y >= 0 && d.Cursor.X < width && d.Cursor.Y < height
	if d.Inline && d.inlineRows > 0 {
		buf = d.appendMove(buf, d.inlineRows, 1)
		buf = append(buf, seqSaveCursor...)
	}
	if wantCursor {
		switch d.Cursor.Shape {
		case CursorBar:
			buf = append(buf, "\x1b[6 q"...)
		case CursorUnderline:
			buf = append(buf, "\x1b[4 q"...)
		default:
			buf = append(buf, "\x1b[2 q"...)
		}
		buf = d.appendMove(buf, d.Cursor.Y+1, d.Cursor.X+1)
		buf = append(buf, "\x1b[?25h"...)
	}
	cursorChanged := wantCursor != d.cursorShown ||
		(wantCursor && (d.Cursor.X != d.cursorAt.X || d.Cursor.Y != d.cursorAt.Y || d.Cursor.Shape != d.cursorAt.Shape))

	if d.SyncOutput {
		buf = append(buf, seqEndSyncOutput...)
		if hold {
			buf = append(buf, seqBeginSyncOutput...)
		}
	} else if d.syncHeld {
		buf = append(buf, seqEndSyncOutput...)
	}

	d.out = buf
	d.hasRender = true

	var out []byte
	if len(buf) > 0 && (changed > 0 || rowsScrolled > 0 || fullRedraw || cursorChanged || graphicsEmitted || d.syncHeld != hold) {
		out = buf
		d.syncHeld = hold
		d.cursorShown = wantCursor
		d.cursorAt = d.Cursor
		if wantCursor {
			d.cursorStyled = true
		}
	} else {
		d.inlineRow, d.inlineRows, d.inlineErase = inlineRowBefore, inlineRowsBefore, inlineEraseBefore
	}

	stats := diffStats{
		CellsChanged: changed,
		TotalCells:   total,
		BytesWritten: len(out),
		DiffDuration: time.Since(start),
		FullRedraw:   fullRedraw,
		RowsScrolled: rowsScrolled,
		Incomplete:   incomplete,
	}
	return out, stats
}

func isPaletteOrRGB(c Color) bool {
	return c.kind == colorRGB || c.kind == colorANSI256 || c.kind == colorANSI16
}

func graphemePrintable(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f || (c == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f) {
			return false
		}
	}
	return true
}

func appendOSC8URI(buf []byte, uri string) []byte {
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(uri); i++ {
		c := uri[i]
		if c > 0x20 && c < 0x7f {
			buf = append(buf, c)
		} else {
			buf = append(buf, '%', hex[c>>4], hex[c&0x0f])
		}
	}
	return buf
}

const staleLinkID = ^uint32(0)

func (d *diffRenderer) syncFrontLinks() {
	back, front := d.Back.links, d.Front.links
	if len(front) == len(back) && slices.Equal(front, back) {
		return
	}
	if len(front) > len(back) || !slices.Equal(front, back[:len(front)]) {
		for i := range d.Front.Cells {
			c := &d.Front.Cells[i]
			if c.linkID == 0 {
				continue
			}
			id, ok := uint32(0), false
			if int(c.linkID) <= len(front) {
				id, ok = d.Back.linkMap[front[c.linkID-1]]
			}
			if !ok {
				id = staleLinkID
			}
			c.linkID = id
		}
	}
	d.Front.links = append(d.Front.links[:0], back...)
	if d.Front.linkMap == nil {
		d.Front.linkMap = make(map[string]uint32, len(back))
	}
	clear(d.Front.linkMap)
	for i, url := range back {
		d.Front.linkMap[url] = uint32(i + 1)
	}
}

func (d *diffRenderer) bindsToNeighbor(c *Cell) bool {
	r := c.Rune
	if c.Grapheme != "" {
		r, _ = utf8.DecodeRuneInString(c.Grapheme)
	}
	return bindsToNeighbor(r, &d.binds)
}

type diffCursor struct {
	termX, termY int
	curFG        Color
	curBG        Color
	curUL        Color
	curAttrs     TextAttr
	curLink      uint32
	sgrKnown     bool
	changed      int
}

func (dc *diffCursor) emitCell(d *diffRenderer, buf []byte, y, x, idx int, back []Cell, nc *Cell, hasGraphics bool) []byte {
	dc.changed++
	// Text that a terminal would draw as part of a cell next to it is written at an
	// explicit position, which starts a new cluster, and the cell after it is positioned
	// again in case the terminal joined the two anyway and left the cursor behind.
	bound := (nc.Grapheme != "" || !neverBinds(nc.Rune)) && d.bindsToNeighbor(nc)
	if dc.termX != x || dc.termY != y || bound {
		if !bound && dc.termY == y && dc.termX >= 0 && dc.termX < x {
			gap := back[dc.termX:x]
			if dc.sgrKnown && !hasGraphics && len(gap) <= maxBridgedGap &&
				bridgeable(gap, dc.curAttrs, dc.curFG, dc.curBG, dc.curUL, dc.curLink) {
				buf = appendBridge(buf, gap)
			} else {
				buf = appendCursorForward(buf, len(gap))
			}
		} else {
			buf = d.appendMove(buf, y+1, x+1)
		}
		dc.termX, dc.termY = x, y
	}

	if nc.linkID != dc.curLink {
		if nc.linkID == 0 {
			buf = append(buf, "\x1b]8;;\x1b\\"...)
		} else {
			buf = append(buf, "\x1b]8;;"...)
			buf = appendOSC8URI(buf, d.Back.linkURL(nc.linkID))
			buf = append(buf, "\x1b\\"...)
		}
		dc.curLink = nc.linkID
	}

	emitRune := nc.Rune
	emitFG := nc.FG
	emitBG := nc.BG
	if dc.sgrKnown && nc.Grapheme == "" {
		if (emitRune == ' ' || emitRune == 0) &&
			nc.Attrs&(AttrUnderline|AttrCurlyUnderline|AttrDottedUnderline|AttrDashedUnderline|AttrStrikethrough|AttrReverse) == 0 {
			emitFG = dc.curFG
		} else if emitRune == '▀' && nc.Attrs&^AttrReverse == 0 && nc.Attrs == dc.curAttrs &&
			nc.UnderlineColor == dc.curUL && d.Profile != ProfileNone &&
			isPaletteOrRGB(emitFG) && isPaletteOrRGB(emitBG) &&
			emitFG != dc.curFG && emitBG != dc.curBG && (emitFG == dc.curBG || emitBG == dc.curFG) {
			emitRune = '▄'
			emitFG, emitBG = emitBG, emitFG
		}
	}
	if !dc.sgrKnown || nc.Attrs != dc.curAttrs || emitFG != dc.curFG || emitBG != dc.curBG || nc.UnderlineColor != dc.curUL {
		buf = d.appendSGRDiff(buf, dc.sgrKnown, dc.curAttrs, dc.curFG, dc.curBG, dc.curUL, nc.Attrs, emitFG, emitBG, nc.UnderlineColor)
		dc.curAttrs = nc.Attrs
		dc.curFG = emitFG
		dc.curBG = emitBG
		dc.curUL = nc.UnderlineColor
		dc.sgrKnown = true
	}

	substituted := false
	switch {
	case nc.Grapheme != "":
		if graphemePrintable(nc.Grapheme) {
			buf = append(buf, nc.Grapheme...)
		} else {
			buf = append(buf, "\uFFFD"...)
			substituted = true
		}
	case emitRune == 0:
		buf = append(buf, ' ')
	case emitRune >= 0x20 && emitRune < 0x7f:
		buf = append(buf, byte(emitRune))
	case emitRune < 0xa0 || !utf8.ValidRune(emitRune):
		buf = append(buf, "\uFFFD"...)
		substituted = true
	default:
		buf = utf8.AppendRune(buf, emitRune)
	}

	adv := int(nc.Width)
	if adv < 1 {
		adv = 1
	}
	if bound || substituted || nc.Width == 2 || nc.Grapheme != "" ||
		(nc.Rune >= 0x1F000 && (nc.Rune < 0x1FB00 || nc.Rune > 0x1FBFF)) ||
		(nc.Rune >= 0x2600 && nc.Rune <= 0x27BF) {
		dc.termX = -1
	} else {
		dc.termX += adv
	}
	d.Front.Cells[idx] = *nc
	if hasGraphics {
		if n := len(d.runs); n > d.rowStart[y] && d.runs[n-1].x1 == x {
			d.runs[n-1].x1 = x + adv
		} else {
			d.runs = append(d.runs, dirtyRun{x0: x, x1: x + adv})
		}
	}
	return buf
}

func sameCell(a, b *Cell) bool {
	return a.Rune == b.Rune &&
		a.FG == b.FG &&
		a.BG == b.BG &&
		a.Width == b.Width &&
		a.Attrs == b.Attrs &&
		a.UnderlineColor == b.UnderlineColor &&
		a.linkID == b.linkID &&
		a.Grapheme == b.Grapheme
}

func sameCellTol(a, b *Cell, tol uint8) bool {
	if sameCell(a, b) {
		return true
	}
	if tol == 0 || a.Rune != b.Rune || a.Width != b.Width || a.Attrs != b.Attrs ||
		a.UnderlineColor != b.UnderlineColor || a.linkID != b.linkID || a.Grapheme != b.Grapheme {
		return false
	}
	if !colorWithinTol(a.BG, b.BG, tol) {
		return false
	}
	if (a.Rune == ' ' || a.Rune == 0) && a.Attrs&fgVisibleOnBlank == 0 {
		return true
	}
	return colorWithinTol(a.FG, b.FG, tol)
}

func colorWithinTol(a, b Color, tol uint8) bool {
	if a == b {
		return true
	}
	if a.kind != colorRGB || b.kind != colorRGB {
		return false
	}
	t := int(tol)
	return absDiffByte(a.R, b.R) <= t && absDiffByte(a.G, b.G) <= t && absDiffByte(a.B, b.B) <= t
}

const subtleCellDeltaThreshold = 23

func isSubtleCellChange(a, b *Cell) bool {
	if a.Width != 1 || b.Width != 1 || a.Rune != b.Rune || a.Attrs != b.Attrs ||
		a.UnderlineColor != b.UnderlineColor || a.linkID != b.linkID || a.Grapheme != b.Grapheme {
		return false
	}
	if !colorWithinTol(a.BG, b.BG, subtleCellDeltaThreshold) {
		return false
	}
	if (a.Rune == ' ' || a.Rune == 0) && a.Attrs&fgVisibleOnBlank == 0 {
		return true
	}
	return colorWithinTol(a.FG, b.FG, subtleCellDeltaThreshold)
}

const maxBridgedGap = 3

const fgVisibleOnBlank = underlineAttrs | AttrStrikethrough | AttrReverse

func bridgeable(gap []Cell, attrs TextAttr, fg, bg, ul Color, link uint32) bool {
	for i := range gap {
		c := &gap[i]
		if c.Width != 1 || c.Grapheme != "" || c.Attrs != attrs || c.BG != bg || c.UnderlineColor != ul || c.linkID != link {
			return false
		}
		switch {
		case c.Rune == ' ' || c.Rune == 0:
			if c.FG != fg && attrs&fgVisibleOnBlank != 0 {
				return false
			}
		case c.Rune > ' ' && c.Rune < 0x7f:
			if c.FG != fg {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func appendBridge(buf []byte, gap []Cell) []byte {
	for i := range gap {
		if r := gap[i].Rune; r == 0 {
			buf = append(buf, ' ')
		} else {
			buf = append(buf, byte(r))
		}
	}
	return buf
}

func appendCursorForward(buf []byte, n int) []byte {
	buf = append(buf, '\x1b', '[')
	if n > 1 {
		buf = strconv.AppendInt(buf, int64(n), 10)
	}
	return append(buf, 'C')
}

func appendCursorPos(buf []byte, row, col int) []byte {
	buf = append(buf, '\x1b', '[')
	buf = strconv.AppendInt(buf, int64(row), 10)
	buf = append(buf, ';')
	buf = strconv.AppendInt(buf, int64(col), 10)
	buf = append(buf, 'H')
	return buf
}

func (d *diffRenderer) invalidateFrontRect(r Rect) {
	vis := r.Intersect(Rect{W: d.Front.Width, H: d.Front.Height})
	if vis.Empty() {
		return
	}
	for y := vis.Y; y < vis.Y+vis.H; y++ {
		rowBase := y * d.Front.Width
		for x := vis.X; x < vis.X+vis.W; x++ {
			d.Front.Cells[rowBase+x].Rune = -1
		}
		if y < len(d.Back.dirtyRows) {
			d.Back.dirtyRows[y] = true
		}
	}
}

func (d *diffRenderer) cellsTouched(r Rect) bool {
	if len(d.runs) == 0 {
		return false
	}
	y0 := max(r.Y, 0)
	y1 := min(r.Y+r.H, len(d.rowStart)-1)
	for y := y0; y < y1; y++ {
		for _, run := range d.runs[d.rowStart[y]:d.rowStart[y+1]] {
			if run.x0 < r.X+r.W && run.x1 > r.X {
				return true
			}
		}
	}
	return false
}

func findSixelPlacement(imgs []placement, id uint32) (placement, bool) {
	for _, img := range imgs {
		if img.id == id && img.protocol == GraphicsSixel {
			return img, true
		}
	}
	return placement{}, false
}

const underlineAttrs = AttrUnderline | AttrCurlyUnderline | AttrDottedUnderline | AttrDashedUnderline

func (d *diffRenderer) appendSGRDiff(
	buf []byte,
	known bool,
	oldAttrs TextAttr, oldFG, oldBG, oldUL Color,
	newAttrs TextAttr, newFG, newBG, newUL Color,
) []byte {
	start := len(buf)
	buf = append(buf, '\x1b', '[')

	colors := d.Profile != ProfileNone
	removed := oldAttrs &^ newAttrs
	reset := !known
	if !reset && removed != 0 {
		reset = !colors || (!isPaletteOrRGB(newFG) && !isPaletteOrRGB(newBG) &&
			!(d.Profile == ProfileTrueColor && isPaletteOrRGB(newUL)))
	}
	if reset {
		buf = append(buf, '0')
		oldAttrs, removed = 0, 0
		oldFG, oldBG, oldUL = DefaultColor, DefaultColor, NoColor
	}

	if removed != 0 {
		if removed&(AttrBold|AttrDim) != 0 {
			buf = appendSGRParam(buf, start, "22")
			oldAttrs &^= AttrBold | AttrDim
		}
		if removed&AttrItalic != 0 {
			buf = appendSGRParam(buf, start, "23")
		}
		if removed&underlineAttrs != 0 {
			buf = appendSGRParam(buf, start, "24")
			oldAttrs &^= underlineAttrs
		}
		if removed&AttrBlink != 0 {
			buf = appendSGRParam(buf, start, "25")
		}
		if removed&AttrReverse != 0 {
			buf = appendSGRParam(buf, start, "27")
		}
		if removed&AttrStrikethrough != 0 {
			buf = appendSGRParam(buf, start, "29")
		}
		oldAttrs &^= removed
	}

	if added := newAttrs &^ oldAttrs; added != 0 {
		if added.Has(AttrBold) {
			buf = appendSGRParam(buf, start, "1")
		}
		if added.Has(AttrDim) {
			buf = appendSGRParam(buf, start, "2")
		}
		if added.Has(AttrItalic) {
			buf = appendSGRParam(buf, start, "3")
		}
		if added.Has(AttrUnderline) {
			buf = appendSGRParam(buf, start, "4")
		}
		if added.Has(AttrCurlyUnderline) {
			buf = appendSGRParam(buf, start, "4:3")
		}
		if added.Has(AttrDottedUnderline) {
			buf = appendSGRParam(buf, start, "4:4")
		}
		if added.Has(AttrDashedUnderline) {
			buf = appendSGRParam(buf, start, "4:5")
		}
		if added.Has(AttrBlink) {
			buf = appendSGRParam(buf, start, "5")
		}
		if added.Has(AttrReverse) {
			buf = appendSGRParam(buf, start, "7")
		}
		if added.Has(AttrStrikethrough) {
			buf = appendSGRParam(buf, start, "9")
		}
	}

	if colors {
		if !sameTerminalColor(newFG, oldFG) {
			buf = d.appendColor(appendSGRParam(buf, start, ""), newFG, false)
		}
		if !sameTerminalColor(newBG, oldBG) {
			buf = d.appendColor(appendSGRParam(buf, start, ""), newBG, true)
		}
		if d.Profile == ProfileTrueColor && !sameTerminalColor(newUL, oldUL) {
			if isPaletteOrRGB(newUL) {
				r, g, b := newUL.ResolveRGB()
				buf = appendSGRParam(buf, start, "58:2::")
				buf = strconv.AppendUint(buf, uint64(r), 10)
				buf = append(buf, ':')
				buf = strconv.AppendUint(buf, uint64(g), 10)
				buf = append(buf, ':')
				buf = strconv.AppendUint(buf, uint64(b), 10)
			} else {
				buf = appendSGRParam(buf, start, "59")
			}
		}
	}

	if len(buf) == start+2 {
		return buf[:start]
	}
	return append(buf, 'm')
}

func appendSGRParam(buf []byte, start int, param string) []byte {
	if len(buf) > start+2 {
		buf = append(buf, ';')
	}
	return append(buf, param...)
}

func sameTerminalColor(a, b Color) bool {
	return a == b || (!isPaletteOrRGB(a) && !isPaletteOrRGB(b))
}

func (d *diffRenderer) appendColor(buf []byte, c Color, isBG bool) []byte {
	if c.kind == colorNone || c.kind == colorDefault {
		if isBG {
			return append(buf, "49"...)
		}
		return append(buf, "39"...)
	}

	switch d.Profile {
	case ProfileTrueColor:
		if c.kind == colorRGB {
			if isBG {
				buf = append(buf, "48;2;"...)
			} else {
				buf = append(buf, "38;2;"...)
			}
			buf = strconv.AppendUint(buf, uint64(c.R), 10)
			buf = append(buf, ';')
			buf = strconv.AppendUint(buf, uint64(c.G), 10)
			buf = append(buf, ';')
			return strconv.AppendUint(buf, uint64(c.B), 10)
		}
		fallthrough
	case ProfileANSI256:
		if isBG {
			buf = append(buf, "48;5;"...)
		} else {
			buf = append(buf, "38;5;"...)
		}
		return strconv.AppendUint(buf, uint64(c.toANSI256()), 10)
	default:
		idx := uint64(c.toANSI16())
		switch {
		case idx < 8 && isBG:
			idx += 40
		case idx < 8:
			idx += 30
		case isBG:
			idx += 100 - 8
		default:
			idx += 90 - 8
		}
		return strconv.AppendUint(buf, idx, 10)
	}
}

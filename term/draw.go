package term

import (
	"cmp"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/nickheyer/matrix/style"
	"github.com/rivo/uniseg"
)

// FillRect fills r with a background color (alpha-blending if translucent) and optional rune.
// When ch == 0 and bg is translucent, existing glyphs are preserved and dimmed/tinted!
func (b *Buffer) FillRect(r Rect, bg style.Color, ch rune) {
	ir := r.Intersect(b.clip)
	if ir.Empty() {
		return
	}
	// Fast path for opaque fills (used by every Box, Panel, Editor row, and Image backdrop):
	// fill the first row via doubling copy and copy it to subsequent rows using SIMD memmove.
	if bg.IsSet() && bg.IsOpaque() {
		if ch == 0 {
			ch = ' '
		}
		cell := Cell{
			Rune:  ch,
			Width: 1,
			FG:    style.Default,
			BG:    bg,
		}
		firstStart := ir.Y*b.Width + ir.X
		b.splitWideAtEdges(firstStart-ir.X, ir.X, ir.X+ir.W)
		firstRow := b.Cells[firstStart : firstStart+ir.W]
		firstRow[0] = cell
		for filled := 1; filled < len(firstRow); filled *= 2 {
			copy(firstRow[filled:], firstRow[:filled])
		}
		b.DirtyRows[ir.Y] = true
		for y := ir.Y + 1; y < ir.Y+ir.H; y++ {
			b.DirtyRows[y] = true
			b.splitWideAtEdges(y*b.Width, ir.X, ir.X+ir.W)
			start := y*b.Width + ir.X
			copy(b.Cells[start:start+ir.W], firstRow)
		}
		return
	}
	preserveGlyph := ch == 0 && bg.IsSet() && !bg.IsOpaque()
	if ch == 0 && !preserveGlyph {
		ch = ' '
	}
	backdrop := b.Caps.DefaultBackdrop()
	for y := ir.Y; y < ir.Y+ir.H; y++ {
		rowBase := y * b.Width
		b.DirtyRows[y] = true
		if !preserveGlyph {
			b.splitWideAtEdges(rowBase, ir.X, ir.X+ir.W)
		}
		for x := ir.X; x < ir.X+ir.W; x++ {
			idx := rowBase + x
			if preserveGlyph {
				cur := b.Cells[idx]
				if cur.IsTransparent() {
					// Nothing to tint yet (a transparent layer cell): remember the tint itself.
					b.Cells[idx] = Cell{Width: 1, FG: style.NoColor, BG: bg}
					continue
				}
				cur.BG = compositeOver(bg, cur.BG, backdrop)
				if cur.FG.IsSet() {
					cur.FG = compositeOver(bg, cur.FG, backdrop)
				}
				b.Cells[idx] = cur
				continue
			}
			cell := Cell{
				Rune:  ch,
				Width: 1,
				FG:    style.Default,
				BG:    bg,
			}
			if !bg.IsSet() {
				cell.BG = b.Cells[idx].BG
			} else if !bg.IsOpaque() {
				cell.BG = compositeOver(bg, b.Cells[idx].BG, backdrop)
			}
			b.Cells[idx] = cell
		}
	}
	if preserveGlyph && len(b.Images) > 0 {
		b.TintImagesInRect(ir, bg)
	}
}

// splitWideAtEdges keeps the row starting at rowBase well formed before columns [x0, x1) are
// overwritten with narrow cells: a wide glyph straddling either edge loses its half outside the
// span, which becomes a blank in the glyph's colours (exactly what SetCell does, and what a
// terminal shows once either half of a wide glyph is overwritten).
func (b *Buffer) splitWideAtEdges(rowBase, x0, x1 int) {
	if x0 > 0 && x0 < b.Width && b.Cells[rowBase+x0].Width == 0 && b.Cells[rowBase+x0-1].Width == 2 {
		lead := &b.Cells[rowBase+x0-1]
		lead.Rune, lead.Grapheme, lead.Width = ' ', "", 1
	}
	if x1 > 0 && x1 < b.Width && b.Cells[rowBase+x1].Width == 0 && b.Cells[rowBase+x1-1].Width == 2 {
		cont := &b.Cells[rowBase+x1]
		cont.Rune, cont.Grapheme, cont.Width = ' ', "", 1
	}
}

// DrawShadow renders a subtle translucent drop shadow along the right and bottom edges of r.
func (b *Buffer) DrawShadow(r Rect, shadowColor style.Color) {
	if r.Empty() || !shadowColor.IsSet() {
		return
	}
	// Right edge shadow (1 cell wide, shifted down by 1).
	b.FillRect(Rect{X: r.X + r.W, Y: r.Y + 1, W: 1, H: r.H}, shadowColor, 0)
	// Bottom edge shadow (shifted right by 1).
	b.FillRect(Rect{X: r.X + 1, Y: r.Y + r.H, W: r.W - 1, H: 1}, shadowColor, 0)
}

// DrawText renders a single line of text at (x, y) clipped to maxW cells.
// Returns the number of terminal columns consumed.
func (b *Buffer) DrawText(x, y, maxW int, s string, fg, bg, ulColor style.Color, attrs style.TextAttr, linkURL string) int {
	if maxW <= 0 || s == "" || y < b.clip.Y || y >= b.clip.Y+b.clip.H {
		return 0
	}
	var linkID uint32
	if linkURL != "" {
		linkID = b.InternLink(linkURL)
	}

	cell := Cell{
		Width:          1,
		FG:             fg,
		BG:             bg,
		UnderlineColor: ulColor,
		Attrs:          attrs,
		LinkID:         linkID,
	}
	// A narrow glyph whose colours are final (an opaque foreground; a background that is opaque
	// or simply the cell's own) can be stored directly over another narrow cell: there is
	// nothing to composite and no wide glyph to repair. Everything else goes through SetCell.
	direct := fg.IsSet() && fg.IsOpaque() && (!bg.IsSet() || bg.IsOpaque())
	keepBG := !bg.IsSet()
	rowBase := y * b.Width
	clipX0, clipX1 := b.clip.X, b.clip.X+b.clip.W
	dirty := false

	// Fast path: pure printable ASCII string (avoids grapheme cluster state machine completely!).
	// One byte is one cell, so the part of the string inside the clip is known up front.
	if isPurePrintableASCII(s) {
		n := min(len(s), maxW)
		for i := max(0, clipX0-x); i < min(n, clipX1-x); i++ {
			if dst := &b.Cells[rowBase+x+i]; direct && dst.Width == 1 {
				under := dst.BG
				*dst = cell
				dst.Rune = rune(s[i])
				if keepBG {
					dst.BG = under
				}
				dirty = true
			} else {
				cell.Rune = rune(s[i])
				b.SetCell(x+i, y, cell)
			}
		}
		if dirty {
			b.DirtyRows[y] = true
		}
		return n
	}

	// Full Unicode path (handles CJK, emoji ZWJ, combining marks). Runs of runes that are
	// known to be one narrow cell each skip the grapheme cluster state machine.
	col := 0
	state := -1
	for len(s) > 0 {
		if r, size := narrowRunePrefix(s); size > 0 {
			if col+1 > maxW {
				break
			}
			if cx := x + col; cx >= clipX0 && cx < clipX1 {
				if dst := &b.Cells[rowBase+cx]; direct && dst.Width == 1 {
					under := dst.BG
					*dst = cell
					dst.Rune, dst.Grapheme, dst.Width = r, "", 1
					if keepBG {
						dst.BG = under
					}
					dirty = true
				} else {
					cell.Rune, cell.Grapheme, cell.Width = r, "", 1
					b.SetCell(cx, y, cell)
				}
			}
			col++
			s = s[size:]
			state = -1
			continue
		}
		var cluster string
		var w int
		cluster, s, w, state = uniseg.FirstGraphemeClusterInString(s, state)
		if cluster == "\n" || cluster == "\r" {
			break
		}
		if w == 0 {
			continue
		}
		if col+w > maxW {
			break
		}
		r, rLen := utf8.DecodeRuneInString(cluster)
		cell.Rune, cell.Grapheme, cell.Width = r, "", uint8(w)
		if rLen != len(cluster) {
			cell.Grapheme = cluster
		}
		b.SetCell(x+col, y, cell)
		col += w
	}
	if dirty {
		b.DirtyRows[y] = true
	}
	return col
}

// isNarrowRune reports whether r is always a grapheme cluster of its own that occupies exactly
// one cell when its neighbours are narrow runes too: printable ASCII and the blocks terminal
// interfaces are drawn with (Latin, Greek, Cyrillic, punctuation, arrows, mathematical operators,
// box drawing, block elements, geometric shapes, Braille, private-use icon fonts). These blocks
// hold no combining marks, joiners, Hangul jamo or wide characters, so text made of them can be
// measured and drawn rune by rune. TestNarrowRunesMatchGraphemeSegmentation checks every rune
// accepted here against the grapheme cluster implementation.

// DrawGradientText draws a single line of text smoothly interpolating FG between from and to.
func (b *Buffer) DrawGradientText(x, y, maxW int, s string, from, to, bg, ulColor style.Color, attrs style.TextAttr, linkURL string) int {
	totalW := StringWidth(s)
	if totalW <= 0 || maxW <= 0 {
		return 0
	}
	var linkID uint32
	if linkURL != "" {
		linkID = b.InternLink(linkURL)
	}
	if totalW > maxW {
		totalW = maxW
	}
	col := 0
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		cluster := gr.Str()
		w := gr.Width()
		if w == 0 {
			continue
		}
		if col+w > maxW {
			break
		}
		t := 0.0
		if totalW > 1 {
			t = float64(col) / float64(totalW-1)
		}
		fg := from.Lerp(to, t)
		r, rLen := utf8.DecodeRuneInString(cluster)
		cell := Cell{
			Rune:           r,
			Width:          uint8(w),
			FG:             fg,
			BG:             bg,
			Attrs:          attrs,
			UnderlineColor: ulColor,
			LinkID:         linkID,
		}
		if rLen != len(cluster) {
			cell.Grapheme = cluster
		}
		b.SetCell(x+col, y, cell)
		col += w
	}
	return col
}

// DrawBorder paints a crisp Unicode box border around r with an optional embedded title.
func (b *Buffer) DrawBorder(r Rect, kind style.BorderKind, sides style.BorderSides, fg, bg style.Color, title string, titleAlign style.TextAlign, titleFG style.Color) {
	if kind == style.BorderNone || r.W <= 0 || r.H <= 0 {
		return
	}
	g := kind.Glyphs()
	// Only the part of the border inside the clip is ever drawn: the edge loops below run over
	// the visible span, so a box much larger than the screen costs what is visible of it.
	const maxExtent = 1 << 30
	r.W, r.H = min(r.W, maxExtent), min(r.H, maxExtent)
	clip := b.Clip()
	clipX0, clipX1 := clip.X, clip.X+clip.W-1
	clipY0, clipY1 := clip.Y, clip.Y+clip.H-1
	x0, y0 := r.X, r.Y
	x1, y1 := r.X+r.W-1, r.Y+r.H-1

	hasTop := sides.HasTop()
	hasBot := sides.HasBottom()
	hasLeft := sides.HasLeft()
	hasRight := sides.HasRight()

	put := func(x, y int, ch rune) {
		b.SetCell(x, y, Cell{Rune: ch, Width: 1, FG: fg, BG: bg})
	}

	if hasTop {
		startX := x0
		endX := x1
		if hasLeft {
			put(x0, y0, g.TopLeft)
			startX++
		}
		if hasRight && x1 > x0 {
			put(x1, y0, g.TopRight)
			endX--
		}
		for x := max(startX, clipX0); x <= min(endX, clipX1); x++ {
			put(x, y0, g.Top)
		}
		// Render optional title embedded into the top border.
		if title != "" && endX-startX >= 2 {
			avail := endX - startX + 1
			padded := " " + title + " "
			tw := StringWidth(padded)
			if tw > avail {
				padded = Truncate(padded, avail, "…")
				tw = StringWidth(padded)
			}
			tx := startX + 1
			switch titleAlign {
			case style.TextCenter:
				tx = startX + (avail-tw)/2
			case style.TextRight:
				tx = endX - tw
			}
			// The title stays between the corners (startX..endX) however it is aligned: a
			// left-aligned title starts one cell in, and one that fills the whole edge would
			// otherwise run one cell past it, over the top-right corner glyph.
			if tx+tw > endX+1 {
				tx = endX + 1 - tw
			}
			if tx < startX {
				tx = startX
			}
			tfg := titleFG
			if !tfg.IsSet() {
				tfg = fg
			}
			b.DrawText(tx, y0, endX-tx+1, padded, tfg, bg, style.NoColor, style.AttrBold, "")
		}
	}

	if hasBot && y1 > y0 {
		startX := x0
		endX := x1
		if hasLeft {
			put(x0, y1, g.BottomLeft)
			startX++
		}
		if hasRight && x1 > x0 {
			put(x1, y1, g.BotRight)
			endX--
		}
		for x := max(startX, clipX0); x <= min(endX, clipX1); x++ {
			put(x, y1, g.Bottom)
		}
	}

	startY := y0
	endY := y1
	if hasTop {
		startY++
	}
	if hasBot {
		endY--
	}
	for y := max(startY, clipY0); y <= min(endY, clipY1); y++ {
		if hasLeft {
			put(x0, y, g.Left)
		}
		if hasRight && x1 > x0 {
			put(x1, y, g.Right)
		}
	}
}


// DrawImage renders img into rect using mode, resolving GraphicsAuto (and unsupported
// native protocols) against b.Caps with automatic HalfBlock fallback.
func (b *Buffer) DrawImage(rect Rect, img *PixelBuffer, mode GraphicsMode) {
	b.DrawImageWithID(0, rect, img, mode)
}

// DrawImageWithID renders img into rect with a stable placement ID for zero-retransmit
// Kitty diffing across frames. If id == 0, a deterministic non-zero ID is derived from rect.
func (b *Buffer) DrawImageWithID(id uint32, rect Rect, img *PixelBuffer, mode GraphicsMode) {
	b.drawImageInternal(id, rect, img, 0, false, mode)
}

// DrawImagePrehashed renders an immutable PixelBuffer with a precomputed ContentHash,
// avoiding per-frame hashing overhead for cached procedural/SDF graphics strips.
func (b *Buffer) DrawImagePrehashed(id uint32, rect Rect, img *PixelBuffer, preHash uint64, mode GraphicsMode) {
	b.drawImageInternal(id, rect, img, preHash, true, mode)
}

func (b *Buffer) drawImageInternal(id uint32, rect Rect, img *PixelBuffer, preHash uint64, hasPreHash bool, mode GraphicsMode) {
	if img == nil || img.Width <= 0 || img.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(b.clip)
	if vis.Empty() {
		return
	}

	resolved := ResolveGraphicsMode(mode, b.Caps)
	switch resolved {
	case GraphicsHalfBlock:
		b.BlitHalfBlock(rect, img)
		return
	case GraphicsQuadrant:
		b.BlitQuadrant(rect, img)
		return
	case GraphicsSextant:
		b.BlitSextant(rect, img)
		return
	case GraphicsBraille:
		b.BlitBraille(rect, img)
		return
	}

	// Native pixel protocol (Kitty or Sixel). A partially clipped/scrolled image keeps sharing
	// the full source pixels and only narrows the source crop: Kitty crops server-side (x/y/w/h),
	// and Sixel resolves the crop + exact cell-fitted scale lazily when it is actually emitted.
	var src PixelRect
	if vis != rect {
		src = normalizeSourceRect(img, subSourceRect(PixelRect{W: img.Width, H: img.Height}, rect, vis))
	}

	if id == 0 {
		// Deterministic non-zero 31-bit placement ID from rect coordinates.
		h := uint32(2166136261)
		for _, v := range [4]int{vis.X, vis.Y, vis.W, vis.H} {
			h ^= uint32(v)
			h *= 16777619
		}
		id = sanitizeImageID(h)
	}
	idx := b.imageIndex()
	id = idx.uniqueID(id)
	zIndex := idx.nextZIndex(b.Images, vis)

	hash := preHash
	if !hasPreHash {
		hash = img.ContentHash()
	}

	// Clear the glyphs the image hides while preserving background fill. Kitty placements are
	// composited above the cell grid with per-pixel alpha, so only cells the image covers with
	// fully opaque pixels lose their glyph: content beneath transparent or translucent pixels
	// (soft shadows, rounded corners) stays in the buffer and shows through, exactly as the
	// terminal renders it. Sixel has no alpha and replaces every cell it touches.
	var cover *imageCoverMask
	if resolved == GraphicsKitty {
		cover = imageCoverFor(img, hash, rect.W, rect.H)
	}
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			if cover != nil && !cover.opaqueAt(cx-rect.X, cy-rect.Y) {
				continue
			}
			existingBG := b.At(cx, cy).BG
			b.SetCell(cx, cy, BlankCell(existingBG))
		}
	}

	b.Images = append(b.Images, ImagePlacement{
		ID:       id,
		Rect:     vis,
		Protocol: resolved,
		Pixels:   img,
		Hash:     hash,
		ZIndex:   zIndex,
		Src:      src,
	})
	idx.appended(b.Images)
	notePixelHolder(img, b)
}

// imageIndex answers the two questions asked for every placement added to Buffer.Images - is
// this id taken, and what is already stacked on these cells - without scanning all placements
// each time, which made a frame with n images cost n*n. It describes the first n placements and
// is rebuilt whenever Images turns out to have been changed in any other way than by appending
// through it.
type imageIndex struct {
	n    int                 // Placements indexed; -1 forces a rebuild
	last uint32              // ID of the last placement indexed
	ids  map[uint32]struct{} // Placement ids in use
	rows [][]int32           // Per buffer row: indices of the placements that cover it
}

// imageIndex returns the index, rebuilt if it no longer describes b.Images.
func (b *Buffer) imageIndex() *imageIndex {
	idx := &b.images
	n := len(b.Images)
	if idx.n == n && len(idx.rows) == b.Height && idx.ids != nil && (n == 0 || b.Images[n-1].ID == idx.last) {
		return idx
	}
	if idx.ids == nil {
		idx.ids = make(map[uint32]struct{}, 64)
	} else {
		clear(idx.ids)
	}
	if cap(idx.rows) >= b.Height {
		idx.rows = idx.rows[:b.Height]
	} else {
		idx.rows = make([][]int32, b.Height)
	}
	for y := range idx.rows {
		idx.rows[y] = idx.rows[y][:0]
	}
	idx.n = 0
	for idx.n < n {
		idx.appended(b.Images[:idx.n+1])
	}
	return idx
}

// appended indexes the placement that was just appended to images.
func (idx *imageIndex) appended(images []ImagePlacement) {
	i := len(images) - 1
	p := &images[i]
	idx.ids[p.ID] = struct{}{}
	for y := max(p.Rect.Y, 0); y < min(p.Rect.Y+p.Rect.H, len(idx.rows)); y++ {
		idx.rows[y] = append(idx.rows[y], int32(i))
	}
	idx.n, idx.last = len(images), p.ID
}

// uniqueID returns id, or the next id of its deterministic sequence that no placement uses.
func (idx *imageIndex) uniqueID(id uint32) uint32 {
	id = sanitizeImageID(id)
	for {
		if _, taken := idx.ids[id]; !taken {
			return id
		}
		id = sanitizeImageID(id*1664525 + 1013904223)
	}
}

// nextZIndex returns the z-index that stacks a placement covering vis above every placement
// already overlapping it (0 when there is none).
func (idx *imageIndex) nextZIndex(images []ImagePlacement, vis Rect) int32 {
	var z int32
	for y := max(vis.Y, 0); y < min(vis.Y+vis.H, len(idx.rows)); y++ {
		for _, i := range idx.rows[y] {
			if p := &images[i]; p.ZIndex >= z && p.Rect.X < vis.X+vis.W && p.Rect.X+p.Rect.W > vis.X {
				z = p.ZIndex + 1
			}
		}
	}
	return z
}

// imageCoverMask records, per cell of a placement, whether the image covers that cell with fully
// opaque pixels. all short-circuits the common fully opaque image.
type imageCoverMask struct {
	all   bool
	cols  int
	cells []bool
}

func (m *imageCoverMask) opaqueAt(col, row int) bool {
	if m.all {
		return true
	}
	idx := row*m.cols + col
	return idx >= 0 && idx < len(m.cells) && m.cells[idx]
}

type imageCoverKey struct {
	hash       uint64
	w, h       int
	cols, rows int
}

const (
	imageCoverCacheMaxEntries = 4096
	// imageCoverCacheMaxBytes bounds the cached masks by size too: a mask costs one byte per
	// cell, so a few full-screen images must not be able to pin megabytes behind an entry cap.
	imageCoverCacheMaxBytes = 4 << 20
	// imageCoverEntryOverhead approximates the per-entry bookkeeping (key, header, map slot).
	imageCoverEntryOverhead = 96
)

var imageCoverCache = struct {
	sync.Mutex
	m     map[imageCoverKey]*imageCoverMask
	bytes int
}{m: make(map[imageCoverKey]*imageCoverMask, 256)}

var opaqueImageCover = &imageCoverMask{all: true}

func imageCoverCost(m *imageCoverMask) int {
	return imageCoverEntryOverhead + len(m.cells)
}

// imageCoverFor returns the per-cell opacity mask of img stretched over cols x rows cells,
// memoized by content hash so cached procedural strips are scanned once.
func imageCoverFor(img *PixelBuffer, hash uint64, cols, rows int) *imageCoverMask {
	if img == nil || cols <= 0 || rows <= 0 || img.Width <= 0 || img.Height <= 0 || len(img.Pix) < img.Width*img.Height*4 {
		return opaqueImageCover
	}
	key := imageCoverKey{hash: hash, w: img.Width, h: img.Height, cols: cols, rows: rows}
	imageCoverCache.Lock()
	if m, ok := imageCoverCache.m[key]; ok {
		imageCoverCache.Unlock()
		return m
	}
	imageCoverCache.Unlock()

	mask := computeImageCover(img, cols, rows)

	imageCoverCache.Lock()
	if prev, ok := imageCoverCache.m[key]; ok {
		// Lost a race with a concurrent renderer: keep the first mask.
		imageCoverCache.Unlock()
		return prev
	}
	cost := imageCoverCost(mask)
	if len(imageCoverCache.m) >= imageCoverCacheMaxEntries || imageCoverCache.bytes+cost > imageCoverCacheMaxBytes {
		// Drop every other entry until the new mask fits in half the budget (map order is random,
		// so this evicts an arbitrary half without tracking recency).
		for len(imageCoverCache.m) > 0 &&
			(len(imageCoverCache.m) >= imageCoverCacheMaxEntries/2 || imageCoverCache.bytes+cost > imageCoverCacheMaxBytes/2) {
			n := 0
			for k, m := range imageCoverCache.m {
				if n&1 == 0 {
					imageCoverCache.bytes -= imageCoverCost(m)
					delete(imageCoverCache.m, k)
				}
				n++
			}
		}
	}
	imageCoverCache.m[key] = mask
	imageCoverCache.bytes += cost
	imageCoverCache.Unlock()
	return mask
}

// computeImageCover scans img stretched over cols x rows cells. A cell counts as covered only if
// every pixel that overlaps it, even partially, is fully opaque: the cell's end bound is rounded
// up, so a transparent pixel column or row straddling a cell boundary keeps both cells' glyphs.
func computeImageCover(img *PixelBuffer, cols, rows int) *imageCoverMask {
	w, h := img.Width, img.Height
	pix := img.Pix
	cells := make([]bool, cols*rows)
	all := true
	for row := 0; row < rows; row++ {
		y0 := row * h / rows
		y1 := max(y0+1, ((row+1)*h+rows-1)/rows)
		for col := 0; col < cols; col++ {
			x0 := col * w / cols
			x1 := max(x0+1, ((col+1)*w+cols-1)/cols)
			opaque := true
		scan:
			for y := y0; y < y1 && y < h; y++ {
				off := (y*w+x0)*4 + 3
				for x := x0; x < x1 && x < w; x++ {
					if pix[off] != 255 {
						opaque = false
						break scan
					}
					off += 4
				}
			}
			cells[row*cols+col] = opaque
			if !opaque {
				all = false
			}
		}
	}
	if all {
		return opaqueImageCover
	}
	return &imageCoverMask{cols: cols, cells: cells}
}

func sanitizeImageID(id uint32) uint32 {
	// Keep all placement IDs within positive 31-bit signed int range [1, 0x7FFFFFFF]
	// so terminal APC parsers using signed 32-bit integers never overflow to 0.
	id &= 0x7FFFFFFF
	if id == 0 {
		id = 1
	}
	return id
}

func ensureUniqueImageID(id uint32, existingA, existingB []ImagePlacement) uint32 {
	id = sanitizeImageID(id)
	for {
		conflict := false
		for i := range existingA {
			if existingA[i].ID == id {
				conflict = true
				break
			}
		}
		if !conflict {
			for i := range existingB {
				if existingB[i].ID == id {
					conflict = true
					break
				}
			}
		}
		if !conflict {
			return id
		}
		id = sanitizeImageID(id*1664525 + 1013904223)
	}
}

func deriveSubPlacementID(baseID, pieceIdx uint32, sub Rect) uint32 {
	h := uint32(2166136261) ^ baseID
	for _, v := range [5]uint32{pieceIdx, uint32(sub.X), uint32(sub.Y), uint32(sub.W), uint32(sub.H)} {
		h ^= v
		h *= 16777619
	}
	return sanitizeImageID(h)
}

// tintCacheKey identifies one tinted variant of a source image: which pixels (region) were
// blended with which translucent color.
type tintCacheKey struct {
	hash       uint64
	w, h       int
	region     PixelRect
	r, g, b, a uint8
}

type tintCacheEntry struct {
	pb    *PixelBuffer
	hash  uint64
	stamp uint64
}

const (
	tintCacheMaxEntries = 2048
	tintCacheMaxBytes   = 96 << 20
)

// tintCache memoizes tinted image variants so a modal backdrop held open over native pixel
// graphics costs one map lookup per placement per frame (no pixel copy, no re-hash), and so the
// tinted variants keep a stable identity that the terminal image store can de-duplicate.
var tintCache = struct {
	sync.Mutex
	m     map[tintCacheKey]*tintCacheEntry
	bytes int
	clock uint64
	// Limits (tintCacheMaxEntries and tintCacheMaxBytes; lowered by tests).
	maxEntries, maxBytes int
}{m: make(map[tintCacheKey]*tintCacheEntry, 64), maxEntries: tintCacheMaxEntries, maxBytes: tintCacheMaxBytes}

// tintedPixels returns src with the tint color alpha-blended over region (copy-on-write) plus a
// derived identity hash for the result.
func tintedPixels(src *PixelBuffer, srcHash uint64, region PixelRect, tr, tg, tb, ta uint8) (*PixelBuffer, uint64) {
	key := tintCacheKey{hash: srcHash, w: src.Width, h: src.Height, region: region, r: tr, g: tg, b: tb, a: ta}

	tintCache.Lock()
	tintCache.clock++
	if e, ok := tintCache.m[key]; ok {
		e.stamp = tintCache.clock
		pb, hash := e.pb, e.hash
		tintCache.Unlock()
		return pb, hash
	}
	tintCache.Unlock()

	pw := src.Width
	cp := NewPixelBuffer(pw, src.Height)
	copy(cp.Pix, src.Pix)

	sa := uint32(ta)
	invSA := 255 - sa
	sR := uint32(tr) * sa
	sG := uint32(tg) * sa
	sB := uint32(tb) * sa
	pix := cp.Pix
	for py := region.Y; py < region.Y+region.H; py++ {
		rowOff := py * pw * 4
		for px := region.X; px < region.X+region.W; px++ {
			off := rowOff + px*4
			if pix[off+3] == 0 {
				continue
			}
			pix[off+0] = uint8((sR + uint32(pix[off+0])*invSA + 127) / 255)
			pix[off+1] = uint8((sG + uint32(pix[off+1])*invSA + 127) / 255)
			pix[off+2] = uint8((sB + uint32(pix[off+2])*invSA + 127) / 255)
		}
	}

	// Derive the identity from the recipe (source identity + region + tint) instead of re-hashing
	// megabytes of pixels: equal recipes always produce equal pixels.
	h := uint64(14695981039346656037)
	mix := func(v uint64) {
		for i := 0; i < 8; i++ {
			h ^= v & 0xFF
			h *= 1099511628211
			v >>= 8
		}
	}
	mix(srcHash)
	mix(uint64(src.Width)<<32 | uint64(uint32(src.Height)))
	mix(uint64(uint32(region.X))<<32 | uint64(uint32(region.Y)))
	mix(uint64(uint32(region.W))<<32 | uint64(uint32(region.H)))
	mix(uint64(tr)<<24 | uint64(tg)<<16 | uint64(tb)<<8 | uint64(ta))
	mix(0x74696E74) // "tint" domain separator

	tintCache.Lock()
	if e, ok := tintCache.m[key]; ok {
		// Lost a race with a concurrent renderer: keep the first entry so identities stay stable.
		e.stamp = tintCache.clock
		pb, hash := e.pb, e.hash
		tintCache.Unlock()
		return pb, hash
	}
	if len(cp.Pix) > tintCache.maxBytes {
		// A variant bigger than the whole budget is handed out without being kept: cached, it
		// would hold the cache over its limit for good and have every later insertion evict
		// everything else. Its identity comes from the recipe, so it is the same every time.
		tintCache.Unlock()
		return cp, h
	}
	tintCache.m[key] = &tintCacheEntry{pb: cp, hash: h, stamp: tintCache.clock}
	tintCache.bytes += len(cp.Pix)
	if len(tintCache.m) > tintCache.maxEntries || tintCache.bytes > tintCache.maxBytes {
		evictTintCacheLocked(key)
	}
	tintCache.Unlock()
	return cp, h
}

// evictTintCacheLocked drops least recently used entries until the cache is down to half of
// both its limits - the entry count and the byte size. Halving only the count would leave a
// cache of few large and many small variants over its byte limit, to be evicted again (and
// sorted again) on every insertion. keep, the entry just added, is never dropped.
func evictTintCacheLocked(keep tintCacheKey) {
	type aged struct {
		key   tintCacheKey
		stamp uint64
	}
	order := make([]aged, 0, len(tintCache.m))
	for k, e := range tintCache.m {
		if k != keep {
			order = append(order, aged{key: k, stamp: e.stamp})
		}
	}
	slices.SortFunc(order, func(a, b aged) int { return cmp.Compare(a.stamp, b.stamp) })
	for _, o := range order {
		if len(tintCache.m) <= tintCache.maxEntries/2 && tintCache.bytes <= tintCache.maxBytes/2 {
			break
		}
		tintCache.bytes -= len(tintCache.m[o.key].pb.Pix)
		delete(tintCache.m, o.key)
	}
}

// TintImagesInRect alpha-blends a translucent overlay scrim color (such as a modal backdrop,
// drop shadow, or highlight box) directly onto overlapping native Kitty/Sixel pixel placements
// using cached copy-on-write buffers so native pixel graphics stay full-resolution under backdrops.
func (b *Buffer) TintImagesInRect(r Rect, tint style.Color) {
	if len(b.Images) == 0 || r.Empty() || !tint.IsSet() || tint.IsOpaque() {
		return
	}
	sr, sg, sb := tint.ResolveRGB()
	sa := uint8(255)
	if tint.Kind == style.ColorRGB {
		sa = tint.A
	}
	if sa == 0 {
		return
	}

	full := Rect{0, 0, b.Width, b.Height}
	tr := r.Intersect(full)
	if tr.Empty() {
		return
	}

	for i := range b.Images {
		img := &b.Images[i]
		if img.Pixels == nil || img.Pixels.Width <= 0 || img.Pixels.Height <= 0 || img.Rect.Empty() {
			continue
		}
		ov := img.Rect.Intersect(tr)
		if ov.Empty() {
			continue
		}
		pw, ph := img.Pixels.Width, img.Pixels.Height
		// A placement covered entirely by the scrim tints its WHOLE source buffer (including
		// pixels outside its crop), so every placement and overlay-split piece sharing that
		// source also shares one tinted variant and therefore one terminal upload.
		region := PixelRect{W: pw, H: ph}
		if ov != img.Rect {
			region = subSourceRect(img.SourceRect(), img.Rect, ov)
		}
		if img.Hash == 0 {
			img.Hash = img.Pixels.ContentHash()
		}
		img.Pixels, img.Hash = tintedPixels(img.Pixels, img.Hash, region, sr, sg, sb, sa)
	}
}

// blitPlacementCells renders the HalfBlock text fallback of img into cells (a sub-rectangle of
// img.Rect), sampling only the pixels that map onto those cells.
func (b *Buffer) blitPlacementCells(img ImagePlacement, cells Rect) {
	if img.Pixels == nil || img.Pixels.Width <= 0 || img.Pixels.Height <= 0 || cells.Empty() {
		return
	}
	sub := subSourceRect(img.SourceRect(), img.Rect, cells)
	pb := img.Pixels
	if sub.X != 0 || sub.Y != 0 || sub.W != pb.Width || sub.H != pb.Height {
		pb = pb.SubImage(sub.X, sub.Y, sub.W, sub.H)
	}
	savedClip := b.clip
	b.clip = cells.Intersect(Rect{0, 0, b.Width, b.Height})
	b.BlitHalfBlock(cells, pb)
	b.clip = savedClip
}

// OccludeImagesInRect subtracts an opaque/glyph overlay rectangle r from overlapping native
// Kitty/Sixel image placements, keeping up to 4 disjoint non-occluded sub-placements at full
// native pixel resolution while blitting HalfBlock fallback ONLY inside the occluded cells.
// Sub-placements keep sharing the original pixels and identity and only narrow the source crop,
// so a Kitty terminal re-places the image it already stores instead of receiving new uploads.
func (b *Buffer) OccludeImagesInRect(r Rect) {
	b.occludeImages(r, GraphicsAuto)
}

// OccludeProtocolImagesInRect is [Buffer.OccludeImagesInRect] restricted to placements of one
// native protocol (GraphicsKitty or GraphicsSixel). Kitty placements blend per pixel above the
// cell grid, so an overlay only needs to cut them under its opaque cells, while Sixel pixels
// cannot blend and are emitted after the cells, so they must be cut under the overlay's whole
// rectangle.
func (b *Buffer) OccludeProtocolImagesInRect(r Rect, proto GraphicsMode) {
	b.occludeImages(r, proto)
}

// occludeImages cuts r out of the native placements of proto (GraphicsAuto = every protocol).
func (b *Buffer) occludeImages(r Rect, proto GraphicsMode) {
	if len(b.Images) == 0 || r.Empty() {
		return
	}
	full := Rect{0, 0, b.Width, b.Height}
	occ := r.Intersect(full)
	if occ.Empty() {
		return
	}

	var next []ImagePlacement
	for idx, img := range b.Images {
		inter := img.Rect.Intersect(occ)
		if proto != GraphicsAuto && img.Protocol != proto {
			inter = Rect{}
		}
		if inter.Empty() {
			if next != nil {
				next = append(next, img)
			}
			continue
		}
		if next == nil {
			next = make([]ImagePlacement, idx, len(b.Images)+3)
			copy(next, b.Images[:idx])
		}

		// Populate ONLY the occluded cells with HalfBlock colors so overlay perimeter halos
		// (snapshotBG) or transparent-BG overlay glyphs composite over accurate cell colors.
		b.blitPlacementCells(img, inter)

		orig := img.Rect
		if img.Pixels == nil || img.Pixels.Width <= 0 || img.Pixels.Height <= 0 || orig.Empty() {
			continue
		}
		src := img.SourceRect()
		pieces := [4]Rect{
			{X: orig.X, Y: orig.Y, W: orig.W, H: inter.Y - orig.Y},
			{X: orig.X, Y: inter.Y + inter.H, W: orig.W, H: (orig.Y + orig.H) - (inter.Y + inter.H)},
			{X: orig.X, Y: inter.Y, W: inter.X - orig.X, H: inter.H},
			{X: inter.X + inter.W, Y: inter.Y, W: (orig.X + orig.W) - (inter.X + inter.W), H: inter.H},
		}
		for pi, sub := range pieces {
			if sub.Empty() {
				continue
			}
			subID := deriveSubPlacementID(img.ID, uint32(pi+1), sub)
			subID = ensureUniqueImageID(subID, next, b.Images[idx+1:])
			next = append(next, ImagePlacement{
				ID:       subID,
				Rect:     sub,
				Protocol: img.Protocol,
				Pixels:   img.Pixels,
				Hash:     img.Hash,
				ZIndex:   img.ZIndex,
				Src:      normalizeSourceRect(img.Pixels, subSourceRect(src, orig, sub)),
			})
		}
	}
	if next != nil {
		b.Images = next
		b.images.n = -1
	}
}

// DemoteImagesInRect rasterizes any native Kitty/Sixel image overlapping r into crisp
// HalfBlock cells and removes its native placement so floating Portals, modals, or tooltips
// painted afterward composite cleanly on top of the image.
func (b *Buffer) DemoteImagesInRect(r Rect) {
	if len(b.Images) == 0 || r.Empty() {
		return
	}
	kept := b.Images[:0]
	for _, img := range b.Images {
		if !img.Rect.Intersect(r).Empty() {
			b.blitPlacementCells(img, img.Rect)
			continue
		}
		kept = append(kept, img)
	}
	clear(b.Images[len(kept):])
	b.Images = kept
	b.images.n = -1
}

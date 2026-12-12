package matrix

import (
	"cmp"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// FillRect fills r with a background color (alpha-blending if translucent) and optional rune.
// When ch == 0 and bg is translucent, existing glyphs and native images are preserved and tinted.
func (b *Buffer) FillRect(r Rect, bg Color, ch rune) {
	ir := r.Intersect(b.clip)
	if ir.Empty() {
		return
	}
	if bg.IsSet() && bg.IsOpaque() {
		if ch == 0 {
			ch = ' '
		}
		cell := Cell{
			Rune:  ch,
			Width: 1,
			FG:    DefaultColor,
			BG:    bg,
		}
		firstStart := ir.Y*b.Width + ir.X
		b.splitWideAtEdges(firstStart-ir.X, ir.X, ir.X+ir.W)
		firstRow := b.Cells[firstStart : firstStart+ir.W]
		firstRow[0] = cell
		for filled := 1; filled < len(firstRow); filled *= 2 {
			copy(firstRow[filled:], firstRow[:filled])
		}
		b.dirtyRows[ir.Y] = true
		for y := ir.Y + 1; y < ir.Y+ir.H; y++ {
			b.dirtyRows[y] = true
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
	backdrop := b.Caps.defaultBackdrop()
	for y := ir.Y; y < ir.Y+ir.H; y++ {
		rowBase := y * b.Width
		b.dirtyRows[y] = true
		if !preserveGlyph {
			b.splitWideAtEdges(rowBase, ir.X, ir.X+ir.W)
		}
		for x := ir.X; x < ir.X+ir.W; x++ {
			idx := rowBase + x
			if preserveGlyph {
				cur := b.Cells[idx]
				if cur.isTransparent() {
					b.Cells[idx] = Cell{Width: 1, FG: NoColor, BG: bg}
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
				FG:    DefaultColor,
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
	if preserveGlyph && len(b.images) > 0 {
		b.tintImagesInRect(ir, bg)
	}
}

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
func (b *Buffer) DrawShadow(r Rect, shadowColor Color) {
	if r.Empty() || !shadowColor.IsSet() {
		return
	}
	b.FillRect(Rect{X: r.X + r.W, Y: r.Y + 1, W: 1, H: r.H}, shadowColor, 0)
	b.FillRect(Rect{X: r.X + 1, Y: r.Y + r.H, W: r.W - 1, H: 1}, shadowColor, 0)
}

// DrawText renders a single line of text at (x, y) clipped to maxW cells, returning columns drawn.
func (b *Buffer) DrawText(x, y, maxW int, s string, fg, bg, ulColor Color, attrs TextAttr, linkURL string) int {
	if maxW <= 0 || s == "" || y < b.clip.Y || y >= b.clip.Y+b.clip.H {
		return 0
	}
	var linkID uint32
	if linkURL != "" {
		linkID = b.internLink(linkURL)
	}

	cell := Cell{
		Width:          1,
		FG:             fg,
		BG:             bg,
		UnderlineColor: ulColor,
		Attrs:          attrs,
		linkID:         linkID,
	}
	direct := fg.IsSet() && fg.IsOpaque() && (!bg.IsSet() || bg.IsOpaque())
	keepBG := !bg.IsSet()
	rowBase := y * b.Width
	clipX0, clipX1 := b.clip.X, b.clip.X+b.clip.W
	dirty := false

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
			b.dirtyRows[y] = true
		}
		return n
	}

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
		b.dirtyRows[y] = true
	}
	return col
}

// DrawGradientText draws a single line of text smoothly interpolating FG between from and to.
func (b *Buffer) DrawGradientText(x, y, maxW int, s string, from, to, bg, ulColor Color, attrs TextAttr, linkURL string) int {
	totalW := StringWidth(s)
	if totalW <= 0 || maxW <= 0 {
		return 0
	}
	var linkID uint32
	if linkURL != "" {
		linkID = b.internLink(linkURL)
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
			linkID:         linkID,
		}
		if rLen != len(cluster) {
			cell.Grapheme = cluster
		}
		b.SetCell(x+col, y, cell)
		col += w
	}
	return col
}

// DrawBorder paints a Unicode box border around r with an optional embedded top-edge title.
func (b *Buffer) DrawBorder(r Rect, kind BorderKind, sides BorderSides, fg, bg Color, title string, titleAlign TextAlign, titleFG Color) {
	if kind == BorderNone || r.W <= 0 || r.H <= 0 {
		return
	}
	g := kind.glyphs()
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
			put(x0, y0, g.topLeft)
			startX++
		}
		if hasRight && x1 > x0 {
			put(x1, y0, g.topRight)
			endX--
		}
		for x := max(startX, clipX0); x <= min(endX, clipX1); x++ {
			put(x, y0, g.top)
		}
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
			case TextCenter:
				tx = startX + (avail-tw)/2
			case TextRight:
				tx = endX - tw
			}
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
			b.DrawText(tx, y0, endX-tx+1, padded, tfg, bg, NoColor, AttrBold, "")
		}
	}

	if hasBot && y1 > y0 {
		startX := x0
		endX := x1
		if hasLeft {
			put(x0, y1, g.bottomLeft)
			startX++
		}
		if hasRight && x1 > x0 {
			put(x1, y1, g.botRight)
			endX--
		}
		for x := max(startX, clipX0); x <= min(endX, clipX1); x++ {
			put(x, y1, g.bottom)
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
			put(x0, y, g.left)
		}
		if hasRight && x1 > x0 {
			put(x1, y, g.right)
		}
	}
}

// DrawImage renders img into rect using mode, resolving [GraphicsAuto] (and unsupported
// native protocols) against b.Caps with automatic HalfBlock fallback.
func (b *Buffer) DrawImage(rect Rect, img *PixelBuffer, mode GraphicsMode) {
	b.DrawImageWithID(0, rect, img, mode)
}

// DrawImageWithID renders img into rect with a stable placement ID for zero-retransmit
// Kitty diffing across frames. If id == 0, a deterministic non-zero ID is derived from rect.
func (b *Buffer) DrawImageWithID(id uint32, rect Rect, img *PixelBuffer, mode GraphicsMode) {
	b.drawImageInternal(id, rect, img, 0, false, mode)
}

// DrawImagePrehashed renders an immutable [PixelBuffer] with a precomputed ContentHash,
// avoiding per-frame hashing overhead for cached procedural graphics.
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

	resolved := resolveGraphicsMode(mode, b.Caps)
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
	case GraphicsASCII:
		b.BlitASCII(rect, img)
		return
	}

	var src pixelRect
	if vis != rect {
		src = normalizeSourceRect(img, subSourceRect(pixelRect{W: img.Width, H: img.Height}, rect, vis))
	}

	if id == 0 {
		h := uint32(2166136261)
		for _, v := range [4]int{vis.X, vis.Y, vis.W, vis.H} {
			h ^= uint32(v)
			h *= 16777619
		}
		id = sanitizePlacementID(h)
	}
	idx := b.imageIndex()
	id = idx.uniqueID(id)
	zIndex := idx.nextZIndex(b.images, vis)

	hash := preHash
	if !hasPreHash {
		hash = img.ContentHash()
	}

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
			b.SetCell(cx, cy, blankCell(existingBG))
		}
	}

	b.images = append(b.images, placement{
		id:       id,
		rect:     vis,
		protocol: resolved,
		pixels:   img,
		hash:     hash,
		zIndex:   zIndex,
		src:      src,
	})
	idx.appended(b.images)
	notePixelHolder(img, b)
}

type imageIndex struct {
	n    int
	last uint32
	ids  map[uint32]struct{}
	rows [][]int32
}

func (b *Buffer) imageIndex() *imageIndex {
	idx := &b.imgIdx
	n := len(b.images)
	if idx.n == n && len(idx.rows) == b.Height && idx.ids != nil && (n == 0 || b.images[n-1].id == idx.last) {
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
		idx.appended(b.images[:idx.n+1])
	}
	return idx
}

func (idx *imageIndex) appended(images []placement) {
	i := len(images) - 1
	p := &images[i]
	idx.ids[p.id] = struct{}{}
	for y := max(p.rect.Y, 0); y < min(p.rect.Y+p.rect.H, len(idx.rows)); y++ {
		idx.rows[y] = append(idx.rows[y], int32(i))
	}
	idx.n, idx.last = len(images), p.id
}

func (idx *imageIndex) uniqueID(id uint32) uint32 {
	id = sanitizePlacementID(id)
	for {
		if _, taken := idx.ids[id]; !taken {
			return id
		}
		id = sanitizePlacementID(id*1664525 + 1013904223)
	}
}

func (idx *imageIndex) nextZIndex(images []placement, vis Rect) int32 {
	var z int32
	for y := max(vis.Y, 0); y < min(vis.Y+vis.H, len(idx.rows)); y++ {
		for _, i := range idx.rows[y] {
			if p := &images[i]; p.zIndex >= z && p.rect.X < vis.X+vis.W && p.rect.X+p.rect.W > vis.X {
				z = p.zIndex + 1
			}
		}
	}
	return z
}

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
	imageCoverCacheMaxBytes   = 4 << 20
	imageCoverEntryOverhead   = 96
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
		imageCoverCache.Unlock()
		return prev
	}
	cost := imageCoverCost(mask)
	if len(imageCoverCache.m) >= imageCoverCacheMaxEntries || imageCoverCache.bytes+cost > imageCoverCacheMaxBytes {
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

func computeImageCover(img *PixelBuffer, cols, rows int) *imageCoverMask {
	w, h := img.Width, img.Height
	pix := img.Pix
	var cells []bool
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
			if !opaque {
				if cells == nil {
					cells = make([]bool, cols*rows)
					idx := row*cols + col
					for i := range idx {
						cells[i] = true
					}
				}
			} else if cells != nil {
				cells[row*cols+col] = true
			}
		}
	}
	if cells == nil {
		return opaqueImageCover
	}
	return &imageCoverMask{cols: cols, cells: cells}
}

func ensureUniqueImageID(id uint32, existingA, existingB []placement) uint32 {
	id = sanitizePlacementID(id)
	for {
		conflict := false
		for i := range existingA {
			if existingA[i].id == id {
				conflict = true
				break
			}
		}
		if !conflict {
			for i := range existingB {
				if existingB[i].id == id {
					conflict = true
					break
				}
			}
		}
		if !conflict {
			return id
		}
		id = sanitizePlacementID(id*1664525 + 1013904223)
	}
}

func deriveSubPlacementID(baseID, pieceIdx uint32, sub Rect) uint32 {
	h := uint32(2166136261) ^ baseID
	for _, v := range [5]uint32{pieceIdx, uint32(sub.X), uint32(sub.Y), uint32(sub.W), uint32(sub.H)} {
		h ^= v
		h *= 16777619
	}
	return sanitizePlacementID(h)
}

type tintCacheKey struct {
	hash       uint64
	w, h       int
	region     pixelRect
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

var tintCache = struct {
	sync.Mutex
	m                    map[tintCacheKey]*tintCacheEntry
	bytes                int
	clock                uint64
	maxEntries, maxBytes int
}{m: make(map[tintCacheKey]*tintCacheEntry, 64), maxEntries: tintCacheMaxEntries, maxBytes: tintCacheMaxBytes}

func tintedPixels(src *PixelBuffer, srcHash uint64, region pixelRect, tr, tg, tb, ta uint8) (*PixelBuffer, uint64) {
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
	mix(0x74696E74)

	tintCache.Lock()
	if e, ok := tintCache.m[key]; ok {
		e.stamp = tintCache.clock
		pb, hash := e.pb, e.hash
		tintCache.Unlock()
		return pb, hash
	}
	if len(cp.Pix) > tintCache.maxBytes {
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

func (b *Buffer) tintImagesInRect(r Rect, tint Color) {
	if len(b.images) == 0 || r.Empty() || !tint.IsSet() || tint.IsOpaque() {
		return
	}
	sr, sg, sb := tint.ResolveRGB()
	sa := uint8(255)
	if tint.kind == colorRGB {
		sa = tint.A
	}
	if sa == 0 {
		return
	}

	full := Rect{W: b.Width, H: b.Height}
	tr := r.Intersect(full)
	if tr.Empty() {
		return
	}

	for i := range b.images {
		img := &b.images[i]
		if img.pixels == nil || img.pixels.Width <= 0 || img.pixels.Height <= 0 || img.rect.Empty() {
			continue
		}
		ov := img.rect.Intersect(tr)
		if ov.Empty() {
			continue
		}
		pw, ph := img.pixels.Width, img.pixels.Height
		region := pixelRect{W: pw, H: ph}
		if ov != img.rect {
			region = subSourceRect(img.sourceRect(), img.rect, ov)
		}
		if img.hash == 0 {
			img.hash = img.pixels.ContentHash()
		}
		img.pixels, img.hash = tintedPixels(img.pixels, img.hash, region, sr, sg, sb, sa)
	}
}

func (b *Buffer) blitPlacementCells(img placement, cells Rect) {
	if img.pixels == nil || img.pixels.Width <= 0 || img.pixels.Height <= 0 || cells.Empty() {
		return
	}
	sub := subSourceRect(img.sourceRect(), img.rect, cells)
	pb := img.pixels
	if sub.X != 0 || sub.Y != 0 || sub.W != pb.Width || sub.H != pb.Height {
		pb = pb.SubImage(sub.X, sub.Y, sub.W, sub.H)
	}
	savedClip := b.clip
	b.clip = cells.Intersect(Rect{W: b.Width, H: b.Height})
	b.BlitHalfBlock(cells, pb)
	b.clip = savedClip
}

func (b *Buffer) occludeImagesInRect(r Rect) {
	b.occludeImages(r, GraphicsAuto)
}

func (b *Buffer) occludeProtocolImagesInRect(r Rect, proto GraphicsMode) {
	b.occludeImages(r, proto)
}

func (b *Buffer) occludeImages(r Rect, proto GraphicsMode) {
	if len(b.images) == 0 || r.Empty() {
		return
	}
	full := Rect{W: b.Width, H: b.Height}
	occ := r.Intersect(full)
	if occ.Empty() {
		return
	}

	var next []placement
	for idx, img := range b.images {
		inter := img.rect.Intersect(occ)
		if proto != GraphicsAuto && img.protocol != proto {
			inter = Rect{}
		}
		if inter.Empty() {
			if next != nil {
				next = append(next, img)
			}
			continue
		}
		if next == nil {
			next = make([]placement, idx, len(b.images)+3)
			copy(next, b.images[:idx])
		}

		b.blitPlacementCells(img, inter)

		orig := img.rect
		if img.pixels == nil || img.pixels.Width <= 0 || img.pixels.Height <= 0 || orig.Empty() {
			continue
		}
		src := img.sourceRect()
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
			subID := deriveSubPlacementID(img.id, uint32(pi+1), sub)
			subID = ensureUniqueImageID(subID, next, b.images[idx+1:])
			next = append(next, placement{
				id:       subID,
				rect:     sub,
				protocol: img.protocol,
				pixels:   img.pixels,
				hash:     img.hash,
				zIndex:   img.zIndex,
				src:      normalizeSourceRect(img.pixels, subSourceRect(src, orig, sub)),
			})
		}
	}
	if next != nil {
		b.images = next
		b.imgIdx.n = -1
	}
}

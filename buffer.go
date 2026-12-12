package matrix

import (
	"strings"
	"weak"
)

// Buffer is a 2D terminal cell surface supporting clipping, Porter-Duff alpha compositing,
// wide-character integrity, OSC 8 hyperlinks, and native Kitty/Sixel pixel placements.
type Buffer struct {
	Width  int
	Height int
	Cells  []Cell
	Caps   Capabilities
	// BlitQuality controls color coalescing and quantization for Unicode subcell blitters.
	BlitQuality BlitQuality

	autoBlitQuality BlitQuality
	usedBlitAuto    bool

	dirtyRows     []bool
	images        []placement
	externalDirty bool
	opaque        bool
	clipStack     []Rect
	clip          Rect

	// Retained-frame regional damage state.
	retainToken  uint64
	retainSeq    uint64
	invalid      []Rect
	regionActive bool
	regionCut    bool
	region       Rect
	regionRead   Rect

	// OSC 8 hyperlink interning table (index 1..N; 0 = no link).
	links   []string
	linkMap map[string]uint32

	imgIdx imageIndex

	// Pooled PixelBuffer tracking via weak self reference.
	pixels  pixelPool[Buffer]
	self    weak.Pointer[Buffer]
	selfSet bool
}

func (b *Buffer) weakSelf() weak.Pointer[Buffer] {
	if !b.selfSet {
		b.self = weak.Make(b)
		b.selfSet = true
	}
	return b.self
}

// NewBuffer allocates a [Buffer] of size w x h filled with blank cells.
func NewBuffer(w, h int) *Buffer {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	b := &Buffer{
		Width:     w,
		Height:    h,
		Cells:     make([]Cell, w*h),
		dirtyRows: make([]bool, h),
		clip:      Rect{W: w, H: h},
		linkMap:   make(map[string]uint32, 16),
	}
	b.Clear(DefaultColor)
	return b
}

// Resize resizes the buffer, reusing backing storage when possible, and clears to [DefaultColor].
func (b *Buffer) Resize(w, h int) {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	total := w * h
	if cap(b.Cells) >= total {
		b.Cells = b.Cells[:total]
	} else {
		b.Cells = make([]Cell, total)
	}
	if cap(b.dirtyRows) >= h {
		b.dirtyRows = b.dirtyRows[:h]
	} else {
		b.dirtyRows = make([]bool, h)
	}
	b.Width = w
	b.Height = h
	b.clipStack = b.clipStack[:0]
	b.clip = Rect{W: w, H: h}
	b.Clear(DefaultColor)
}

// Clear resets the entire buffer to blank cells with the given background color.
func (b *Buffer) Clear(bg Color) {
	if len(b.Cells) > 0 {
		b.Cells[0] = blankCell(bg)
		for filled := 1; filled < len(b.Cells); filled *= 2 {
			copy(b.Cells[filled:], b.Cells[:filled])
		}
	}
	b.opaque = bg.IsSet() && bg.IsOpaque()
	b.resetFrame()
}

// ClearTransparent resets the entire buffer to transparent sentinel cells for offscreen layer compositing.
func (b *Buffer) ClearTransparent() {
	if len(b.Cells) > 0 {
		b.Cells[0] = transparentCell()
		for filled := 1; filled < len(b.Cells); filled *= 2 {
			copy(b.Cells[filled:], b.Cells[:filled])
		}
	}
	b.opaque = false
	b.resetFrame()
}

func (b *Buffer) resetFrame() {
	for i := range b.dirtyRows {
		b.dirtyRows[i] = true
	}
	b.externalDirty = false
	b.clipStack = b.clipStack[:0]
	b.clip = Rect{W: b.Width, H: b.Height}
	clear(b.images)
	b.images = b.images[:0]
	b.imgIdx.n = -1
	b.links = b.links[:0]
	clear(b.linkMap)
	b.retainToken, b.regionActive, b.regionCut, b.regionRead = 0, false, false, Rect{}
	b.invalid = b.invalid[:0]
}

const maxRetainedLinks = 1024

func (b *Buffer) retain() uint64 {
	b.invalid = b.invalid[:0]
	if len(b.links) > maxRetainedLinks {
		b.retainToken = 0
		return 0
	}
	b.retainSeq++
	b.retainToken = b.retainSeq
	return b.retainToken
}

const maxInvalidRects = 8

func (b *Buffer) invalidate(r Rect) {
	r = r.Intersect(Rect{W: b.Width, H: b.Height})
	if r.Empty() {
		return
	}
	if len(b.invalid) >= maxInvalidRects {
		u := b.invalid[0]
		for _, o := range b.invalid[1:] {
			x0, y0 := min(u.X, o.X), min(u.Y, o.Y)
			u = Rect{X: x0, Y: y0, W: max(u.X+u.W, o.X+o.W) - x0, H: max(u.Y+u.H, o.Y+o.H) - y0}
		}
		b.invalid = append(b.invalid[:0], u)
	}
	b.invalid = append(b.invalid, r)
}

func (b *Buffer) invalidated() []Rect {
	return b.invalid
}

func (b *Buffer) retained(token uint64) bool {
	return token != 0 && b.retainToken == token
}

func (b *Buffer) beginRegion(r Rect, bg Color) Rect {
	b.clipStack = b.clipStack[:0]
	b.clip = Rect{W: b.Width, H: b.Height}
	b.regionActive, b.regionCut, b.regionRead = false, false, Rect{}
	r = r.Intersect(b.clip)
	if r.Empty() {
		b.clip = Rect{}
		b.region, b.regionActive = Rect{}, true
		return Rect{}
	}
	x0, x1 := r.X, r.X+r.W
	for widened := true; widened; {
		widened = false
		for y := r.Y; y < r.Y+r.H; y++ {
			rowBase := y * b.Width
			if x0 > 0 && b.Cells[rowBase+x0].Width == 0 && b.Cells[rowBase+x0-1].Width == 2 {
				x0--
				widened = true
			}
			if x1 < b.Width && b.Cells[rowBase+x1].Width == 0 && b.Cells[rowBase+x1-1].Width == 2 {
				x1++
				widened = true
			}
		}
	}
	r.X, r.W = x0, x1-x0

	blank := blankCell(bg)
	first := b.Cells[r.Y*b.Width+x0 : r.Y*b.Width+x1]
	first[0] = blank
	for filled := 1; filled < len(first); filled *= 2 {
		copy(first[filled:], first[:filled])
	}
	b.dirtyRows[r.Y] = true
	for y := r.Y + 1; y < r.Y+r.H; y++ {
		copy(b.Cells[y*b.Width+x0:y*b.Width+x1], first)
		b.dirtyRows[y] = true
	}
	if !(bg.IsSet() && bg.IsOpaque()) {
		b.opaque = false
	}
	b.clip = r
	b.region, b.regionActive = r, true
	return r
}

func (b *Buffer) endRegion() Rect {
	r, grown := b.region, false
	if b.regionCut {
		r.X--
		r.W += 2
		grown = true
	}
	if !b.regionRead.Empty() {
		x0, y0 := min(r.X, b.regionRead.X), min(r.Y, b.regionRead.Y)
		x1, y1 := max(r.X+r.W, b.regionRead.X+b.regionRead.W), max(r.Y+r.H, b.regionRead.Y+b.regionRead.H)
		r = Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
		grown = true
	}
	b.clipStack = b.clipStack[:0]
	b.clip = Rect{W: b.Width, H: b.Height}
	b.regionActive, b.regionCut, b.regionRead = false, false, Rect{}
	if !grown {
		return Rect{}
	}
	return r.Intersect(b.clip)
}

// BlitRect copies a sub-rectangle region from an opaque same-sized source [Buffer] into b,
// preserving wide-character boundary invariants and remapping interned OSC 8 hyperlinks.
func (b *Buffer) BlitRect(src *Buffer, region Rect) {
	if src == nil || !src.opaque || src.Width != b.Width || src.Height != b.Height {
		b.Blit(src, 0, 0)
		return
	}
	vis := region.Intersect(b.clip)
	if vis.Empty() {
		return
	}
	if len(src.images) > 0 {
		b.PushClip(vis)
		b.Blit(src, 0, 0)
		b.PopClip()
		return
	}
	relink := len(src.links) > 0
	// One more column on either side, where the clip allows it, brings a wide glyph that
	// crosses the region's edge over whole.
	x0, x1 := vis.X, vis.X+vis.W
	if x0 > b.clip.X {
		x0--
	}
	if x1 < b.clip.X+b.clip.W {
		x1++
	}
	for y := vis.Y; y < vis.Y+vis.H; y++ {
		rowBase := y * b.Width
		copy(b.Cells[rowBase+x0:rowBase+x1], src.Cells[rowBase+x0:rowBase+x1])
		if relink {
			for i := rowBase + x0; i < rowBase+x1; i++ {
				if c := &b.Cells[i]; c.linkID != 0 {
					c.linkID = b.internLink(src.linkURL(c.linkID))
				}
			}
		}
		b.repairWideBoundary(rowBase, x0)
		b.repairWideBoundary(rowBase, x1)
		b.dirtyRows[y] = true
	}
}

func (b *Buffer) repairWideBoundary(rowBase, x int) {
	if x > 0 {
		if left := &b.Cells[rowBase+x-1]; left.Width == 2 && (x >= b.Width || b.Cells[rowBase+x].Width != 0) {
			left.Rune, left.Grapheme, left.Width = ' ', "", 1
		}
	}
	if x < b.Width {
		if right := &b.Cells[rowBase+x]; right.Width == 0 && !right.isTransparent() && (x == 0 || b.Cells[rowBase+x-1].Width != 2) {
			right.Rune, right.Grapheme, right.Width = ' ', "", 1
		}
	}
}

// Blit composites an offscreen layer [Buffer] src onto b at (dstX, dstY), respecting active
// clipping, transparent sentinel cells, alpha blending, wide glyphs, hyperlinks, and native images.
func (b *Buffer) Blit(src *Buffer, dstX, dstY int) {
	if src == nil || src.Width <= 0 || src.Height <= 0 {
		return
	}
	dstRect := Rect{X: dstX, Y: dstY, W: src.Width, H: src.Height}
	vis := dstRect.Intersect(b.clip)
	if vis.Empty() {
		return
	}

	if src.opaque && dstX == 0 && dstY == 0 && src.Width == b.Width && src.Height == b.Height &&
		vis.X == 0 && vis.Y == 0 && vis.W == b.Width && vis.H == b.Height &&
		len(src.links) == 0 && len(src.images) == 0 {
		copy(b.Cells, src.Cells)
		for y := range b.dirtyRows {
			b.dirtyRows[y] = true
		}
		return
	}

	backdrop := b.Caps.defaultBackdrop()
	for y := vis.Y; y < vis.Y+vis.H; y++ {
		sy := y - dstY
		srcRow := sy * src.Width
		dstRow := y * b.Width
		b.dirtyRows[y] = true
		for x := vis.X; x < vis.X+vis.W; x++ {
			sx := x - dstX
			if sc := &src.Cells[srcRow+sx]; sc.Width == 1 && sc.linkID == 0 && sc.BG.IsOpaque() && (!sc.FG.IsSet() || sc.FG.IsOpaque()) {
				if dst := &b.Cells[dstRow+x]; dst.Width == 1 {
					under := dst.FG
					*dst = *sc
					if !sc.FG.IsSet() {
						dst.FG = under
					}
					continue
				}
			}
			c := src.Cells[srcRow+sx]
			if c.isTransparent() {
				continue
			}
			if c.Width == 0 {
				if b.regionActive && x == b.region.X && sx > 0 && x > 0 {
					b.regionCut = true
				}
				continue
			}
			if c.isTint() {
				dst := &b.Cells[dstRow+x]
				if dst.isTransparent() {
					*dst = Cell{Width: 1, FG: NoColor, BG: c.BG}
				} else {
					dst.BG = compositeOver(c.BG, dst.BG, backdrop)
					if dst.FG.IsSet() {
						dst.FG = compositeOver(c.BG, dst.FG, backdrop)
					}
				}
				continue
			}
			if c.linkID != 0 {
				c.linkID = b.internLink(src.linkURL(c.linkID))
			}
			if c.Width == 1 && c.BG.IsSet() && c.BG.IsOpaque() && (!c.FG.IsSet() || c.FG.IsOpaque()) {
				dstIdx := dstRow + x
				existing := b.Cells[dstIdx]
				if existing.Width == 1 {
					if !c.FG.IsSet() {
						c.FG = existing.FG
					}
					b.Cells[dstIdx] = c
					continue
				}
			}
			b.SetCell(x, y, c)
		}
	}

	for _, img := range src.images {
		shifted := Rect{
			X: img.rect.X + dstX,
			Y: img.rect.Y + dstY,
			W: img.rect.W,
			H: img.rect.H,
		}
		clipped := shifted.Intersect(b.clip)
		if clipped.Empty() {
			continue
		}
		cp := img
		cp.rect = clipped
		if clipped != shifted && img.pixels != nil && img.pixels.Width > 0 && img.pixels.Height > 0 {
			cp.src = normalizeSourceRect(img.pixels, subSourceRect(img.sourceRect(), shifted, clipped))
		}
		idx := b.imageIndex()
		cp.id = idx.uniqueID(cp.id)
		cp.zIndex = max(cp.zIndex, idx.nextZIndex(b.images, clipped))
		b.images = append(b.images, cp)
		idx.appended(b.images)
		notePixelHolder(cp.pixels, b)
	}
}

// PushClip restricts subsequent drawing operations to the intersection of the active clip and r.
func (b *Buffer) PushClip(r Rect) {
	b.clipStack = append(b.clipStack, b.clip)
	b.clip = b.clip.Intersect(r)
}

// PopClip restores the previous clip rectangle pushed by [Buffer.PushClip].
func (b *Buffer) PopClip() {
	if n := len(b.clipStack); n > 0 {
		b.clip = b.clipStack[n-1]
		b.clipStack = b.clipStack[:n-1]
	}
}

// Clip returns the buffer's currently active clip rectangle.
func (b *Buffer) Clip() Rect {
	return b.clip
}

func (b *Buffer) internLink(url string) uint32 {
	if url == "" {
		return 0
	}
	if id, ok := b.linkMap[url]; ok {
		return id
	}
	b.links = append(b.links, url)
	id := uint32(len(b.links))
	b.linkMap[url] = id
	return id
}

func (b *Buffer) linkURL(id uint32) string {
	if id == 0 || int(id) > len(b.links) {
		return ""
	}
	return b.links[id-1]
}

// At returns the cell at (x, y) or a zero [Cell] if out of bounds.
func (b *Buffer) At(x, y int) Cell {
	if x < 0 || y < 0 || x >= b.Width || y >= b.Height {
		return Cell{}
	}
	if b.regionActive && !b.region.Contains(x, y) {
		b.noteRegionRead(x, y)
	}
	return b.Cells[y*b.Width+x]
}

func (b *Buffer) noteRegionRead(x, y int) {
	r := b.regionRead
	if r.Empty() {
		b.regionRead = Rect{X: x, Y: y, W: 1, H: 1}
		return
	}
	x0, y0 := min(r.X, x), min(r.Y, y)
	x1, y1 := max(r.X+r.W, x+1), max(r.Y+r.H, y+1)
	b.regionRead = Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// SetCell writes a cell at (x, y) respecting clipping, alpha compositing, and wide-character cleanup.
func (b *Buffer) SetCell(x, y int, c Cell) {
	if !b.clip.Contains(x, y) {
		if b.regionActive && c.Width == 2 && x >= 0 && x == b.region.X-1 && y >= b.region.Y && y < b.region.Y+b.region.H {
			b.regionCut = true
		}
		return
	}
	idx := y*b.Width + x
	existing := b.Cells[idx]

	if existing.Width == 0 && x > 0 {
		leftIdx := idx - 1
		if b.Cells[leftIdx].Width == 2 {
			b.Cells[leftIdx].Rune = ' '
			b.Cells[leftIdx].Grapheme = ""
			b.Cells[leftIdx].Width = 1
		}
	}
	if existing.Width == 2 && x+1 < b.Width {
		rightIdx := idx + 1
		if b.Cells[rightIdx].Width == 0 {
			b.Cells[rightIdx].Rune = ' '
			b.Cells[rightIdx].Grapheme = ""
			b.Cells[rightIdx].Width = 1
		}
	}

	if !c.BG.IsSet() {
		c.BG = existing.BG
	} else if !c.BG.IsOpaque() {
		c.BG = compositeOver(c.BG, existing.BG, b.Caps.defaultBackdrop())
	}
	if !c.FG.IsSet() {
		c.FG = existing.FG
	} else if !c.FG.IsOpaque() && c.BG.IsOpaque() {
		c.FG = c.FG.BlendOverBackdrop(c.BG, b.Caps.defaultBackdrop())
	}

	if c.Width == 0 && c.Rune == 0 && c.Grapheme == "" {
		c.Rune = ' '
		c.Width = 1
	}

	b.Cells[idx] = c
	b.dirtyRows[y] = true

	if c.Width == 2 {
		if x+1 < b.Width && b.clip.Contains(x+1, y) {
			nextIdx := idx + 1
			if b.Cells[nextIdx].Width == 2 && x+2 < b.Width {
				b.Cells[nextIdx+1].Rune = ' '
				b.Cells[nextIdx+1].Grapheme = ""
				b.Cells[nextIdx+1].Width = 1
			}
			b.Cells[nextIdx] = wideContinuation(c.FG, c.BG, c.UnderlineColor, c.Attrs, c.linkID)
		} else {
			b.Cells[idx].Rune = ' '
			b.Cells[idx].Grapheme = ""
			b.Cells[idx].Width = 1
			if b.regionActive && x+1 == b.region.X+b.region.W && x+1 < b.Width {
				b.regionCut = true
			}
		}
	}
}

// PlainText extracts the visible text lines of the buffer separated by newlines.
func (b *Buffer) PlainText() string {
	var sb strings.Builder
	sb.Grow(b.Width*b.Height + b.Height)
	for y := 0; y < b.Height; y++ {
		if y > 0 {
			sb.WriteByte('\n')
		}
		for x := 0; x < b.Width; x++ {
			c := b.Cells[y*b.Width+x]
			if c.Width == 0 {
				continue
			}
			if c.Grapheme != "" {
				sb.WriteString(c.Grapheme)
			} else if c.Rune == 0 {
				sb.WriteByte(' ')
			} else {
				sb.WriteRune(c.Rune)
			}
		}
	}
	return sb.String()
}

func (b *Buffer) setRune(x, y int, ch rune, fg, bg Color) {
	b.SetCell(x, y, Cell{Rune: ch, Width: 1, FG: fg, BG: bg})
}

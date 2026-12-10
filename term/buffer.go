package term

import (
	"strings"
	"weak"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
)

// Buffer is a 2D cell grid with clipping, alpha compositing, hyperlink interning,
// native image placements, and dirty row tracking.
type Buffer struct {
	Width     int
	Height    int
	Cells     []Cell
	DirtyRows []bool
	Caps      Capabilities
	// Images are the native (Kitty/Sixel) image placements of the frame. Add placements with
	// DrawImage*, Blit or BlitRect rather than by appending here: pixels that come from a
	// pixel pool (AcquirePixels) are tracked through those calls.
	Images        []graphics.Placement
	ExternalDirty bool // Set when an external post-paint pass (paint flashing) mutates cells anywhere; see Invalidate for one rectangle
	opaque        bool // True when every cell is guaranteed opaque (e.g. after Clear with opaque BG)
	clipStack     []Rect
	clip          Rect

	// Retained-frame state (see Retain and BeginRegion).
	retainToken  uint64 // Token of the painted frame the cells hold (0 = none a painter may build on)
	retainSeq    uint64 // Last token handed out
	invalid      []Rect // Rectangles written behind the painter's back since the frame was retained
	regionActive bool   // Between BeginRegion and EndRegion
	regionCut    bool   // A wide glyph drawn since BeginRegion crossed the region's left or right edge
	region       Rect
	regionRead   Rect // Bounding box of the cells outside the region that At was asked for since BeginRegion

	// OSC 8 hyperlink interning table (index 1..N; 0 = no link).
	links   []string
	linkMap map[string]uint32

	images imageIndex

	// pixels recycles the PixelBuffers handed out by AcquirePixels; self is b's own weak
	// pointer, by which pooled pixels remember the Buffers that show them.
	pixels  graphics.PixelPool[Buffer]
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

// NewBuffer allocates a Buffer of size w x h filled with blank cells.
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
		DirtyRows: make([]bool, h),
		clip:      Rect{W: w, H: h},
		linkMap:   make(map[string]uint32, 16),
	}
	b.Clear(style.Default)
	return b
}

// Resize resizes the buffer, reusing backing storage when possible.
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
	if cap(b.DirtyRows) >= h {
		b.DirtyRows = b.DirtyRows[:h]
	} else {
		b.DirtyRows = make([]bool, h)
	}
	b.Width = w
	b.Height = h
	b.clipStack = b.clipStack[:0]
	b.clip = Rect{W: w, H: h}
	b.Clear(style.Default)
}

// Clear resets the entire buffer to blank cells with the given background color.
func (b *Buffer) Clear(bg style.Color) {
	if len(b.Cells) > 0 {
		b.Cells[0] = BlankCell(bg)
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
		b.Cells[0] = TransparentCell()
		for filled := 1; filled < len(b.Cells); filled *= 2 {
			copy(b.Cells[filled:], b.Cells[:filled])
		}
	}
	b.opaque = false
	b.resetFrame()
}

// resetFrame returns everything but the cells to the state of an empty frame: every row dirty,
// no clip, no images, no hyperlinks, nothing retained.
func (b *Buffer) resetFrame() {
	for i := range b.DirtyRows {
		b.DirtyRows[i] = true
	}
	b.ExternalDirty = false
	b.clipStack = b.clipStack[:0]
	b.clip = Rect{W: b.Width, H: b.Height}
	clear(b.Images)
	b.Images = b.Images[:0]
	b.images.n = -1
	b.links = b.links[:0]
	clear(b.linkMap)
	b.retainToken, b.regionActive, b.regionCut, b.regionRead = 0, false, false, Rect{}
	b.invalid = b.invalid[:0]
}

// maxRetainedLinks bounds the hyperlink table of a retained frame. Painting in place never
// resets the table, so a frame that keeps introducing new link targets is repainted from
// scratch (which empties it) once it has grown this large.
const maxRetainedLinks = 1024

// Retain declares that the buffer now holds a complete painted frame and returns a token for
// it. A painter that finds its token still valid ([Buffer.Retained]) may repaint only the regions
// that changed ([Buffer.BeginRegion]) instead of starting again from [Buffer.Clear].
//
// The token stays valid until the buffer is cleared, resized or retained again (by this or any
// other painter). Whoever writes cells into the buffer behind the painter's back has to say so:
// through [Buffer.Invalidate] for a rectangle, or through ExternalDirty for the whole buffer.
// Retain returns 0, a token that is never valid, when the frame should not be built upon.
func (b *Buffer) Retain() uint64 {
	b.invalid = b.invalid[:0]
	if len(b.links) > maxRetainedLinks {
		b.retainToken = 0
		return 0
	}
	b.retainSeq++
	b.retainToken = b.retainSeq
	return b.retainToken
}

// maxInvalidRects bounds the list Invalidate keeps; beyond it the rectangles are merged into
// their bounding box.
const maxInvalidRects = 8

// Invalidate records that the cells of r were written by someone other than the painter of the
// retained frame, after it was painted: an overlay drawn on top of the finished frame, such as
// the overflow tooltip. The painter repaints these cells in its next frame ([Buffer.Invalidated])
// instead of repainting everything, which is what ExternalDirty asks for.
//
// r has to cover every cell that was written. (Half of a wide glyph that such a write blanked
// just outside r comes back with the glyph: a repaint that draws a wide glyph across its edge
// is widened, see [Buffer.EndRegion].)
func (b *Buffer) Invalidate(r Rect) {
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

// Invalidated returns the rectangles passed to [Buffer.Invalidate] since the frame was retained.
// The slice is the buffer's own: it is valid until the next Invalidate, Retain or Clear.
func (b *Buffer) Invalidated() []Rect {
	return b.invalid
}

// Retained reports whether the buffer still holds the frame for which [Buffer.Retain] returned
// token.
func (b *Buffer) Retained(token uint64) bool {
	return token != 0 && b.retainToken == token
}

// BeginRegion starts repainting one rectangle of a retained frame. It resets the clip stack to
// the region, blanks the region's cells with bg exactly as Clear blanks the whole buffer, and
// marks only the region's rows dirty; everything drawn until [Buffer.EndRegion] is clipped to
// the region, so the caller repaints by drawing the frame as usual.
//
// The region actually started is returned: r clipped to the buffer and widened sideways until
// neither edge cuts a wide glyph of the retained frame in half (its other half lies outside the
// region and would otherwise be left behind without its partner).
func (b *Buffer) BeginRegion(r Rect, bg style.Color) Rect {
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

	blank := BlankCell(bg)
	first := b.Cells[r.Y*b.Width+x0 : r.Y*b.Width+x1]
	first[0] = blank
	for filled := 1; filled < len(first); filled *= 2 {
		copy(first[filled:], first[:filled])
	}
	b.DirtyRows[r.Y] = true
	for y := r.Y + 1; y < r.Y+r.H; y++ {
		copy(b.Cells[y*b.Width+x0:y*b.Width+x1], first)
		b.DirtyRows[y] = true
	}
	if !(bg.IsSet() && bg.IsOpaque()) {
		b.opaque = false
	}
	b.clip = r
	b.region, b.regionActive = r, true
	return r
}

// EndRegion ends the repaint started by [Buffer.BeginRegion] and restores the full-buffer clip.
// It returns an empty Rect when the region was repainted faithfully. Otherwise the region could
// not be repainted on its own, and the rectangle returned (which contains it) has to be
// repainted in its place:
//
//   - a wide glyph was drawn across the region's left or right edge, so only half of it could be
//     drawn: the rectangle takes in the column beyond each edge;
//   - a draw callback read cells outside the region through [Buffer.At]. There the buffer still
//     holds the finished previous frame, not what lies beneath the callback in this one: the
//     rectangle takes in the cells that were read, so that they are painted before it runs.
func (b *Buffer) EndRegion() Rect {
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

// BlitRect copies a sub-rectangle region directly from an opaque same-sized source Buffer
// into b, marking ONLY the affected rows dirty. Used for O(damage) restoration of cached
// background regions vacated or overlapped by floating overlays.
//
// Hyperlinks are carried over by target: a LinkID only means something in the Buffer that
// interned it. A source holding native image placements is composited with Blit, clipped to
// the region, since a raw cell copy would leave their cells without the images.
func (b *Buffer) BlitRect(src *Buffer, region Rect) {
	if src == nil || !src.opaque || src.Width != b.Width || src.Height != b.Height {
		b.Blit(src, 0, 0)
		return
	}
	vis := region.Intersect(b.clip)
	if vis.Empty() {
		return
	}
	if len(src.Images) > 0 {
		b.PushClip(vis)
		b.Blit(src, 0, 0)
		b.PopClip()
		return
	}
	relink := len(src.links) > 0
	// Expand by 1 cell left/right if region boundaries cut across a wide character.
	x0, x1 := vis.X, vis.X+vis.W
	if x0 > 0 {
		x0--
	}
	if x1 < b.Width {
		x1++
	}
	for y := vis.Y; y < vis.Y+vis.H; y++ {
		rowBase := y * b.Width
		copy(b.Cells[rowBase+x0:rowBase+x1], src.Cells[rowBase+x0:rowBase+x1])
		if relink {
			for i := rowBase + x0; i < rowBase+x1; i++ {
				if c := &b.Cells[i]; c.LinkID != 0 {
					c.LinkID = b.InternLink(src.LinkURL(c.LinkID))
				}
			}
		}
		// The widened copy keeps a cut wide glyph whole only where b and src agree just outside
		// it; repair any half left without its partner at either copy boundary.
		b.repairWideBoundary(rowBase, x0)
		b.repairWideBoundary(rowBase, x1)
		b.DirtyRows[y] = true
	}
}

// repairWideBoundary blanks a wide-glyph half orphaned at the boundary between columns x-1 and
// x of the row starting at rowBase: a left half whose right half is missing, or a right half
// whose left half is missing.
func (b *Buffer) repairWideBoundary(rowBase, x int) {
	if x > 0 {
		if left := &b.Cells[rowBase+x-1]; left.Width == 2 && (x >= b.Width || b.Cells[rowBase+x].Width != 0) {
			left.Rune, left.Grapheme, left.Width = ' ', "", 1
		}
	}
	if x < b.Width {
		if right := &b.Cells[rowBase+x]; right.Width == 0 && !right.IsTransparent() && (x == 0 || b.Cells[rowBase+x-1].Width != 2) {
			right.Rune, right.Grapheme, right.Width = ' ', "", 1
		}
	}
}

// Blit composites an offscreen layer Buffer src onto b at (dstX, dstY),
// respecting b's active clip rectangle, transparent sentinel cells, alpha blending,
// wide-character integrity, OSC 8 hyperlink interning, and native image placements.
func (b *Buffer) Blit(src *Buffer, dstX, dstY int) {
	if src == nil || src.Width <= 0 || src.Height <= 0 {
		return
	}
	dstRect := Rect{X: dstX, Y: dstY, W: src.Width, H: src.Height}
	vis := dstRect.Intersect(b.clip)
	if vis.Empty() {
		return
	}

	// O(1)-checked fast full-buffer opaque copy: skips per-cell opacity scan completely!
	if src.opaque && dstX == 0 && dstY == 0 && src.Width == b.Width && src.Height == b.Height &&
		vis.X == 0 && vis.Y == 0 && vis.W == b.Width && vis.H == b.Height &&
		len(src.links) == 0 && len(src.Images) == 0 {
		copy(b.Cells, src.Cells)
		for y := range b.DirtyRows {
			b.DirtyRows[y] = true
		}
		return
	}

	backdrop := b.Caps.DefaultBackdrop()
	for y := vis.Y; y < vis.Y+vis.H; y++ {
		sy := y - dstY
		srcRow := sy * src.Width
		dstRow := y * b.Width
		b.DirtyRows[y] = true
		for x := vis.X; x < vis.X+vis.W; x++ {
			sx := x - dstX
			// The common cell first, without copying it: an opaque narrow glyph without a
			// hyperlink, over a narrow cell.
			if sc := &src.Cells[srcRow+sx]; sc.Width == 1 && sc.LinkID == 0 && sc.BG.IsOpaque() && (!sc.FG.IsSet() || sc.FG.IsOpaque()) {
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
			if c.IsTransparent() {
				continue
			}
			// Skip wide-char continuation cells; the leading cell handles writing x+1.
			if c.Width == 0 {
				if b.regionActive && x == b.region.X && sx > 0 && x > 0 {
					// Its leading cell lies just left of the region being repainted.
					b.regionCut = true
				}
				continue
			}
			if c.isTint() {
				dst := &b.Cells[dstRow+x]
				if dst.IsTransparent() {
					*dst = Cell{Width: 1, FG: style.NoColor, BG: c.BG}
				} else {
					dst.BG = compositeOver(c.BG, dst.BG, backdrop)
					if dst.FG.IsSet() {
						dst.FG = compositeOver(c.BG, dst.FG, backdrop)
					}
				}
				continue
			}
			if c.LinkID != 0 {
				c.LinkID = b.InternLink(src.LinkURL(c.LinkID))
			}
			// Fast path: opaque 1-cell glyph with no destination wide-char collision.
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

	// Translate and copy native image placements from src into b.
	for _, img := range src.Images {
		shifted := Rect{
			X: img.Rect.X + dstX,
			Y: img.Rect.Y + dstY,
			W: img.Rect.W,
			H: img.Rect.H,
		}
		clipped := shifted.Intersect(b.clip)
		if clipped.Empty() {
			continue
		}
		cp := img
		cp.Rect = clipped
		if clipped != shifted && img.Pixels != nil && img.Pixels.Width > 0 && img.Pixels.Height > 0 {
			// Partially clipped layer image: narrow the source crop instead of copying pixels, so the
			// terminal keeps displaying the same stored image.
			cp.Src = graphics.NormalizeSourceRect(img.Pixels, graphics.SubSourceRect(img.SourceRect(), shifted, clipped))
		}
		idx := b.imageIndex()
		cp.ID = idx.uniqueID(cp.ID)
		cp.ZIndex = max(cp.ZIndex, idx.nextZIndex(b.Images, clipped))
		b.Images = append(b.Images, cp)
		idx.appended(b.Images)
		notePixelHolder(cp.Pixels, b)
	}
}

// MarkAllDirty forces every row to be diffed.
func (b *Buffer) MarkAllDirty() {
	for i := range b.DirtyRows {
		b.DirtyRows[i] = true
	}
}

// PushClip restricts subsequent drawing operations to the intersection of the current clip and r.
func (b *Buffer) PushClip(r Rect) {
	b.clipStack = append(b.clipStack, b.clip)
	b.clip = b.clip.Intersect(r)
}

// PopClip restores the previous clip rectangle.
func (b *Buffer) PopClip() {
	if n := len(b.clipStack); n > 0 {
		b.clip = b.clipStack[n-1]
		b.clipStack = b.clipStack[:n-1]
	}
}

// Clip returns the active clip rectangle.
func (b *Buffer) Clip() Rect {
	return b.clip
}

// InternLink assigns a compact LinkID for an OSC 8 URL.
func (b *Buffer) InternLink(url string) uint32 {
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

// LinkURL resolves a LinkID back to its URL string.
func (b *Buffer) LinkURL(id uint32) string {
	if id == 0 || int(id) > len(b.links) {
		return ""
	}
	return b.links[id-1]
}

// At returns the cell at (x, y) or a zero Cell if out of bounds.
func (b *Buffer) At(x, y int) Cell {
	if x < 0 || y < 0 || x >= b.Width || y >= b.Height {
		return Cell{}
	}
	if b.regionActive && !b.region.Contains(x, y) {
		b.noteRegionRead(x, y)
	}
	return b.Cells[y*b.Width+x]
}

// noteRegionRead records that a cell outside the region being repainted was read (see EndRegion).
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
			// A wide glyph that starts just left of the region being repainted reaches into it.
			b.regionCut = true
		}
		return
	}
	idx := y*b.Width + x
	existing := b.Cells[idx]

	// Fix wide-character collisions so we never leave half of a 2-cell glyph orphaned.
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

	// Composite BG over existing BG if transparent or translucent.
	if !c.BG.IsSet() {
		c.BG = existing.BG
	} else if !c.BG.IsOpaque() {
		c.BG = compositeOver(c.BG, existing.BG, b.Caps.DefaultBackdrop())
	}
	if !c.FG.IsSet() {
		c.FG = existing.FG
	} else if !c.FG.IsOpaque() && c.BG.IsOpaque() {
		// A translucent glyph colour is resolved against the cell's final background. Inside a
		// layer whose backdrop is not there yet it stays translucent until the layer is blitted.
		c.FG = c.FG.BlendOverBackdrop(c.BG, b.Caps.DefaultBackdrop())
	}

	if c.Width == 0 && c.Rune == 0 && c.Grapheme == "" {
		c.Rune = ' '
		c.Width = 1
	}

	b.Cells[idx] = c
	b.DirtyRows[y] = true

	// If wide character (width 2), mark continuation cell at x+1.
	if c.Width == 2 {
		if x+1 < b.Width && b.clip.Contains(x+1, y) {
			nextIdx := idx + 1
			if b.Cells[nextIdx].Width == 2 && x+2 < b.Width {
				b.Cells[nextIdx+1].Rune = ' '
				b.Cells[nextIdx+1].Grapheme = ""
				b.Cells[nextIdx+1].Width = 1
			}
			b.Cells[nextIdx] = Cell{
				Rune:           0,
				Width:          0,
				FG:             c.FG,
				BG:             c.BG,
				UnderlineColor: c.UnderlineColor,
				Attrs:          c.Attrs,
				LinkID:         c.LinkID,
			}
		} else {
			// Doesn't fit on the right edge; draw space instead of broken wide char.
			b.Cells[idx].Rune = ' '
			b.Cells[idx].Grapheme = ""
			b.Cells[idx].Width = 1
			if b.regionActive && x+1 == b.region.X+b.region.W && x+1 < b.Width {
				// It would have fit: its second half lies just right of the region being repainted.
				b.regionCut = true
			}
		}
	}
}

// PlainText extracts the visible text lines of the buffer (useful for testing & snapshots).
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

type bufferSink struct{ b *Buffer }

func (s bufferSink) ClipRect() style.Rect         { return s.b.clip }
func (s bufferSink) DefaultBackdrop() style.Color { return s.b.Caps.DefaultBackdrop() }
func (s bufferSink) CellBG(x, y int) style.Color  { return s.b.At(x, y).BG }
func (s bufferSink) SetCell(x, y int, ch rune, fg, bg style.Color) {
	s.b.SetCell(x, y, Cell{Rune: ch, Width: 1, FG: fg, BG: bg})
}

// BlitBlockRuns renders pb into rect as solid-background space cells grouped into horizontal runs.
func (b *Buffer) BlitBlockRuns(rect Rect, pb *graphics.PixelBuffer, blockW int) {
	graphics.BlitBlockRuns(bufferSink{b}, rect, pb, blockW)
}

// BlitHalfBlock renders pb into rect at 1x2 RGBA subpixel resolution using half-block runes.
func (b *Buffer) BlitHalfBlock(rect Rect, pb *graphics.PixelBuffer) {
	graphics.BlitHalfBlock(bufferSink{b}, rect, pb)
}

// BlitQuadrant renders pb into rect at 2x2 subpixel resolution using Unicode quadrant runes.
func (b *Buffer) BlitQuadrant(rect Rect, pb *graphics.PixelBuffer) {
	graphics.BlitQuadrant(bufferSink{b}, rect, pb)
}

// BlitSextant renders pb into rect at 2x3 subpixel resolution using Unicode 13.0 sextant runes.
func (b *Buffer) BlitSextant(rect Rect, pb *graphics.PixelBuffer) {
	graphics.BlitSextant(bufferSink{b}, rect, pb)
}

// BlitBraille renders pb into rect at 2x4 subpixel resolution using Unicode Braille dots.
func (b *Buffer) BlitBraille(rect Rect, pb *graphics.PixelBuffer) {
	graphics.BlitBraille(bufferSink{b}, rect, pb)
}

// BlitASCII renders pb into rect at 1x1 resolution using an ASCII luminance ramp.
func (b *Buffer) BlitASCII(rect Rect, pb *graphics.PixelBuffer) {
	graphics.BlitASCII(bufferSink{b}, rect, pb)
}

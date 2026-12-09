package term

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
	"weak"

	"github.com/nickheyer/matrix/style"
	"github.com/rivo/uniseg"
)

// Rect defines an axis-aligned rectangle in terminal cell coordinates.
type Rect struct {
	X, Y, W, H int
}

// Empty reports whether the rectangle has zero area.
func (r Rect) Empty() bool { return r.W <= 0 || r.H <= 0 }

// Contains reports whether cell coordinate (x, y) lies within r.
func (r Rect) Contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// Intersect returns the overlapping rectangle of r and o.
func (r Rect) Intersect(o Rect) Rect {
	x1 := max(r.X, o.X)
	y1 := max(r.Y, o.Y)
	x2 := min(r.X+r.W, o.X+o.W)
	y2 := min(r.Y+r.H, o.Y+o.H)
	if x2 <= x1 || y2 <= y1 {
		return Rect{}
	}
	return Rect{X: x1, Y: y1, W: x2 - x1, H: y2 - y1}
}

// Cell is a single terminal character cell. Kept compact for L1/L2 cache locality.
type Cell struct {
	Rune           rune
	Grapheme       string // Empty in 99.9% of cells (single-rune fast path)
	Width          uint8  // 0 = continuation of wide char, 1 = normal, 2 = wide
	FG             style.Color
	BG             style.Color
	UnderlineColor style.Color
	Attrs          style.TextAttr
	LinkID         uint32
}

// BlankCell returns an empty space cell with default colors.
func BlankCell(bg style.Color) Cell {
	return Cell{
		Rune:  ' ',
		Width: 1,
		FG:    style.Default,
		BG:    bg,
	}
}

// TransparentCell returns a sentinel empty cell used by offscreen layer surfaces
// so untouched pixels remain transparent when composited onto a destination Buffer.
func TransparentCell() Cell {
	return Cell{
		Rune:  0,
		Width: 0,
		FG:    style.NoColor,
		BG:    style.NoColor,
	}
}

// IsTransparent reports whether c is an untouched offscreen-layer sentinel cell.
func (c Cell) IsTransparent() bool {
	return c.Rune == 0 && c.Width == 0 && c.Grapheme == "" && !c.FG.IsSet() && !c.BG.IsSet()
}

// isTint reports whether c carries only a translucent background and no glyph: what a
// translucent fill leaves on a transparent layer cell. Blitting it tints whatever is underneath
// and keeps that cell's glyph, exactly as the fill would have done on the destination itself.
func (c Cell) isTint() bool {
	return c.Rune == 0 && c.Width == 1 && c.Grapheme == "" && c.BG.IsSet() && !c.BG.IsOpaque()
}

// compositeOver alpha-composites src over dst for a cell color. A dst that is not set stays
// out of it: inside an offscreen layer it means "nothing here yet", and src is kept as it is
// (translucent) until the layer is blitted over its backdrop. Everything else is
// style.Color.BlendOverBackdrop, with backdrop standing for the terminal's default background.
func compositeOver(src, dst, backdrop style.Color) style.Color {
	if !src.IsSet() || (src.Kind == style.ColorRGB && src.A == 0) {
		return dst
	}
	if src.IsOpaque() {
		return src
	}
	if dst.Kind == style.ColorNone {
		return src
	}
	return src.BlendOverBackdrop(dst, backdrop)
}

// DefaultBackdrop is the color translucent colors are blended with where they lie over the
// terminal's default background: the background the terminal reported (OSC 11), or failing
// that a typical light or dark one, by what is known of it - dark when nothing is.
func (c Capabilities) DefaultBackdrop() style.Color {
	if c.BackgroundColor.Kind == style.ColorRGB {
		return c.BackgroundColor.WithAlpha(255)
	}
	if c.HasBackground && !c.BackgroundIsDark {
		return style.AssumedLightBackdrop
	}
	return style.AssumedDarkBackdrop
}

// Equal reports whether two Cells have identical glyph, colors, attributes, width, and link ID.
func (c Cell) Equal(o Cell) bool {
	return c.Rune == o.Rune &&
		c.Width == o.Width &&
		c.FG == o.FG &&
		c.BG == o.BG &&
		c.UnderlineColor == o.UnderlineColor &&
		c.Attrs == o.Attrs &&
		c.LinkID == o.LinkID &&
		c.Grapheme == o.Grapheme
}

// PixelRect is an axis-aligned rectangle in image pixel coordinates.
type PixelRect struct {
	X, Y, W, H int
}

// Empty reports whether the pixel rectangle has zero area.
func (p PixelRect) Empty() bool { return p.W <= 0 || p.H <= 0 }

// ImagePlacement records a native pixel-graphics placement (Kitty or Sixel) to be emitted
// by DiffRenderer after cell diffing.
//
// Pixels is shared and immutable: clipping, overlay occlusion, and layer compositing never copy
// it, they only narrow Src. Identical Pixels (same Hash and dimensions) are uploaded to a Kitty
// terminal once and displayed by any number of placements.
type ImagePlacement struct {
	ID       uint32
	Rect     Rect         // Visible cell rect (already intersected with Buffer.Clip)
	Protocol GraphicsMode // GraphicsKitty or GraphicsSixel
	Pixels   *PixelBuffer // Shared source pixels (never mutated once placed)
	Hash     uint64       // Identity of the entire Pixels buffer for upload de-duplication and diffing
	ZIndex   int32        // Kitty z-index stacking order (>= 0; incremented when placements overlap)
	Src      PixelRect    // Source crop within Pixels shown in Rect (zero value = entire buffer)
}

// SourceRect returns the effective source crop of the placement in Pixels coordinates.
func (p ImagePlacement) SourceRect() PixelRect {
	if p.Src.W > 0 && p.Src.H > 0 {
		return p.Src
	}
	if p.Pixels == nil {
		return PixelRect{}
	}
	return PixelRect{W: p.Pixels.Width, H: p.Pixels.Height}
}

// ResolvePixels returns the placement's visible pixels as a standalone buffer: the Src crop of
// Pixels, scaled to targetW x targetH when both are positive and differ from the crop size.
// It returns Pixels itself when neither cropping nor scaling is required. Kitty terminals crop
// and scale server-side, so only Sixel emission and text fallbacks need resolved pixels.
func (p ImagePlacement) ResolvePixels(targetW, targetH int) *PixelBuffer {
	pb := p.Pixels
	if pb == nil {
		return nil
	}
	src := p.SourceRect()
	if src.X != 0 || src.Y != 0 || src.W != pb.Width || src.H != pb.Height {
		pb = pb.SubImage(src.X, src.Y, src.W, src.H)
	}
	if targetW > 0 && targetH > 0 && pb.Width > 0 && pb.Height > 0 && (pb.Width != targetW || pb.Height != targetH) {
		pb = pb.ScaleTo(targetW, targetH)
	}
	return pb
}

// subSourceRect maps sub, a cell sub-rectangle of full, onto the pixel crop src displayed across
// full. Adjacent cell sub-rectangles map to adjacent, non-overlapping pixel crops.
func subSourceRect(src PixelRect, full, sub Rect) PixelRect {
	if full.W <= 0 || full.H <= 0 || src.W <= 0 || src.H <= 0 {
		return src
	}
	x0 := clampInt(src.X+(sub.X-full.X)*src.W/full.W, src.X, src.X+src.W)
	x1 := clampInt(src.X+(sub.X+sub.W-full.X)*src.W/full.W, x0, src.X+src.W)
	y0 := clampInt(src.Y+(sub.Y-full.Y)*src.H/full.H, src.Y, src.Y+src.H)
	y1 := clampInt(src.Y+(sub.Y+sub.H-full.Y)*src.H/full.H, y0, src.Y+src.H)
	if x1 <= x0 {
		if x0 >= src.X+src.W {
			x0 = src.X + src.W - 1
		}
		x1 = x0 + 1
	}
	if y1 <= y0 {
		if y0 >= src.Y+src.H {
			y0 = src.Y + src.H - 1
		}
		y1 = y0 + 1
	}
	return PixelRect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// normalizeSourceRect collapses a crop covering the entire buffer to the zero value so equal
// placements always compare equal.
func normalizeSourceRect(pb *PixelBuffer, src PixelRect) PixelRect {
	if pb == nil || src.Empty() || (src.X == 0 && src.Y == 0 && src.W == pb.Width && src.H == pb.Height) {
		return PixelRect{}
	}
	return src
}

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
	Images        []ImagePlacement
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
	pixels  pixelPool
	self    weak.Pointer[Buffer]
	selfSet bool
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
		clip:      Rect{0, 0, w, h},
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
	b.clip = Rect{0, 0, w, h}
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
	b.clip = Rect{0, 0, b.Width, b.Height}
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
	b.clip = Rect{0, 0, b.Width, b.Height}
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
	b.clip = Rect{0, 0, b.Width, b.Height}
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
			cp.Src = normalizeSourceRect(img.Pixels, subSourceRect(img.SourceRect(), shifted, clipped))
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
func isNarrowRune(r rune) bool {
	switch {
	case r < 0x7f:
		return r >= 0x20
	case r < 0xa1:
		return false
	case r < 0x300:
		return r != 0xad // soft hyphen is a format control
	case r < 0x370:
		return false // combining diacritical marks
	case r < 0x530:
		return r < 0x483 || r > 0x489 // Greek and Cyrillic, minus the Cyrillic combining marks
	case r < 0x2010:
		return false
	case r < 0x2190:
		// General punctuation, minus line/paragraph separators, bidi and invisible format
		// controls; super- and subscripts, currency, letterlike symbols and number forms follow.
		return r < 0x2028 || (r >= 0x2030 && r < 0x205f) || (r >= 0x2070 && r < 0x20d0) || r >= 0x2100
	case r < 0x2300:
		return true // arrows, mathematical operators
	case r < 0x2500:
		return false // miscellaneous technical and enclosed characters hold wide emoji
	case r < 0x2600:
		return r != 0x25fd && r != 0x25fe // box drawing, blocks, shapes (two are wide emoji)
	case r < 0x2800:
		return false // symbols and dingbats: emoji of both widths
	case r < 0x2900:
		return true // Braille patterns
	case r < 0xe000:
		return false
	case r < 0xf900:
		return true // private use area (icon fonts)
	}
	return false
}

// narrowRunePrefix returns the first rune of s and its encoded size when that rune can be drawn
// as a single narrow cell without consulting the grapheme cluster rules: it is a narrow rune and
// so is the rune after it (which rules out a following combining mark, joiner or variation
// selector attaching to it). size is 0 otherwise.
func narrowRunePrefix(s string) (r rune, size int) {
	if c := s[0]; c < utf8.RuneSelf {
		if c < 0x20 || c == 0x7f {
			return 0, 0
		}
		r, size = rune(c), 1
	} else {
		r, size = utf8.DecodeRuneInString(s)
		if !isNarrowRune(r) {
			return 0, 0
		}
	}
	if size == len(s) {
		return r, size
	}
	if c := s[size]; c < utf8.RuneSelf {
		if c < 0x20 || c == 0x7f {
			return 0, 0
		}
		return r, size
	}
	if next, _ := utf8.DecodeRuneInString(s[size:]); !isNarrowRune(next) {
		return 0, 0
	}
	return r, size
}

// narrowWidth returns the display width of s when it consists of narrow runes only.
func narrowWidth(s string) (width int, ok bool) {
	for i := 0; i < len(s); {
		if c := s[i]; c < utf8.RuneSelf {
			if c < 0x20 || c == 0x7f {
				return 0, false
			}
			i++
		} else {
			r, size := utf8.DecodeRuneInString(s[i:])
			if !isNarrowRune(r) {
				return 0, false
			}
			i += size
		}
		width++
	}
	return width, true
}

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

// StringWidth computes the exact terminal display column width of s.
func StringWidth(s string) int {
	if w, ok := narrowWidth(s); ok {
		return w
	}
	return uniseg.StringWidth(s)
}

// Truncate clips s to at most maxW display columns, appending ellipsis if truncated.
func Truncate(s string, maxW int, ellipsis string) string {
	if maxW <= 0 {
		return ""
	}
	if StringWidth(s) <= maxW {
		return s
	}
	ellW := StringWidth(ellipsis)
	if ellW >= maxW {
		ellipsis = ""
		ellW = 0
	}
	budget := maxW - ellW
	var sb strings.Builder
	col := 0
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		w := gr.Width()
		if col+w > budget {
			break
		}
		sb.WriteString(gr.Str())
		col += w
	}
	sb.WriteString(ellipsis)
	return sb.String()
}

// WrapText wraps or truncates s into display lines fitting maxW columns.
func WrapText(s string, maxW int, mode style.TextWrap) []string {
	if maxW <= 0 {
		return nil
	}
	rawLines := strings.Split(s, "\n")
	if mode == style.WrapNone {
		return rawLines
	}
	if mode == style.WrapTruncate {
		out := make([]string, len(rawLines))
		for i, line := range rawLines {
			out[i] = Truncate(line, maxW, "…")
		}
		return out
	}

	var out []string
	for _, raw := range rawLines {
		if raw == "" {
			out = append(out, "")
			continue
		}
		if StringWidth(raw) <= maxW {
			out = append(out, raw)
			continue
		}
		if mode == style.WrapChar {
			out = append(out, wrapChars(raw, maxW)...)
			continue
		}
		// WrapWord: break only at breaking white space (no-break spaces glue their neighbours).
		words := strings.FieldsFunc(raw, isBreakingSpace)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		cur := ""
		curW := 0
		for _, word := range words {
			ww := StringWidth(word)
			if curW == 0 {
				if ww <= maxW {
					cur = word
					curW = ww
				} else {
					parts := wrapChars(word, maxW)
					out = append(out, parts[:len(parts)-1]...)
					cur = parts[len(parts)-1]
					curW = StringWidth(cur)
				}
				continue
			}
			if curW+1+ww <= maxW {
				cur += " " + word
				curW += 1 + ww
			} else {
				out = append(out, cur)
				if ww <= maxW {
					cur = word
					curW = ww
				} else {
					parts := wrapChars(word, maxW)
					out = append(out, parts[:len(parts)-1]...)
					cur = parts[len(parts)-1]
					curW = StringWidth(cur)
				}
			}
		}
		if cur != "" {
			out = append(out, cur)
		}
	}
	return out
}

// ExpandTabs replaces every tab in s with the spaces that reach the next tab stop: the next
// multiple of tabWidth cells counted from the start of the tab's line. Text without tabs is
// returned unchanged, without allocating.
func ExpandTabs(s string, tabWidth int) string {
	if strings.IndexByte(s, '\t') < 0 {
		return s
	}
	if tabWidth < 1 {
		tabWidth = 1
	}
	var sb strings.Builder
	sb.Grow(len(s) + 8)
	col := 0
	for len(s) > 0 {
		i := strings.IndexAny(s, "\t\n")
		if i < 0 {
			sb.WriteString(s)
			break
		}
		sb.WriteString(s[:i])
		col += StringWidth(s[:i])
		if s[i] == '\n' {
			sb.WriteByte('\n')
			col = 0
		} else {
			pad := tabWidth - col%tabWidth
			for j := 0; j < pad; j++ {
				sb.WriteByte(' ')
			}
			col += pad
		}
		s = s[i+1:]
	}
	return sb.String()
}

// isBreakingSpace reports whether r is white space that allows a line break: every Unicode
// white space character except the no-break spaces U+00A0, U+2007, and U+202F.
func isBreakingSpace(r rune) bool {
	return unicode.IsSpace(r) && r != '\u00a0' && r != '\u2007' && r != '\u202f'
}

func wrapChars(s string, maxW int) []string {
	var out []string
	var sb strings.Builder
	col := 0
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		w := gr.Width()
		if col+w > maxW && col > 0 {
			out = append(out, sb.String())
			sb.Reset()
			col = 0
		}
		sb.WriteString(gr.Str())
		col += w
	}
	if sb.Len() > 0 {
		out = append(out, sb.String())
	}
	return out
}

func isPurePrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c > 0x7E {
			return false
		}
	}
	return true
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

package term

import (
	"strings"
	"unicode/utf8"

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

// ImagePlacement records a native pixel-graphics placement (Kitty or Sixel) to be emitted
// by DiffRenderer after cell diffing.
type ImagePlacement struct {
	ID       uint32
	Rect     Rect         // Visible cell rect (already intersected with Buffer.Clip)
	Protocol GraphicsMode // GraphicsKitty or GraphicsSixel
	Pixels   *PixelBuffer // Pixel data cropped (and for Sixel, scaled) to Rect
	Hash     uint64       // Precomputed content hash for frame-to-frame diffing
}

// Buffer is a 2D cell grid with clipping, alpha compositing, hyperlink interning,
// native image placements, and dirty row tracking.
type Buffer struct {
	Width         int
	Height        int
	Cells         []Cell
	DirtyRows     []bool
	Caps          Capabilities
	Images        []ImagePlacement
	ExternalDirty bool // Set when external post-paint passes (PaintFlashing, OverflowTooltip) mutate cells
	opaque        bool // True when every cell is guaranteed opaque (e.g. after Clear with opaque BG)
	clipStack     []Rect
	clip          Rect

	// OSC 8 hyperlink interning table (index 1..N; 0 = no link).
	links   []string
	linkMap map[string]uint32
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
	for i := range b.DirtyRows {
		b.DirtyRows[i] = true
	}
	b.opaque = bg.IsSet() && bg.IsOpaque()
	b.ExternalDirty = false
	b.clipStack = b.clipStack[:0]
	b.clip = Rect{0, 0, b.Width, b.Height}
	clear(b.Images)
	b.Images = b.Images[:0]
	b.links = b.links[:0]
	clear(b.linkMap)
}

// ClearTransparent resets the entire buffer to transparent sentinel cells for offscreen layer compositing.
func (b *Buffer) ClearTransparent() {
	if len(b.Cells) > 0 {
		b.Cells[0] = TransparentCell()
		for filled := 1; filled < len(b.Cells); filled *= 2 {
			copy(b.Cells[filled:], b.Cells[:filled])
		}
	}
	for i := range b.DirtyRows {
		b.DirtyRows[i] = true
	}
	b.opaque = false
	b.ExternalDirty = false
	b.clipStack = b.clipStack[:0]
	b.clip = Rect{0, 0, b.Width, b.Height}
	clear(b.Images)
	b.Images = b.Images[:0]
	b.links = b.links[:0]
	clear(b.linkMap)
}

// BlitRect copies a sub-rectangle region directly from an opaque same-sized source Buffer
// into b, marking ONLY the affected rows dirty. Used for O(damage) restoration of cached
// background regions vacated or overlapped by floating overlays.
func (b *Buffer) BlitRect(src *Buffer, region Rect) {
	if src == nil || !src.opaque || src.Width != b.Width || src.Height != b.Height {
		b.Blit(src, 0, 0)
		return
	}
	vis := region.Intersect(b.clip)
	if vis.Empty() {
		return
	}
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
		b.DirtyRows[y] = true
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

	for y := vis.Y; y < vis.Y+vis.H; y++ {
		sy := y - dstY
		srcRow := sy * src.Width
		dstRow := y * b.Width
		b.DirtyRows[y] = true
		for x := vis.X; x < vis.X+vis.W; x++ {
			sx := x - dstX
			c := src.Cells[srcRow+sx]
			if c.IsTransparent() {
				continue
			}
			// Skip wide-char continuation cells; the leading cell handles writing x+1.
			if c.Width == 0 {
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
		b.Images = append(b.Images, cp)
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
	return b.Cells[y*b.Width+x]
}

// SetCell writes a cell at (x, y) respecting clipping, alpha compositing, and wide-character cleanup.
func (b *Buffer) SetCell(x, y int, c Cell) {
	if !b.clip.Contains(x, y) {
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
		c.BG = c.BG.BlendOver(existing.BG)
	}
	if !c.FG.IsSet() {
		c.FG = existing.FG
	} else if !c.FG.IsOpaque() {
		c.FG = c.FG.BlendOver(c.BG)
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
		firstRow := b.Cells[firstStart : firstStart+ir.W]
		firstRow[0] = cell
		for filled := 1; filled < len(firstRow); filled *= 2 {
			copy(firstRow[filled:], firstRow[:filled])
		}
		b.DirtyRows[ir.Y] = true
		for y := ir.Y + 1; y < ir.Y+ir.H; y++ {
			b.DirtyRows[y] = true
			start := y*b.Width + ir.X
			copy(b.Cells[start:start+ir.W], firstRow)
		}
		return
	}
	preserveGlyph := ch == 0 && bg.IsSet() && !bg.IsOpaque()
	if ch == 0 && !preserveGlyph {
		ch = ' '
	}
	for y := ir.Y; y < ir.Y+ir.H; y++ {
		rowBase := y * b.Width
		b.DirtyRows[y] = true
		for x := ir.X; x < ir.X+ir.W; x++ {
			idx := rowBase + x
			if preserveGlyph {
				cur := b.Cells[idx]
				cur.BG = bg.BlendOver(cur.BG)
				if cur.FG.IsSet() {
					cur.FG = bg.BlendOver(cur.FG)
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
				cell.BG = bg.BlendOver(b.Cells[idx].BG)
			}
			b.Cells[idx] = cell
		}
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

	// Fast path: pure printable ASCII string (avoids grapheme cluster state machine completely!).
	if isPurePrintableASCII(s) {
		col := 0
		n := len(s)
		if n > maxW {
			n = maxW
		}
		for i := 0; i < n; i++ {
			b.SetCell(x+col, y, Cell{
				Rune:           rune(s[i]),
				Width:          1,
				FG:             fg,
				BG:             bg,
				UnderlineColor: ulColor,
				Attrs:          attrs,
				LinkID:         linkID,
			})
			col++
		}
		return col
	}

	// Full Unicode grapheme cluster path (handles CJK, emoji ZWJ, combining marks).
	col := 0
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		cluster := gr.Str()
		if cluster == "\n" || cluster == "\r" {
			break
		}
		w := gr.Width()
		if w == 0 {
			continue
		}
		if col+w > maxW {
			break
		}
		r, rLen := utf8.DecodeRuneInString(cluster)
		cell := Cell{
			Width:          uint8(w),
			FG:             fg,
			BG:             bg,
			UnderlineColor: ulColor,
			Attrs:          attrs,
			LinkID:         linkID,
		}
		if rLen == len(cluster) {
			cell.Rune = r
		} else {
			cell.Rune = r
			cell.Grapheme = cluster
		}
		b.SetCell(x+col, y, cell)
		col += w
	}
	return col
}

// DrawGradientText draws a single line of text smoothly interpolating FG between from and to.
func (b *Buffer) DrawGradientText(x, y, maxW int, s string, from, to, bg style.Color, attrs style.TextAttr) int {
	totalW := StringWidth(s)
	if totalW <= 0 || maxW <= 0 {
		return 0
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
			Rune:  r,
			Width: uint8(w),
			FG:    fg,
			BG:    bg,
			Attrs: attrs,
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
		for x := startX; x <= endX; x++ {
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
			if tx < startX {
				tx = startX
			}
			tfg := titleFG
			if !tfg.IsSet() {
				tfg = fg
			}
			b.DrawText(tx, y0, avail, padded, tfg, bg, style.NoColor, style.AttrBold, "")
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
		for x := startX; x <= endX; x++ {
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
	for y := startY; y <= endY; y++ {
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
		lineStart := sb.Len()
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
		_ = lineStart
	}
	return sb.String()
}

// StringWidth computes the exact terminal display column width of s.
func StringWidth(s string) int {
	if isPurePrintableASCII(s) {
		return len(s)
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
		// WrapWord
		words := strings.Fields(raw)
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

	// Native pixel protocol (Kitty or Sixel): crop to visible clip region if partially scrolled.
	src := img
	if vis != rect {
		srcX := (vis.X - rect.X) * img.Width / rect.W
		srcY := (vis.Y - rect.Y) * img.Height / rect.H
		srcW := max(1, vis.W*img.Width/rect.W)
		srcH := max(1, vis.H*img.Height/rect.H)
		src = img.SubImage(srcX, srcY, srcW, srcH)
	}
	if src.Width <= 0 || src.Height <= 0 {
		return
	}

	// DEC Sixel renders at literal 1:1 terminal pixels (no c/r cell scaling like Kitty),
	// so scale to exact target cell pixel dimensions so it stays strictly within vis.
	if resolved == GraphicsSixel {
		cw, ch := SubcellDimensions(GraphicsSixel, b.Caps)
		targetW := vis.W * cw
		targetH := vis.H * ch
		if src.Width != targetW || src.Height != targetH {
			src = src.ScaleTo(targetW, targetH)
		}
	}

	if id == 0 {
		// Deterministic non-zero placement ID from rect coordinates.
		h := uint32(2166136261)
		for _, v := range [4]int{vis.X, vis.Y, vis.W, vis.H} {
			h ^= uint32(v)
			h *= 16777619
		}
		if h == 0 {
			h = 1
		}
		id = h
	}

	// Clear underlying cell glyphs inside vis while preserving background fill.
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			existingBG := b.At(cx, cy).BG
			b.SetCell(cx, cy, BlankCell(existingBG))
		}
	}

	b.Images = append(b.Images, ImagePlacement{
		ID:       id,
		Rect:     vis,
		Protocol: resolved,
		Pixels:   src,
		Hash:     src.ContentHash(),
	})
}

// DemoteImagesInRect rasterizes any native Kitty/Sixel image overlapping r into crisp
// HalfBlock cells and removes its native placement so floating Portals, modals, or tooltips
// painted afterward composite cleanly on top of the image.
func (b *Buffer) DemoteImagesInRect(r Rect) {
	if len(b.Images) == 0 || r.Empty() {
		return
	}
	kept := b.Images[:0]
	full := Rect{0, 0, b.Width, b.Height}
	for _, img := range b.Images {
		if !img.Rect.Intersect(r).Empty() {
			savedClip := b.clip
			b.clip = full.Intersect(img.Rect)
			b.BlitHalfBlock(img.Rect, img.Pixels)
			b.clip = savedClip
			continue
		}
		kept = append(kept, img)
	}
	clear(b.Images[len(kept):])
	b.Images = kept
}

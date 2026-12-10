package term

import (
	"strings"
	"unicode"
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

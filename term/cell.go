package term

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nickheyer/matrix/style"
	"github.com/rivo/uniseg"
)

// Rect aliases [style.Rect] in terminal cell coordinates.
type Rect = style.Rect

// Cell is a single terminal character cell, kept compact for L1/L2 cache locality.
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

// BlankCell returns an empty space cell with default foreground and bg background.
func BlankCell(bg style.Color) Cell {
	return Cell{
		Rune:  ' ',
		Width: 1,
		FG:    style.Default,
		BG:    bg,
	}
}

// TransparentCell returns a sentinel empty cell used by offscreen layer surfaces
// so untouched cells remain transparent when composited onto a destination Buffer.
func TransparentCell() Cell {
	return Cell{
		Rune:  0,
		Width: 0,
		FG:    style.NoColor,
		BG:    style.NoColor,
	}
}

// WideContinuation returns the trailing continuation cell paired with a width-2 glyph.
func WideContinuation(fg, bg, underline style.Color, attrs style.TextAttr, linkID uint32) Cell {
	return Cell{
		Rune:           0,
		Width:          0,
		FG:             fg,
		BG:             bg,
		UnderlineColor: underline,
		Attrs:          attrs,
		LinkID:         linkID,
	}
}

// IsTransparent reports whether c is an untouched offscreen-layer sentinel cell.
func (c Cell) IsTransparent() bool {
	return c.Rune == 0 && c.Width == 0 && c.Grapheme == "" && !c.FG.IsSet() && !c.BG.IsSet()
}

func (c Cell) isTint() bool {
	return c.Rune == 0 && c.Width == 1 && c.Grapheme == "" && c.BG.IsSet() && !c.BG.IsOpaque()
}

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

// DefaultBackdrop is the color translucent colors blend against over the terminal's
// default background.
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

func isNarrowRune(r rune) bool {
	switch {
	case r < 0x7f:
		return r >= 0x20
	case r < 0xa1:
		return false
	case r < 0x300:
		return r != 0xad
	case r < 0x370:
		return false
	case r < 0x530:
		return r < 0x483 || r > 0x489
	case r < 0x2010:
		return false
	case r < 0x2190:
		return r < 0x2028 || (r >= 0x2030 && r < 0x205f) || (r >= 0x2070 && r < 0x20d0) || r >= 0x2100
	case r < 0x2300:
		return true
	case r < 0x2500:
		return false
	case r < 0x2600:
		return r != 0x25fd && r != 0x25fe
	case r < 0x2800:
		return false
	case r < 0x2900:
		return true
	case r < 0xe000:
		return false
	case r < 0xf900:
		return true
	}
	return false
}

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

// ExpandTabs replaces every tab in s with spaces reaching the next tabWidth multiple.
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
			for range pad {
				sb.WriteByte(' ')
			}
			col += pad
		}
		s = s[i+1:]
	}
	return sb.String()
}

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
	for i := range len(s) {
		c := s[i]
		if c < 0x20 || c > 0x7E {
			return false
		}
	}
	return true
}

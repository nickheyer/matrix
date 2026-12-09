package term

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nickheyer/matrix/style"
	"github.com/rivo/uniseg"
)

// clusters splits s into grapheme clusters with the reference implementation.
func clusters(s string) []string {
	var out []string
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		out = append(out, gr.Str())
	}
	return out
}

// Every rune the rune-by-rune text path accepts must be what that path assumes: one cell wide
// and a grapheme cluster of its own next to any other accepted rune. The probes cover each rule
// of the grapheme cluster algorithm that could join it to a neighbour.
func TestNarrowRunesMatchGraphemeSegmentation(t *testing.T) {
	const (
		combining = "́" // Extend
		jamoL     = "ᄀ"
		jamoV     = "ᅡ"
		jamoT     = "ᆨ"
	)
	checked := 0
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if !isNarrowRune(r) {
			continue
		}
		checked++
		s := string(r)
		if w := uniseg.StringWidth(s); w != 1 {
			t.Fatalf("U+%04X is accepted as narrow but is %d cells wide", r, w)
		}
		// A control character would refuse the combining mark; anything else takes it.
		if got := clusters(s + combining); len(got) != 1 {
			t.Fatalf("U+%04X does not take a combining mark (clusters %q): it is a control character", r, got)
		}
		for _, probe := range []string{"a", "é", "─", "⣿", s, jamoV, jamoT} {
			if got := clusters(s + probe); len(got) != 2 {
				t.Fatalf("U+%04X joins a following %q into %q", r, probe, got)
			}
		}
		for _, probe := range []string{"a", "é", "─", "⣿", jamoL, jamoV, jamoT} {
			if got := clusters(probe + s); len(got) != 2 {
				t.Fatalf("U+%04X joins a preceding %q into %q", r, probe, got)
			}
		}
	}
	if checked < 8000 {
		t.Fatalf("only %d narrow runes were checked; the table lost its ranges", checked)
	}
}

// referenceDrawText is DrawText as it was before the narrow-rune path existed: every cluster
// goes through the grapheme iterator.
func referenceDrawText(b *Buffer, x, y, maxW int, s string, fg style.Color) int {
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
		cell := Cell{Rune: r, Width: uint8(w), FG: fg, BG: style.NoColor}
		if rLen != len(cluster) {
			cell.Grapheme = cluster
		}
		b.SetCell(x+col, y, cell)
		col += w
	}
	return col
}

// Text drawn and measured through the narrow-rune path must be cell for cell what the grapheme
// iterator produces, for any mix of narrow runes, wide glyphs, combining sequences, emoji and
// malformed input.
func TestDrawTextAndStringWidthMatchGraphemeIterator(t *testing.T) {
	pieces := []string{
		"a", "Z", " ", "~", "é", "ß", "Ω", "я", "…", "•", "—", "→", "∑", "│", "─", "█", "▀", "◆", "⣿", "⠁", "",
		"é", "ạ̈", "→\ufe0f", "✓", "✅", "⌚", "◾", "世", "界", "한", "각",
		"👩\u200d👩\u200d👧", "👍🏽", "🇺🇸", "🇬", "\u200d", "\ufe0f", "́", "\u00ad", " ", "\t", "\n", "\r", "\r\n",
		"\x00", "\x1b", "\x7f", "\u0085", "\xff", "\xe2\x94", "؀", "्", "क्ष",
	}
	rng := rand.New(rand.NewPCG(7, 11))
	for i := 0; i < 20000; i++ {
		var sb strings.Builder
		for n := rng.IntN(12); n >= 0; n-- {
			sb.WriteString(pieces[rng.IntN(len(pieces))])
		}
		s := sb.String()

		if got, want := StringWidth(s), uniseg.StringWidth(s); got != want {
			t.Fatalf("StringWidth(%q) = %d, the grapheme iterator says %d", s, got, want)
		}

		maxW := 1 + rng.IntN(24)
		got, want := NewBuffer(30, 1), NewBuffer(30, 1)
		fg := style.RGB(1, 2, 3)
		gotCols := got.DrawText(2, 0, maxW, s, fg, style.NoColor, style.NoColor, style.AttrNone, "")
		wantCols := referenceDrawText(want, 2, 0, maxW, s, fg)
		if gotCols != wantCols {
			t.Fatalf("DrawText(%q, maxW=%d) used %d columns, the grapheme iterator uses %d", s, maxW, gotCols, wantCols)
		}
		for x := range got.Cells {
			if !got.Cells[x].Equal(want.Cells[x]) {
				t.Fatalf("DrawText(%q, maxW=%d): cell %d is %+v, the grapheme iterator draws %+v", s, maxW, x, got.Cells[x], want.Cells[x])
			}
		}
	}
}

func BenchmarkDrawTextNarrowUnicode(b *testing.B) {
	buf := NewBuffer(240, 1)
	line := strings.Repeat("│ service-01 · running → 12 ms … ok • ", 6)
	fg := style.RGB(192, 202, 245)
	b.ReportAllocs()
	for b.Loop() {
		buf.DrawText(0, 0, 240, line, fg, style.NoColor, style.NoColor, style.AttrNone, "")
	}
}

func BenchmarkStringWidthNarrowUnicode(b *testing.B) {
	line := strings.Repeat("│ service-01 · running → 12 ms … ok • ", 6)
	b.ReportAllocs()
	for b.Loop() {
		_ = StringWidth(line)
	}
}

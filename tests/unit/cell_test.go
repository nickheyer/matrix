package matrix_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	ui "github.com/nickheyer/matrix"
)

func TestStringWidthCountsTerminalColumns(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"", 0},
		{"hello", 5},
		{"héllo", 5},
		{"e\u0301", 1},
		{"Ωмega→∑", 7},
		{"│ ok … •", 8},
		{"⣿⠁█▀", 4},
		{"世界", 4},
		{"한국어", 6},
		{"\u1100\u1161\u11a8", 2},
		{"👍", 2},
		{"👍🏽", 2},
		{"👩\u200d👩\u200d👧", 2},
		{"🇺🇸", 2},
		{"✓✅", 3},
		{"a\u200db", 2},
		{"a\x1bb", 2},
	}
	for _, tc := range cases {
		if got := ui.StringWidth(tc.in); got != tc.want {
			t.Errorf("StringWidth(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestStringWidthMatchesGraphemeSegmentationForEveryRune(t *testing.T) {
	cellForEveryRune(t, func(t *testing.T, runes []rune) {
		for _, r := range runes {
			for _, s := range cellRuneNeighborhoods(r) {
				if got, want := ui.StringWidth(s), uniseg.StringWidth(s); got != want {
					t.Fatalf("StringWidth(%q) = %d for U+%04X, grapheme segmentation says %d", s, got, r, want)
				}
			}
		}
	})
}

func TestDrawTextMatchesGraphemeSegmentationForEveryRune(t *testing.T) {
	cellForEveryRune(t, func(t *testing.T, runes []rune) {
		got, want := ui.NewBuffer(48, 1), ui.NewBuffer(48, 1)
		for _, r := range runes {
			for _, s := range cellRuneNeighborhoods(r) {
				got.Clear(ui.DefaultColor)
				want.Clear(ui.DefaultColor)
				if msg := cellCompareDrawText(got, want, 0, got.Width, s); msg != "" {
					t.Fatalf("U+%04X: %s", r, msg)
				}
			}
		}
	})
}

func TestStringWidthAndDrawTextMatchGraphemeSegmentationOnMixedText(t *testing.T) {
	pieces := []string{
		"a", "Z", " ", "~", "é", "ß", "Ω", "я", "…", "•", "—", "→", "∑", "│", "─", "█", "▀", "◆", "⣿", "⠁", "",
		"e\u0301", "ạ\u0308", "→\ufe0f", "✓", "✅", "⌚", "◾", "世", "界", "한", "각",
		"👩\u200d👩\u200d👧", "👍🏽", "🇺🇸", "🇬", "\u200d", "\ufe0f", "\u0301", "\u00ad", "\u00a0", "\t", "\n", "\r", "\r\n",
		"\x00", "\x1b", "\x7f", "\u0085", "\xff", "\xe2\x94", "\u0600", "\u094d", "क\u094dष",
	}
	rng := rand.New(rand.NewPCG(7, 11))
	got, want := ui.NewBuffer(30, 1), ui.NewBuffer(30, 1)
	for range 20000 {
		var sb strings.Builder
		for n := rng.IntN(12); n >= 0; n-- {
			sb.WriteString(pieces[rng.IntN(len(pieces))])
		}
		s := sb.String()
		if got, want := ui.StringWidth(s), uniseg.StringWidth(s); got != want {
			t.Fatalf("StringWidth(%q) = %d, grapheme segmentation says %d", s, got, want)
		}
		got.Clear(ui.DefaultColor)
		want.Clear(ui.DefaultColor)
		if msg := cellCompareDrawText(got, want, 2, 1+rng.IntN(24), s); msg != "" {
			t.Fatal(msg)
		}
	}
}

func BenchmarkStringWidthNarrowUnicode(b *testing.B) {
	line := strings.Repeat("│ service-01 · running → 12 ms … ok • ", 6)
	b.ReportAllocs()
	for b.Loop() {
		ui.StringWidth(line)
	}
}

func TestTruncateFitsTextIntoTheWidth(t *testing.T) {
	cases := []struct {
		in       string
		maxW     int
		ellipsis string
		want     string
	}{
		{"hello", 10, "…", "hello"},
		{"hello", 5, "…", "hello"},
		{"hello world", 8, "…", "hello w…"},
		{"hello world", 8, "...", "hello..."},
		{"hello", 3, "", "hel"},
		{"世界你好", 5, "…", "世界…"},
		{"世界你好", 4, "…", "世…"},
		{"e\u0301e\u0301e\u0301", 2, "…", "e\u0301…"},
		{"👍🏽👍🏽", 3, "…", "👍🏽…"},
		{"hello", 1, "…", "h"},
		{"hello", 2, "...", "he"},
		{"hello", 0, "…", ""},
		{"hello", -3, "…", ""},
	}
	for _, tc := range cases {
		if got := ui.Truncate(tc.in, tc.maxW, tc.ellipsis); got != tc.want {
			t.Errorf("Truncate(%q, %d, %q) = %q, want %q", tc.in, tc.maxW, tc.ellipsis, got, tc.want)
		}
	}
}

func TestWrapTextReturnsNoLinesForANonPositiveWidth(t *testing.T) {
	for _, mode := range []ui.TextWrap{ui.WrapWord, ui.WrapNone, ui.WrapChar, ui.WrapTruncate} {
		for _, w := range []int{0, -1} {
			if got := ui.WrapText("hello", w, mode); got != nil {
				t.Errorf("WrapText(%q, %d, mode %d) = %q, want nil", "hello", w, mode, got)
			}
		}
	}
}

func TestWrapWordBreaksBetweenWords(t *testing.T) {
	cases := []struct {
		in   string
		w    int
		want []string
	}{
		{"hello world", 5, []string{"hello", "world"}},
		{"hello world", 11, []string{"hello world"}},
		{"a b c d", 3, []string{"a b", "c d"}},
		{"a   b", 5, []string{"a   b"}},
		{"a   b   c", 3, []string{"a b", "c"}},
		{"a verylongword b", 4, []string{"a", "very", "long", "word", "b"}},
		{"abcdefgh ij", 3, []string{"abc", "def", "gh", "ij"}},
		{"世界 你好吗", 4, []string{"世界", "你好", "吗"}},
		{"ab\n\ncd", 5, []string{"ab", "", "cd"}},
		{"ab\n", 5, []string{"ab", ""}},
		{"", 5, []string{""}},
		{"      ", 3, []string{""}},
	}
	for _, tc := range cases {
		if got := ui.WrapText(tc.in, tc.w, ui.WrapWord); !slices.Equal(got, tc.want) {
			t.Errorf("WrapText(%q, %d, WrapWord) = %q, want %q", tc.in, tc.w, got, tc.want)
		}
	}
}

func TestWrapWordKeepsNoBreakSpaces(t *testing.T) {
	cases := []struct {
		in   string
		w    int
		want []string
	}{
		{"total 100\u00a0km", 9, []string{"total", "100\u00a0km"}},
		{"prix 12\u202f€ net", 8, []string{"prix", "12\u202f€ net"}},
		{"n =\u2007\u20077", 4, []string{"n", "=\u2007\u20077"}},
		{"a b\tc", 3, []string{"a b", "c"}},
	}
	for _, tc := range cases {
		if got := ui.WrapText(tc.in, tc.w, ui.WrapWord); !slices.Equal(got, tc.want) {
			t.Errorf("WrapText(%q, %d, WrapWord) = %q, want %q", tc.in, tc.w, got, tc.want)
		}
	}
}

func TestWrapWordKeepsZeroWidthWords(t *testing.T) {
	cases := []struct {
		in   string
		w    int
		want []string
	}{
		{"\u200b hello world", 7, []string{"\u200b hello", "world"}},
		{"aaaaaaa \u200b bbb", 7, []string{"aaaaaaa", "\u200b bbb"}},
	}
	for _, tc := range cases {
		if got := ui.WrapText(tc.in, tc.w, ui.WrapWord); !slices.Equal(got, tc.want) {
			t.Errorf("WrapText(%q, %d, WrapWord) = %q, want %q", tc.in, tc.w, got, tc.want)
		}
	}
}

func TestWrapCharBreaksBetweenGraphemes(t *testing.T) {
	cases := []struct {
		in   string
		w    int
		want []string
	}{
		{"abcdefg", 3, []string{"abc", "def", "g"}},
		{"hello world", 6, []string{"hello ", "world"}},
		{"世界世界", 3, []string{"世", "界", "世", "界"}},
		{"e\u0301e\u0301e\u0301", 2, []string{"e\u0301e\u0301", "e\u0301"}},
		{"👍🏽👍🏽", 2, []string{"👍🏽", "👍🏽"}},
		{"世", 1, []string{"世"}},
		{"abc\n\ndefg", 3, []string{"abc", "", "def", "g"}},
	}
	for _, tc := range cases {
		if got := ui.WrapText(tc.in, tc.w, ui.WrapChar); !slices.Equal(got, tc.want) {
			t.Errorf("WrapText(%q, %d, WrapChar) = %q, want %q", tc.in, tc.w, got, tc.want)
		}
	}
}

func TestWrapNoneOnlySplitsAtNewlines(t *testing.T) {
	got := ui.WrapText("a line far wider than three\nb", 3, ui.WrapNone)
	if want := []string{"a line far wider than three", "b"}; !slices.Equal(got, want) {
		t.Fatalf("WrapText(WrapNone) = %q, want %q", got, want)
	}
}

func TestWrapTruncateClipsEveryLineWithAnEllipsis(t *testing.T) {
	got := ui.WrapText("abcdef\nxy\n世界你好", 4, ui.WrapTruncate)
	if want := []string{"abc…", "xy", "世…"}; !slices.Equal(got, want) {
		t.Fatalf("WrapText(WrapTruncate) = %q, want %q", got, want)
	}
}

func TestExpandTabsPadsToTheNextTabStop(t *testing.T) {
	cases := []struct {
		in       string
		tabWidth int
		want     string
	}{
		{"no tabs", 4, "no tabs"},
		{"a\tb", 4, "a   b"},
		{"\tx", 4, "    x"},
		{"abcd\tx", 4, "abcd    x"},
		{"a\t\tb", 3, "a     b"},
		{"ab\tc\n\td", 4, "ab  c\n    d"},
		{"世\tx", 4, "世  x"},
		{"a\tb", 0, "a b"},
		{"a\tb", -2, "a b"},
	}
	for _, tc := range cases {
		if got := ui.ExpandTabs(tc.in, tc.tabWidth); got != tc.want {
			t.Errorf("ExpandTabs(%q, %d) = %q, want %q", tc.in, tc.tabWidth, got, tc.want)
		}
	}
}

func TestCellEqualComparesEveryExportedField(t *testing.T) {
	base := ui.Cell{Rune: 'x', Width: 1, FG: ui.RGB(1, 2, 3), BG: ui.RGB(4, 5, 6), UnderlineColor: ui.RGB(7, 8, 9), Attrs: ui.AttrBold}
	if !base.Equal(base) {
		t.Fatalf("%+v is not Equal to itself", base)
	}
	changes := map[string]func(*ui.Cell){
		"Rune":           func(c *ui.Cell) { c.Rune = 'y' },
		"Grapheme":       func(c *ui.Cell) { c.Grapheme = "x\u0301" },
		"Width":          func(c *ui.Cell) { c.Width = 2 },
		"FG":             func(c *ui.Cell) { c.FG = ui.RGB(1, 2, 4) },
		"BG":             func(c *ui.Cell) { c.BG = ui.ANSI256(4) },
		"UnderlineColor": func(c *ui.Cell) { c.UnderlineColor = ui.NoColor },
		"Attrs":          func(c *ui.Cell) { c.Attrs |= ui.AttrItalic },
	}
	for field, change := range changes {
		other := base
		change(&other)
		if base.Equal(other) || other.Equal(base) {
			t.Errorf("cells differing only in %s are Equal", field)
		}
	}
}

func TestCellEqualComparesHyperlinks(t *testing.T) {
	buf := ui.NewBuffer(4, 1)
	for x, link := range []string{"https://a.example", "https://b.example", "https://a.example", ""} {
		buf.DrawText(x, 0, 1, "x", ui.RGB(1, 2, 3), ui.NoColor, ui.NoColor, ui.AttrNone, link)
	}
	linkA, linkB, linkAAgain, unlinked := buf.At(0, 0), buf.At(1, 0), buf.At(2, 0), buf.At(3, 0)
	if !linkA.Equal(linkAAgain) {
		t.Error("two cells linking the same URL are not Equal")
	}
	if linkA.Equal(linkB) {
		t.Error("cells linking different URLs are Equal")
	}
	if linkA.Equal(unlinked) {
		t.Error("a linked cell is Equal to an unlinked one")
	}
}

func FuzzWrapTextAndTruncate(f *testing.F) {
	f.Add("hello world", 5, uint8(0))
	f.Add("Hi世界🚀! e\u0301", 4, uint8(2))
	f.Add("supercalifragilisticexpialidocious\n\nline2", 6, uint8(3))
	f.Add("total 100\u00a0km  and\tmore", 7, uint8(0))
	f.Add("", 0, uint8(1))

	f.Fuzz(func(t *testing.T, text string, maxW int, modeRaw uint8) {
		maxW = max(-1, min(maxW, 120))
		valid := utf8.ValidString(text)

		trunc := ui.Truncate(text, maxW, "…")
		switch {
		case maxW <= 0:
			if trunc != "" {
				t.Fatalf("Truncate(%q, %d) = %q, want empty", text, maxW, trunc)
			}
		case valid && ui.StringWidth(text) <= maxW:
			if trunc != text {
				t.Fatalf("Truncate(%q, %d) = %q, but the text already fits", text, maxW, trunc)
			}
		case valid:
			if ui.StringWidth(trunc) > maxW || !strings.HasPrefix(text, strings.TrimSuffix(trunc, "…")) {
				t.Fatalf("Truncate(%q, %d) = %q (width %d), want a prefix of the text plus an ellipsis within the width",
					text, maxW, trunc, ui.StringWidth(trunc))
			}
		}

		mode := ui.TextWrap(modeRaw % 4)
		lines := ui.WrapText(text, maxW, mode)
		if maxW <= 0 {
			if lines != nil {
				t.Fatalf("WrapText(%q, %d, mode %d) = %q, want nil", text, maxW, mode, lines)
			}
			return
		}
		if rawLines := strings.Count(text, "\n") + 1; len(lines) < rawLines {
			t.Fatalf("WrapText(%q, %d, mode %d) returned %d lines for %d newline-separated lines", text, maxW, mode, len(lines), rawLines)
		}
		if mode == ui.WrapNone {
			if joined := strings.Join(lines, "\n"); joined != text {
				t.Fatalf("WrapText(%q, %d, WrapNone) changed the text to %q", text, maxW, joined)
			}
			return
		}
		if !valid {
			return
		}
		for _, line := range lines {
			// A grapheme wider than the line has to overflow it, alone.
			if ui.StringWidth(line) > maxW && (mode == ui.WrapTruncate || cellVisibleGraphemes(line) > 1) {
				t.Fatalf("WrapText(%q, %d, mode %d) produced %q of width %d", text, maxW, mode, line, ui.StringWidth(line))
			}
		}
		switch mode {
		case ui.WrapChar:
			if strings.Join(lines, "") != strings.ReplaceAll(text, "\n", "") {
				t.Fatalf("WrapText(%q, %d, WrapChar) lost text: lines %q", text, maxW, lines)
			}
		case ui.WrapWord:
			if strings.Join(strings.Fields(strings.Join(lines, " ")), "") != strings.Join(strings.Fields(text), "") {
				t.Fatalf("WrapText(%q, %d, WrapWord) lost text: lines %q", text, maxW, lines)
			}
		}
	})
}

// cellForEveryRune hands check every BMP rune and a sample of the supplementary planes (all of
// the emoji and tag/variation-selector blocks), split into parallel subtests so the sweep stays
// quick under the race detector.
func cellForEveryRune(t *testing.T, check func(t *testing.T, runes []rune)) {
	var runes []rune
	for r := rune(0); r <= 0xffff; r++ {
		if utf8.ValidRune(r) {
			runes = append(runes, r)
		}
	}
	for r := rune(0x10000); r <= utf8.MaxRune; r += 61 {
		runes = append(runes, r)
	}
	for r := rune(0x1f000); r <= 0x1faff; r++ {
		runes = append(runes, r)
	}
	for r := rune(0xe0000); r <= 0xe01ef; r++ {
		runes = append(runes, r)
	}
	for chunk := range slices.Chunk(runes, 4096) {
		t.Run(fmt.Sprintf("U+%04X-U+%04X", chunk[0], chunk[len(chunk)-1]), func(t *testing.T) {
			t.Parallel()
			check(t, chunk)
		})
	}
}

// cellRuneNeighborhoods places r alone, between narrow runes on both sides, and next to a
// combining mark and Hangul jamo: every kind of neighbor that could merge with it into one grapheme.
func cellRuneNeighborhoods(r rune) []string {
	s := string(r)
	return []string{
		s,
		"a" + s + "a" + s + "é" + s + "─" + s + "⣿" + s + s,
		s + "\u0301" + s + "\u1161" + "\u1100" + s + "\u11a8" + "a" + s + s + "é" + s,
	}
}

// cellCompareDrawText draws s with Buffer.DrawText into got and grapheme by grapheme into want,
// and describes the first difference ("" when they match).
func cellCompareDrawText(got, want *ui.Buffer, x, maxW int, s string) string {
	fg := ui.RGB(1, 2, 3)
	gotCols := got.DrawText(x, 0, maxW, s, fg, ui.NoColor, ui.NoColor, ui.AttrNone, "")
	wantCols := 0
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		cluster, w := gr.Str(), gr.Width()
		if cluster == "\n" || cluster == "\r" || wantCols+w > maxW {
			break
		}
		if w == 0 {
			continue
		}
		r, size := utf8.DecodeRuneInString(cluster)
		cell := ui.Cell{Rune: r, Width: uint8(w), FG: fg, BG: ui.NoColor}
		if size != len(cluster) {
			cell.Grapheme = cluster
		}
		want.SetCell(x+wantCols, 0, cell)
		wantCols += w
	}
	if gotCols != wantCols {
		return fmt.Sprintf("DrawText(%q, maxW=%d) used %d columns, grapheme segmentation uses %d", s, maxW, gotCols, wantCols)
	}
	for i := range got.Width {
		if g, w := got.At(i, 0), want.At(i, 0); !g.Equal(w) {
			return fmt.Sprintf("DrawText(%q, maxW=%d): cell %d is %+v, grapheme segmentation draws %+v", s, maxW, i, g, w)
		}
	}
	return ""
}

// cellVisibleGraphemes counts the grapheme clusters of s that take up at least one column.
func cellVisibleGraphemes(s string) int {
	n := 0
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		if gr.Width() > 0 {
			n++
		}
	}
	return n
}

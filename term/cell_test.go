package term

import (
	rand "math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
	"github.com/rivo/uniseg"
)

// Drawing a border costs what is visible of it. A box far larger than the screen (scrolled
// content, a runaway Width) must not make DrawBorder walk every cell of its edges.
func TestDrawBorderIsBoundedByTheClip(t *testing.T) {
	b := NewBuffer(20, 6)
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.DrawBorder(Rect{X: -5, Y: -3, W: 1 << 40, H: 1 << 40}, style.BorderSingle, style.BorderAll, style.Default, style.Default, "", style.TextLeft, style.Default)
		b.DrawBorder(Rect{X: 2, Y: 1, W: 1 << 40, H: 4}, style.BorderSingle, style.BorderAll, style.Default, style.Default, "title", style.TextLeft, style.Default)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("DrawBorder did not return: it walks the whole border of an off-screen box")
	}
	// The visible part of the second box is drawn exactly as for a box that fits.
	if got := b.At(2, 1).Rune; got != '┌' {
		t.Fatalf("top-left corner = %q", got)
	}
	if got := b.At(2, 2).Rune; got != '│' {
		t.Fatalf("left edge = %q", got)
	}
	if got := b.At(19, 1).Rune; got != '─' {
		t.Fatalf("top edge at the last visible column = %q", got)
	}
	if got := b.At(10, 4).Rune; got != '─' {
		t.Fatalf("bottom edge = %q", got)
	}
}

func TestOccludeAndDemoteHandleCropsFullCoverAndPixelLessPlacements(t *testing.T) {
	b := NewBuffer(20, 8)
	b.Clear(style.RGB(10, 10, 10))
	pb := graphics.NewPixelBuffer(40, 32) // 10x4 cells at 4x8
	pb.Clear(style.RGB(200, 50, 50))
	b.Images = []graphics.Placement{
		{ID: 1, Rect: Rect{W: 10, H: 4}, Protocol: graphics.ModeKitty, Pixels: pb, Hash: 1},
		{ID: 2, Rect: Rect{X: 12, Y: 0, W: 2, H: 2}, Protocol: graphics.ModeKitty},
		{ID: 3, Rect: Rect{X: 15, Y: 5, W: 4, H: 2}, Protocol: graphics.ModeKitty, Pixels: pb, Hash: 1, Src: graphics.PixelRect{X: 0, Y: 0, W: 16, H: 16}},
	}
	b.OccludeImagesInRect(Rect{X: 15, Y: 5, W: 4, H: 2})
	if len(b.Images) != 2 {
		t.Fatalf("fully occluded placement should be removed, have %d", len(b.Images))
	}
	if bg := b.At(16, 5).BG; bg != style.RGB(200, 50, 50) {
		t.Fatalf("occluded cell should carry the image colour, got %+v", bg)
	}
	b.OccludeImagesInRect(Rect{X: 12, Y: 0, W: 1, H: 1})
	if len(b.Images) != 1 || b.Images[0].ID != 1 {
		t.Fatalf("pixel-less placement should be dropped, have %+v", b.Images)
	}
	b.OccludeImagesInRect(Rect{X: 100, Y: 100, W: 2, H: 2})
	b.OccludeImagesInRect(Rect{})
	if len(b.Images) != 1 {
		t.Fatalf("no-op occluders changed placements: %+v", b.Images)
	}
	b.OccludeImagesInRect(Rect{W: 4, H: 4})
	if len(b.Images) != 1 || b.Images[0].Rect != (Rect{X: 4, Y: 0, W: 6, H: 4}) || b.Images[0].Src != (graphics.PixelRect{X: 16, Y: 0, W: 24, H: 32}) {
		t.Fatalf("unexpected piece after left-edge occlusion: %+v", b.Images)
	}
	b.DemoteImagesInRect(Rect{X: 4, Y: 0, W: 1, H: 1})
	if len(b.Images) != 0 || b.At(9, 3).BG != style.RGB(200, 50, 50) {
		t.Fatal("demote should rasterize the crop and drop the placement")
	}
	b.DemoteImagesInRect(Rect{})
}

func linkCell(b *Buffer, x, y int, r rune, url string) {
	b.SetCell(x, y, Cell{Rune: r, Width: 1, FG: style.Default, BG: style.Default, LinkID: b.InternLink(url)})
}

// BlitRect copies cells between two Buffers with tables of their own: a hyperlink has to
// arrive with its target, whatever id that target has on either side.
func TestBlitRectRemapsHyperlinks(t *testing.T) {
	src := NewBuffer(10, 3)
	src.Clear(style.RGB(0, 0, 0))
	linkCell(src, 1, 1, 'a', "https://first.example")  // id 1 in src
	linkCell(src, 2, 1, 'b', "https://second.example") // id 2 in src

	dst := NewBuffer(10, 3)
	dst.Clear(style.RGB(0, 0, 0))
	// dst numbers the same targets the other way round, and has one of its own.
	linkCell(dst, 5, 0, 'z', "https://second.example") // id 1 in dst
	linkCell(dst, 6, 0, 'y', "https://other.example")  // id 2 in dst

	dst.BlitRect(src, Rect{X: 0, Y: 1, W: 10, H: 1})

	for _, want := range []struct {
		x, y int
		r    rune
		url  string
	}{
		{1, 1, 'a', "https://first.example"},
		{2, 1, 'b', "https://second.example"},
		{5, 0, 'z', "https://second.example"},
		{6, 0, 'y', "https://other.example"},
	} {
		c := dst.At(want.x, want.y)
		if c.Rune != want.r || dst.LinkURL(c.LinkID) != want.url {
			t.Fatalf("cell (%d,%d): %q linking to %q, want %q linking to %q",
				want.x, want.y, c.Rune, dst.LinkURL(c.LinkID), want.r, want.url)
		}
	}
	if c := dst.At(4, 1); c.LinkID != 0 {
		t.Fatalf("an unlinked cell arrived with link id %d", c.LinkID)
	}
}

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

func BenchmarkStringWidthNarrowUnicode(b *testing.B) {
	line := strings.Repeat("│ service-01 · running → 12 ms … ok • ", 6)
	b.ReportAllocs()
	for b.Loop() {
		_ = StringWidth(line)
	}
}

// Outside the region the buffer still holds the previous frame, finished: a draw callback that
// reads the cells beneath it there (to blend with them, to sample their colours) would see its
// own earlier output. EndRegion asks for those cells to be repainted as well.
func TestEndRegionGrowsOverCellsReadOutsideTheRegion(t *testing.T) {
	b := NewBuffer(20, 6)
	b.BeginRegion(Rect{X: 5, Y: 2, W: 3, H: 1}, style.Default)
	b.At(6, 2)   // inside: fine
	b.At(-1, 0)  // outside the buffer: there is nothing to repaint
	b.At(99, 99) // likewise
	if grow := b.EndRegion(); !grow.Empty() {
		t.Fatalf("reads inside the region or outside the buffer made EndRegion ask for %+v", grow)
	}

	b.BeginRegion(Rect{X: 5, Y: 2, W: 3, H: 1}, style.Default)
	b.At(2, 1)
	b.At(9, 4)
	if grow, want := b.EndRegion(), (Rect{X: 2, Y: 1, W: 8, H: 4}); grow != want {
		t.Fatalf("EndRegion returned %+v, want %+v (the region and both cells read)", grow, want)
	}
	// Reads between two repaints are nobody's business.
	b.At(0, 0)
	b.BeginRegion(Rect{X: 5, Y: 2, W: 3, H: 1}, style.Default)
	if grow := b.EndRegion(); !grow.Empty() {
		t.Fatalf("a read before BeginRegion made EndRegion ask for %+v", grow)
	}
}

// Word wrapping must never break a line at a no-break space (U+00A0, U+202F, U+2007), nor turn
// one into an ordinary space: "100 km", "12 €", and figure-aligned numbers stay on one line.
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
		if got := WrapText(tc.in, tc.w, style.WrapWord); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("WrapText(%q, %d) = %q, want %q", tc.in, tc.w, got, tc.want)
		}
	}
}

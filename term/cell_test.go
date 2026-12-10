package term

import (
	rand "math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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

func TestPlacementSourceRectHelpers(t *testing.T) {
	pb := NewPixelBuffer(40, 20)
	for i := range pb.Pix {
		pb.Pix[i] = uint8(i)
	}

	if got := (ImagePlacement{}).SourceRect(); got != (PixelRect{}) || !got.Empty() {
		t.Fatalf("nil-pixel placement source rect = %+v", got)
	}
	if (ImagePlacement{}).ResolvePixels(4, 4) != nil {
		t.Fatal("nil-pixel placement must resolve to nil")
	}
	full := ImagePlacement{Pixels: pb}
	if got := full.SourceRect(); got != (PixelRect{W: 40, H: 20}) {
		t.Fatalf("full source rect = %+v", got)
	}
	if full.ResolvePixels(0, 0) != pb || full.ResolvePixels(40, 20) != pb {
		t.Fatal("an uncropped, unscaled placement must resolve to the shared buffer itself")
	}
	crop := ImagePlacement{Pixels: pb, Src: PixelRect{X: 10, Y: 5, W: 20, H: 10}}
	if got := crop.ResolvePixels(0, 0); got.Width != 20 || got.Height != 10 || got.Pix[0] != pb.Pix[(5*40+10)*4] {
		t.Fatalf("cropped resolve mismatch: %dx%d", got.Width, got.Height)
	}
	if got := crop.ResolvePixels(40, 30); got.Width != 40 || got.Height != 30 {
		t.Fatalf("scaled resolve = %dx%d, want 40x30", got.Width, got.Height)
	}

	src := PixelRect{W: 40, H: 20}
	cells := Rect{X: 2, Y: 3, W: 4, H: 2}
	// Adjacent cell columns map to adjacent, gap-free pixel crops.
	left := subSourceRect(src, cells, Rect{X: 2, Y: 3, W: 1, H: 2})
	rest := subSourceRect(src, cells, Rect{X: 3, Y: 3, W: 3, H: 2})
	if left != (PixelRect{X: 0, Y: 0, W: 10, H: 20}) || rest != (PixelRect{X: 10, Y: 0, W: 30, H: 20}) {
		t.Fatalf("sub crops = %+v / %+v", left, rest)
	}
	// Degenerate inputs never produce an empty or out-of-range crop.
	tiny := PixelRect{W: 2, H: 1}
	wide := Rect{X: 0, Y: 0, W: 8, H: 4}
	for x := 0; x < 8; x++ {
		for y := 0; y < 4; y++ {
			got := subSourceRect(tiny, wide, Rect{X: x, Y: y, W: 1, H: 1})
			if got.W < 1 || got.H < 1 || got.X < 0 || got.Y < 0 || got.X+got.W > 2 || got.Y+got.H > 1 {
				t.Fatalf("cell (%d,%d) mapped to invalid crop %+v", x, y, got)
			}
		}
	}
	if got := subSourceRect(src, Rect{}, Rect{W: 1, H: 1}); got != src {
		t.Fatalf("empty full rect must return src unchanged, got %+v", got)
	}
	if got := subSourceRect(PixelRect{}, cells, cells); got != (PixelRect{}) {
		t.Fatalf("empty src must return src unchanged, got %+v", got)
	}
	if normalizeSourceRect(nil, src) != (PixelRect{}) || normalizeSourceRect(pb, PixelRect{W: 40, H: 20}) != (PixelRect{}) ||
		normalizeSourceRect(pb, PixelRect{X: 1, W: 39, H: 20}) != (PixelRect{X: 1, W: 39, H: 20}) {
		t.Fatal("normalizeSourceRect mismatch")
	}
}

func TestOccludeAndDemoteHandleCropsFullCoverAndPixelLessPlacements(t *testing.T) {
	b := NewBuffer(20, 8)
	b.Clear(style.RGB(10, 10, 10))
	pb := NewPixelBuffer(40, 32) // 10x4 cells at 4x8
	pb.Clear(style.RGB(200, 50, 50))
	b.Images = []ImagePlacement{
		{ID: 1, Rect: Rect{0, 0, 10, 4}, Protocol: GraphicsKitty, Pixels: pb, Hash: 1},
		{ID: 2, Rect: Rect{12, 0, 2, 2}, Protocol: GraphicsKitty}, // no pixels
		{ID: 3, Rect: Rect{15, 5, 4, 2}, Protocol: GraphicsKitty, Pixels: pb, Hash: 1, Src: PixelRect{X: 0, Y: 0, W: 16, H: 16}},
	}
	// Fully covering a placement removes it and leaves HalfBlock-coloured cells behind.
	b.OccludeImagesInRect(Rect{15, 5, 4, 2})
	if len(b.Images) != 2 {
		t.Fatalf("fully occluded placement should be removed, have %d", len(b.Images))
	}
	if bg := b.At(16, 5).BG; bg != style.RGB(200, 50, 50) {
		t.Fatalf("occluded cell should carry the image colour, got %+v", bg)
	}
	// Occluding a pixel-less placement just drops it.
	b.OccludeImagesInRect(Rect{12, 0, 1, 1})
	if len(b.Images) != 1 || b.Images[0].ID != 1 {
		t.Fatalf("pixel-less placement should be dropped, have %+v", b.Images)
	}
	// Out-of-buffer and empty occluders are no-ops.
	b.OccludeImagesInRect(Rect{100, 100, 2, 2})
	b.OccludeImagesInRect(Rect{})
	if len(b.Images) != 1 {
		t.Fatalf("no-op occluders changed placements: %+v", b.Images)
	}
	// A left-edge occluder leaves one cropped piece that covers the remainder exactly.
	b.OccludeImagesInRect(Rect{0, 0, 4, 4})
	if len(b.Images) != 1 || b.Images[0].Rect != (Rect{4, 0, 6, 4}) || b.Images[0].Src != (PixelRect{X: 16, Y: 0, W: 24, H: 32}) {
		t.Fatalf("unexpected piece after left-edge occlusion: %+v", b.Images)
	}
	// Demoting a cropped placement rasterizes only its visible crop.
	b.DemoteImagesInRect(Rect{4, 0, 1, 1})
	if len(b.Images) != 0 || b.At(9, 3).BG != style.RGB(200, 50, 50) {
		t.Fatalf("demote should rasterize the crop and drop the placement")
	}
	b.DemoteImagesInRect(Rect{})
}

// A placement whose visible part resolves to no pixels at all is neither registered as stored
// nor placed: no command names an image the terminal was never sent.
func TestKittyStoreSkipsPlacementsThatResolveToNothing(t *testing.T) {
	k := &kittyStore{}
	// Wider than the terminal accepts, so only the visible crop is uploaded - and that crop
	// lies outside the pixels.
	wide := NewPixelBuffer(kittyMaxImageDimension+1, 1)
	bad := ImagePlacement{
		ID: 5, Rect: Rect{X: 1, Y: 1, W: 4, H: 1}, Protocol: GraphicsKitty,
		Pixels: wide, Hash: 0xBAD, Src: PixelRect{X: 2 * kittyMaxImageDimension, Y: 0, W: 8, H: 1},
	}
	good := NewPixelBuffer(4, 4)
	fill(good, 255)
	ok := ImagePlacement{ID: 6, Rect: Rect{X: 1, Y: 3, W: 2, H: 1}, Protocol: GraphicsKitty, Pixels: good, Hash: good.ContentHash()}

	out, emitted := k.encode(nil, []ImagePlacement{bad}, DefaultKittyStoreBudget, time.Unix(0, 0), nil)
	if len(out) != 0 || emitted {
		t.Fatalf("a placement with nothing to show produced %d bytes (emitted=%v): %q", len(out), emitted, out)
	}
	if len(k.images) != 0 || len(k.slots) != 0 || k.bytes != 0 {
		t.Fatalf("store recorded %d images, %d slots, %d bytes for it", len(k.images), len(k.slots), k.bytes)
	}

	// It does not get in the way of the placements around it.
	out, emitted = k.encode(nil, []ImagePlacement{bad, ok}, DefaultKittyStoreBudget, time.Unix(1, 0), nil)
	if !emitted || strings.Count(string(out), "\x1b_Ga=t,") != 1 || strings.Count(string(out), "\x1b_Ga=p,") != 1 {
		t.Fatalf("expected exactly one upload and one put for the valid placement: %q", out)
	}
	if len(k.images) != 1 || len(k.slots) != 1 {
		t.Fatalf("store holds %d images and %d slots, want 1 and 1", len(k.images), len(k.slots))
	}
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

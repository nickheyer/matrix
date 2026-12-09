package term

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func lineText(b *Buffer, y int) string {
	return strings.TrimRight(strings.Split(b.PlainText(), "\n")[y], " ")
}

func TestRetainTokenIsWithdrawnByAnythingThatReplacesTheFrame(t *testing.T) {
	b := NewBuffer(10, 3)
	if b.Retained(0) {
		t.Fatal("token 0 must never be valid")
	}
	tok := b.Retain()
	if tok == 0 || !b.Retained(tok) {
		t.Fatalf("Retain returned %d and Retained(%d) = %v", tok, tok, b.Retained(tok))
	}
	// Region repaints keep the frame retained: that is what they are for.
	b.BeginRegion(Rect{X: 1, Y: 1, W: 3, H: 1}, style.Default)
	b.EndRegion()
	if !b.Retained(tok) {
		t.Fatal("repainting a region withdrew the token")
	}
	// A second painter retaining the buffer takes it over.
	other := b.Retain()
	if b.Retained(tok) || !b.Retained(other) {
		t.Fatal("a later Retain must invalidate the earlier token")
	}
	for name, replace := range map[string]func(){
		"Clear":            func() { b.Clear(style.Default) },
		"ClearTransparent": func() { b.ClearTransparent() },
		"Resize":           func() { b.Resize(10, 3) },
	} {
		tok := b.Retain()
		replace()
		if b.Retained(tok) {
			t.Fatalf("%s left the retain token valid", name)
		}
	}
}

// A retained frame never resets its hyperlink table, so a frame that keeps interning new link
// targets is refused once the table is large: the next paint starts from Clear, which empties it.
func TestRetainRefusesAFrameWithAnOvergrownLinkTable(t *testing.T) {
	b := NewBuffer(10, 1)
	for i := 0; i <= maxRetainedLinks; i++ {
		b.InternLink(fmt.Sprintf("https://example.com/%d", i))
	}
	if tok := b.Retain(); tok != 0 || b.Retained(tok) {
		t.Fatalf("Retain returned %d for a frame with %d link targets", tok, maxRetainedLinks+1)
	}
	b.Clear(style.Default)
	if tok := b.Retain(); tok == 0 {
		t.Fatal("after Clear the frame can be retained again")
	}
}

func TestBeginRegionBlanksAndClipsToTheRegion(t *testing.T) {
	bg := style.RGB(1, 2, 3)
	b := NewBuffer(12, 4)
	b.Clear(bg)
	for y := 0; y < 4; y++ {
		b.DrawText(0, y, 12, "abcdefghijkl", style.RGB(9, 9, 9), style.NoColor, style.NoColor, 0, "")
	}
	for y := range b.DirtyRows {
		b.DirtyRows[y] = false
	}
	b.PushClip(Rect{X: 0, Y: 0, W: 1, H: 1}) // a clip left behind by an interrupted paint

	got := b.BeginRegion(Rect{X: 3, Y: 1, W: 4, H: 2}, bg)
	if want := (Rect{X: 3, Y: 1, W: 4, H: 2}); got != want || b.Clip() != want {
		t.Fatalf("BeginRegion returned %+v with clip %+v, want %+v for both", got, b.Clip(), want)
	}
	if lineText(b, 0) != "abcdefghijkl" || lineText(b, 1) != "abc    hijkl" || lineText(b, 2) != "abc    hijkl" || lineText(b, 3) != "abcdefghijkl" {
		t.Fatalf("region was not blanked exactly:\n%s", b.PlainText())
	}
	if c := b.At(4, 1); c != BlankCell(bg) {
		t.Fatalf("a blanked cell is %+v, want %+v", c, BlankCell(bg))
	}
	if b.DirtyRows[0] || !b.DirtyRows[1] || !b.DirtyRows[2] || b.DirtyRows[3] {
		t.Fatalf("dirty rows %v, want only rows 1 and 2", b.DirtyRows)
	}

	// Drawing is clipped to the region, also through a nested clip.
	b.DrawText(0, 1, 12, "ABCDEFGHIJKL", style.RGB(9, 9, 9), style.NoColor, style.NoColor, 0, "")
	b.DrawText(0, 0, 12, "XXXXXXXXXXXX", style.RGB(9, 9, 9), style.NoColor, style.NoColor, 0, "")
	b.PushClip(Rect{X: 0, Y: 0, W: 5, H: 4})
	b.FillRect(Rect{X: 0, Y: 2, W: 12, H: 1}, style.RGB(7, 7, 7), '#')
	b.PopClip()
	if lineText(b, 0) != "abcdefghijkl" || lineText(b, 1) != "abcDEFGhijkl" || lineText(b, 2) != "abc##  hijkl" {
		t.Fatalf("drawing was not clipped to the region:\n%s", b.PlainText())
	}
	if b.DirtyRows[0] || b.DirtyRows[3] {
		t.Fatalf("clipped drawing marked rows outside the region dirty: %v", b.DirtyRows)
	}

	if grow := b.EndRegion(); !grow.Empty() {
		t.Fatalf("EndRegion asks for %+v to be repainted; the region was painted faithfully", grow)
	}
	if want := (Rect{X: 0, Y: 0, W: 12, H: 4}); b.Clip() != want {
		t.Fatalf("clip after EndRegion is %+v, want the whole buffer", b.Clip())
	}
}

func TestBeginRegionOutsideTheBufferDrawsNothing(t *testing.T) {
	b := NewBuffer(6, 2)
	b.DrawText(0, 0, 6, "abcdef", style.Default, style.NoColor, style.NoColor, 0, "")
	if got := b.BeginRegion(Rect{X: 10, Y: 5, W: 3, H: 3}, style.Default); !got.Empty() {
		t.Fatalf("BeginRegion outside the buffer returned %+v", got)
	}
	b.DrawText(0, 0, 6, "ZZZZZZ", style.Default, style.NoColor, style.NoColor, 0, "")
	if grow := b.EndRegion(); !grow.Empty() || lineText(b, 0) != "abcdef" {
		t.Fatalf("an empty region let drawing through (%q) or asked for %+v", lineText(b, 0), grow)
	}
}

// The region grows sideways until neither edge splits a wide glyph of the frame it repaints;
// the half left outside would otherwise stay on screen without its partner.
func TestBeginRegionWidensAroundWideGlyphsOfTheRetainedFrame(t *testing.T) {
	b := NewBuffer(12, 2)
	b.DrawText(0, 0, 12, "世界世界ab", style.Default, style.NoColor, style.NoColor, 0, "") // cells 0-7 wide, 8-9 narrow
	b.DrawText(0, 1, 12, "abcdefghij", style.Default, style.NoColor, style.NoColor, 0, "")

	// Columns 3..4 of row 0 are the right half of the second glyph and the left half of the third.
	got := b.BeginRegion(Rect{X: 3, Y: 0, W: 2, H: 1}, style.Default)
	if want := (Rect{X: 2, Y: 0, W: 4, H: 1}); got != want {
		t.Fatalf("region %+v, want %+v (both cut glyphs taken in whole)", got, want)
	}
	b.EndRegion()
	if lineText(b, 0) != "世    界ab" {
		t.Fatalf("row after blanking the widened region: %q", lineText(b, 0))
	}

	// A region spanning rows widens for the row that needs it and blanks the same columns in all.
	b.Clear(style.Default)
	b.DrawText(0, 0, 12, "世界世界ab", style.Default, style.NoColor, style.NoColor, 0, "")
	b.DrawText(0, 1, 12, "abcdefghij", style.Default, style.NoColor, style.NoColor, 0, "")
	got = b.BeginRegion(Rect{X: 1, Y: 0, W: 1, H: 2}, style.Default)
	if want := (Rect{X: 0, Y: 0, W: 2, H: 2}); got != want {
		t.Fatalf("region %+v, want %+v", got, want)
	}
	b.EndRegion()
	if lineText(b, 0) != "  界世界ab" || lineText(b, 1) != "  cdefghij" {
		t.Fatalf("rows after blanking:\n%s", b.PlainText())
	}
}

// A wide glyph drawn across the region's left or right edge cannot be drawn whole; EndRegion
// asks for a region one column wider on both sides instead.
func TestEndRegionReportsWideGlyphsDrawnAcrossAnEdge(t *testing.T) {
	draw := func(b *Buffer, x int) {
		b.DrawText(x, 0, 2, "世", style.Default, style.NoColor, style.NoColor, 0, "")
	}
	cases := []struct {
		name   string
		region Rect
		paint  func(b *Buffer)
		cut    bool
	}{
		{"inside", Rect{X: 2, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, 3) }, false},
		{"flush with both edges", Rect{X: 2, Y: 0, W: 2, H: 1}, func(b *Buffer) { draw(b, 2) }, false},
		{"across the left edge", Rect{X: 2, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, 1) }, true},
		{"across the right edge", Rect{X: 2, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, 5) }, true},
		{"left of the region entirely", Rect{X: 4, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, 1) }, false},
		{"on another row", Rect{X: 2, Y: 1, W: 4, H: 1}, func(b *Buffer) { draw(b, 1) }, false},
		{"off the buffer's left edge", Rect{X: 0, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, -1) }, false},
		{"at the buffer's right edge", Rect{X: 6, Y: 0, W: 4, H: 1}, func(b *Buffer) { draw(b, 9) }, false},
		{"a layer blitted across the left edge", Rect{X: 2, Y: 0, W: 4, H: 1}, func(b *Buffer) {
			layer := NewBuffer(4, 1)
			layer.ClearTransparent()
			layer.DrawText(0, 0, 4, "世界", style.Default, style.RGB(1, 1, 1), style.NoColor, 0, "")
			b.Blit(layer, 1, 0)
		}, true},
		{"a layer blitted from the region's edge", Rect{X: 2, Y: 0, W: 4, H: 1}, func(b *Buffer) {
			layer := NewBuffer(4, 1)
			layer.ClearTransparent()
			layer.DrawText(0, 0, 4, "世界", style.Default, style.RGB(1, 1, 1), style.NoColor, 0, "")
			b.Blit(layer, 2, 0)
		}, false},
	}
	for _, tc := range cases {
		b := NewBuffer(10, 2)
		b.BeginRegion(tc.region, style.Default)
		tc.paint(b)
		want := Rect{}
		if tc.cut {
			want = Rect{X: tc.region.X - 1, Y: tc.region.Y, W: tc.region.W + 2, H: tc.region.H}
		}
		if grow := b.EndRegion(); grow != want {
			t.Errorf("%s: EndRegion returned %+v, want %+v", tc.name, grow, want)
		}
		// Whatever was reported, the grid must stay well formed.
		for x := 0; x < b.Width; x++ {
			c := b.Cells[x]
			if c.Width == 2 && (x+1 >= b.Width || b.Cells[x+1].Width != 0) || c.Width == 0 && (x == 0 || b.Cells[x-1].Width != 2) {
				t.Errorf("%s: cell %d is half a wide glyph: %q", tc.name, x, lineText(b, 0))
			}
		}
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

func TestDiffStepsOverUnchangedCellsWithCursorForward(t *testing.T) {
	dr := NewDiffRenderer(60, 2, style.ProfileTrueColor)
	vt := newTestVT(60, 2)
	dr.Back.Clear(style.RGB(10, 10, 10))
	dr.Back.DrawText(0, 0, 60, strings.Repeat("unchanged ", 6), style.RGB(200, 200, 200), style.NoColor, style.NoColor, 0, "")
	flushTo(t, dr, vt, true)

	// Two cells far apart on the same row change; the cells between them keep another colour.
	red := style.RGB(250, 0, 0)
	dr.Back.SetCell(5, 0, Cell{Rune: 'X', Width: 1, FG: red, BG: style.NoColor})
	dr.Back.SetCell(40, 0, Cell{Rune: 'Y', Width: 1, FG: red, BG: style.NoColor})
	out := string(flushTo(t, dr, vt, false))
	requireScreenMatches(t, vt, dr.Back)
	if !strings.Contains(out, "X\x1b[34CY") {
		t.Fatalf("the second cell was not reached with a cursor-forward of 34 cells: %q", out)
	}
	if n := strings.Count(out, "H"); n != 1 {
		t.Fatalf("the frame addresses the cursor absolutely %d times, want once: %q", n, out)
	}
}

func TestDiffRewritesShortGapsOfTheSameStyle(t *testing.T) {
	fg, bg := style.RGB(200, 200, 200), style.RGB(10, 10, 10)
	dr := NewDiffRenderer(40, 1, style.ProfileTrueColor)
	vt := newTestVT(40, 1)
	dr.Back.Clear(bg)
	dr.Back.DrawText(0, 0, 40, "12:34:56 up", fg, style.NoColor, style.NoColor, 0, "")
	flushTo(t, dr, vt, true)

	// A clock ticks: digits change, the separators between them do not.
	dr.Back.DrawText(0, 0, 40, "12:35:07 up", fg, style.NoColor, style.NoColor, 0, "")
	out := string(flushTo(t, dr, vt, false))
	requireScreenMatches(t, vt, dr.Back)
	if !strings.Contains(out, "5:07") {
		t.Fatalf("the unchanged ':' between the changed digits was not simply written again: %q", out)
	}
	if strings.Contains(out, "C") {
		t.Fatalf("a one-cell gap was stepped over with a 3-byte cursor move: %q", out)
	}

	// The same gap in another colour cannot be rewritten without changing the pen twice.
	dr.Back.SetCell(4, 0, Cell{Rune: '9', Width: 1, FG: fg, BG: bg})
	dr.Back.SetCell(5, 0, Cell{Rune: ':', Width: 1, FG: style.RGB(250, 0, 0), BG: bg})
	flushTo(t, dr, vt, false)
	dr.Back.SetCell(4, 0, Cell{Rune: '1', Width: 1, FG: fg, BG: bg})
	dr.Back.SetCell(6, 0, Cell{Rune: '2', Width: 1, FG: fg, BG: bg})
	out = string(flushTo(t, dr, vt, false))
	requireScreenMatches(t, vt, dr.Back)
	if !strings.Contains(out, "1\x1b[C2") {
		t.Fatalf("a gap in a different colour must be stepped over, not rewritten: %q", out)
	}
}

// Dropping an attribute must not cost a full reset followed by both colours again.
func TestDiffSwitchesAttributesOffIndividually(t *testing.T) {
	fg, bg := style.RGB(200, 200, 200), style.RGB(10, 10, 10)
	type run struct {
		text  string
		attrs style.TextAttr
	}
	cases := []struct {
		name string
		runs []run
		want []string // SGR sequences expected after the first run, in order
	}{
		{"bold off", []run{{"A", style.AttrBold}, {"b", 0}}, []string{"\x1b[22m"}},
		{"bold off, dim stays", []run{{"A", style.AttrBold | style.AttrDim}, {"b", style.AttrDim}}, []string{"\x1b[22;2m"}},
		{"italic off", []run{{"A", style.AttrItalic}, {"b", 0}}, []string{"\x1b[23m"}},
		{"underline off", []run{{"A", style.AttrUnderline}, {"b", 0}}, []string{"\x1b[24m"}},
		{"curly to dashed", []run{{"A", style.AttrCurlyUnderline}, {"b", style.AttrDashedUnderline}}, []string{"\x1b[24;4:5m"}},
		{"blink reverse strike off", []run{{"A", style.AttrBlink | style.AttrReverse | style.AttrStrikethrough}, {"b", 0}}, []string{"\x1b[25;27;29m"}},
		{"swap", []run{{"A", style.AttrBold}, {"b", style.AttrItalic}, {"C", style.AttrBold}}, []string{"\x1b[22;3m", "\x1b[23;1m"}},
	}
	for _, tc := range cases {
		dr := NewDiffRenderer(10, 1, style.ProfileTrueColor)
		vt := newTestVT(10, 1)
		dr.Back.Clear(bg)
		flushTo(t, dr, vt, true)
		x := 0
		for _, r := range tc.runs {
			x += dr.Back.DrawText(x, 0, 10, r.text, fg, style.NoColor, style.NoColor, r.attrs, "")
		}
		out := string(flushTo(t, dr, vt, false))
		requireScreenMatches(t, vt, dr.Back)
		rest := out
		for _, seq := range tc.want {
			i := strings.Index(rest, seq)
			if i < 0 {
				t.Fatalf("%s: expected %q in %q", tc.name, seq, out)
			}
			rest = rest[i+len(seq):]
		}
		if n := strings.Count(out, "38;2;"); n != 1 {
			t.Errorf("%s: the foreground colour was sent %d times, want once: %q", tc.name, n, out)
		}
	}

	// With the terminal's default colours a reset is the shorter way and nothing follows it.
	dr := NewDiffRenderer(10, 1, style.ProfileTrueColor)
	vt := newTestVT(10, 1)
	flushTo(t, dr, vt, true)
	dr.Back.DrawText(0, 0, 10, "A", style.Default, style.NoColor, style.NoColor, style.AttrBold|style.AttrUnderline, "")
	dr.Back.DrawText(1, 0, 10, "b", style.Default, style.NoColor, style.NoColor, 0, "")
	out := string(flushTo(t, dr, vt, false))
	requireScreenMatches(t, vt, dr.Back)
	if !strings.Contains(out, "A\x1b[0mb") {
		t.Fatalf("attributes over default colours should end with a bare reset: %q", out)
	}
}

// A Sixel image that touches the bottom row makes the terminal scroll the screen by a line
// (observed in xterm 411, with and without mode 8452, for any pixel height). The renderer
// therefore ends the native image one row higher and draws its last row with cells.
func TestSixelImageNeverCoversTheLastRow(t *testing.T) {
	const w, h = 30, 8
	img := NewPixelBuffer(10*6, 3*12)
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 200, 40, 90, 255
	}
	newRenderer := func(top int, mode GraphicsMode) *DiffRenderer {
		dr := NewDiffRenderer(w, h, style.ProfileTrueColor)
		dr.Back.Caps = Capabilities{Sixel: true, KittyGraphics: true, CellWidthPx: 6, CellHeightPx: 12, ColorProfile: style.ProfileTrueColor}
		dr.Back.Clear(style.RGB(10, 10, 10))
		dr.Back.DrawImage(Rect{X: 5, Y: top, W: 10, H: 3}, img, mode)
		return dr
	}

	// Reaching the last row: the placement loses that row, which is drawn with cells.
	dr := newRenderer(h-3, GraphicsSixel)
	out, _ := dr.DiffEncode(true)
	if !strings.Contains(string(out), "\x1bP0;1;0q") {
		t.Fatal("the frame carries no Sixel image at all")
	}
	for _, p := range dr.Back.Images {
		if p.Protocol == GraphicsSixel && p.Rect.Y+p.Rect.H > h-1 {
			t.Fatalf("a Sixel placement still covers the last row: %+v", p.Rect)
		}
	}
	if len(dr.Back.Images) != 1 || dr.Back.Images[0].Rect != (Rect{X: 5, Y: h - 3, W: 10, H: 2}) {
		t.Fatalf("placements after encoding: %+v, want the image's first two rows", dr.Back.Images)
	}
	for x := 5; x < 15; x++ {
		if c := dr.Back.At(x, h-1); c.BG != style.RGB(200, 40, 90) && c.FG != style.RGB(200, 40, 90) {
			t.Fatalf("cell (%d,%d) does not show the image's last row: %+v", x, h-1, c)
		}
	}

	// One row higher nothing is touched, and Kitty images (which never move the cursor) keep
	// the last row.
	dr = newRenderer(h-4, GraphicsSixel)
	dr.DiffEncode(true)
	if len(dr.Back.Images) != 1 || dr.Back.Images[0].Rect.H != 3 {
		t.Fatalf("an image above the last row was cut: %+v", dr.Back.Images)
	}
	dr = newRenderer(h-3, GraphicsKitty)
	dr.DiffEncode(true)
	if len(dr.Back.Images) != 1 || dr.Back.Images[0].Rect.H != 3 {
		t.Fatalf("a Kitty image on the last row was cut: %+v", dr.Back.Images)
	}
}

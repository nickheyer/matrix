package term

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

// halfColor is one visible half of a block-element cell: the colour it is painted with, whether
// that colour is the terminal's default FOREGROUND or default BACKGROUND (they differ), and
// whether it is drawn dimmed.
type halfColor struct {
	c         vtColor
	defaultFG bool
	dim       bool
}

func screenHalves(c vtCell) (top, bottom halfColor) {
	fg := halfColor{c: c.fg, defaultFG: c.fg.kind == 0, dim: c.attrs&style.AttrDim != 0}
	bg := halfColor{c: c.bg}
	switch c.s {
	case "▀":
		return fg, bg
	case "▄":
		return bg, fg
	}
	return bg, bg
}

func bufferHalves(c Cell) (top, bottom halfColor) {
	fg := halfColor{c: vtExpectColor(c.FG), defaultFG: !c.FG.IsSet() || c.FG.Kind == style.ColorDefault, dim: c.Attrs&style.AttrDim != 0}
	bg := halfColor{c: vtExpectColor(c.BG)}
	if c.Rune == '▀' {
		return fg, bg
	}
	return bg, fg
}

// The '▀' -> '▄' colour-flip optimisation is only valid when the two colours are interchangeable
// between the foreground and background slots. The terminal default foreground and default
// background are different colours, and SGR 2 (dim) only affects the foreground, so flipping such
// cells paints the wrong colour into one half of the cell.
func TestHalfBlockFlipPreservesDefaultColorsAndDim(t *testing.T) {
	cases := []struct {
		name string
		prev Cell
		cell Cell
	}{
		{
			name: "default background",
			prev: Cell{Rune: 'x', Width: 1, FG: style.Default, BG: style.RGB(200, 0, 0)},
			cell: Cell{Rune: '▀', Width: 1, FG: style.RGB(10, 20, 30), BG: style.Default},
		},
		{
			name: "default foreground",
			prev: Cell{Rune: 'x', Width: 1, FG: style.RGB(9, 9, 9), BG: style.Default},
			cell: Cell{Rune: '▀', Width: 1, FG: style.Default, BG: style.RGB(50, 60, 70)},
		},
		{
			name: "dim",
			prev: Cell{Rune: 'x', Width: 1, FG: style.RGB(1, 2, 3), BG: style.RGB(4, 5, 6), Attrs: style.AttrDim},
			cell: Cell{Rune: '▀', Width: 1, FG: style.RGB(4, 5, 6), BG: style.RGB(1, 2, 3), Attrs: style.AttrDim},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dr := NewDiffRenderer(4, 1, style.ProfileTrueColor)
			dr.Back.Clear(style.Default)
			dr.Back.SetCell(0, 0, tc.prev)
			dr.Back.SetCell(1, 0, tc.cell)
			vt := newTestVT(4, 1)
			flushTo(t, dr, vt, false)

			wantTop, wantBot := bufferHalves(dr.Back.At(1, 0))
			gotTop, gotBot := screenHalves(vt.at(1, 0))
			if gotTop != wantTop || gotBot != wantBot {
				t.Fatalf("half-block shows top=%+v bottom=%+v (glyph %q), want top=%+v bottom=%+v",
					gotTop, gotBot, vt.at(1, 0).s, wantTop, wantBot)
			}
		})
	}

	// Without colour (NO_COLOR) the flip turns the glyph upside down: no SGR colour is emitted,
	// so '▄' is simply drawn where the grid holds '▀'.
	dr := NewDiffRenderer(4, 1, style.ProfileNone)
	dr.Back.Clear(style.Default)
	dr.Back.SetCell(0, 0, Cell{Rune: 'x', Width: 1, FG: style.RGB(1, 1, 1), BG: style.RGB(2, 2, 2)})
	dr.Back.SetCell(1, 0, Cell{Rune: '▀', Width: 1, FG: style.RGB(2, 2, 2), BG: style.RGB(1, 1, 1)})
	vt := newTestVT(4, 1)
	flushTo(t, dr, vt, false)
	if got := vt.at(1, 0).s; got != "▀" {
		t.Fatalf("ProfileNone shows %q for an upper half block", got)
	}
}

// A renderer that changed the hardware cursor shape must hand the terminal back with the
// user's own cursor shape on exit (DECSCUSR 0), or a beam/underline/steady-block cursor stays
// in the shell after the application quits.
func TestCursorShapeIsResetOnExit(t *testing.T) {
	dr := NewDiffRenderer(10, 2, style.ProfileTrueColor)
	dr.Back.Clear(style.Default)
	dr.Cursor = CursorState{X: 1, Y: 0, Visible: true, Shape: CursorBar}
	vt := newTestVT(10, 2)
	flushTo(t, dr, vt, false)
	if vt.cursorShape != 6 {
		t.Fatalf("cursor shape %d, want 6 (steady bar)", vt.cursorShape)
	}
	if err := dr.ClearGraphics(vt); err != nil {
		t.Fatal(err)
	}
	if vt.cursorShape != 0 {
		t.Fatalf("cursor shape after exit = %d, want 0 (terminal default)", vt.cursorShape)
	}

	// A renderer that never showed a cursor leaves the shape alone.
	quiet := NewDiffRenderer(10, 2, style.ProfileTrueColor)
	quiet.Back.Clear(style.Default)
	var out bytes.Buffer
	if _, err := quiet.DiffAndFlush(&out, false); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := quiet.ClearGraphics(&out); err != nil || out.Len() != 0 {
		t.Fatalf("ClearGraphics without any cursor shape wrote %q (err %v)", out.String(), err)
	}
}

// A cell whose underline has no explicit colour must not inherit the previous cell's SGR 58
// underline colour: the encoder has to emit SGR 59 when the colour goes away.
func TestUnderlineColorIsResetBetweenCells(t *testing.T) {
	dr := NewDiffRenderer(4, 1, style.ProfileTrueColor)
	dr.Back.Clear(style.Default)
	dr.Back.SetCell(0, 0, Cell{Rune: 'a', Width: 1, FG: style.Default, Attrs: style.AttrUnderline, UnderlineColor: style.RGB(255, 0, 0)})
	dr.Back.SetCell(1, 0, Cell{Rune: 'b', Width: 1, FG: style.Default, Attrs: style.AttrUnderline})
	dr.Back.SetCell(2, 0, Cell{Rune: 'c', Width: 1, FG: style.Default, Attrs: style.AttrUnderline, UnderlineColor: style.Default})
	vt := newTestVT(4, 1)
	flushTo(t, dr, vt, false)

	if got := vt.at(0, 0).ul; got != (vtColor{kind: 1, r: 255}) {
		t.Fatalf("first cell underline colour = %+v, want red", got)
	}
	for x := 1; x <= 2; x++ {
		if got := vt.at(x, 0).ul; got != (vtColor{}) {
			t.Fatalf("cell %d (no underline colour) is underlined in %+v, want the default underline colour", x, got)
		}
	}
}

// Hiding the hardware cursor is a visible change on its own: a frame in which only the cursor
// disappears must still be written, or the terminal keeps showing a blinking cursor.
func TestCursorHideIsFlushedWithoutCellChanges(t *testing.T) {
	dr := NewDiffRenderer(10, 2, style.ProfileTrueColor)
	dr.Back.Clear(style.Default)
	dr.Back.DrawText(0, 0, 10, "input", style.Default, style.NoColor, style.NoColor, 0, "")
	vt := newTestVT(10, 2)

	dr.Cursor = CursorState{X: 5, Y: 0, Visible: true, Shape: CursorBar}
	flushTo(t, dr, vt, false)
	if !vt.cursorVisible || vt.x != 5 || vt.y != 0 {
		t.Fatalf("cursor not shown at (5,0): visible=%v at (%d,%d)", vt.cursorVisible, vt.x, vt.y)
	}

	// Focus leaves the input; nothing else on screen changes.
	dr.Cursor = CursorState{}
	flushTo(t, dr, vt, false)
	if vt.cursorVisible {
		t.Fatal("hardware cursor still visible after the renderer was told to hide it")
	}

	// An unchanged frame with an unchanged cursor writes nothing at all.
	if out, _ := dr.DiffEncode(false); out != nil {
		t.Fatalf("idle frame wrote %q", out)
	}
	dr.Cursor = CursorState{X: 2, Y: 1, Visible: true}
	flushTo(t, dr, vt, false)
	if !vt.cursorVisible || vt.x != 2 || vt.y != 1 {
		t.Fatalf("cursor not re-shown at (2,1): visible=%v at (%d,%d)", vt.cursorVisible, vt.x, vt.y)
	}
	if out, _ := dr.DiffEncode(false); out != nil {
		t.Fatalf("frame with an unchanged visible cursor wrote %q", out)
	}
}

// A cell holds a printable glyph. Control characters that reach the grid (an editor showing a
// file that contains ESC bytes draws them with SetCell) must never be written to the terminal as
// control functions, and neither may a hyperlink target or a window title: otherwise untrusted
// text can set the clipboard (OSC 52), retitle the window, switch screens, and so on.
func TestCellContentCannotInjectControlSequences(t *testing.T) {
	dr := NewDiffRenderer(60, 2, style.ProfileTrueColor)
	dr.Back.Clear(style.Default)
	payload := "\x1b]2;pwned\x07\x1b]52;c;cHduZWQ=\x07\x1b[?1049l\u009b2J\r\n\x08\x7f"
	x := 0
	for _, r := range payload {
		dr.Back.SetCell(x, 0, Cell{Rune: r, Width: 1, FG: style.Default})
		x++
	}
	dr.Back.SetCell(x, 0, Cell{Rune: 'e', Grapheme: "é\x1b]2;pwned2\x07", Width: 1, FG: style.Default})
	dr.Back.DrawText(0, 1, 60, "link", style.Default, style.NoColor, style.NoColor, 0, "https://x.test/\x1b]2;pwned3\x07\x1b\\é ")
	vt := newTestVT(60, 2)
	flushTo(t, dr, vt, false)

	if len(vt.controls) != 0 {
		t.Fatalf("frame executed control characters %q", vt.controls)
	}
	for _, osc := range vt.oscs {
		if !strings.HasPrefix(osc, "8;") {
			t.Fatalf("cell content injected OSC %q", osc)
		}
	}
	if vt.title != "" {
		t.Fatalf("cell content retitled the window to %q", vt.title)
	}
	// Every hostile cell still occupies exactly its own column, so the row stays aligned.
	if got := vt.at(x, 0).s; got != "\uFFFD" {
		t.Fatalf("grapheme with embedded controls rendered as %q", got)
	}
	if got := vt.at(0, 1); got.s != "l" || got.link != "https://x.test/%1B]2;pwned3%07%1B\\%C3%A9%20" {
		t.Fatalf("link cell = %q link %q", got.s, got.link)
	}

	for _, title := range []string{"a\x18b", "a\x1ab", "a\u009cb", "a\x1b\\b", "a\x07b", "a\u009d0;x"} {
		seq := FormatWindowTitle(title)
		body := strings.TrimSuffix(strings.TrimPrefix(seq, "\x1b]2;"), "\x07")
		for _, r := range body {
			if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
				t.Fatalf("FormatWindowTitle(%q) = %q keeps control %U", title, seq, r)
			}
		}
	}
}

// Filling a rectangle whose edge cuts through a wide glyph must leave a well-formed grid: a
// right half without its left half (or the reverse) makes the encoder skip a column the
// terminal has actually erased, and the glyph never comes back once the fill is gone.
func TestFillRectAcrossWideGlyphKeepsScreenInSync(t *testing.T) {
	for _, opaque := range []bool{true, false} {
		dr := NewDiffRenderer(10, 1, style.ProfileTrueColor)
		vt := newTestVT(10, 1)
		bg := style.RGB(20, 20, 30)
		fill := style.RGB(200, 200, 0)
		if !opaque {
			fill = style.RGBA(200, 200, 0, 128)
		}
		paint := func(popup bool) {
			dr.Back.Clear(bg)
			dr.Back.DrawText(0, 0, 10, "世界ab", style.Default, style.NoColor, style.NoColor, 0, "")
			if popup {
				// A popover covering columns 1..2: the right half of 世 and the left half of 界.
				dr.Back.FillRect(Rect{X: 1, Y: 0, W: 2, H: 1}, fill, ' ')
			}
		}
		paint(false)
		flushTo(t, dr, vt, false)
		requireScreenMatches(t, vt, dr.Back)

		// Open the popover, then close it again: the text underneath must be fully restored.
		paint(true)
		flushTo(t, dr, vt, false)
		paint(false)
		flushTo(t, dr, vt, false)
		requireScreenMatches(t, vt, dr.Back)

		// And while the popover is open, the screen shows exactly what the grid holds.
		paint(true)
		for x := 0; x < 10; x++ {
			if c := dr.Back.At(x, 0); c.Width == 2 && dr.Back.At(x+1, 0).Width != 0 || c.Width == 0 && (x == 0 || dr.Back.At(x-1, 0).Width != 2) {
				t.Fatalf("opaque=%v: FillRect left a broken wide glyph at column %d: %+v", opaque, x, c)
			}
		}
		flushTo(t, dr, vt, false)
		requireScreenMatches(t, vt, dr.Back)
	}
}

// BlitRect restores a region from a same-sized opaque source, widened by one column on each side
// so wide glyphs cut by the region are copied whole. When the source holds a wide glyph whose
// other half lies beyond that column, the copy must still leave a well-formed grid, or the
// terminal shows half of a glyph where the buffer holds something else.
func TestBlitRectKeepsWideGlyphsWhole(t *testing.T) {
	bg := style.RGB(9, 9, 9)
	src := NewBuffer(8, 1)
	src.Clear(bg)
	src.DrawText(0, 0, 8, "ab世cd界", style.Default, style.NoColor, style.NoColor, 0, "") // 世 at 2-3, 界 at 6-7
	dr := NewDiffRenderer(8, 1, style.ProfileTrueColor)
	vt := newTestVT(8, 1)
	paint := func() {
		dr.Back.Clear(bg)
		dr.Back.DrawText(0, 0, 8, "qrstuvwx", style.Default, style.NoColor, style.NoColor, 0, "")
	}
	paint()
	flushTo(t, dr, vt, false)

	// Region [4,5): the copy widens to [3,6), taking the right half of 世 and the left half of 界's
	// neighbour; neither glyph fits whole.
	paint()
	dr.Back.BlitRect(src, Rect{X: 4, Y: 0, W: 1, H: 1})
	flushTo(t, dr, vt, false)
	requireScreenMatches(t, vt, dr.Back)

	// Region [1,2): the copy widens to [0,3) and ends on the left half of 世.
	paint()
	flushTo(t, dr, vt, false)
	dr.Back.BlitRect(src, Rect{X: 1, Y: 0, W: 1, H: 1})
	flushTo(t, dr, vt, false)
	requireScreenMatches(t, vt, dr.Back)
	paint()
	flushTo(t, dr, vt, false)
	requireScreenMatches(t, vt, dr.Back)
}

func TestDiffNoControlBytesInSteadyFrames(t *testing.T) {
	// Guard for the encoder's own framing: a normal frame only contains ESC-introduced sequences.
	dr := NewDiffRenderer(20, 2, style.ProfileTrueColor)
	dr.Back.Clear(style.RGB(1, 2, 3))
	dr.Back.DrawText(0, 0, 20, "héllo 世界 👨‍👩‍👧", style.RGB(9, 9, 9), style.NoColor, style.NoColor, style.AttrBold, "")
	var out bytes.Buffer
	if _, err := dr.DiffAndFlush(&out, true); err != nil {
		t.Fatal(err)
	}
	vt := newTestVT(20, 2)
	vt.feed(out.Bytes())
	if len(vt.controls) != 0 {
		t.Fatalf("controls %q", vt.controls)
	}
	requireScreenMatches(t, vt, dr.Back)
}

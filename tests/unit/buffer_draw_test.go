package matrix_test

import (
	"runtime"
	"strings"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestFillRectPaintsCellsWithTheBackgroundAndGlyph(t *testing.T) {
	under := ui.Cell{Rune: 'u', Width: 1, FG: ui.RGB(10, 20, 30), BG: ui.RGB(100, 110, 120), Attrs: ui.AttrBold}
	glass := ui.RGBA(200, 0, 0, 128)
	for _, tc := range []struct {
		name string
		bg   ui.Color
		ch   rune
		want ui.Cell
	}{
		{"an opaque fill with a glyph", ui.RGB(1, 2, 3), '#', ui.Cell{Rune: '#', Width: 1, FG: ui.DefaultColor, BG: ui.RGB(1, 2, 3)}},
		{"an opaque fill without a glyph blanks the cells", ui.RGB(1, 2, 3), 0, ui.Cell{Rune: ' ', Width: 1, FG: ui.DefaultColor, BG: ui.RGB(1, 2, 3)}},
		{"a translucent fill with a glyph blends the background", glass, '#', ui.Cell{Rune: '#', Width: 1, FG: ui.DefaultColor, BG: glass.BlendOver(under.BG)}},
		{"a translucent fill without a glyph tints what is there", glass, 0, ui.Cell{Rune: 'u', Width: 1, FG: glass.BlendOver(under.FG), BG: glass.BlendOver(under.BG), Attrs: ui.AttrBold}},
		{"an unset background keeps the background", ui.NoColor, '#', ui.Cell{Rune: '#', Width: 1, FG: ui.DefaultColor, BG: under.BG}},
		{"an unset background without a glyph erases the glyph", ui.NoColor, 0, ui.Cell{Rune: ' ', Width: 1, FG: ui.DefaultColor, BG: under.BG}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ui.NewBuffer(4, 3)
			for y := range 3 {
				for x := range 4 {
					b.SetCell(x, y, under)
				}
			}
			b.FillRect(ui.Rect{X: 1, Y: 1, W: 2, H: 2}, tc.bg, tc.ch)
			for y := range 3 {
				for x := range 4 {
					want := under
					if x >= 1 && x < 3 && y >= 1 {
						want = tc.want
					}
					if got := b.At(x, y); !got.Equal(want) {
						t.Fatalf("cell (%d,%d) = %+v, want %+v", x, y, got, want)
					}
				}
			}
		})
	}
}

func TestFillRectIsClippedToTheBufferAndTheClip(t *testing.T) {
	b := ui.NewBuffer(5, 3)
	b.FillRect(ui.Rect{X: -2, Y: -1, W: 4, H: 2}, ui.RGB(1, 1, 1), 'a')
	b.FillRect(ui.Rect{X: 4, Y: 2, W: 9, H: 9}, ui.RGB(1, 1, 1), 'b')
	b.PushClip(ui.Rect{X: 2, Y: 1, W: 2, H: 1})
	b.FillRect(ui.Rect{W: 5, H: 3}, ui.RGBA(1, 1, 1, 100), 'c')
	if got, want := b.PlainText(), "aa   \n  cc \n    b"; got != want {
		t.Fatalf("fills partly outside the buffer and the clip show %q, want %q", got, want)
	}
}

func TestDrawShadowTintsTheCellsBelowAndRightOfTheRect(t *testing.T) {
	bg, fg := ui.RGB(100, 100, 100), ui.RGB(200, 200, 200)
	shade := ui.RGBA(0, 0, 0, 140)
	b := ui.NewBuffer(6, 5)
	b.Clear(bg)
	for y := range 5 {
		b.DrawText(0, y, 6, "abcdef", fg, ui.NoColor, ui.NoColor, 0, "")
	}

	b.DrawShadow(ui.Rect{X: 1, Y: 1, W: 3, H: 2}, shade)

	shadowed := map[[2]int]bool{{4, 2}: true, {4, 3}: true, {2, 3}: true, {3, 3}: true}
	for y := range 5 {
		for x := range 6 {
			want := ui.Cell{Rune: rune('a' + x), Width: 1, FG: fg, BG: bg}
			if shadowed[[2]int{x, y}] {
				want.FG, want.BG = shade.BlendOver(fg), shade.BlendOver(bg)
			}
			if got := b.At(x, y); !got.Equal(want) {
				t.Fatalf("cell (%d,%d) = %+v, want %+v", x, y, got, want)
			}
		}
	}

	before := b.PlainText()
	b.DrawShadow(ui.Rect{X: 1, Y: 1}, shade)
	b.DrawShadow(ui.Rect{X: 1, Y: 1, W: 3, H: 2}, ui.NoColor)
	if b.At(4, 1).BG != bg || b.PlainText() != before {
		t.Fatal("a shadow of an empty rect or without a color changed the buffer")
	}
}

func TestDrawTextWritesGlyphsAndReturnsTheColumnsUsed(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		maxW int
		want string
		cols int
	}{
		{"ascii", "hello", 10, "hello", 5},
		{"narrow symbols", "│ → … •", 10, "│ → … •", 7},
		{"wide glyphs", "世界", 10, "世界", 4},
		{"a combining accent", "e\u0301x", 10, "e\u0301x", 2},
		{"an emoji with a skin tone", "👍🏽!", 10, "👍🏽!", 3},
		{"cut at maxW", "abcdef", 3, "abc", 3},
		{"narrow symbols cut at maxW", "│→…•", 2, "│→", 2},
		{"a control character takes no column", "a\x07b", 10, "ab", 2},
		{"a wide glyph that does not fit in maxW", "ab世", 3, "ab", 2},
		{"a newline ends the line", "ab\ncd", 10, "ab", 2},
		{"no room", "abc", 0, "", 0},
		{"no text", "", 10, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ui.NewBuffer(10, 1)
			cols := b.DrawText(0, 0, tc.maxW, tc.text, ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
			if got := strings.TrimRight(b.PlainText(), " "); got != tc.want || cols != tc.cols {
				t.Fatalf("DrawText(%q, maxW=%d) drew %q and returned %d, want %q and %d", tc.text, tc.maxW, got, cols, tc.want, tc.cols)
			}
		})
	}
}

func TestDrawTextStylesEveryCellItDraws(t *testing.T) {
	fg, bg, ul := ui.RGB(1, 2, 3), ui.RGB(4, 5, 6), ui.RGB(7, 8, 9)
	attrs := ui.AttrBold | ui.AttrUnderline
	for _, text := range []string{"abc", "→•…", "世x"} {
		b := ui.NewBuffer(3, 1)
		b.DrawText(0, 0, 3, text, fg, bg, ul, attrs, "")
		for x := range 3 {
			if c := b.At(x, 0); c.FG != fg || c.BG != bg || c.UnderlineColor != ul || c.Attrs != attrs {
				t.Fatalf("%q: cell %d has fg %v bg %v underline %v attrs %b", text, x, c.FG, c.BG, c.UnderlineColor, c.Attrs)
			}
		}
	}
}

func TestDrawTextBackgroundComposesWithTheCellsUnderneath(t *testing.T) {
	under := ui.RGB(50, 60, 70)
	glass := ui.RGBA(250, 0, 0, 90)
	for _, tc := range []struct {
		name string
		text string
		bg   ui.Color
		want ui.Color
	}{
		{"unset keeps the background", "abc", ui.NoColor, under},
		{"unset keeps the background of narrow symbols", "→•…", ui.NoColor, under},
		{"unset keeps the background of a wide glyph", "世x", ui.NoColor, under},
		{"translucent blends over the background", "abc", glass, glass.BlendOver(under)},
		{"translucent blends under narrow symbols", "→•…", glass, glass.BlendOver(under)},
		{"translucent blends under a wide glyph", "世x", glass, glass.BlendOver(under)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ui.NewBuffer(3, 1)
			b.Clear(under)
			b.DrawText(0, 0, 3, tc.text, ui.RGB(1, 1, 1), tc.bg, ui.NoColor, 0, "")
			for x := range 3 {
				if got := b.At(x, 0).BG; got != tc.want {
					t.Fatalf("cell %d has background %v, want %v", x, got, tc.want)
				}
			}
		})
	}
}

func TestDrawTextIsClippedToTheClip(t *testing.T) {
	for _, text := range []string{"abcdefgh", "a→cdefgh"} {
		b := ui.NewBuffer(8, 3)
		b.PushClip(ui.Rect{X: 2, Y: 1, W: 3, H: 1})
		if cols := b.DrawText(0, 0, 8, text, ui.DefaultColor, ui.NoColor, ui.NoColor, 0, ""); cols != 0 {
			t.Fatalf("%q: drawing on a row outside the clip returned %d columns", text, cols)
		}
		b.DrawText(0, 1, 8, text, ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
		if got, want := b.PlainText(), "        \n  cde   \n        "; got != want {
			t.Fatalf("%q through a clip of columns 2-4 on row 1 shows %q, want %q", text, got, want)
		}
	}
}

func TestDrawTextReplacesAWideGlyphCutByTheBufferEdgeWithABlank(t *testing.T) {
	b := ui.NewBuffer(4, 1)
	if cols := b.DrawText(2, 0, 4, "a世", ui.DefaultColor, ui.NoColor, ui.NoColor, 0, ""); cols != 3 {
		t.Fatalf("DrawText returned %d columns, want 3", cols)
	}
	if got, c := b.PlainText(), b.At(3, 0); got != "  a " || c.Width != 1 {
		t.Fatalf("a wide glyph in the last column shows %q with width %d, want a one-column blank", got, c.Width)
	}
}

func TestDrawGradientTextBlendsTheForegroundAcrossTheText(t *testing.T) {
	from, to := ui.RGB(0, 0, 0), ui.RGB(200, 100, 40)
	for _, tc := range []struct {
		name string
		text string
		maxW int
		want map[int]ui.Color
		cols int
	}{
		{"ascii", "abcde", 10, map[int]ui.Color{0: from, 1: from.Lerp(to, 0.25), 2: from.Lerp(to, 0.5), 4: to}, 5},
		{"wide glyphs", "世界ab", 10, map[int]ui.Color{0: from, 2: from.Lerp(to, 0.4), 5: to}, 6},
		{"cut at maxW the gradient still ends on the last color", "abcdefgh", 3, map[int]ui.Color{0: from, 1: from.Lerp(to, 0.5), 2: to}, 3},
		{"a combining accent", "e\u0301x", 10, map[int]ui.Color{0: from, 1: to}, 2},
		{"a single glyph uses the first color", "x", 10, map[int]ui.Color{0: from}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ui.NewBuffer(10, 1)
			cols := b.DrawGradientText(0, 0, tc.maxW, tc.text, from, to, ui.NoColor, ui.NoColor, 0, "")
			if cols != tc.cols {
				t.Fatalf("DrawGradientText returned %d columns, want %d", cols, tc.cols)
			}
			for x, want := range tc.want {
				if got := b.At(x, 0).FG; got != want {
					t.Fatalf("cell %d of %q has foreground %v, want %v", x, tc.text, got, want)
				}
			}
		})
	}
}

func TestDrawGradientTextStylesEveryCellItDraws(t *testing.T) {
	bg, ul := ui.RGB(4, 5, 6), ui.RGB(7, 8, 9)
	b := ui.NewBuffer(5, 1)
	if cols := b.DrawGradientText(0, 0, 5, "ab世", ui.RGB(1, 1, 1), ui.RGB(9, 9, 9), bg, ul, ui.AttrItalic, ""); cols != 4 {
		t.Fatalf("DrawGradientText returned %d columns, want 4", cols)
	}
	if got := b.PlainText(); got != "ab世 " {
		t.Fatalf("buffer shows %q", got)
	}
	for x := range 4 {
		if c := b.At(x, 0); c.BG != bg || c.UnderlineColor != ul || c.Attrs != ui.AttrItalic {
			t.Fatalf("cell %d has bg %v underline %v attrs %b", x, c.BG, c.UnderlineColor, c.Attrs)
		}
	}
	for _, maxW := range []int{0, -1} {
		if cols := b.DrawGradientText(0, 0, maxW, "zz", ui.RGB(1, 1, 1), ui.RGB(9, 9, 9), bg, ul, 0, ""); cols != 0 {
			t.Fatalf("maxW %d returned %d columns", maxW, cols)
		}
	}
	if cols := b.DrawGradientText(0, 0, 5, "", ui.RGB(1, 1, 1), ui.RGB(9, 9, 9), bg, ul, 0, ""); cols != 0 || b.PlainText() != "ab世 " {
		t.Fatalf("empty text returned %d columns and left %q", cols, b.PlainText())
	}
}

func TestDrawTextAndDrawGradientTextLinkTheCellsTheyDraw(t *testing.T) {
	frame := ui.Canvas(func(buf *ui.Buffer, _ ui.Rect) {
		buf.DrawText(0, 0, 6, "ab世", ui.RGB(9, 9, 9), ui.NoColor, ui.NoColor, 0, "https://plain.example")
		buf.DrawText(0, 1, 6, "cd", ui.RGB(9, 9, 9), ui.NoColor, ui.NoColor, 0, "")
		buf.DrawGradientText(0, 2, 6, "ef世", ui.RGB(9, 9, 9), ui.RGB(99, 99, 99), ui.NoColor, ui.NoColor, 0, "https://gradient.example")
	}, ui.Props{Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(3)}})
	h := utils.Render(t, frame, utils.WithSize(6, 3))
	vt := utils.NewVT(6, 3)
	vt.Feed(h.Terminal().TakeOutput())
	for y, want := range []string{"https://plain.example", "", "https://gradient.example"} {
		for _, x := range []int{0, 1, 2} {
			if got := vt.At(x, y).Link; got != want {
				t.Errorf("cell (%d,%d) %q links to %q, want %q", x, y, vt.At(x, y).Str, got, want)
			}
		}
	}
}

func TestDrawBorderDrawsEachKindsGlyphs(t *testing.T) {
	for _, tc := range []struct {
		kind ui.BorderKind
		want string
	}{
		{ui.BorderRounded, "╭──╮\n│..│\n╰──╯"},
		{ui.BorderSingle, "┌──┐\n│..│\n└──┘"},
		{ui.BorderDouble, "╔══╗\n║..║\n╚══╝"},
		{ui.BorderHeavy, "┏━━┓\n┃..┃\n┗━━┛"},
		{ui.BorderDashed, "┌┄┄┐\n┆..┆\n└┄┄┘"},
		{ui.BorderHalfBlock, "▛▀▀▜\n▌..▐\n▙▄▄▟"},
		{ui.BorderHidden, "    \n .. \n    "},
		{ui.BorderNone, "....\n....\n...."},
	} {
		b := borderTestBuffer(4, 3)
		b.DrawBorder(ui.Rect{W: 4, H: 3}, tc.kind, ui.BorderAll, ui.DefaultColor, ui.NoColor, "", ui.TextLeft, ui.NoColor)
		if got := b.PlainText(); got != tc.want {
			t.Errorf("border kind %d:\n%s\nwant:\n%s", tc.kind, got, tc.want)
		}
	}
}

func TestDrawBorderDrawsOnlyTheRequestedSides(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sides ui.BorderSides
		want  string
	}{
		{"all", ui.BorderAll, "┌──┐\n│..│\n└──┘"},
		{"top", ui.BorderTop, "────\n....\n...."},
		{"bottom", ui.BorderBottom, "....\n....\n────"},
		{"left and right", ui.BorderLeft | ui.BorderRight, "│..│\n│..│\n│..│"},
		{"top and left", ui.BorderTop | ui.BorderLeft, "┌───\n│...\n│..."},
		{"bottom and right", ui.BorderBottom | ui.BorderRight, "...│\n...│\n───┘"},
		{"top and bottom", ui.BorderTop | ui.BorderBottom, "────\n....\n────"},
	} {
		b := borderTestBuffer(4, 3)
		b.DrawBorder(ui.Rect{W: 4, H: 3}, ui.BorderSingle, tc.sides, ui.DefaultColor, ui.NoColor, "", ui.TextLeft, ui.NoColor)
		if got := b.PlainText(); got != tc.want {
			t.Errorf("%s:\n%s\nwant:\n%s", tc.name, got, tc.want)
		}
	}
}

func TestDrawBorderOfASingleRowOrColumn(t *testing.T) {
	b := borderTestBuffer(4, 3)
	b.DrawBorder(ui.Rect{W: 4, H: 1}, ui.BorderSingle, ui.BorderAll, ui.DefaultColor, ui.NoColor, "", ui.TextLeft, ui.NoColor)
	b.DrawBorder(ui.Rect{X: 0, Y: 1, W: 1, H: 2}, ui.BorderSingle, ui.BorderAll, ui.DefaultColor, ui.NoColor, "", ui.TextLeft, ui.NoColor)
	b.DrawBorder(ui.Rect{X: 2, Y: 1, W: 0, H: 2}, ui.BorderSingle, ui.BorderAll, ui.DefaultColor, ui.NoColor, "", ui.TextLeft, ui.NoColor)
	if got, want := b.PlainText(), "┌──┐\n┌...\n└..."; got != want {
		t.Fatalf("one-row, one-column and zero-width borders:\n%s\nwant:\n%s", got, want)
	}
}

func TestDrawBorderColorsItsCells(t *testing.T) {
	under := ui.RGB(30, 30, 30)
	fg, bg := ui.RGB(200, 0, 0), ui.RGB(0, 0, 200)
	b := ui.NewBuffer(3, 3)
	b.Clear(under)
	b.DrawBorder(ui.Rect{W: 3, H: 3}, ui.BorderSingle, ui.BorderAll, fg, bg, "", ui.TextLeft, ui.NoColor)
	b.DrawBorder(ui.Rect{W: 3, H: 3}, ui.BorderSingle, ui.BorderBottom, fg, ui.NoColor, "", ui.TextLeft, ui.NoColor)
	for _, tc := range []struct {
		x, y int
		bg   ui.Color
	}{{0, 0, bg}, {1, 0, bg}, {2, 1, bg}, {0, 1, bg}, {1, 1, under}, {1, 2, bg}} {
		if c := b.At(tc.x, tc.y); c.BG != tc.bg || (tc.bg == bg && c.FG != fg) {
			t.Errorf("cell (%d,%d) has fg %v bg %v, want fg %v bg %v", tc.x, tc.y, c.FG, c.BG, fg, tc.bg)
		}
	}
}

func TestDrawBorderPlacesTheTitleOnTheTopEdge(t *testing.T) {
	for _, tc := range []struct {
		name  string
		w     int
		title string
		align ui.TextAlign
		want  string
	}{
		{"left", 14, "Title", ui.TextLeft, "┌─ Title ────┐"},
		{"center", 14, "Title", ui.TextCenter, "┌── Title ───┐"},
		{"right", 14, "Title", ui.TextRight, "┌──── Title ─┐"},
		{"truncated to the edge", 8, "Title", ui.TextLeft, "┌ Titl…┐"},
		{"truncated when centered", 8, "Title", ui.TextCenter, "┌ Titl…┐"},
		{"right-aligned filling the edge", 8, "Titl", ui.TextRight, "┌ Titl ┐"},
		{"a wide title", 10, "世界", ui.TextLeft, "┌─ 世界 ─┐"},
		{"no room for a title", 4, "Title", ui.TextLeft, "┌──┐"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ui.NewBuffer(tc.w, 3)
			b.DrawBorder(ui.Rect{W: tc.w, H: 3}, ui.BorderSingle, ui.BorderAll, ui.DefaultColor, ui.NoColor, tc.title, tc.align, ui.NoColor)
			if got := strings.Split(b.PlainText(), "\n")[0]; got != tc.want {
				t.Fatalf("top edge %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDrawBorderTitleIsBoldInTheTitleColor(t *testing.T) {
	border, title := ui.RGB(1, 1, 1), ui.RGB(250, 250, 0)
	for _, tc := range []struct {
		titleFG, want ui.Color
	}{{title, title}, {ui.NoColor, border}} {
		b := ui.NewBuffer(10, 3)
		b.DrawBorder(ui.Rect{W: 10, H: 3}, ui.BorderSingle, ui.BorderAll, border, ui.NoColor, "Hi", ui.TextLeft, tc.titleFG)
		if got := strings.Split(b.PlainText(), "\n")[0]; got != "┌─ Hi ───┐" {
			t.Fatalf("top edge %q", got)
		}
		if c := b.At(3, 0); c.FG != tc.want || !c.Attrs.Has(ui.AttrBold) {
			t.Fatalf("title color %v given: title cell has fg %v attrs %b, want bold %v", tc.titleFG, c.FG, c.Attrs, tc.want)
		}
		if c := b.At(1, 0); c.FG != border || c.Attrs != 0 {
			t.Fatalf("edge cell has fg %v attrs %b, want plain %v", c.FG, c.Attrs, border)
		}
	}
}

func TestDrawBorderIsBoundedByTheClip(t *testing.T) {
	b := ui.NewBuffer(20, 6)
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.DrawBorder(ui.Rect{X: -5, Y: -3, W: 1 << 30, H: 1 << 30}, ui.BorderSingle, ui.BorderAll, ui.DefaultColor, ui.DefaultColor, "", ui.TextLeft, ui.DefaultColor)
		b.DrawBorder(ui.Rect{X: 2, Y: 1, W: 1 << 30, H: 4}, ui.BorderSingle, ui.BorderAll, ui.DefaultColor, ui.DefaultColor, "title", ui.TextLeft, ui.DefaultColor)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("DrawBorder did not return: it walks the whole border of a box far larger than the buffer")
	}
	want := []string{
		"                    ",
		"  ┌─ title ─────────",
		"  │                 ",
		"  │                 ",
		"  └─────────────────",
		"                    ",
	}
	if got := b.PlainText(); got != strings.Join(want, "\n") {
		t.Fatalf("huge borders drew:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

func TestKittyImageClearsOnlyTheCellsItCoversCompletely(t *testing.T) {
	// One 4x4 pixel cell each: opaque, opaque, half opaque, translucent, empty.
	img := ui.NewPixelBuffer(20, 4)
	for y := range 4 {
		for x := range 20 {
			alpha := [5]uint8{255, 255, 0, 96, 0}[x/4]
			if x/4 == 2 && x%4 < 2 {
				alpha = 255
			}
			img.SetPixel(x, y, ui.RGBA(10, 20, 30, alpha))
		}
	}
	draw := func(hash uint64) string {
		buf := ui.NewBuffer(5, 1)
		buf.Caps = ui.Capabilities{ColorProfile: ui.ProfileTrueColor, KittyGraphics: true}
		buf.DrawText(0, 0, 5, "abcde", ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
		buf.DrawImagePrehashed(1, ui.Rect{W: 5, H: 1}, img, hash, ui.GraphicsKitty)
		return buf.PlainText()
	}
	const want = "  cde"
	if got := draw(1); got != want {
		t.Fatalf("text under the image reads %q, want %q: only the two cells the image covers completely are cleared", got, want)
	}
	// What an image covers is remembered by its content hash; more images than are remembered
	// must not change the answer for one that was forgotten.
	for hash := uint64(2); hash < 10_000; hash++ {
		draw(hash)
	}
	if got := draw(1); got != want {
		t.Fatalf("after %d other images the text under the first reads %q, want %q", 10_000, got, want)
	}
}

func TestTintedCopiesOfImagesAreNotKeptWithoutBound(t *testing.T) {
	if testing.Short() {
		t.Skip("tints 120 MiB of pixels")
	}
	// Every translucent fill over a native image makes a tinted copy of its pixels, and copies
	// are kept for the frames that show the same tint again: up to 96 MiB of them.
	const budget, copies = 96 << 20, 60
	img := ui.NewPixelBuffer(1024, 512)
	img.Clear(ui.RGB(200, 100, 50))
	buf := ui.NewBuffer(8, 4)
	buf.Caps = ui.Capabilities{ColorProfile: ui.ProfileTrueColor, KittyGraphics: true}
	rect := ui.Rect{W: 8, H: 4}

	before := bufferDrawLiveHeap()
	buf.DrawImage(rect, img, ui.GraphicsKitty)
	for i := range copies {
		buf.FillRect(rect, ui.RGBA(uint8(i), 0, 0, 40), 0)
	}
	buf.Clear(ui.NoColor)
	if kept := bufferDrawLiveHeap() - before; kept >= budget {
		t.Fatalf("%d tinted copies of a %d MiB image left %d MiB on the heap, want less than the %d MiB that may be kept",
			copies, len(img.Pix)>>20, kept>>20, budget>>20)
	}
}

func BenchmarkDrawTextNarrowUnicode(b *testing.B) {
	buf := ui.NewBuffer(240, 1)
	line := strings.Repeat("│ service-01 · running → 12 ms … ok • ", 6)
	fg := ui.RGB(192, 202, 245)
	b.ReportAllocs()
	for b.Loop() {
		buf.DrawText(0, 0, 240, line, fg, ui.NoColor, ui.NoColor, ui.AttrNone, "")
	}
}

// borderTestBuffer returns a w x h buffer filled with dots, so the cells a border leaves alone show.
func borderTestBuffer(w, h int) *ui.Buffer {
	b := ui.NewBuffer(w, h)
	b.FillRect(ui.Rect{W: w, H: h}, ui.DefaultColor, '.')
	return b
}

// bufferDrawLiveHeap returns the bytes of heap objects that survive a collection.
func bufferDrawLiveHeap() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

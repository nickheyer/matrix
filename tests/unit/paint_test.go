package matrix_test

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestTextAlignPlacesEachLineInsideTheBox(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		style ui.Style
		want  []string
	}{
		{"left", "hi\nabcd", ui.Style{TextAlign: ui.TextLeft}, []string{"hi", "abcd"}},
		{"center", "hi\nabcd", ui.Style{TextAlign: ui.TextCenter}, []string{"    hi", "   abcd"}},
		{"right", "hi\nabcd", ui.Style{TextAlign: ui.TextRight}, []string{"        hi", "      abcd"}},
		{"a line wider than the box starts at its left edge", "abcdefghijkl", ui.Style{TextAlign: ui.TextRight, TextWrap: ui.WrapNone}, []string{"abcdefghij", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.style.Width, tc.style.Height = ui.Cells(10), ui.Cells(2)
			h := utils.Render(t, ui.Text(tc.text, tc.style), utils.WithSize(12, 2))
			if got := paintRows(h); !slices.Equal(got, tc.want) {
				t.Fatalf("rows %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTextStyleReachesEveryCellOfTheText(t *testing.T) {
	fg, ul := ui.RGB(10, 200, 10), ui.RGB(200, 10, 10)
	attrs := ui.AttrBold | ui.AttrItalic | ui.AttrUnderline
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.Text("ab世", ui.Style{FG: fg, Attrs: attrs, UnderlineColor: ul, LinkURL: "https://example.com"}),
		ui.Text("cd"),
	), utils.WithSize(6, 2))
	vt := utils.NewVT(6, 2)
	vt.Feed(h.Terminal().TakeOutput())
	for x := range 4 {
		if c := h.Screen().At(x, 0); c.FG != fg || c.Attrs != attrs || c.UnderlineColor != ul {
			t.Fatalf("styled cell %d has fg %v attrs %b underline %v", x, c.FG, c.Attrs, c.UnderlineColor)
		}
		if got := vt.At(x, 0).Link; got != "https://example.com" {
			t.Fatalf("styled cell %d links to %q", x, got)
		}
	}
	for x := range 2 {
		if c := h.Screen().At(x, 1); c.FG != ui.DefaultColor || c.Attrs != 0 || vt.At(x, 1).Link != "" {
			t.Fatalf("unstyled cell %d has fg %v attrs %b link %q, want the default foreground and nothing else", x, c.FG, c.Attrs, vt.At(x, 1).Link)
		}
	}
}

func TestGradientTextBlendsFromTheFirstToTheLastColor(t *testing.T) {
	from, to := ui.RGB(255, 0, 0), ui.RGB(0, 0, 255)
	h := utils.Render(t, ui.Text("abcde", ui.Style{Width: ui.Cells(10), TextAlign: ui.TextRight, GradientFrom: from, GradientTo: to}), utils.WithSize(10, 1))
	if got := paintRows(h)[0]; got != "     abcde" {
		t.Fatalf("row %q", got)
	}
	for i := range 5 {
		if got, want := h.Screen().At(5+i, 0).FG, from.Lerp(to, float64(i)/4); got != want {
			t.Fatalf("glyph %d has foreground %v, want %v", i, got, want)
		}
	}
}

func TestGradientTextKeepsLinkAndUnderlineColor(t *testing.T) {
	ul := ui.RGB(9, 8, 7)
	h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(2)}},
		ui.Text("link", ui.Style{
			GradientFrom: ui.RGB(255, 0, 0), GradientTo: ui.RGB(0, 0, 255),
			Attrs: ui.AttrUnderline, UnderlineColor: ul, LinkURL: "https://example.com",
		}),
	), utils.WithSize(10, 2))
	vt := utils.NewVT(10, 2)
	vt.Feed(h.Terminal().TakeOutput())
	for x, want := range []string{"l", "i", "n", "k"} {
		c := vt.At(x, 0)
		if c.Str != want || c.Link != "https://example.com" {
			t.Fatalf("cell %d shows %q linking to %q, want %q linking to https://example.com", x, c.Str, c.Link, want)
		}
		if c.UL != (utils.VTColor{Kind: 1, R: 9, G: 8, B: 7}) || c.Attrs&ui.AttrUnderline == 0 {
			t.Fatalf("cell %d of gradient text has underline %b in %+v, want underlined in %v", x, c.Attrs, c.UL, ul)
		}
	}
	if first, last := vt.At(0, 0).FG, vt.At(3, 0).FG; first == last {
		t.Fatalf("the text is not painted as a gradient (%+v .. %+v)", first, last)
	}
}

func TestTextThatDoesNotFitItsBoxIsCutAndReportedTruncated(t *testing.T) {
	for _, tc := range []struct {
		name      string
		text      string
		w, h      int
		wrap      ui.TextWrap
		want      []string
		truncated bool
	}{
		{"text that fits", "abc", 5, 1, ui.WrapWord, []string{"abc"}, false},
		{"lines past the bottom end on an ellipsis", "line1\nline2\nline3", 8, 2, ui.WrapWord, []string{"line1", "line2…"}, true},
		{"wrapped words past the bottom end on an ellipsis", "one two three four", 9, 2, ui.WrapWord, []string{"one two", "three…"}, true},
		{"a one-column box shows only the ellipsis", "ab\ncd", 1, 1, ui.WrapWord, []string{"…"}, true},
		{"WrapTruncate ends a long line on an ellipsis", "abcdefghij", 5, 1, ui.WrapTruncate, []string{"abcd…"}, true},
		{"WrapTruncate cuts each long line", "abcdefgh\nxy", 5, 2, ui.WrapTruncate, []string{"abcd…", "xy"}, true},
		{"WrapNone clips a long line at the edge", "abcdefghij", 5, 1, ui.WrapNone, []string{"abcde"}, true},
		{"WrapNone clips lines past the bottom", "line1\nline2\nline3", 8, 2, ui.WrapNone, []string{"line1", "line2"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := &ui.Ref[*ui.HostNode]{}
			text := ui.TextProps(tc.text, ui.Props{Ref: ref, Style: ui.Style{Width: ui.Cells(tc.w), Height: ui.Cells(tc.h), TextWrap: tc.wrap}})
			h := utils.Render(t, text, utils.WithSize(tc.w+2, tc.h+1))
			if got, want := paintRows(h), append(tc.want, ""); !slices.Equal(got, want) {
				t.Fatalf("rows %q, want %q", got, want)
			}
			if got := ref.Current.Truncated(); got != tc.truncated {
				t.Fatalf("Truncated() = %v, want %v", got, tc.truncated)
			}
		})
	}
}

func TestTextWhoseLastVisibleLineFillsTheBoxStillEndsOnAnEllipsis(t *testing.T) {
	h := utils.Render(t, ui.Text("line1\nline2\nline3", ui.Style{Width: ui.Cells(5), Height: ui.Cells(2)}), utils.WithSize(5, 2))
	if got, want := paintRows(h), []string{"line1", "line…"}; !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}
}

func TestTruncatedFollowsTheLatestPaint(t *testing.T) {
	ref := &ui.Ref[*ui.HostNode]{}
	text := func(s string) ui.Node {
		return ui.TextProps(s, ui.Props{Ref: ref, Style: ui.Style{Width: ui.Cells(5), TextWrap: ui.WrapTruncate}})
	}
	h := utils.Render(t, text("abcdefgh"), utils.WithSize(8, 1))
	if !ref.Current.Truncated() {
		t.Fatal("text wider than its box is not reported truncated")
	}
	h.ReRender(text("abc"))
	if ref.Current.Truncated() {
		t.Fatal("text that now fits is still reported truncated")
	}
}

func TestTextWrapModesBreakLongLines(t *testing.T) {
	for _, tc := range []struct {
		wrap ui.TextWrap
		want []string
	}{
		{ui.WrapWord, []string{"hello", "wide", "world"}},
		{ui.WrapChar, []string{"hello", "wide w", "orld"}},
	} {
		h := utils.Render(t, ui.Text("hello wide world", ui.Style{Width: ui.Cells(6), TextWrap: tc.wrap}), utils.WithSize(8, 3))
		if got := paintRows(h); !slices.Equal(got, tc.want) {
			t.Errorf("wrap mode %d: rows %q, want %q", tc.wrap, got, tc.want)
		}
	}
}

func TestBoxBackgroundFillsItsWholeRectIncludingPadding(t *testing.T) {
	bg := ui.RGB(0, 0, 200)
	h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(3), BG: bg, Padding: ui.Pad(1)}},
		ui.Text("x"),
	), utils.WithSize(8, 4))
	if got, want := paintRows(h), []string{"", " x", "", ""}; !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}
	canvas := h.Root().Theme().Canvas
	for y := range 4 {
		for x := range 8 {
			want := canvas
			if x < 6 && y < 3 {
				want = bg
			}
			if got := h.Screen().At(x, y).BG; got != want {
				t.Fatalf("cell (%d,%d) has background %v, want %v", x, y, got, want)
			}
		}
	}
}

func TestBoxBorderTakesItsColorFromBorderColorThenFG(t *testing.T) {
	green, red := ui.RGB(0, 200, 0), ui.RGB(200, 0, 0)
	for _, tc := range []struct {
		name            string
		style           ui.Style
		edgeFG, titleFG ui.Color
	}{
		{"neither set", ui.Style{}, ui.DefaultColor, ui.DefaultColor},
		{"FG only", ui.Style{FG: green}, green, green},
		{"BorderColor only", ui.Style{BorderColor: red}, red, red},
		{"both", ui.Style{BorderColor: red, FG: green}, red, green},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.style.Width, tc.style.Height = ui.Cells(10), ui.Cells(3)
			tc.style.Border, tc.style.BorderTitle = ui.BorderRounded, "Hi"
			h := utils.Render(t, ui.Box(ui.Props{Style: tc.style}), utils.WithSize(10, 3))
			if got, want := paintRows(h), []string{"╭─ Hi ───╮", "│        │", "╰────────╯"}; !slices.Equal(got, want) {
				t.Fatalf("rows %q, want %q", got, want)
			}
			if got := h.Screen().At(0, 1).FG; got != tc.edgeFG {
				t.Fatalf("border has foreground %v, want %v", got, tc.edgeFG)
			}
			if got := h.Screen().At(3, 0).FG; got != tc.titleFG {
				t.Fatalf("title has foreground %v, want %v", got, tc.titleFG)
			}
		})
	}
}

func TestBoxBorderDrawsTheChosenSidesAndTitleAlignment(t *testing.T) {
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(3), Border: ui.BorderSingle, BorderTitle: "Hi", BorderTitleAlign: ui.TextRight}}),
		ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(3), Border: ui.BorderDouble, BorderSides: ui.BorderTop | ui.BorderBottom}},
			ui.Text("inside"),
		),
	), utils.WithSize(10, 6))
	want := []string{"┌─── Hi ─┐", "│        │", "└────────┘", "══════════", "inside", "══════════"}
	if got := paintRows(h); !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}
}

func TestOverflowHiddenAndScrollClipChildrenToTheContentBox(t *testing.T) {
	for _, tc := range []struct {
		overflow ui.Overflow
		want     string
	}{
		{ui.OverflowHidden, "│abcd│"},
		{ui.OverflowScroll, "│abcd│"},
		{ui.OverflowVisible, "│abcdefghij"},
	} {
		h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(3), Border: ui.BorderSingle, Overflow: tc.overflow}},
			ui.Text("abcdefghij", ui.Style{Width: ui.Cells(10), NoShrink: true, TextWrap: ui.WrapNone}),
		), utils.WithSize(16, 3))
		if got := paintRows(h)[1]; got != tc.want {
			t.Errorf("overflow %d: row %q, want %q", tc.overflow, got, tc.want)
		}
	}
}

func TestScrollOffsetsShiftTheChildrenOfAScrollport(t *testing.T) {
	rows := []ui.Node{ui.Text("r0"), ui.Text("r1"), ui.Text("r2"), ui.Text("r3")}
	for _, tc := range []struct {
		name string
		el   ui.Node
		want []string
	}{
		{"unscrolled", ui.Col(ui.Props{Style: ui.Style{Width: ui.Cells(5), Height: ui.Cells(2), Overflow: ui.OverflowScroll}}, rows...), []string{"r0", "r1", ""}},
		{"ScrollY", ui.Col(ui.Props{ScrollY: 1, Style: ui.Style{Width: ui.Cells(5), Height: ui.Cells(2), Overflow: ui.OverflowScroll}}, rows...), []string{"r1", "r2", ""}},
		{"ScrollX", ui.Row(ui.Props{ScrollX: 2, Style: ui.Style{Width: ui.Cells(5), Height: ui.Cells(1), Overflow: ui.OverflowScroll}},
			ui.Text("abcdefgh", ui.Style{Width: ui.Cells(8), NoShrink: true}),
		), []string{"cdefg", "", ""}},
	} {
		h := utils.Render(t, tc.el, utils.WithSize(8, 3))
		if got := paintRows(h); !slices.Equal(got, tc.want) {
			t.Errorf("%s: rows %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestTranslucentBackgroundsBlendOverWhatIsBehindThem(t *testing.T) {
	outer, mid, inner := ui.RGB(0, 0, 200), ui.RGBA(200, 0, 0, 128), ui.RGBA(0, 200, 0, 100)
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(3), BG: outer}},
			ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(2), BG: mid}},
				ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(2), Height: ui.Cells(1), BG: inner}}),
			),
		),
		ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(2), Height: ui.Cells(1), BG: mid}}),
	), utils.WithSize(6, 4))
	canvas := h.Root().Theme().Canvas
	for _, tc := range []struct {
		x, y int
		want ui.Color
	}{
		{0, 0, inner.BlendOver(mid.BlendOver(outer))},
		{3, 1, mid.BlendOver(outer)},
		{5, 2, outer},
		{0, 3, mid.BlendOver(canvas)},
	} {
		if got := h.Screen().At(tc.x, tc.y).BG; got != tc.want {
			t.Errorf("cell (%d,%d) has background %v, want %v", tc.x, tc.y, got, tc.want)
		}
	}
}

func TestShadowTintsTheCellsBelowAndRightOfTheBox(t *testing.T) {
	ink := ui.RGB(200, 200, 200)
	for _, tc := range []struct {
		name  string
		color ui.Color
		want  ui.Color
	}{
		{"default shadow color", ui.NoColor, ui.RGBA(0, 0, 0, 140)},
		{"ShadowColor", ui.RGBA(0, 0, 255, 90), ui.RGBA(0, 0, 255, 90)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := make([]ui.Node, 5)
			for i := range lines {
				lines[i] = ui.Text("abcdef", ui.Style{FG: ink})
			}
			lines = append(lines, ui.Box(ui.Props{Style: ui.Style{
				Position: ui.PositionAbsolute, Left: ui.Int(1), Top: ui.Int(1), Width: ui.Cells(3), Height: ui.Cells(2),
				BG: ui.RGB(90, 0, 0), Shadow: true, ShadowColor: tc.color,
			}}))
			h := utils.Render(t, ui.Col(ui.Props{}, lines...), utils.WithSize(6, 5))
			canvas := h.Root().Theme().Canvas
			for _, p := range [][2]int{{4, 2}, {4, 3}, {2, 3}, {3, 3}} {
				want := ui.Cell{Rune: rune('a' + p[0]), Width: 1, FG: tc.want.BlendOver(ink), BG: tc.want.BlendOver(canvas)}
				if got := h.Screen().At(p[0], p[1]); !got.Equal(want) {
					t.Fatalf("shadowed cell %v = %+v, want %+v", p, got, want)
				}
			}
			for _, p := range [][2]int{{4, 1}, {1, 3}, {5, 2}, {4, 4}} {
				if got := h.Screen().At(p[0], p[1]); got.BG != canvas || got.FG != ink {
					t.Fatalf("cell %v outside the shadow = %+v", p, got)
				}
			}
		})
	}
}

func TestTheThemeCanvasIsTheBackgroundOfEmptyCells(t *testing.T) {
	h := utils.Render(t, ui.Text("x"), utils.WithSize(4, 2))
	if got := h.Screen().At(3, 1).BG; got != ui.TokyoNight.Canvas {
		t.Fatalf("an empty cell has background %v, want the theme canvas %v", got, ui.TokyoNight.Canvas)
	}
	h.Root().SetTheme(&ui.Nord)
	h.Flush()
	if got := h.Screen().At(3, 1).BG; got != ui.Nord.Canvas {
		t.Fatalf("after SetTheme an empty cell has background %v, want %v", got, ui.Nord.Canvas)
	}

	inline := utils.Render(t, ui.Text("x"), utils.WithSize(4, 2), utils.WithRootOptions(ui.WithInlineMode()))
	if got := inline.Screen().At(3, 0).BG; got != ui.DefaultColor {
		t.Fatalf("inline, an empty cell has background %v, want the terminal default", got)
	}
}

func TestCursorRequestPlacesTheTerminalCursor(t *testing.T) {
	cursorText := func(req ui.CursorRequest, st ui.Style) ui.Node {
		return ui.TextProps("hello", ui.Props{Cursor: req, Style: st})
	}
	bar := ui.CursorRequest{Active: true, X: 2, Shape: ui.CursorBar}
	for _, tc := range []struct {
		name    string
		el      ui.Node
		visible bool
		x, y    int
		shape   int
	}{
		{"a bar", ui.Col(ui.Props{}, ui.Text("above"), cursorText(bar, ui.Style{})), true, 2, 1, 6},
		{"an underline", cursorText(ui.CursorRequest{Active: true, X: 1, Shape: ui.CursorUnderline}, ui.Style{}), true, 1, 0, 4},
		{"a block", cursorText(ui.CursorRequest{Active: true, X: 4, Shape: ui.CursorBlock}, ui.Style{}), true, 4, 0, 2},
		{"relative to the content box", ui.Box(ui.Props{
			Cursor: ui.CursorRequest{Active: true, X: 1, Y: 1, Shape: ui.CursorBar},
			Style:  ui.Style{Width: ui.Cells(8), Height: ui.Cells(6), Border: ui.BorderSingle, Padding: ui.Pad(1)},
		}), true, 3, 3, 6},
		{"inside a layer", ui.Box(ui.Props{Style: ui.Style{
			Position: ui.PositionAbsolute, Left: ui.Int(3), Top: ui.Int(2), Width: ui.Cells(6), Height: ui.Cells(2), Layer: true,
		}}, cursorText(bar, ui.Style{})), true, 5, 2, 6},
		{"inactive", cursorText(ui.CursorRequest{X: 2, Shape: ui.CursorBar}, ui.Style{}), false, 0, 0, 0},
		{"outside the content box", cursorText(ui.CursorRequest{Active: true, X: 5, Shape: ui.CursorBar}, ui.Style{Width: ui.Cells(5)}), false, 0, 0, 0},
		{"scrolled out of view", ui.Col(ui.Props{ScrollY: 2, Style: ui.Style{Height: ui.Cells(2), Overflow: ui.OverflowScroll}},
			cursorText(bar, ui.Style{}), ui.Text("r1"), ui.Text("r2"), ui.Text("r3"),
		), false, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := utils.Render(t, tc.el, utils.WithSize(12, 6))
			vt := utils.NewVT(12, 6)
			vt.Feed(h.Terminal().TakeOutput())
			if vt.CursorVisible != tc.visible {
				t.Fatalf("cursor visible = %v, want %v", vt.CursorVisible, tc.visible)
			}
			if tc.visible && (vt.X != tc.x || vt.Y != tc.y || vt.CursorShape != tc.shape) {
				t.Fatalf("cursor at (%d,%d) shape %d, want (%d,%d) shape %d", vt.X, vt.Y, vt.CursorShape, tc.x, tc.y, tc.shape)
			}
		})
	}
}

func TestALayerPaintsTheSameCellsAsAPlainBox(t *testing.T) {
	scene := func(layer bool) ui.Node {
		content := make([]ui.Node, 0, 12)
		for i := range 10 {
			content = append(content, ui.Text(strings.Repeat(fmt.Sprintf("row %d ", i), 5), ui.Style{FG: ui.RGB(150, 160, 170)}))
		}
		window := func(left int, title string) ui.Node {
			return ui.Box(ui.Props{Style: ui.Style{
				Position: ui.PositionAbsolute, Left: ui.Int(left), Top: ui.Int(1), Width: ui.Cells(14), Height: ui.Cells(6),
				BG: ui.RGB(30, 40, 50), Border: ui.BorderRounded, BorderTitle: title, Shadow: true, Layer: layer,
			}},
				ui.Text("inside 世界", ui.Style{FG: ui.RGB(250, 250, 0)}),
				ui.Box(ui.Props{Style: ui.Style{Height: ui.Cells(1), BG: ui.RGBA(200, 0, 0, 100)}}, ui.Text("tinted")),
				ui.Text("a long line clipped by the border", ui.Style{TextWrap: ui.WrapNone}),
			)
		}
		content = append(content, window(2, "In tree"), ui.Portal(ui.PortalProps{}, window(14, "In portal")))
		return ui.Col(ui.Props{}, content...)
	}
	plain := utils.Render(t, scene(false), utils.WithSize(32, 10))
	layered := utils.Render(t, scene(true), utils.WithSize(32, 10))
	if d := paintScreenDiff(layered.Screen(), plain.Screen()); d != "" {
		t.Fatalf("layered windows differ from plain ones: %s\nlayered:\n%s\nplain:\n%s", d, layered.PlainText(), plain.PlainText())
	}
}

func TestPortalPaintsATranslucentWindowOverTheContent(t *testing.T) {
	ink, glass, shade := ui.RGB(200, 200, 200), ui.RGBA(20, 30, 60, 180), ui.RGBA(0, 0, 0, 140)
	lines := make([]ui.Node, 0, 6)
	for range 5 {
		lines = append(lines, ui.Text("abcdefgh", ui.Style{FG: ink}))
	}
	lines = append(lines, ui.Portal(ui.PortalProps{}, ui.Box(ui.Props{Style: ui.Style{
		Position: ui.PositionAbsolute, Left: ui.Int(1), Top: ui.Int(1), Width: ui.Cells(5), Height: ui.Cells(3),
		BG: glass, Border: ui.BorderSingle, Shadow: true,
	}})))
	h := utils.Render(t, ui.Col(ui.Props{}, lines...), utils.WithSize(8, 5))
	canvas := h.Root().Theme().Canvas

	want := []string{"abcdefgh", "a┌───┐gh", "a│cde│gh", "a└───┘gh", "abcdefgh"}
	if got := paintRows(h); !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}
	for _, tc := range []struct {
		what string
		x, y int
		want ui.Cell
	}{
		{"content under the window", 3, 2, ui.Cell{Rune: 'd', Width: 1, FG: glass.BlendOver(ink), BG: glass.BlendOver(canvas)}},
		{"the window border", 1, 1, ui.Cell{Rune: '┌', Width: 1, FG: ui.DefaultColor, BG: glass.BlendOver(canvas)}},
		{"content under the right shadow", 6, 3, ui.Cell{Rune: 'g', Width: 1, FG: shade.BlendOver(ink), BG: shade.BlendOver(canvas)}},
		{"content under the bottom shadow", 2, 4, ui.Cell{Rune: 'c', Width: 1, FG: shade.BlendOver(ink), BG: shade.BlendOver(canvas)}},
		{"content beside the window", 6, 1, ui.Cell{Rune: 'g', Width: 1, FG: ink, BG: canvas}},
	} {
		if got := h.Screen().At(tc.x, tc.y); !got.Equal(tc.want) {
			t.Errorf("%s (%d,%d) = %+v, want %+v", tc.what, tc.x, tc.y, got, tc.want)
		}
	}
}

func TestPortalsPaintInZIndexOrderThenTreeOrder(t *testing.T) {
	window := func(glyph string, left int) ui.Node {
		return ui.Box(ui.Props{Style: ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(left), Width: ui.Cells(3), Height: ui.Cells(1), BG: ui.RGB(1, 1, 1)}},
			ui.Text(strings.Repeat(glyph, 3)),
		)
	}
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.Portal(ui.PortalProps{ZIndex: 5}, window("A", 0)),
		ui.Portal(ui.PortalProps{ZIndex: 3}, window("B", 1)),
		ui.Portal(ui.PortalProps{ZIndex: 3}, window("C", 2)),
	), utils.WithSize(6, 1))
	if got := paintRows(h)[0]; got != "AAACC" {
		t.Fatalf("row %q, want %q: the ZIndex 5 portal on top, then the later of the two ZIndex 3 portals", got, "AAACC")
	}
}

func TestSiblingsPaintInZIndexOrderAndTheTopMostTakesTheClick(t *testing.T) {
	for _, n := range []int{3, 16, 17, 40, 200} {
		t.Run(fmt.Sprint(n, " children"), func(t *testing.T) {
			zs := make([]int, n)
			for i := range zs {
				zs[i] = (i*5)%3 - 1
			}
			order, top, clicked := paintStacking(t, zs, -1)
			want := make([]int, n)
			for i := range want {
				want[i] = i
			}
			slices.SortStableFunc(want, func(a, b int) int { return cmp.Compare(zs[a], zs[b]) })
			if !slices.Equal(order, want) {
				t.Fatalf("paint order %v, want siblings by z-index and in tree order within one z-index: %v", order, want)
			}
			if last := want[n-1]; top != last || !slices.Equal(clicked, []int{last}) {
				t.Fatalf("the visible sibling is %d and the click hit %v, want %d for both", top, clicked, last)
			}
		})
	}
}

func TestZIndexAtTheIntegerLimitsOrdersSiblings(t *testing.T) {
	order, top, clicked := paintStacking(t, []int{math.MaxInt, 0, math.MinInt, 1, -1}, -1)
	if want := []int{2, 4, 1, 3, 0}; !slices.Equal(order, want) {
		t.Fatalf("paint order %v, want %v (MinInt first, MaxInt last)", order, want)
	}
	if top != 0 || !slices.Equal(clicked, []int{0}) {
		t.Fatalf("the visible sibling is %d and the click hit %v, want the MaxInt sibling 0", top, clicked)
	}
}

func TestStickyChildPaintsAboveItsSiblingsOfTheSameZIndex(t *testing.T) {
	order, top, clicked := paintStacking(t, []int{0, 0, 0}, 0)
	if want := []int{1, 2, 0}; !slices.Equal(order, want) {
		t.Fatalf("paint order %v, want the sticky sibling 0 last: %v", order, want)
	}
	if top != 0 || !slices.Equal(clicked, []int{0}) {
		t.Fatalf("the visible sibling is %d and the click hit %v, want the sticky sibling 0", top, clicked)
	}

	order, top, _ = paintStacking(t, []int{0, 1, 0}, 0)
	if want := []int{2, 0, 1}; !slices.Equal(order, want) || top != 1 {
		t.Fatalf("paint order %v with sibling %d on top, want %v: a higher z-index beats sticky", order, top, want)
	}
}

func TestOverflowTooltipIsATitledBoxBelowTheTextInTheThemesOverlayColors(t *testing.T) {
	h := utils.Render(t, ui.Text("abcdefghijklmnop", ui.Style{Width: ui.Cells(5), TextWrap: ui.WrapTruncate}), utils.WithSize(30, 6))
	h.MoveMouse(1, 0)
	h.Advance(time.Second)
	want := []string{"abcd…", " ╭─ Full Text ──────╮", " │ abcdefghijklmnop │", " ╰──────────────────╯", "", ""}
	if got := paintRows(h); !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}

	th, canvas := h.Root().Theme(), h.Root().Theme().Canvas
	for _, tc := range []struct {
		what   string
		x, y   int
		fg, bg ui.Color
	}{
		{"border", 1, 2, th.BorderFocused, th.SurfaceOverlay},
		{"title", 4, 1, th.Accent, th.SurfaceOverlay},
		{"text", 3, 2, th.TextPrimary, th.SurfaceOverlay},
		{"shadow", 21, 3, th.Shadow.BlendOver(ui.DefaultColor), th.Shadow.BlendOver(canvas)},
	} {
		if c := h.Screen().At(tc.x, tc.y); c.FG != tc.fg || c.BG != tc.bg {
			t.Errorf("tooltip %s (%d,%d) has fg %v bg %v, want fg %v bg %v", tc.what, tc.x, tc.y, c.FG, c.BG, tc.fg, tc.bg)
		}
	}
}

func TestOverflowTooltipClampsItsLinesToATinyTerminal(t *testing.T) {
	h := utils.Render(t, ui.Text("line1\nline2\nline3\nline4\nline5", ui.Style{Width: ui.Cells(4), Height: ui.Cells(1), TextWrap: ui.WrapNone}), utils.WithSize(14, 5))
	h.MoveMouse(0, 0)
	h.Advance(200 * time.Millisecond)
	want := []string{"line", " ╭ Full Tex…╮", " │ line1…   │", " ╰──────────╯", ""}
	if got := paintRows(h); !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}
}

func TestOverflowTooltipOpensAboveTextAtTheBottomRightAndStaysOnScreen(t *testing.T) {
	h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(24), Top: ui.Int(7)}},
		ui.Text("abcdefghij", ui.Style{Width: ui.Cells(5), TextWrap: ui.WrapTruncate}),
	), utils.WithSize(30, 8))
	h.MoveMouse(25, 7)
	h.Advance(200 * time.Millisecond)
	rows := paintRows(h)
	want := []string{"              ╭─ Full Text ─╮", "              │ abcdefghij  │", "              ╰─────────────╯"}
	if got := rows[4:7]; !slices.Equal(got, want) {
		t.Fatalf("rows 4-6 %q, want %q; screen:\n%s", got, want, h.PlainText())
	}
	if got := rows[7]; got != "                        abcd…" {
		t.Fatalf("the hovered text row is %q", got)
	}
}

func TestNoOverflowTooltipForBlankTextOrATinyTerminal(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		wrap ui.TextWrap
		w, h int
	}{
		{"blank text", "          ", ui.WrapNone, 30, 6},
		{"a terminal narrower than 10 columns", "abcdefghij", ui.WrapTruncate, 9, 6},
		{"a terminal shorter than 4 rows", "abcdefghij", ui.WrapTruncate, 30, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := utils.Render(t, ui.Text(tc.text, ui.Style{Width: ui.Cells(3), TextWrap: tc.wrap}), utils.WithSize(tc.w, tc.h))
			before := h.PlainText()
			h.MoveMouse(1, 0)
			h.Advance(time.Second)
			if got := h.PlainText(); got != before {
				t.Fatalf("hovering opened a tooltip:\n%s", got)
			}
		})
	}
}

func TestPortalContentCutsTheImageBeneathItOnlyWhereItDraws(t *testing.T) {
	at := func(st ui.Style) ui.Style {
		st.Position, st.Left, st.Top, st.Width, st.Height = ui.PositionAbsolute, ui.Int(4), ui.Int(2), ui.Cells(10), ui.Cells(4)
		return st
	}
	var asked []ui.Rect
	occlude := func(inset int) func(*ui.Buffer, ui.Rect) ui.Rect {
		return func(_ *ui.Buffer, r ui.Rect) ui.Rect {
			asked = append(asked, r)
			if inset < 0 {
				return ui.Rect{}
			}
			return r.InsetAll(inset)
		}
	}
	noop := func(*ui.Buffer, ui.Rect) {}
	for _, tc := range []struct {
		name    string
		overlay ui.Node
		cut     [][2]int
		kept    [][2]int
		asks    bool
	}{
		{"a canvas cuts its whole rect", ui.Canvas(noop, ui.Props{Style: at(ui.Style{})}),
			[][2]int{{4, 2}, {8, 3}, {13, 5}}, [][2]int{{0, 0}, {3, 2}, {14, 2}, {19, 7}}, false},
		{"a canvas that reports its interior keeps the image under its margin", ui.Canvas(noop, ui.Props{CanvasOcclude: occlude(1), Style: at(ui.Style{})}),
			[][2]int{{5, 3}, {8, 3}, {12, 4}}, [][2]int{{4, 2}, {13, 5}, {8, 2}, {0, 0}}, true},
		{"a canvas that reports nothing keeps the whole image", ui.Canvas(noop, ui.Props{CanvasOcclude: occlude(-1), Style: at(ui.Style{})}),
			nil, [][2]int{{4, 2}, {8, 3}, {13, 5}, {0, 0}, {19, 7}}, true},
		{"an opaque box cuts its whole rect", ui.Box(ui.Props{Style: at(ui.Style{BG: ui.RGB(1, 1, 1)})}),
			[][2]int{{4, 2}, {8, 3}, {13, 5}}, [][2]int{{3, 2}, {14, 5}}, false},
		{"text cuts its rect", ui.Box(ui.Props{Style: at(ui.Style{})}, ui.Text("hello", ui.Style{Width: ui.Cells(5)})),
			[][2]int{{4, 2}, {8, 2}}, [][2]int{{9, 2}, {4, 3}, {8, 3}}, false},
		{"a hollow bordered box cuts only its border", ui.Box(ui.Props{Style: at(ui.Style{Border: ui.BorderSingle})}),
			[][2]int{{4, 2}, {8, 2}, {4, 4}, {13, 3}, {8, 5}}, [][2]int{{5, 3}, {8, 4}, {12, 4}}, false},
		{"an empty transparent box cuts nothing", ui.Box(ui.Props{Style: at(ui.Style{})}),
			nil, [][2]int{{4, 2}, {8, 3}, {13, 5}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked = nil
			covered := paintImageCover(t, ui.Portal(ui.PortalProps{}, tc.overlay))
			for _, p := range tc.cut {
				if covered(p[0], p[1]) {
					t.Errorf("the image still shows at %v under the overlay", p)
				}
			}
			for _, p := range tc.kept {
				if !covered(p[0], p[1]) {
					t.Errorf("the image was cut at %v where the overlay draws nothing", p)
				}
			}
			if want := []ui.Rect{{X: 4, Y: 2, W: 10, H: 4}}; tc.asks && !slices.Equal(asked, want) {
				t.Errorf("CanvasOcclude was asked about %v, want once about the canvas rect %v", asked, want)
			}
		})
	}
}

func TestAFloatingWindowWithAnImageRestoresTheContentItUncovers(t *testing.T) {
	caps := ui.Capabilities{ColorProfile: ui.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 2, CellHeightPx: 2}
	img := ui.NewPixelBuffer(12, 6)
	img.Clear(ui.RGB(0, 200, 100))
	scene := func(left int) ui.Node {
		rows := make([]ui.Node, 0, 7)
		for i := range 6 {
			rows = append(rows, ui.Text(fmt.Sprintf("content row %d", i), ui.Style{FG: ui.RGB(150, 160, 170)}))
		}
		rows = append(rows, ui.Portal(ui.PortalProps{}, ui.Box(ui.Props{Style: ui.Style{
			Position: ui.PositionAbsolute, Left: ui.Int(left), Top: ui.Int(1), Width: ui.Cells(6), Height: ui.Cells(3), BG: ui.RGB(30, 30, 30),
		}}, ui.Canvas(func(buf *ui.Buffer, r ui.Rect) { buf.DrawImage(r, img, ui.GraphicsKitty) }, ui.Props{Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(3)}}))))
		return ui.Col(ui.Props{}, rows...)
	}
	var moveTo func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		left, setLeft := ui.UseState(c, 2)
		moveTo = setLeft
		return scene(left)
	})
	h := utils.Render(t, app(), utils.WithSize(20, 6), utils.WithCapabilities(caps))
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	sim.CellWidthPx, sim.CellHeightPx = 2, 2
	sim.Consume(t, "start", h.Terminal().TakeOutput())

	for _, left := range []int{10, 4, 13} {
		moveTo(left)
		h.Flush()
		sim.Consume(t, fmt.Sprint("move to ", left), h.Terminal().TakeOutput())
		fresh := utils.Render(t, scene(left), utils.WithSize(20, 6), utils.WithCapabilities(caps))
		if d := paintScreenDiff(h.Screen(), fresh.Screen()); d != "" {
			t.Fatalf("after moving to column %d the screen differs from a fresh mount: %s\nscreen:\n%s\nfresh:\n%s", left, d, h.PlainText(), fresh.PlainText())
		}
		if pls := sim.Placements(); len(pls) != 1 || pls[0].Rect != (ui.Rect{X: left, Y: 1, W: 6, H: 3}) {
			t.Fatalf("after moving to column %d the terminal shows the image at %+v", left, pls)
		}
	}
}

// paintRows returns the rows of the screen without trailing blanks.
func paintRows(h *utils.Harness) []string {
	rows := strings.Split(h.PlainText(), "\n")
	for i, r := range rows {
		rows[i] = strings.TrimRight(r, " ")
	}
	return rows
}

// paintScreenDiff describes the first cell where got and want differ, or returns "".
func paintScreenDiff(got, want *ui.Buffer) string {
	if got.Width != want.Width || got.Height != want.Height {
		return fmt.Sprintf("size %dx%d, want %dx%d", got.Width, got.Height, want.Width, want.Height)
	}
	for i := range want.Cells {
		if a, b := got.Cells[i], want.Cells[i]; !a.Equal(b) {
			return fmt.Sprintf("cell (%d,%d) is %+v, want %+v", i%want.Width, i/want.Width, a, b)
		}
	}
	return ""
}

// paintStacking renders siblings that all cover cell (0,0), one per z-index in zs (the sibling at
// index sticky, if any, is position: sticky instead of absolute). It returns the order their
// canvases were painted in, the sibling left visible at (0,0), and the siblings a click there hit.
func paintStacking(t *testing.T, zs []int, sticky int) (order []int, top int, clicked []int) {
	t.Helper()
	glyph := func(i int) rune { return rune(0x100 + i) }
	siblings := make([]ui.Node, len(zs))
	for i, z := range zs {
		st := ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(0), Top: ui.Int(0), Width: ui.Cells(1), Height: ui.Cells(1), ZIndex: z}
		if i == sticky {
			st.Position, st.Left = ui.PositionSticky, ui.OptInt{}
		}
		siblings[i] = ui.Canvas(func(buf *ui.Buffer, r ui.Rect) {
			order = append(order, i)
			buf.SetCell(r.X, r.Y, ui.Cell{Rune: glyph(i), Width: 1, FG: ui.DefaultColor, BG: ui.DefaultColor})
		}, ui.Props{Style: st, OnClick: func(*ui.MouseEvent) { clicked = append(clicked, i) }})
	}
	h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(2)}}, siblings...), utils.WithSize(4, 2))
	top = int(h.Screen().At(0, 0).Rune - glyph(0))
	h.Click(0, 0)
	return order, top, clicked
}

// paintImageCover renders a Kitty image filling a 20x8 terminal beneath overlay and reports
// which cells the terminal still shows the image in.
func paintImageCover(t *testing.T, overlay ui.Node) func(x, y int) bool {
	t.Helper()
	img := ui.NewPixelBuffer(40, 16)
	img.Clear(ui.RGB(0, 200, 100))
	h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(8)}},
		ui.Canvas(func(buf *ui.Buffer, r ui.Rect) { buf.DrawImageWithID(11, r, img, ui.GraphicsKitty) },
			ui.Props{Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(8)}}),
		overlay,
	), utils.WithSize(20, 8), utils.WithCapabilities(ui.Capabilities{ColorProfile: ui.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 2, CellHeightPx: 2}))
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	sim.CellWidthPx, sim.CellHeightPx = 2, 2
	sim.Consume(t, "first frame", h.Terminal().TakeOutput())
	pls := sim.Placements()
	return func(x, y int) bool {
		return slices.ContainsFunc(pls, func(p utils.KittySimPlacement) bool { return p.Rect.Contains(x, y) })
	}
}

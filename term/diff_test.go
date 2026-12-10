package term

import (
	"io"
	"math/rand"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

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

// TestDiffMatchesTerminalOnRandomFrames drives the renderer with random incremental frames
// built from every Buffer mutator (text with wide glyphs, graphemes, emoji, half blocks, links;
// opaque and translucent fills; layer Blit; BlitRect; clipped drawing; cursor changes) and
// checks after every frame that the modelled terminal shows exactly the back buffer and that the
// grid stays well formed.
func TestDiffMatchesTerminalOnRandomFrames(t *testing.T) {
	glyphs := []string{"a", "b", " ", "世", "界", "é", "é", "👍", "❤", "─", "▀", "x", "👨‍👩‍👧", "ｱ", "Z"}
	colors := []style.Color{style.Default, style.RGB(10, 20, 30), style.RGB(200, 0, 0), style.ANSI256(33), style.ANSI16(3), style.ANSI16(12)}
	attrsList := []style.TextAttr{0, style.AttrBold, style.AttrUnderline, style.AttrReverse, style.AttrDim | style.AttrItalic, style.AttrStrikethrough, style.AttrCurlyUnderline}
	for seed := int64(0); seed < 1000; seed++ {
		r := rand.New(rand.NewSource(seed))
		w, h := 3+r.Intn(14), 1+r.Intn(5)
		dr := NewDiffRenderer(w, h, style.ProfileTrueColor)
		vt := newTestVT(w, h)
		for frame := 0; frame < 12; frame++ {
			if frame == 0 || r.Intn(4) == 0 {
				dr.Back.Clear(colors[r.Intn(len(colors))])
			}
			n := r.Intn(w * h)
			for i := 0; i < n; i++ {
				x, y := r.Intn(w), r.Intn(h)
				op := r.Intn(9)
				checkWF := func() {
					for yy := 0; yy < h; yy++ {
						for xx := 0; xx < w; xx++ {
							c := dr.Back.Cells[yy*w+xx]
							if c.Width == 2 && (xx+1 >= w || dr.Back.Cells[yy*w+xx+1].Width != 0) || c.Width == 0 && (xx == 0 || dr.Back.Cells[yy*w+xx-1].Width != 2) {
								t.Fatalf("seed %d frame %d op %d at (%d,%d) left malformed cell (%d,%d) %+v", seed, frame, op, x, y, xx, yy, c)
							}
						}
					}
				}
				switch op {
				case 6:
					layer := NewBuffer(1+r.Intn(w), 1+r.Intn(h))
					layer.ClearTransparent()
					layer.DrawText(r.Intn(layer.Width), r.Intn(layer.Height), layer.Width, glyphs[r.Intn(len(glyphs))]+glyphs[r.Intn(len(glyphs))], colors[r.Intn(len(colors))], colors[1+r.Intn(len(colors)-1)], style.NoColor, 0, "")
					dr.Back.Blit(layer, x-1, y)
				case 7:
					src := NewBuffer(w, h)
					src.Clear(colors[1+r.Intn(len(colors)-1)])
					for k := 0; k < 4; k++ {
						src.DrawText(r.Intn(w), r.Intn(h), w, glyphs[r.Intn(len(glyphs))], colors[r.Intn(len(colors))], style.NoColor, style.NoColor, 0, "")
					}
					dr.Back.BlitRect(src, Rect{X: x, Y: y, W: 1 + r.Intn(4), H: 1})
				case 8:
					dr.Back.PushClip(Rect{X: x, Y: 0, W: 1 + r.Intn(3), H: h})
					dr.Back.DrawText(x-1, y, w, glyphs[r.Intn(len(glyphs))]+glyphs[r.Intn(len(glyphs))]+glyphs[r.Intn(len(glyphs))], colors[r.Intn(len(colors))], colors[r.Intn(len(colors))], style.NoColor, 0, "")
					dr.Back.FillRect(Rect{X: x - 1, Y: y, W: 3, H: 1}, style.RGBA(0, 0, 0, 100), 0)
					dr.Back.PopClip()
				case 0:
					dr.Back.FillRect(Rect{X: x, Y: y, W: 1 + r.Intn(4), H: 1 + r.Intn(2)}, colors[1+r.Intn(len(colors)-1)], ' ')
				case 1:
					dr.Back.DrawText(x, y, w, glyphs[r.Intn(len(glyphs))]+glyphs[r.Intn(len(glyphs))], colors[r.Intn(len(colors))], colors[r.Intn(len(colors))], colors[r.Intn(len(colors))], attrsList[r.Intn(len(attrsList))], []string{"", "", "https://a", "https://b"}[r.Intn(4)])
				default:
					g := glyphs[r.Intn(len(glyphs))]
					dr.Back.DrawText(x, y, w-x, g, colors[r.Intn(len(colors))], colors[r.Intn(len(colors))], style.NoColor, attrsList[r.Intn(len(attrsList))], "")
				}
				checkWF()
			}
			if r.Intn(3) == 0 {
				dr.Cursor = CursorState{X: r.Intn(w), Y: r.Intn(h), Visible: r.Intn(2) == 0}
			}
			out, _ := dr.DiffEncode(r.Intn(10) == 0)
			vt.feed(append([]byte(nil), out...))
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					want := dr.Back.Cells[y*w+x]
					if want.Width == 0 {
						continue
					}
					got := vt.at(x, y)
					if want.Rune == '▀' && want.Grapheme == "" {
						wt, wb := bufferHalves(want)
						gt, gb := screenHalves(got)
						if wt != gt || wb != gb {
							t.Fatalf("seed %d frame %d half block (%d,%d): screen %q %+v/%+v want %+v/%+v", seed, frame, x, y, got.s, gt, gb, wt, wb)
						}
						continue
					}
					if got.s != cellGlyph(want) || got.w != int(want.Width) || got.bg != vtExpectColor(want.BG) {
						t.Fatalf("seed %d frame %d cell (%d,%d): screen %q w%d bg%+v, buffer %q w%d bg%+v\n%s", seed, frame, x, y, got.s, got.w, got.bg, cellGlyph(want), want.Width, want.BG, vt.text())
					}
					if got.s != " " && (got.fg != vtExpectColor(want.FG) || got.attrs != want.Attrs || got.ul != ulExpect(want.UnderlineColor)) {
						t.Fatalf("seed %d frame %d cell (%d,%d) %q: fg %+v attrs %b ul %+v; want fg %+v attrs %b ul %+v", seed, frame, x, y, got.s, got.fg, got.attrs, got.ul, want.FG, want.Attrs, want.UnderlineColor)
					}
					// A blank shows its foreground only through the attributes that draw with it.
					if visible := want.Attrs & fgVisibleOnBlank; got.s == " " && ((got.attrs^want.Attrs)&fgVisibleOnBlank != 0 || (visible != 0 && got.fg != vtExpectColor(want.FG))) {
						t.Fatalf("seed %d frame %d blank (%d,%d): fg %+v attrs %b; want fg %+v attrs %b", seed, frame, x, y, got.fg, got.attrs, want.FG, want.Attrs)
					}
					if got.link != dr.Back.LinkURL(want.LinkID) {
						t.Fatalf("seed %d frame %d cell (%d,%d) %q: link %q want %q", seed, frame, x, y, got.s, got.link, dr.Back.LinkURL(want.LinkID))
					}
				}
			}
			if len(vt.controls) > 0 {
				t.Fatalf("controls %q", vt.controls)
			}
		}
	}
}

func ulExpect(c style.Color) vtColor {
	if c.Kind == style.ColorANSI16 || c.Kind == style.ColorANSI256 {
		r, g, b := c.ResolveRGB()
		return vtColor{kind: 1, r: r, g: g, b: b}
	}
	return vtExpectColor(c)
}

func BenchmarkDiffFull240x80(b *testing.B) {
	dr := NewDiffRenderer(240, 80, style.ProfileTrueColor)
	dr.Back.Clear(style.RGB(22, 22, 30))
	for y := 0; y < 80; y++ {
		dr.Back.DrawText(0, y, 240, "Matrix concurrent virtual DOM TUI benchmark line with ANSI diffing", style.RGB(192, 202, 245), style.NoColor, style.NoColor, style.AttrNone, "")
	}

	b.ReportAllocs()

	for b.Loop() {
		_, _ = dr.DiffAndFlush(io.Discard, true)
	}
}

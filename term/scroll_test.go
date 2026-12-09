package term

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

// logLine is line i of a document of long lines that all differ.
func logLine(i int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "line %04d ", i)
	for j := 0; j < 240; j++ {
		sb.WriteByte(byte('a' + (i*7+j*3+j*j*i)%26))
	}
	return sb.String()
}

// paintDocument paints rows first..first+height-1 of the document into the rows [top, bottom)
// of b, on a cleared buffer: what a scrolled pane between a title row and a status row looks
// like. Columns left of indent hold a sidebar that does not scroll.
func paintDocument(b *Buffer, first, top, bottom, indent int) {
	b.Clear(style.RGB(16, 18, 26))
	fg := style.RGB(200, 200, 210)
	for y := 0; y < b.Height; y++ {
		switch {
		case y < top:
			b.DrawText(0, y, b.Width, "TITLE", fg, style.NoColor, style.NoColor, style.AttrBold, "")
		case y >= bottom:
			b.DrawText(0, y, b.Width, "status: ready", fg, style.NoColor, style.NoColor, style.AttrReverse, "")
		default:
			if indent > 0 {
				b.DrawText(0, y, indent-1, fmt.Sprintf("entry %c%02d", 'A'+y%20, y), fg, style.NoColor, style.NoColor, 0, "")
			}
			b.DrawText(indent, y, b.Width-indent, logLine(first+y-top), fg, style.NoColor, style.NoColor, 0, "")
		}
	}
}

// scrollPair is two renderers given the same frames: one scrolls with the terminal, one writes
// every row. Each has a terminal of its own.
type scrollPair struct {
	scroll, plain     *DiffRenderer
	scrollVT, plainVT *testVT
}

func newScrollPair(w, h int) *scrollPair {
	p := &scrollPair{
		scroll: NewDiffRenderer(w, h, style.ProfileTrueColor), plain: NewDiffRenderer(w, h, style.ProfileTrueColor),
		scrollVT: newTestVT(w, h), plainVT: newTestVT(w, h),
	}
	p.plain.NoScrollRegions = true
	return p
}

// frame paints the same frame into both renderers and returns what each wrote.
func (p *scrollPair) frame(t *testing.T, paint func(b *Buffer)) (scrolled, plain []byte, stats DiffStats) {
	t.Helper()
	paint(p.scroll.Back)
	paint(p.plain.Back)
	out, stats := p.scroll.DiffEncode(false)
	scrolled = append([]byte(nil), out...)
	p.scrollVT.feed(scrolled)
	plain = flushTo(t, p.plain, p.plainVT, false)
	requireScreenMatches(t, p.scrollVT, p.scroll.Back)
	requireScreenMatches(t, p.plainVT, p.plain.Back)
	return scrolled, plain, stats
}

func TestDiffScrollsRowsThatMoved(t *testing.T) {
	const w, h = 60, 20
	for _, k := range []int{1, 3, 7, -1, -4, -9} {
		p := newScrollPair(w, h)
		p.frame(t, func(b *Buffer) { paintDocument(b, 100, 0, h, 0) })
		scrolled, plain, stats := p.frame(t, func(b *Buffer) { paintDocument(b, 100+k, 0, h, 0) })

		moved := h - max(k, -k)
		if stats.RowsScrolled != moved {
			t.Fatalf("shift %d: %d rows were scrolled, want %d", k, stats.RowsScrolled, moved)
		}
		want := fmt.Sprintf("\x1b[1;%dr\x1b[1;1H\x1b[%dM\x1b[r", h, k)
		if k < 0 {
			want = fmt.Sprintf("\x1b[1;%dr\x1b[1;1H\x1b[%dL\x1b[r", h, -k)
		}
		if !bytes.Contains(scrolled, []byte(want)) {
			t.Fatalf("shift %d: the frame does not contain %q:\n%q", k, want, scrolled)
		}
		// Only the lines that came into view are written.
		if stats.CellsChanged > max(k, -k)*w {
			t.Fatalf("shift %d: %d cells were written, the %d new lines hold at most %d", k, stats.CellsChanged, max(k, -k), max(k, -k)*w)
		}
		if lines := max(k, -k); len(scrolled) > len(plain)*(lines+3)/h {
			t.Fatalf("shift %d: scrolling wrote %d bytes for %d new lines, writing all %d rows takes %d", k, len(scrolled), lines, h, len(plain))
		}
	}
}

// Rows above and below the scrolled pane stay where they are: the margins go around the pane.
func TestDiffScrollLeavesRowsOutsideThePaneAlone(t *testing.T) {
	const w, h = 60, 20
	p := newScrollPair(w, h)
	p.frame(t, func(b *Buffer) { paintDocument(b, 40, 2, h-1, 0) })
	scrolled, plain, stats := p.frame(t, func(b *Buffer) { paintDocument(b, 42, 2, h-1, 0) })
	if want := "\x1b[3;19r\x1b[3;1H\x1b[2M\x1b[r"; !bytes.Contains(scrolled, []byte(want)) {
		t.Fatalf("the frame does not scroll rows 3 to 19 by two lines (%q):\n%q", want, scrolled)
	}
	if stats.RowsScrolled != 15 || len(scrolled)*2 > len(plain) {
		t.Fatalf("%d rows scrolled, %d bytes against %d for writing every row", stats.RowsScrolled, len(scrolled), len(plain))
	}
}

// What stands beside the scrolled pane has to be written again after the terminal moved whole
// lines. Scrolling is used when that is the smaller part, and not when it is the larger.
func TestDiffScrollsBesideContentThatStaysOnlyWhenItSaves(t *testing.T) {
	const w, h = 80, 24
	narrow := newScrollPair(w, h)
	narrow.frame(t, func(b *Buffer) { paintDocument(b, 10, 0, h, 12) })
	scrolled, plain, stats := narrow.frame(t, func(b *Buffer) { paintDocument(b, 13, 0, h, 12) })
	if stats.RowsScrolled == 0 || len(scrolled) >= len(plain) {
		t.Fatalf("next to a 12-column sidebar: %d rows scrolled, %d bytes against %d for writing every row", stats.RowsScrolled, len(scrolled), len(plain))
	}

	wide := newScrollPair(w, h)
	wide.frame(t, func(b *Buffer) { paintDocument(b, 10, 0, h, 66) })
	scrolled, plain, stats = wide.frame(t, func(b *Buffer) { paintDocument(b, 13, 0, h, 66) })
	if stats.RowsScrolled != 0 || !bytes.Equal(scrolled, plain) {
		t.Fatalf("next to a 66-column sidebar: %d rows scrolled (%d bytes against %d)", stats.RowsScrolled, len(scrolled), len(plain))
	}
}

func TestDiffWritesRowsInFullWhereScrollingCannotHelp(t *testing.T) {
	const w, h = 60, 20
	for name, tc := range map[string]struct {
		setup  func(dr *DiffRenderer)
		before func(b *Buffer)
		after  func(b *Buffer)
	}{
		"a whole new page": {
			before: func(b *Buffer) { paintDocument(b, 100, 0, h, 0) },
			after:  func(b *Buffer) { paintDocument(b, 100+h, 0, h, 0) },
		},
		"nothing moved": {
			before: func(b *Buffer) { paintDocument(b, 100, 0, h, 0) },
			after:  func(b *Buffer) { paintDocument(b, 100, 0, h, 0) },
		},
		"three rows": {
			before: func(b *Buffer) { paintDocument(b, 100, 0, h, 0) },
			after: func(b *Buffer) {
				// Rows 5..7 take the text of rows 6..8; only those three are dirty.
				for y := 5; y < 8; y++ {
					b.FillRect(Rect{X: 0, Y: y, W: w, H: 1}, style.RGB(16, 18, 26), ' ')
					b.DrawText(0, y, w, logLine(100+y+1), style.RGB(200, 200, 210), style.NoColor, style.NoColor, 0, "")
				}
			},
		},
		"an inline block": {
			setup:  func(dr *DiffRenderer) { dr.Inline = true },
			before: func(b *Buffer) { paintDocument(b, 100, 0, h, 0) },
			after:  func(b *Buffer) { paintDocument(b, 103, 0, h, 0) },
		},
		"switched off": {
			setup:  func(dr *DiffRenderer) { dr.NoScrollRegions = true },
			before: func(b *Buffer) { paintDocument(b, 100, 0, h, 0) },
			after:  func(b *Buffer) { paintDocument(b, 103, 0, h, 0) },
		},
		"an image on screen": {
			before: func(b *Buffer) { paintDocument(b, 100, 0, h, 0) },
			after: func(b *Buffer) {
				paintDocument(b, 103, 0, h, 0)
				b.Caps.KittyGraphics = true
				b.DrawImage(Rect{X: 40, Y: 2, W: 4, H: 2}, NewPixelBuffer(8, 8), GraphicsKitty)
			},
		},
	} {
		dr := NewDiffRenderer(w, h, style.ProfileTrueColor)
		if tc.setup != nil {
			tc.setup(dr)
		}
		tc.before(dr.Back)
		dr.DiffEncode(false)
		tc.after(dr.Back)
		out, stats := dr.DiffEncode(false)
		if stats.RowsScrolled != 0 || bytes.Contains(out, []byte("\x1b[r")) {
			t.Fatalf("%s: %d rows were scrolled:\n%q", name, stats.RowsScrolled, out)
		}
	}
}

// Whatever a frame does to the rows of the last one - moves bands of them up or down, changes
// cells in them, keeps columns in place beside them - the terminal shows the new frame.
func TestDiffMatchesTerminalWhenRowsMove(t *testing.T) {
	glyphs := []string{"a", "b", "c", " ", " ", "世", "é", "👍", "─", "x", "y", "Z", "0", "1"}
	colors := []style.Color{style.Default, style.RGB(10, 20, 30), style.RGB(200, 0, 0), style.ANSI256(33), style.ANSI16(3)}
	attrs := []style.TextAttr{0, 0, style.AttrBold, style.AttrUnderline, style.AttrReverse}
	seeds, scrolledFrames := 1500, 0
	if testing.Short() {
		seeds = 300
	}
	for seed := 0; seed < seeds; seed++ {
		r := rand.New(rand.NewSource(int64(seed)))
		w, h := 6+r.Intn(30), 4+r.Intn(22)
		dr := NewDiffRenderer(w, h, style.ProfileTrueColor)
		vt := newTestVT(w, h)
		bg := colors[r.Intn(len(colors))]
		randomRow := func(b *Buffer, y int) {
			b.FillRect(Rect{X: 0, Y: y, W: w, H: 1}, bg, ' ')
			for x := 0; x < w; {
				x += max(1, b.DrawText(x, y, w-x, glyphs[r.Intn(len(glyphs))], colors[r.Intn(len(colors))], colors[r.Intn(len(colors))], style.NoColor, attrs[r.Intn(len(attrs))], ""))
			}
		}
		dr.Back.Clear(bg)
		for y := 0; y < h; y++ {
			randomRow(dr.Back, y)
		}
		flushTo(t, dr, vt, false)
		requireScreenMatches(t, vt, dr.Back)

		for frame := 0; frame < 10; frame++ {
			b := dr.Back
			// Move a band of rows by k lines, row by row, and fill what comes into view.
			top := r.Intn(h - 2)
			bottom := top + 2 + r.Intn(h-top-1)
			bottom = min(bottom, h)
			k := 1 + r.Intn(max(1, (bottom-top)/2))
			old := append([]Cell(nil), b.Cells...)
			if r.Intn(2) == 0 {
				for y := top; y < bottom-k; y++ {
					copy(b.Cells[y*w:(y+1)*w], old[(y+k)*w:(y+k+1)*w])
				}
				for y := max(top, bottom-k); y < bottom; y++ {
					randomRow(b, y)
				}
			} else {
				for y := bottom - 1; y >= top+k; y-- {
					copy(b.Cells[y*w:(y+1)*w], old[(y-k)*w:(y-k+1)*w])
				}
				for y := top; y < min(bottom, top+k); y++ {
					randomRow(b, y)
				}
			}
			// Columns that did not move with the band: put back what was there.
			if r.Intn(3) == 0 {
				keep := 1 + r.Intn(w/2)
				x0 := r.Intn(w - keep + 1)
				for y := top; y < bottom; y++ {
					row, was := b.Cells[y*w:(y+1)*w], old[y*w:(y+1)*w]
					// Only where that splits no wide glyph on either side.
					if was[x0].Width != 0 && row[x0].Width != 0 && (x0+keep == w || (was[x0+keep].Width != 0 && row[x0+keep].Width != 0)) {
						copy(row[x0:x0+keep], was[x0:x0+keep])
					}
				}
			}
			// A few cells that changed anyway, anywhere.
			for i := r.Intn(4); i > 0; i-- {
				b.DrawText(r.Intn(w), r.Intn(h), 3, glyphs[r.Intn(len(glyphs))]+glyphs[r.Intn(len(glyphs))], colors[r.Intn(len(colors))], colors[r.Intn(len(colors))], style.NoColor, 0, "")
			}
			dirtyTop, dirtyBottom := top, bottom
			if r.Intn(3) == 0 {
				dirtyTop, dirtyBottom = 0, h // a frame painted from scratch marks every row
			}
			for y := dirtyTop; y < dirtyBottom; y++ {
				b.DirtyRows[y] = true
			}

			out, stats := dr.DiffEncode(false)
			vt.feed(append([]byte(nil), out...))
			if stats.RowsScrolled > 0 {
				scrolledFrames++
			}
			requireScreenMatches(t, vt, dr.Back)
			if t.Failed() {
				t.Fatalf("seed %d frame %d", seed, frame)
			}
		}
	}
	if scrolledFrames < seeds {
		t.Fatalf("only %d frames of %d seeds scrolled; the frames no longer exercise scrolling", scrolledFrames, seeds)
	}
}

func TestDiffScrollAllocatesNothing(t *testing.T) {
	const w, h = 120, 40
	dr := NewDiffRenderer(w, h, style.ProfileTrueColor)
	first := 0
	paintDocument(dr.Back, first, 1, h-1, 0)
	dr.DiffEncode(false)
	step := func() {
		first += 2
		paintDocument(dr.Back, first%50, 1, h-1, 0)
		if _, stats := dr.DiffEncode(false); stats.RowsScrolled == 0 && first%50 != 0 {
			t.Fatalf("the frame at line %d did not scroll", first%50)
		}
	}
	for i := 0; i < 60; i++ {
		step() // warm up: every line of the document has been formatted and drawn once
	}
	if allocs := testing.AllocsPerRun(50, func() {
		first += 2
		for y := 1; y < h-1; y++ {
			// Shift the rows of the back buffer by hand: painting text would allocate strings.
			if y+2 < h-1 {
				copy(dr.Back.Cells[y*w:(y+1)*w], dr.Front.Cells[(y+2)*w:(y+3)*w])
			} else {
				for x := 0; x < w; x++ {
					dr.Back.Cells[y*w+x].Rune = rune('a' + (first+x+y)%26)
				}
			}
			dr.Back.DirtyRows[y] = true
		}
		dr.DiffEncode(false)
	}); allocs != 0 {
		t.Fatalf("a scrolled frame allocates %v times", allocs)
	}
}

func BenchmarkDiffScrolledPage240x67(b *testing.B) {
	for _, mode := range []string{"scroll", "rewrite"} {
		b.Run(mode, func(b *testing.B) {
			const w, h = 240, 67
			dr := NewDiffRenderer(w, h, style.ProfileTrueColor)
			dr.NoScrollRegions = mode == "rewrite"
			// Two pages of a document, one line apart, painted once and blitted in turn.
			pages := [2]*Buffer{NewBuffer(w, h), NewBuffer(w, h)}
			for i, page := range pages {
				paintDocument(page, 500+i, 1, h-1, 0)
			}
			dr.Back.Blit(pages[0], 0, 0)
			dr.DiffEncode(false)
			bytesOut := 0
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				copy(dr.Back.Cells, pages[(i+1)%2].Cells)
				for y := range dr.Back.DirtyRows {
					dr.Back.DirtyRows[y] = true
				}
				out, _ := dr.DiffEncode(false)
				bytesOut += len(out)
			}
			b.ReportMetric(float64(bytesOut)/float64(b.N), "bytes/frame")
		})
	}
}

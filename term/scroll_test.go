package term_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/term/termtest"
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
func paintDocument(b *term.Buffer, first, top, bottom, indent int) {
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
		dr := term.NewDiffRenderer(w, h, style.ProfileTrueColor)
		vt := termtest.NewVT(w, h)
		bg := colors[r.Intn(len(colors))]
		randomRow := func(b *term.Buffer, y int) {
			b.FillRect(term.Rect{X: 0, Y: y, W: w, H: 1}, bg, ' ')
			for x := 0; x < w; {
				x += max(1, b.DrawText(x, y, w-x, glyphs[r.Intn(len(glyphs))], colors[r.Intn(len(colors))], colors[r.Intn(len(colors))], style.NoColor, attrs[r.Intn(len(attrs))], ""))
			}
		}
		dr.Back.Clear(bg)
		for y := 0; y < h; y++ {
			randomRow(dr.Back, y)
		}
		termtest.FlushTo(t, dr, vt, false)
		requireScreenMatches(t, vt, dr.Back)

		for frame := 0; frame < 10; frame++ {
			b := dr.Back
			top := r.Intn(h - 2)
			bottom := top + 2 + r.Intn(h-top-1)
			bottom = min(bottom, h)
			k := 1 + r.Intn(max(1, (bottom-top)/2))
			old := append([]term.Cell(nil), b.Cells...)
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
			vt.Feed(append([]byte(nil), out...))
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
	dr := term.NewDiffRenderer(w, h, style.ProfileTrueColor)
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
			dr := term.NewDiffRenderer(w, h, style.ProfileTrueColor)
			dr.NoScrollRegions = mode == "rewrite"
			pages := [2]*term.Buffer{term.NewBuffer(w, h), term.NewBuffer(w, h)}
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

// requireScreenMatches fails t unless every glyph cell of buf is shown by vt with the same text,
// width, background, and (wherever the foreground is visible) foreground and attributes.
func requireScreenMatches(t *testing.T, vt *termtest.VT, buf *term.Buffer) {
	t.Helper()
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			want := buf.Cells[y*buf.Width+x]
			if want.Width == 0 {
				if x == 0 || buf.Cells[y*buf.Width+x-1].Width != 2 {
					t.Fatalf("cell (%d,%d) is the right half of a wide glyph whose left half is gone", x, y)
				}
				continue
			}
			if want.Width == 2 && (x+1 >= buf.Width || buf.Cells[y*buf.Width+x+1].Width != 0) {
				t.Fatalf("cell (%d,%d) is the left half of a wide glyph whose right half is gone", x, y)
			}
			got := vt.At(x, y)
			if got.Str != termtest.CellGlyph(want) || got.W != int(want.Width) {
				t.Fatalf("cell (%d,%d): screen shows %q (w=%d), buffer holds %q (w=%d)\nscreen:\n%s",
					x, y, got.Str, got.W, termtest.CellGlyph(want), want.Width, vt.Text())
			}
			if got.BG != termtest.ExpectColor(want.BG) {
				t.Fatalf("cell (%d,%d) %q: screen BG %+v, buffer BG %+v", x, y, got.Str, got.BG, want.BG)
			}
			if got.Str != " " && (got.FG != termtest.ExpectColor(want.FG) || got.Attrs != want.Attrs) {
				t.Fatalf("cell (%d,%d) %q: screen FG %+v attrs %b, buffer FG %+v attrs %b", x, y, got.Str, got.FG, got.Attrs, want.FG, want.Attrs)
			}
		}
	}
}

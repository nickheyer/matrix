package matrix_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestTerminalShowsFramesWhoseRowsMoved(t *testing.T) {
	glyphs := []string{"a", "b", "c", " ", " ", "世", "é", "👍", "─", "x", "y", "Z", "0", "1"}
	colors := []ui.Color{ui.DefaultColor, ui.RGB(10, 20, 30), ui.RGB(200, 0, 0), ui.ANSI256(33), ui.ANSI16(3)}
	attrs := []ui.TextAttr{0, 0, ui.AttrBold, ui.AttrUnderline, ui.AttrReverse}
	seeds := 250
	if testing.Short() {
		seeds = 60
	}
	scrolledFrames := 0
	for seed := range seeds {
		r := rand.New(rand.NewSource(int64(seed)))
		w, h := 6+r.Intn(30), 4+r.Intn(22)
		st := utils.NewStage(t, utils.NewVT(w, h))
		bg := colors[r.Intn(len(colors))]
		randomRow := func(b *ui.Buffer, y int) {
			b.FillRect(ui.Rect{X: 0, Y: y, W: w, H: 1}, bg, ' ')
			for x := 0; x < w; {
				x += max(1, b.DrawText(x, y, w-x, glyphs[r.Intn(len(glyphs))], colors[r.Intn(len(colors))], colors[r.Intn(len(colors))], ui.NoColor, attrs[r.Intn(len(attrs))], ""))
			}
		}
		st.Buffer.Clear(bg)
		for y := range h {
			randomRow(st.Buffer, y)
		}
		st.Frame()
		scrollRequireStageShowsItsBuffer(t, st, fmt.Sprintf("seed %d first frame", seed))

		for frame := range 10 {
			prev, next := st.Buffer, ui.NewBuffer(w, h)
			next.Blit(prev, 0, 0)
			top := r.Intn(h - 2)
			bottom := min(top+2+r.Intn(h-top-1), h)
			k := 1 + r.Intn(max(1, (bottom-top)/2))
			if r.Intn(2) == 0 {
				for y := top; y < bottom-k; y++ {
					scrollCopyBufferRow(next, y, prev, y+k)
				}
				for y := max(top, bottom-k); y < bottom; y++ {
					randomRow(next, y)
				}
			} else {
				for y := bottom - 1; y >= top+k; y-- {
					scrollCopyBufferRow(next, y, prev, y-k)
				}
				for y := top; y < min(bottom, top+k); y++ {
					randomRow(next, y)
				}
			}
			for range r.Intn(4) {
				next.DrawText(r.Intn(w), r.Intn(h), 3, glyphs[r.Intn(len(glyphs))]+glyphs[r.Intn(len(glyphs))], colors[r.Intn(len(colors))], colors[r.Intn(len(colors))], ui.NoColor, 0, "")
			}
			st.Buffer = next
			if strings.Contains(st.Frame(), scrollResetMargins) {
				scrolledFrames++
			}
			scrollRequireStageShowsItsBuffer(t, st, fmt.Sprintf("seed %d frame %d", seed, frame))
		}
	}
	if scrolledFrames < seeds {
		t.Fatalf("only %d frames of %d seeds were scrolled: the frames no longer exercise scroll regions", scrolledFrames, seeds)
	}
}

func TestScrollingAPageMovesRowsInsteadOfRewritingThem(t *testing.T) {
	const w, h = 120, 40
	scrolled := utils.NewStage(t, utils.NewVT(w, h))
	rewritten := utils.NewStage(t, utils.NewVT(w, h), utils.WithRootOptions(ui.WithoutScrollRegions()))
	stages := []*utils.Stage{scrolled, rewritten}
	for _, st := range stages {
		scrollPaintLogPage(st.Buffer, 0)
		st.Frame()
	}
	for first := 2; first <= 40; first += 2 {
		var written [2]int
		for i, st := range stages {
			scrollPaintLogPage(st.Buffer, first)
			out := st.Frame()
			scrollRequireStageShowsItsBuffer(t, st, fmt.Sprintf("page at line %d", first))
			written[i] = len(out)
			if usedRegion := strings.Contains(out, scrollResetMargins); usedRegion != (st == scrolled) {
				t.Fatalf("page at line %d: scroll region used = %v, want %v", first, usedRegion, st == scrolled)
			}
		}
		if written[0]*4 > written[1] {
			t.Fatalf("page at line %d: scrolling wrote %d bytes, rewriting %d: scrolling should cost under a quarter", first, written[0], written[1])
		}
	}
}

func TestScrollRegionLeavesRowsOutsideTheMovedBandAlone(t *testing.T) {
	st := utils.NewStage(t, utils.NewVT(60, 20))
	scrollPaintLogPage(st.Buffer, 100)
	st.Frame()
	scrollPaintLogPage(st.Buffer, 103)
	out := st.Frame()
	if !strings.Contains(out, "\x1b[2;19r") {
		t.Fatalf("scrolling the body under a fixed title and status row did not confine the scroll to rows 2-19: %q", out)
	}
	if strings.Contains(out, "TITLE") || strings.Contains(out, "status") {
		t.Fatalf("the fixed title or status row was rewritten: %q", out)
	}
	scrollRequireStageShowsItsBuffer(t, st, "after scrolling three lines")
	if st.VT.MarginTop != 0 || st.VT.MarginBottom != 19 {
		t.Fatalf("the frame left the scroll margins at rows %d-%d instead of resetting them to the whole screen", st.VT.MarginTop, st.VT.MarginBottom)
	}
}

func BenchmarkScrolledPage240x67(b *testing.B) {
	const w, h = 240, 67
	for _, mode := range []string{"scroll", "rewrite"} {
		b.Run(mode, func(b *testing.B) {
			var opts []ui.Option
			if mode == "rewrite" {
				opts = append(opts, ui.WithoutScrollRegions())
			}
			pages := [2]*ui.Buffer{ui.NewBuffer(w, h), ui.NewBuffer(w, h)}
			for i, page := range pages {
				scrollPaintLogPage(page, 500+i)
			}
			st := utils.NewStage(b, utils.NewVT(w, h), utils.WithRootOptions(opts...))
			st.Buffer = pages[0]
			st.Frame()
			bytesOut := 0
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				st.Buffer = pages[(i+1)%2]
				bytesOut += len(st.Frame())
			}
			b.ReportMetric(float64(bytesOut)/float64(b.N), "bytes/frame")
		})
	}
}

func scrollRequireStageShowsItsBuffer(t *testing.T, st *utils.Stage, at string) {
	t.Helper()
	if d := utils.DiffBuffers(st.Harness.Screen(), st.Buffer); d != "" {
		t.Fatalf("%s: the frame is not what was drawn: %s", at, d)
	}
	if d := st.Mismatch(0); d != "" {
		t.Fatalf("%s: %s\nterminal:\n%s", at, d, st.VT.Text())
	}
}

// scrollPaintLogPage draws a title row, a status row, and between them a page of a log whose first
// visible line is line number first.
func scrollPaintLogPage(b *ui.Buffer, first int) {
	b.Clear(ui.RGB(16, 18, 26))
	fg := ui.RGB(200, 200, 210)
	b.DrawText(0, 0, b.Width, "TITLE", fg, ui.NoColor, ui.NoColor, ui.AttrBold, "")
	b.DrawText(0, b.Height-1, b.Width, "status: ready", fg, ui.NoColor, ui.NoColor, ui.AttrReverse, "")
	for y := 1; y < b.Height-1; y++ {
		line := first + y - 1
		var sb strings.Builder
		fmt.Fprintf(&sb, "line %04d ", line)
		for j := range 240 {
			sb.WriteByte(byte('a' + (line*7+j*3+j*j*line)%26))
		}
		b.DrawText(0, y, b.Width, sb.String(), fg, ui.NoColor, ui.NoColor, 0, "")
	}
}

func scrollCopyBufferRow(dst *ui.Buffer, dstY int, src *ui.Buffer, srcY int) {
	for x := range dst.Width {
		dst.SetCell(x, dstY, src.At(x, srcY))
	}
}

// A frame that moved rows with a scroll region ends the region by resetting the margins.
const scrollResetMargins = "\x1b[r"

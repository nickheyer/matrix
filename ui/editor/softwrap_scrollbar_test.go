package editor_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui/editor"
)

// thumbRows returns the text-area rows (0-based) on which the vertical scrollbar's thumb is
// drawn, and whether a scrollbar track is drawn at all.
func thumbRows(h *matrixtest.Harness, w, rows int) (thumb []int, hasBar bool) {
	x := w - 2 // inside the right border
	for y := 0; y < rows; y++ {
		switch h.CellAt(x, y+1).Rune {
		case '┃':
			thumb = append(thumb, y)
			hasBar = true
		case '│':
			hasBar = true
		}
	}
	return thumb, hasBar
}

// With soft wrap the document is as tall as the rows its lines wrap into. Three paragraphs
// that fill thirty rows overflow an eight-row editor although they are only three lines, and
// the scrollbar says so: it is there, its thumb covers the visible share of the rows, and it
// travels with the rows scrolled.
func TestSoftWrapScrollbarFollowsVisualRows(t *testing.T) {
	const w, hgt = 24, 10                                                         // text area: 8 rows, 21 columns with the scrollbar
	para := func(ch string) string { return strings.Repeat(ch+ch+ch+ch+" ", 42) } // 210 cells: 10 rows
	doc := editor.NewDocument(para("a") + "\n" + para("b") + "\n" + para("c"))
	h := mountEditor(t, doc, w, hgt, func(p *editor.Props) { p.SoftWrap = true })
	defer h.Close()
	const rows = hgt - 2

	thumb, hasBar := thumbRows(h, w, rows)
	if !hasBar {
		t.Fatalf("no scrollbar on a soft-wrapped document of 3 lines that wrap into about 30 rows:\n%s", h.ScreenText())
	}
	if len(thumb) < 1 || len(thumb) > 3 || thumb[0] != 0 {
		t.Fatalf("thumb at rows %v; want it at the top, covering about 8/30 of the track:\n%s", thumb, h.ScreenText())
	}

	// Scrolling down within the first (long) line moves the thumb, though the top logical
	// line stays the same.
	for i := 0; i < 5; i++ {
		h.WheelDown(5, 3)
	}
	moved, _ := thumbRows(h, w, rows)
	if len(moved) == 0 || moved[0] <= thumb[0] {
		t.Fatalf("thumb did not move while scrolling through one wrapped line: %v -> %v\n%s", thumb, moved, h.ScreenText())
	}

	// At the end of the document the thumb is at the end of the track.
	for i := 0; i < 40; i++ {
		h.WheelDown(5, 3)
	}
	end, _ := thumbRows(h, w, rows)
	if len(end) == 0 || end[len(end)-1] != rows-1 {
		t.Fatalf("thumb at rows %v with the document scrolled to its end; want it to reach row %d:\n%s", end, rows-1, h.ScreenText())
	}
	if !h.Contains("cccc") || h.Contains("aaaa") {
		t.Fatalf("expected the end of the document on screen:\n%s", h.ScreenText())
	}

	// A press in the middle of the track goes to the middle of the rows: the second paragraph.
	barX := w - 2
	h.Engine().InjectEvent(term.MouseEvent{X: barX, Y: 1 + rows/2, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: barX, Y: 1 + rows/2, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	if !h.Contains("bbbb") {
		t.Fatalf("a press in the middle of the scrollbar did not show the middle of the document:\n%s", h.ScreenText())
	}
	// And at the top of the track, back to the start.
	h.Engine().InjectEvent(term.MouseEvent{X: barX, Y: 1, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: barX, Y: 1, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	if !strings.Contains(screenRow(h, 0), "aaaa") {
		t.Fatalf("a press at the top of the scrollbar did not return to the start:\n%s", h.ScreenText())
	}
}

// Lines that fit need no scrollbar, wrapped or not; the scrollbar appears when typing makes
// the wrapped rows outgrow the viewport and goes again when they fit.
func TestSoftWrapScrollbarAppearsWithWrappedOverflowOnly(t *testing.T) {
	const w, hgt = 24, 8 // 6 text rows
	doc := editor.NewDocument("one\ntwo\nthree")
	h := mountEditor(t, doc, w, hgt, func(p *editor.Props) { p.SoftWrap = true })
	defer h.Close()
	if _, hasBar := thumbRows(h, w, hgt-2); hasBar {
		t.Fatalf("scrollbar on three short lines in six rows:\n%s", h.ScreenText())
	}
	h.Type(strings.Repeat("word ", 30)) // 150 cells into the first line: 7+ rows
	if _, hasBar := thumbRows(h, w, hgt-2); !hasBar {
		t.Fatalf("no scrollbar after the first line grew to wrap past the viewport:\n%s", h.ScreenText())
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'a', Mod: term.ModCtrl}) // select all
	h.Type("short again")
	if doc.Text() != "short again" {
		t.Fatalf("test setup: document is %q", doc.Text())
	}
	if _, hasBar := thumbRows(h, w, hgt-2); hasBar {
		t.Fatalf("scrollbar still shown after the text was removed again:\n%s", h.ScreenText())
	}
}

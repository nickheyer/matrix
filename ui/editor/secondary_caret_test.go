package editor_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

// One secondary caret is one mark on screen. With soft wrap, a caret that sits on a wrap
// boundary belongs to the start of the following row (where the primary caret is drawn too):
// it must not be painted a second time at the end of the row before.
func TestSecondaryCaretOnWrapBoundaryIsDrawnOnce(t *testing.T) {
	// 12 text columns: the first line wraps into "aaaaaaa " / "bbbbbbbbbb " / "cc".
	text := "aaaaaaa bbbbbbbbbb cc\nsecond line"
	doc := editor.NewDocument(text)
	// Primary caret at the very start, secondary caret on the first wrap boundary (before the b's).
	doc.SetCursor(0)
	doc.AddCursor(8)
	h := mountEditor(t, doc, 14, 8, func(p *editor.Props) { p.SoftWrap = true })
	defer h.Close()
	h.Flush()
	ed := h.FindByTestID("ed")
	if ed == nil {
		t.Fatal("no editor")
	}
	lines := strings.Split(h.ScreenText(), "\n")
	if !strings.Contains(lines[1], "aaaaaaa") || strings.Contains(lines[1], "b") || !strings.Contains(lines[2], "bbbbbbbbbb") {
		t.Fatalf("test setup: unexpected wrapping:\n%s", h.ScreenText())
	}
	x0, y0 := ed.Rect.X+1, ed.Rect.Y+1 // inside the border

	// The caret's own cell: the first b of the second row.
	if c := h.CellAt(x0, y0+1); !c.Attrs.Has(style.AttrReverse) {
		t.Fatalf("secondary caret not drawn at the start of the row it belongs to (cell %q, attrs %v):\n%s", c.Rune, c.Attrs, h.ScreenText())
	}
	// The end of the row before must look like any other empty cell of that row.
	mark, neighbour := h.CellAt(x0+8, y0), h.CellAt(x0+10, y0)
	if mark.BG != neighbour.BG || mark.Attrs != neighbour.Attrs {
		t.Fatalf("the same caret is drawn a second time at the end of the previous row (cell BG %v attrs %v, plain cell BG %v attrs %v):\n%s",
			mark.BG, mark.Attrs, neighbour.BG, neighbour.Attrs, h.ScreenText())
	}
}

package editor_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui/editor"
)

// A double-width glyph that starts in the last text column has only half the room it needs.
// It is left out (the column stays blank, as a terminal would wrap it) rather than drawn with
// its right half over the scrollbar or the border.
func TestWideGlyphAtRightEdgeDoesNotOverflowTextArea(t *testing.T) {
	// 14 columns: border, 12 text columns, border. No scrollbar: 12 text columns (x = 1..12).
	doc := editor.NewDocument(strings.Repeat("a", 11) + "世界")
	h := mountEditor(t, doc, 14, 5, nil)
	defer h.Close()
	last := h.CellAt(12, 1)
	if last.Width == 2 || last.Rune == '世' {
		t.Fatalf("a wide glyph was drawn into the last text column (width %d, %q):\n%s", last.Width, last.Rune, h.ScreenText())
	}
	if h.CellAt(11, 1).Rune != 'a' {
		t.Fatalf("the text before the edge is not where it should be:\n%s", h.ScreenText())
	}

	// With a vertical scrollbar the last text column is one further in; the scrollbar column
	// keeps its track glyph on every row.
	doc2 := editor.NewDocument(strings.Repeat("a", 10) + "世界\n" + strings.Repeat("line\n", 10))
	h2 := mountEditor(t, doc2, 14, 5, nil)
	defer h2.Close()
	for y := 1; y <= 2; y++ {
		if r := h2.CellAt(12, y).Rune; r != '│' && r != '┃' {
			t.Fatalf("row %d of the scrollbar column holds %q:\n%s", y, r, h2.ScreenText())
		}
	}
	if c := h2.CellAt(11, 1); c.Width == 2 {
		t.Fatalf("a wide glyph was drawn into the last text column, over the scrollbar:\n%s", h2.ScreenText())
	}

	// A wide glyph that fits exactly is drawn.
	doc3 := editor.NewDocument(strings.Repeat("a", 10) + "世")
	h3 := mountEditor(t, doc3, 14, 5, nil)
	defer h3.Close()
	if c := h3.CellAt(11, 1); c.Rune != '世' || c.Width != 2 {
		t.Fatalf("a wide glyph ending exactly at the edge was not drawn (%q width %d):\n%s", c.Rune, c.Width, h3.ScreenText())
	}
}

// Only the left button places the caret, selects or drags a scrollbar; other buttons leave
// the editor's state alone (and are left for whatever is around the editor to handle).
func TestEditorIgnoresNonLeftMouseButtons(t *testing.T) {
	doc := editor.NewDocument("hello world\nsecond line\nthird line")
	h := mountEditor(t, doc, 30, 6, nil)
	defer h.Close()
	doc.SetCursor(0)
	h.Flush()
	for _, btn := range []term.MouseButton{term.MouseRight, term.MouseMiddle} {
		h.Engine().InjectEvent(term.MouseEvent{X: 8, Y: 2, Button: btn, Action: term.MousePress})
		h.Flush()
		h.Engine().InjectEvent(term.MouseEvent{X: 12, Y: 3, Button: btn, Action: term.MouseDrag})
		h.Flush()
		h.Engine().InjectEvent(term.MouseEvent{X: 12, Y: 3, Button: btn, Action: term.MouseRelease})
		h.Flush()
		if cur := doc.PrimaryCursor(); cur.Active != 0 || cur.Anchor != 0 {
			t.Fatalf("button %v moved the caret or selected text: %+v", btn, cur)
		}
	}
	h.Engine().InjectEvent(term.MouseEvent{X: 8, Y: 2, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: 8, Y: 2, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	if cur := doc.PrimaryCursor(); cur.Active == 0 {
		t.Fatalf("the left button did not place the caret")
	}
}

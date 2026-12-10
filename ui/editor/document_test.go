package editor_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui/editor"
)

func TestDocumentMovesCursorsEditsAndClipboard(t *testing.T) {
	doc := editor.NewDocument("  alpha beta\ngamma  delta\nepsilon\nzeta")
	if doc.PieceTable() == nil || doc.Len() == 0 {
		t.Fatal("expected non-empty document and PieceTable")
	}
	ls, le := doc.LineBounds(0)
	if doc.Slice(ls, le) != "  alpha beta" {
		t.Fatalf("unexpected LineBounds/Slice: %q", doc.Slice(ls, le))
	}

	// Move across all 10 directions + Smart Home + word boundaries + shift-select.
	doc.SetCursorLineCol(0, 5) // inside "alpha"
	doc.Move(editor.MoveHome, false, false, 10)
	if _, col := doc.PrimaryLineCol(); col != 2 {
		t.Fatalf("expected Smart Home to jump to indent col 2, got %d", col)
	}
	doc.Move(editor.MoveHome, false, false, 10)
	if _, col := doc.PrimaryLineCol(); col != 0 {
		t.Fatalf("expected second Smart Home to jump to col 0, got %d", col)
	}
	doc.Move(editor.MoveRight, false, true, 10) // word right
	doc.Move(editor.MoveLeft, false, true, 10)  // word left
	doc.Move(editor.MoveEnd, true, false, 10)   // extend to line end
	if doc.SelectedText() == "" {
		t.Fatal("expected MoveEnd with extend=true to select text")
	}
	// Plain Left collapses selection to Start, Right with extend selects.
	doc.Move(editor.MoveLeft, false, false, 10)
	if !doc.PrimaryCursor().Empty() {
		t.Fatal("expected MoveLeft without extend to collapse selection")
	}
	doc.Move(editor.MoveRight, true, false, 10)
	doc.Move(editor.MoveRight, false, false, 10) // collapse to End
	doc.Move(editor.MoveDown, false, false, 10)
	doc.Move(editor.MoveUp, false, false, 10)
	doc.Move(editor.MovePageDown, false, false, 2)
	doc.Move(editor.MovePageUp, false, false, 2)
	doc.Move(editor.MoveDocEnd, false, false, 10)
	if doc.PrimaryCursor().Active != doc.Len() {
		t.Fatalf("expected MoveDocEnd to reach EOF %d, got %d", doc.Len(), doc.PrimaryCursor().Active)
	}
	doc.Move(editor.MoveDocStart, false, false, 10)
	if doc.PrimaryCursor().Active != 0 {
		t.Fatalf("expected MoveDocStart to reach 0, got %d", doc.PrimaryCursor().Active)
	}

	// Copy when collapsed copies current line; Cut removes selection.
	if got := doc.Copy(); got != "  alpha beta" {
		t.Fatalf("collapsed Copy = %q", got)
	}
	doc.SelectLineAt(1)
	if got := doc.Cut(); !strings.Contains(got, "gamma") {
		t.Fatalf("Cut after SelectLineAt = %q", got)
	}
	doc.Undo()

	// InsertNewline with AutoIndent, DeleteForward (single & word), AddCursorAbove/Below, CollapseCursors.
	doc.SetCursorLineCol(0, 5)
	doc.InsertNewline()
	if !strings.Contains(doc.Line(1), "  ") {
		t.Fatalf("expected AutoIndent spaces on newline, got %q", doc.Line(1))
	}
	doc.BreakUndoGroup()
	if !doc.CanUndo() {
		t.Fatal("expected CanUndo true")
	}
	doc.DeleteForward(false)
	doc.DeleteForward(true)
	doc.Undo()
	if !doc.CanRedo() {
		t.Fatal("expected CanRedo true")
	}
	doc.Redo()

	doc.SetCursorLineCol(1, 0)
	if !doc.AddCursorAbove() || !doc.AddCursorBelow() {
		t.Fatal("expected AddCursorAbove & AddCursorBelow to succeed")
	}
	if len(doc.Cursors) < 2 {
		t.Fatalf("expected multiple cursors, got %d", len(doc.Cursors))
	}
	// Multi-cursor Paste matching cursor count distributes 1 line per cursor.
	parts := make([]string, len(doc.Cursors))
	for i := range parts {
		parts[i] = fmt.Sprintf("P%d", i)
	}
	doc.Paste(strings.Join(parts, "\n"))
	if !strings.Contains(doc.Text(), "P0") || !strings.Contains(doc.Text(), "P1") {
		t.Fatalf("expected multi-cursor distributed paste, got %q", doc.Text())
	}
	doc.CollapseCursors()
	if len(doc.Cursors) != 1 {
		t.Fatalf("expected 1 cursor after CollapseCursors, got %d", len(doc.Cursors))
	}

	// SetText resets undo/redo and updates content.
	doc.SetText("fresh\nlines")
	if doc.Text() != "fresh\nlines" || doc.CanUndo() || doc.CanRedo() {
		t.Fatalf("unexpected SetText state: text=%q undo=%v redo=%v", doc.Text(), doc.CanUndo(), doc.CanRedo())
	}

	// Empty cursors defensive guard & ReadOnly guards.
	doc.Cursors = nil
	if !doc.PrimaryCursor().Empty() {
		t.Fatal("expected empty Selection when Cursors is nil")
	}
	doc.CollapseCursors()
	doc.ReadOnly = true
	doc.InsertNewline()
	doc.DeleteForward(false)
	if doc.Cut() != "" {
		t.Fatal("expected ReadOnly Cut to return empty")
	}
}

// Grapheme clusters render as one unit with their real width, so text after them stays aligned with
// what the terminal shows, and the caret lands where the terminal draws the text.
func TestEditorRendersGraphemeClusters(t *testing.T) {
	family := "👨\u200d👩\u200d👧"
	doc := editor.NewDocument("e\u0301x\n" + family + "y")
	h := mountEditor(t, doc, 30, 6, nil)
	defer h.Close()
	if c := h.CellAt(1, 1); c.Grapheme != "e\u0301" || c.Width != 1 {
		t.Fatalf("cell(1,1) = %+v, want grapheme e+U+0301 width 1", c)
	}
	if c := h.CellAt(2, 1); c.Rune != 'x' {
		t.Fatalf("cell(2,1) = %q, want 'x' right after the 1-cell cluster", c.Rune)
	}
	if c := h.CellAt(1, 2); c.Grapheme != family || c.Width != 2 {
		t.Fatalf("cell(1,2) = %+v, want ZWJ family as one 2-cell grapheme", c)
	}
	if c := h.CellAt(3, 2); c.Rune != 'y' {
		t.Fatalf("cell(3,2) = %q, want 'y' after the 2-cell family", c.Rune)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyEnd, Mod: term.ModCtrl})
	if cur := editorCursor(t, h); !cur.Active || cur.X != 3 || cur.Y != 1 {
		t.Fatalf("caret at end of %q drawn at %+v, want X=3 Y=1", family+"y", cur)
	}
	// Clicking the second cell of the wide cluster maps to a cluster boundary, never inside it.
	h.Click(2, 2)
	if off := doc.PrimaryCursor().Active; off != len("e\u0301x\n") {
		t.Fatalf("click inside the family cluster put the caret at byte %d", off)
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

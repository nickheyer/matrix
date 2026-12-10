package ui_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// mountTextInput mounts a controlled, auto-focused TextInput of the given outer width and
// returns the harness plus a pointer to the live value.
func mountTextInput(t *testing.T, initial string, width int, password bool) (*matrixtest.Harness, *string) {
	t.Helper()
	val := initial
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, initial)
		val = v
		return matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Cells(width)}},
			ui.TextInput(ui.TextInputProps{
				Value:     v,
				AutoFocus: true,
				Password:  password,
				TestID:    "ti",
				Style:     style.Style{Width: style.Cells(width)},
				OnChange:  setV,
			}))
	}, 60, 5)
	if err != nil {
		t.Fatal(err)
	}
	return h, &val
}

// cursorScreenX returns the absolute screen column of the TextInput hardware cursor.
func cursorScreenX(t *testing.T, h *matrixtest.Harness) (x int, contentW int) {
	t.Helper()
	n := h.FindByTestID("ti")
	if n == nil || !n.Cursor.Active {
		t.Fatalf("TextInput has no active cursor")
	}
	return n.ContentRect.X + n.Cursor.X, n.ContentRect.W
}

// Wide (2-cell) characters: the cursor sits after the last glyph (positions are display
// columns, not rune counts).
func TestTextInputCursorAfterWideCharacters(t *testing.T) {
	h, _ := mountTextInput(t, "日本語", 30, false)
	defer h.Close()
	n := h.FindByTestID("ti")
	x, _ := cursorScreenX(t, h)
	if want := n.ContentRect.X + 6; x != want {
		t.Fatalf("cursor at screen x=%d, want %d (after 3 wide glyphs)", x, want)
	}
}

// Left/Right/Backspace step over whole grapheme clusters (ZWJ emoji, flags), so a deletion
// never leaves half an emoji behind.
func TestTextInputGraphemeClusterNavigationAndDeletion(t *testing.T) {
	family := "👨‍👩‍👧"
	flag := "🇯🇵"
	h, val := mountTextInput(t, "a"+family+flag+"b", 40, false)
	defer h.Close()

	h.Press(term.KeyLeft)      // before b
	h.Press(term.KeyLeft)      // before flag
	h.Press(term.KeyBackspace) // deletes the whole family emoji
	if want := "a" + flag + "b"; *val != want {
		t.Fatalf("after Left,Left,Backspace value=%q want %q", *val, want)
	}
	h.Press(term.KeyDelete) // deletes the whole flag
	if *val != "ab" {
		t.Fatalf("after Delete value=%q want %q", *val, "ab")
	}
}

// A combining mark typed after its base joins the base's cluster: one Left steps over both.
func TestTextInputCombiningMarkIsOneCluster(t *testing.T) {
	h, val := mountTextInput(t, "xe", 30, false)
	defer h.Close()
	h.Type("́") // combining acute accent -> "xé"
	h.Press(term.KeyLeft)
	h.Type("y")
	if want := "xyé"; *val != want {
		t.Fatalf("value=%q want %q", *val, want)
	}
}

// Horizontal scrolling must be measured in cells: with wide text longer than the field, the
// glyph right before the cursor is visible and the cursor stays inside the field.
func TestTextInputHorizontalScrollWithWideText(t *testing.T) {
	long := strings.Repeat("日本語", 10) + "末" // 31 wide glyphs = 62 cells
	h, _ := mountTextInput(t, long, 20, false)
	defer h.Close()
	x, w := cursorScreenX(t, h)
	n := h.FindByTestID("ti")
	if x >= n.ContentRect.X+w {
		t.Fatalf("cursor x=%d outside content [%d,%d)", x, n.ContentRect.X, n.ContentRect.X+w)
	}
	// The cell two columns left of the cursor holds the final glyph.
	if got := h.CellAt(x-2, n.ContentRect.Y).Rune; got != '末' {
		t.Fatalf("glyph before cursor = %q, want '末'\n%s", got, h.ScreenText())
	}
}

// Moving the cursor left inside a scrolled field moves the caret, not the text: the window
// only scrolls once the caret reaches its left edge (Bubbles/browser behaviour).
func TestTextInputScrollWindowIsStableWhileCaretMoves(t *testing.T) {
	h, _ := mountTextInput(t, strings.Repeat("abcdefghij", 4), 20, false)
	defer h.Close()
	before := h.ScreenText()
	x0, _ := cursorScreenX(t, h)
	h.Press(term.KeyLeft)
	x1, _ := cursorScreenX(t, h)
	if h.ScreenText() != before {
		t.Fatalf("text scrolled on a single Left inside the window:\nbefore:\n%s\nafter:\n%s", before, h.ScreenText())
	}
	if x1 != x0-1 {
		t.Fatalf("caret x %d -> %d, want one column left", x0, x1)
	}
}

// Narrow fields (< 12 cells) scroll within their own width and keep the caret inside the box.
func TestTextInputNarrowFieldKeepsCursorInside(t *testing.T) {
	h, _ := mountTextInput(t, "abcdefghijkl", 10, false)
	defer h.Close()
	x, w := cursorScreenX(t, h)
	n := h.FindByTestID("ti")
	if x >= n.ContentRect.X+w {
		t.Fatalf("cursor x=%d outside content [%d,%d)\n%s", x, n.ContentRect.X, n.ContentRect.X+w, h.ScreenText())
	}
	if got := h.CellAt(x-1, n.ContentRect.Y).Rune; got != 'l' {
		t.Fatalf("glyph before cursor = %q, want 'l'\n%s", got, h.ScreenText())
	}
}

// Clicking a wide glyph positions the caret by display column.
func TestTextInputClickOnWideGlyph(t *testing.T) {
	h, val := mountTextInput(t, "日本語", 30, false)
	defer h.Close()
	n := h.FindByTestID("ti")
	// Click the first cell of the third glyph -> caret before it (index 2), then type.
	h.Click(n.ContentRect.X+4, n.ContentRect.Y)
	h.Type("x")
	if want := "日本x語"; *val != want {
		t.Fatalf("value=%q want %q", *val, want)
	}
}

// Pasted control characters must not end up invisibly inside a single-line value: tabs
// become spaces, newlines become spaces, other C0/C1 controls (ESC etc.) are dropped.
func TestTextInputPasteSanitizesControlCharacters(t *testing.T) {
	h, val := mountTextInput(t, "", 40, false)
	defer h.Close()
	h.Paste("a\tb\x1b[31mc\r\nd\x00e\u0085f")
	if want := "a b[31mc def"; *val != want {
		t.Fatalf("value=%q want %q", *val, want)
	}
}

// Password masking shows one bullet per user-perceived character.
func TestTextInputPasswordMasksPerCluster(t *testing.T) {
	h, _ := mountTextInput(t, "é👨‍👩‍👧", 30, true)
	defer h.Close()
	n := h.FindByTestID("ti")
	row := ""
	for x := n.ContentRect.X; x < n.ContentRect.X+n.ContentRect.W; x++ {
		row += string(h.CellAt(x, n.ContentRect.Y).Rune)
	}
	if got := strings.Count(row, "•"); got != 2 {
		t.Fatalf("password shows %d bullets for 2 characters: %q", got, row)
	}
}

// mountEditableTable mounts a one-column editable VirtualTable whose row 0 holds initial.
func mountEditableTable(t *testing.T, initial string, edited *string) *matrixtest.Harness {
	t.Helper()
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:   []ui.Column{{Key: "name", Title: "Name", Width: style.Cells(30), Editable: true}},
			RowCount:  3,
			Selected:  0,
			FocusID:   "tbl",
			AutoFocus: true,
			Style:     style.Style{Width: style.Cells(40), Height: style.Cells(8)},
			CellValue: func(r int, k string) (string, style.Color, style.TextAttr) {
				return initial, style.NoColor, 0
			},
			OnCellEdit: func(_ int, _ string, v string) { *edited = v },
		})
	}, 50, 10)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// The inline cell editor places its caret by display width and edits whole grapheme clusters.
func TestVirtualTableCellEditorWideAndClusterText(t *testing.T) {
	var edited string
	h := mountEditableTable(t, "日本👨‍👩‍👧", &edited)
	defer h.Close()
	h.Press(term.KeyF2)
	n := h.FindByTestID("cell-edit-0-name")
	if n == nil || !n.Cursor.Active {
		t.Fatalf("cell editor not open:\n%s", h.ScreenText())
	}
	if want := 6; n.Cursor.X != want { // 2 + 2 + 2 cells
		t.Fatalf("editor caret at x=%d, want %d", n.Cursor.X, want)
	}
	h.Press(term.KeyBackspace) // removes the whole family emoji
	h.Press(term.KeyLeft)      // before 本
	h.Type("x")
	h.Press(term.KeyEnter)
	if want := "日x本"; edited != want {
		t.Fatalf("edited value %q, want %q", edited, want)
	}
}

// A value wider than the cell keeps the caret inside the cell (horizontal scrolling).
func TestVirtualTableCellEditorKeepsCaretInsideCell(t *testing.T) {
	var edited string
	h := mountEditableTable(t, strings.Repeat("abcdefghij", 5), &edited)
	defer h.Close()
	h.Press(term.KeyF2)
	n := h.FindByTestID("cell-edit-0-name")
	if n == nil {
		t.Fatalf("cell editor not open")
	}
	if n.Cursor.X >= n.ContentRect.W {
		t.Fatalf("caret x=%d outside the %d-wide cell\n%s", n.Cursor.X, n.ContentRect.W, h.ScreenText())
	}
	if got := h.CellAt(n.ContentRect.X+n.Cursor.X-1, n.ContentRect.Y).Rune; got != 'j' {
		t.Fatalf("glyph before caret = %q, want 'j'\n%s", got, h.ScreenText())
	}
}

// A value holding control characters (a tab loaded from a file) is drawn with one blank cell per
// control character, and the caret and clicks agree with what is drawn.
func TestTextInputCaretMatchesDrawnControlCharacters(t *testing.T) {
	h, val := mountTextInput(t, "a\tb", 30, false)
	defer h.Close()
	n := h.FindByTestID("ti")
	x, _ := cursorScreenX(t, h)
	if got := h.CellAt(x-1, n.ContentRect.Y).Rune; got != 'b' {
		t.Fatalf("glyph before the caret = %q, want 'b'\n%s", got, h.ScreenText())
	}
	h.Click(n.ContentRect.X+2, n.ContentRect.Y) // the cell drawn for "b": caret before it
	h.Type("x")
	if want := "a\txb"; *val != want {
		t.Fatalf("value=%q want %q", *val, want)
	}
}

// Word moves and word deletion in a password field treat the masked value as one word, so the
// caret never reveals where its spaces are.
func TestTextInputPasswordWordMovesDoNotRevealSpaces(t *testing.T) {
	h, val := mountTextInput(t, "ab cd", 30, true)
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyLeft, Mod: term.ModCtrl})
	if got := h.FindByTestID("ti").Cursor.X; got != 0 {
		t.Fatalf("Ctrl+Left in a password field stopped at %d", got)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRight, Mod: term.ModCtrl})
	if got := h.FindByTestID("ti").Cursor.X; got != 5 {
		t.Fatalf("Ctrl+Right in a password field stopped at %d", got)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
	if *val != "" {
		t.Fatalf("Ctrl+W in a password field left %q", *val)
	}
}

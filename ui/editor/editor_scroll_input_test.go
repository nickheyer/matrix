package editor_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
	"github.com/nickheyer/matrix/ui/editor"
)

func mountEditor(t testing.TB, doc *editor.Document, w, h int, edit func(*editor.Props)) *testutil.Harness {
	t.Helper()
	app := func(c *matrix.Ctx) matrix.Node {
		p := editor.Props{
			Document:  doc,
			AutoFocus: true,
			TestID:    "ed",
			Style:     style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		}
		if edit != nil {
			edit(&p)
		}
		return editor.CodeEditor(p)
	}
	hr, err := testutil.New(app, w, h)
	if err != nil {
		t.Fatalf("testutil.New: %v", err)
	}
	return hr
}

func editorCursor(t testing.TB, h *testutil.Harness) layout.CursorRequest {
	t.Helper()
	n := h.FindByTestID("ed")
	if n == nil {
		t.Fatal("editor node not found")
	}
	return n.Cursor
}

func numberedLines(n int) string {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 {
			sb.WriteByte('\n')
		}
		fmt.Fprintf(&sb, "L%03d", i)
	}
	return sb.String()
}

// screenRow returns the text-area row y (0-based inside the 1-cell border) as plain text.
func screenRow(h *testutil.Harness, y int) string {
	lines := strings.Split(h.ScreenText(), "\n")
	if y+1 >= len(lines) {
		return ""
	}
	return lines[y+1]
}

// Pressing Enter on the last line of a document that exactly fills the viewport must scroll the new
// line (and the caret) into view: the scroll clamp must use the post-edit line count.
func TestEditorEnterAtBottomKeepsCaretVisible(t *testing.T) {
	doc := editor.NewDocument("l0\nl1\nl2\nl3")
	h := mountEditor(t, doc, 30, 6, nil) // 4 text rows
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyEnd, Mod: term.ModCtrl})
	h.Press(term.KeyEnter)
	cur := editorCursor(t, h)
	if !cur.Active || cur.Y != 3 {
		t.Fatalf("caret after Enter on last visible line: %+v (want active on row 3)\n%s", cur, h.ScreenText())
	}
	h.Type("new")
	if !strings.Contains(screenRow(h, 3), "new") {
		t.Fatalf("typed text on the new last line is not visible:\n%s", h.ScreenText())
	}
}

// A burst of wheel events delivered in one input batch must scroll by the sum of all of them.
func TestEditorWheelBurstScrollsCumulatively(t *testing.T) {
	doc := editor.NewDocument(numberedLines(100))
	h := mountEditor(t, doc, 30, 12, nil)
	defer h.Close()
	for i := 0; i < 4; i++ {
		h.Engine().InjectEvent(term.MouseEvent{X: 5, Y: 5, Action: term.MouseWheelDown})
	}
	h.Flush()
	if row := screenRow(h, 0); !strings.Contains(row, "L012") {
		t.Fatalf("4 wheel-downs (3 lines each) should put L012 at the top, top row = %q", row)
	}
}

// Two PageDowns in one batch move the caret two pages; the viewport must follow it.
func TestEditorPageDownBurstKeepsCaretVisible(t *testing.T) {
	doc := editor.NewDocument(numberedLines(100))
	h := mountEditor(t, doc, 30, 12, nil) // 10 text rows
	defer h.Close()
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyPageDown})
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyPageDown})
	h.Flush()
	line, _ := doc.PrimaryLineCol()
	cur := editorCursor(t, h)
	if line != 20 || !cur.Active {
		t.Fatalf("after 2x PageDown: caret line %d, cursor %+v (want line 20 visible)\n%s", line, cur, h.ScreenText())
	}
}

// Keys typed into the Find bar within one input batch must all reach the query, and keys typed right
// after Ctrl+F must go to the Find bar, not into the document.
func TestEditorFindBarBurstTyping(t *testing.T) {
	doc := editor.NewDocument("alpha foo beta")
	h := mountEditor(t, doc, 40, 8, nil)
	defer h.Close()
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyRune, Rune: 'f', Mod: term.ModCtrl})
	for _, r := range "foo" {
		h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyRune, Rune: r})
	}
	h.Flush()
	if doc.Text() != "alpha foo beta" {
		t.Fatalf("keys typed after Ctrl+F leaked into the document: %q", doc.Text())
	}
	if !h.Contains("Find: foo") || !h.Contains("1/1") {
		t.Fatalf("find query lost keystrokes typed in one batch:\n%s", h.ScreenText())
	}
}

// Two "replace" presses handled in the same batch must not reuse match offsets computed before the
// first replacement (that overwrote unrelated text).
func TestEditorReplaceBurstDoesNotCorrupt(t *testing.T) {
	doc := editor.NewDocument("foo foo foo")
	h := mountEditor(t, doc, 50, 8, nil)
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'h', Mod: term.ModCtrl})
	h.Type("foo")
	h.Press(term.KeyTab)
	h.Type("barbaz")
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyEnter})
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyEnter})
	h.Flush()
	if got := doc.Text(); got != "barbaz barbaz foo" {
		t.Fatalf("two replace presses in one batch produced %q, want %q", got, "barbaz barbaz foo")
	}
}

func softWrapProps(p *editor.Props) { p.SoftWrap = true }

// With soft wrap on, moving the caret down through wrapped lines must keep it on screen.
func TestEditorSoftWrapScrollFollowsCaret(t *testing.T) {
	long := strings.Repeat("a", 30)
	doc := editor.NewDocument(strings.TrimSuffix(strings.Repeat(long+"\n", 6), "\n"))
	h := mountEditor(t, doc, 14, 6, softWrapProps) // 4 rows; each line wraps into 3 rows
	defer h.Close()
	for i := 0; i < 12; i++ {
		h.Press(term.KeyDown)
		if cur := editorCursor(t, h); !cur.Active {
			ln, col := doc.PrimaryLineCol()
			t.Fatalf("Down #%d: caret (%d,%d) scrolled off screen:\n%s", i+1, ln, col, h.ScreenText())
		}
	}
	h.SendKey(term.KeyEvent{Key: term.KeyEnd, Mod: term.ModCtrl})
	if cur := editorCursor(t, h); !cur.Active {
		t.Fatalf("Ctrl+End: caret off screen:\n%s", h.ScreenText())
	}
	h.SendKey(term.KeyEvent{Key: term.KeyHome, Mod: term.ModCtrl})
	if cur := editorCursor(t, h); !cur.Active || cur.Y != 0 {
		t.Fatalf("Ctrl+Home: caret %+v:\n%s", editorCursor(t, h), h.ScreenText())
	}
}

// A single logical line taller than the viewport must still be scrollable to its caret.
func TestEditorSoftWrapLineTallerThanViewport(t *testing.T) {
	doc := editor.NewDocument(strings.Repeat("b", 120))
	h := mountEditor(t, doc, 14, 6, softWrapProps)
	defer h.Close()
	h.Press(term.KeyEnd)
	if cur := editorCursor(t, h); !cur.Active {
		t.Fatalf("End on a 120-char wrapped line: caret off screen:\n%s", h.ScreenText())
	}
}

// With soft wrap, Up/Down move between visual rows of a wrapped line (keeping the visual column).
func TestEditorSoftWrapUpDownByVisualRow(t *testing.T) {
	doc := editor.NewDocument(strings.Repeat("a", 30) + "\nend")
	h := mountEditor(t, doc, 14, 8, softWrapProps) // 12 cols, no scrollbar (3+1 rows < 6)
	defer h.Close()
	h.Press(term.KeyRight)
	h.Press(term.KeyRight)
	h.Press(term.KeyDown)
	if l, c := doc.PrimaryLineCol(); l != 0 || c != 14 {
		t.Fatalf("Down from (0,2) -> (%d,%d), want (0,14) on the 2nd visual row", l, c)
	}
	h.Press(term.KeyDown)
	if l, c := doc.PrimaryLineCol(); l != 0 || c != 26 {
		t.Fatalf("Down -> (%d,%d), want (0,26)", l, c)
	}
	h.Press(term.KeyDown)
	if l, c := doc.PrimaryLineCol(); l != 1 || c != 2 {
		t.Fatalf("Down -> (%d,%d), want (1,2)", l, c)
	}
	h.Press(term.KeyUp)
	if l, c := doc.PrimaryLineCol(); l != 0 || c != 26 {
		t.Fatalf("Up -> (%d,%d), want (0,26)", l, c)
	}
}

// The caret at the end of a soft-wrapped line that exactly fills the width must still be drawn.
func TestEditorSoftWrapCaretAtExactWidthEOL(t *testing.T) {
	doc := editor.NewDocument("0123456789")
	h := mountEditor(t, doc, 12, 5, softWrapProps) // 10 text columns
	defer h.Close()
	h.Press(term.KeyEnd)
	if cur := editorCursor(t, h); !cur.Active {
		t.Fatalf("caret at end of a full-width line is not drawn: %+v\n%s", cur, h.ScreenText())
	}
}

// Control characters in document text must never reach the terminal raw (escape injection), and must
// be shown as visible placeholders.
func TestEditorControlCharactersAreNotEmittedRaw(t *testing.T) {
	doc := editor.NewDocument("a\x1b]52;c;cHduZWQ=\x07b\x1b]0;pwned\x07\x00\x7f\u0085c")
	h := mountEditor(t, doc, 60, 6, nil)
	defer h.Close()
	out := h.Terminal().Output()
	for _, bad := range []string{"\x1b]52;c;cHduZWQ=", "\x1b]0;pwned", "\x07", "\x00", "\x7f", "\u0085"} {
		if strings.Contains(out, bad) {
			t.Fatalf("raw control sequence %q from document text was written to the terminal", bad)
		}
	}
	if !h.Contains("a␛]52;c;cHduZWQ=␇b") {
		t.Fatalf("control characters not rendered as visible placeholders:\n%s", h.ScreenText())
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

// Moving the caret while the Find bar is open must not rescan the whole document every keystroke.
func BenchmarkEditorCaretMoveWithFindOpen(b *testing.B) {
	line := "func processEvent(id int, payload string) error { return nil }\n"
	doc := editor.NewDocument(strings.Repeat(line, 80_000)) // ~5MB
	h := mountEditor(b, doc, 100, 30, nil)
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f', Mod: term.ModCtrl})
	h.Type("payload")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		if i%2 == 0 {
			h.Press(term.KeyDown)
		} else {
			h.Press(term.KeyUp)
		}
	}
}

// A search match spanning a line break must be highlighted on every line it covers.
func TestEditorHighlightsMultiLineMatchOnEveryLine(t *testing.T) {
	doc := editor.NewDocument("foo bar\nbaz qux")
	h := mountEditor(t, doc, 30, 8, nil)
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'r', Mod: term.ModAlt}) // regex: \s spans the newline
	h.Type(`bar\sbaz`)
	if !h.Contains("1/1") {
		t.Fatalf("expected one cross-line match:\n%s", h.ScreenText())
	}
	// Row layout: border(0), find bar(1), line0(2), line1(3). Text starts at x=1.
	first := h.CellAt(1+4, 2)  // 'b' of "bar"
	second := h.CellAt(1+0, 3) // 'b' of "baz"
	plain := h.CellAt(1+4, 3)  // 'q' of "qux"
	if first.BG != second.BG || second.BG == plain.BG {
		t.Fatalf("continuation line of a multi-line match not highlighted: bar=%v baz=%v qux=%v", first.BG, second.BG, plain.BG)
	}
}

// Clicking to the right of a soft-wrapped (non-final) row must put the caret on that row, not at the
// start of the next one.
func TestEditorSoftWrapClickPastRowEnd(t *testing.T) {
	doc := editor.NewDocument("alpha beta gamma delta epsilon")
	h := mountEditor(t, doc, 14, 8, softWrapProps) // 12 text columns
	defer h.Close()
	h.Click(12, 1) // right of the first row "alpha beta "
	cur := editorCursor(t, h)
	if !cur.Active || cur.Y != 0 {
		ln, col := doc.PrimaryLineCol()
		t.Fatalf("click past the end of row 0 put the caret at (%d,%d), drawn at %+v", ln, col, cur)
	}
}

package editor_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui/editor"
)

type docAwareHighlighter struct {
	prepared int
}

func (h *docAwareHighlighter) PrepareDocument(doc *editor.Document) {
	if doc != nil {
		h.prepared = doc.LineCount()
	}
}

func (h *docAwareHighlighter) HighlightLine(_ int, lineText string) []editor.TokenSpan {
	if len(lineText) == 0 {
		return nil
	}
	return []editor.TokenSpan{{
		Start: 0,
		End:   min(len(lineText), 3),
		FG:    style.RGB(100, 200, 250),
		BG:    style.RGB(20, 30, 40),
		Attrs: style.AttrBold,
	}}
}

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

func TestHighlightersSearchAndWrapHelpers(t *testing.T) {
	// GoHighlighter & JSONHighlighter (including nil theme fallback and all token kinds).
	goHL := editor.GoHighlighter(nil)
	goLine := `func main() { s := "hi\""; r := 'a'; raw := ` + "`x`" + `; n := 12_3.4; x := len(s) // cmt`
	if spans := goHL.HighlightLine(0, goLine); len(spans) < 6 {
		t.Fatalf("expected GoHighlighter spans, got %+v", spans)
	}

	jsonHL := editor.JSONHighlighter(nil)
	jsonLine := `{"key\"1": "val\"2", "num": -42.5e1, "ok": true, "no": false, "nil": null}`
	if spans := jsonHL.HighlightLine(0, jsonLine); len(spans) < 8 {
		t.Fatalf("expected JSONHighlighter spans, got %+v", spans)
	}

	var nilHL editor.HighlighterFunc
	if nilHL.HighlightLine(0, "abc") != nil {
		t.Fatal("nil HighlighterFunc should return nil")
	}

	// Search: literal single-line, literal multi-line, regex cross-line, zero-width regex, FindNext/Prev, ReplaceMatch/ReplaceAll.
	doc := editor.NewDocument("foo bar\nfoo baz\nFOO qux\n")
	litMulti, err := editor.FindAll(doc, editor.SearchQuery{Pattern: "bar\nfoo", CaseSensitive: true})
	if err != nil || len(litMulti) != 1 {
		t.Fatalf("expected 1 multi-line literal match, got %d err=%v", len(litMulti), err)
	}
	litSingle, err := editor.FindAll(doc, editor.SearchQuery{Pattern: "foo", CaseSensitive: true})
	if err != nil || len(litSingle) != 2 {
		t.Fatalf("expected 2 case-sensitive literal matches, got %d err=%v", len(litSingle), err)
	}
	zeroWidth, err := editor.FindAll(doc, editor.SearchQuery{Pattern: `(?s)9*`, Regex: true})
	if err != nil || len(zeroWidth) != 0 {
		t.Fatalf("expected zero-width matches skipped, got %d err=%v", len(zeroWidth), err)
	}
	if _, err := editor.FindAll(doc, editor.SearchQuery{Pattern: `[`, Regex: true}); err == nil {
		t.Fatal("expected invalid regex error")
	}
	if _, _, ok := editor.FindNext(nil, 0); ok {
		t.Fatal("expected FindNext(nil) false")
	}
	if _, _, ok := editor.FindPrev(nil, 0); ok {
		t.Fatal("expected FindPrev(nil) false")
	}
	if _, idx, ok := editor.FindPrev(litSingle, 0); !ok || idx != len(litSingle)-1 {
		t.Fatalf("expected FindPrev wrap to last match, got idx=%d ok=%v", idx, ok)
	}
	if err := editor.ReplaceMatch(doc, editor.SearchQuery{Pattern: `(foo)`, Regex: true}, litSingle[0], "$1!"); err != nil {
		t.Fatalf("ReplaceMatch error: %v", err)
	}
	if !strings.HasPrefix(doc.Text(), "foo! bar") {
		t.Fatalf("unexpected text after ReplaceMatch: %q", doc.Text())
	}

	// PieceTable NextRuneOffset / PrevRuneOffset / WrapLine / SegmentForRuneCol edge cases.
	pt := editor.NewPieceTable("a\t世界b")
	if pt.NextRuneOffset(-1) != 0 || pt.NextRuneOffset(999) != pt.Len() {
		t.Fatal("NextRuneOffset clamp failed")
	}
	if next := pt.NextRuneOffset(2); next <= 2 {
		t.Fatalf("expected NextRuneOffset across multi-byte rune > 2, got %d", next)
	}
	if w := editor.RuneVisualWidth('\t', 1, 0); w != 3 {
		t.Fatalf("expected default tabSize=4 width at col 1 to be 3, got %d", w)
	}
	if col := editor.RuneColAtVisualCol("abc", 0, 4); col != 0 {
		t.Fatalf("RuneColAtVisualCol(0) = %d", col)
	}
	if col := editor.RuneColAtVisualCol("abc", 99, 4); col != 3 {
		t.Fatalf("RuneColAtVisualCol(99) = %d", col)
	}
	if idx, vc := editor.SegmentForRuneCol("abc", nil, 1, 4); idx != 0 || vc != 0 {
		t.Fatalf("SegmentForRuneCol(nil) = %d, %d", idx, vc)
	}
	segs := editor.WrapLine(0, "hello world again", 7, 4)
	if len(segs) < 2 {
		t.Fatalf("expected wrapped segments, got %+v", segs)
	}
	if idx, _ := editor.SegmentForRuneCol("hello world again", segs, 7, 4); idx != 1 {
		t.Fatalf("expected runeCol 7 in segment 1, got %d", idx)
	}
	if idx, _ := editor.SegmentForRuneCol("hello world again", segs, 999, 4); idx != len(segs)-1 {
		t.Fatalf("expected clamped last segment %d, got %d", len(segs)-1, idx)
	}
}

func TestCodeEditorControlledModeFindReplaceKeyboardAndMouse(t *testing.T) {
	dh := &docAwareHighlighter{}
	var changed string
	var cursorCalls int
	var setExternalVal func(string)

	app := func(c *matrix.Ctx) matrix.Node {
		val, sv := matrix.UseState(c, "alpha\nbeta alpha\ngamma\ndelta\nepsilon\nzeta\neta\ntheta\niota")
		setExternalVal = sv
		return editor.CodeEditor(editor.Props{
			Value:       val,
			OnChange:    func(s string) { changed = s; sv(s) },
			OnCursor:    func(_, _ int) { cursorCalls++ },
			LineNumbers: true,
			TabIndents:  true,
			AutoFocus:   true,
			Highlighter: dh,
			TestID:      "ce",
			Diagnostics: []editor.Diagnostic{
				{Line: 0, StartCol: 0, EndCol: 3, Severity: editor.SeverityWarning, Message: "warn"},
				{Line: 1, StartCol: 0, EndCol: 0, Severity: editor.SeverityInfo, Message: "info"},
				{Line: 2, StartCol: 0, EndCol: 2, Severity: editor.SeverityHint, Message: "hint"},
			},
			GutterMarks: map[int]editor.GutterMark{
				0: {Sign: '*', Diff: editor.DiffAdded},
				1: {Diff: editor.DiffDeleted},
			},
			Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}

	h, err := matrixtest.New(app, 60, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if dh.prepared == 0 {
		t.Fatal("expected DocumentHighlighter.PrepareDocument to be invoked")
	}

	// External Value prop update syncs internal Document.
	setExternalVal("one two one\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten")
	h.Flush()
	if !h.Contains("one two one") {
		t.Fatalf("expected controlled Value sync:\n%s", h.ScreenText())
	}

	// Multi-cursor, navigation, indent/outdent, clipboard, undo/redo, and paste.
	h.SendKey(term.KeyEvent{Key: term.KeyUp, Mod: term.ModCtrl | term.ModAlt})
	h.SendKey(term.KeyEvent{Key: term.KeyDown, Mod: term.ModCtrl | term.ModAlt})
	h.Press(term.KeyEscape) // collapse secondary cursors
	h.Press(term.KeyTab)    // indent
	h.Press(term.KeyBackTab)
	h.SendKey(term.KeyEvent{Key: term.KeyTab, Mod: term.ModShift}) // outdent
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'a', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'c', Mod: term.ModCtrl}) // copy selection
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'x', Mod: term.ModCtrl}) // cut
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'v', Mod: term.ModCtrl}) // paste back
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'z', Mod: term.ModCtrl}) // undo
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'y', Mod: term.ModCtrl}) // redo
	h.Press(term.KeyHome)
	h.SendKey(term.KeyEvent{Key: term.KeyHome, Mod: term.ModCtrl})
	h.Press(term.KeyEnd)
	h.SendKey(term.KeyEvent{Key: term.KeyEnd, Mod: term.ModCtrl})
	h.Press(term.KeyPageUp)
	h.Press(term.KeyPageDown)
	h.Press(term.KeyLeft)
	h.Press(term.KeyRight)
	h.Press(term.KeyEnter)
	h.Press(term.KeySpace)
	h.Press(term.KeyBackspace)
	h.Press(term.KeyDelete)
	h.Paste("XYZ")
	if !strings.Contains(changed, "XYZ") || cursorCalls == 0 {
		t.Fatalf("expected OnChange & OnCursor updates, changed=%q cursorCalls=%d", changed, cursorCalls)
	}

	// Find & Replace bar: Ctrl+F, Alt+R/C/W, invalid regex, 0 matches, single replace, Ctrl+H, Paste in find bar, Esc.
	h.SendKey(term.KeyEvent{Key: term.KeyHome, Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'r', Mod: term.ModAlt})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'c', Mod: term.ModAlt})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModAlt})
	h.Type("[")
	if !h.Contains("invalid regex") {
		t.Fatalf("expected invalid regex status:\n%s", h.ScreenText())
	}
	h.Press(term.KeyBackspace)
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'r', Mod: term.ModAlt}) // disable regex
	h.Type("nomatch")
	if !h.Contains("0 matches") {
		t.Fatalf("expected 0 matches status:\n%s", h.ScreenText())
	}
	for i := 0; i < 7; i++ {
		h.Press(term.KeyBackspace)
	}
	h.Paste("one")
	h.Press(term.KeyEnter)
	h.SendKey(term.KeyEvent{Key: term.KeyEnter, Mod: term.ModShift})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'h', Mod: term.ModCtrl})
	h.Type("two")
	h.Press(term.KeyEnter) // replace single match
	h.Press(term.KeyEscape)

	// Mouse: vertical scrollbar click/drag, triple-click, Alt+click, Shift+click, drag selection, wheel left/right.
	h.Click(58, 4)
	h.Drag(58, 2, 58, 6)
	h.Click(10, 2)
	h.Click(10, 2)
	h.Click(10, 2) // triple click
	h.Engine().InjectEvent(term.MouseEvent{X: 10, Y: 3, Button: term.MouseLeft, Action: term.MousePress, Mod: term.ModAlt})
	h.Engine().InjectEvent(term.MouseEvent{X: 10, Y: 3, Button: term.MouseLeft, Action: term.MouseRelease, Mod: term.ModAlt})
	h.Engine().InjectEvent(term.MouseEvent{X: 12, Y: 4, Button: term.MouseLeft, Action: term.MousePress, Mod: term.ModShift})
	h.Engine().InjectEvent(term.MouseEvent{X: 12, Y: 4, Button: term.MouseLeft, Action: term.MouseRelease, Mod: term.ModShift})
	h.Flush()
	h.Drag(8, 2, 18, 3)
	h.Engine().InjectEvent(term.MouseEvent{X: 15, Y: 3, Action: term.MouseWheelRight})
	h.Engine().InjectEvent(term.MouseEvent{X: 15, Y: 3, Action: term.MouseWheelLeft})
	h.Flush()

	// Ctrl+D next occurrence.
	h.SendKey(term.KeyEvent{Key: term.KeyHome, Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'd', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'd', Mod: term.ModCtrl})
}

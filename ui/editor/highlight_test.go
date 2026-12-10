package editor_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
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

	h, err := harness.New(app, 60, 10)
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

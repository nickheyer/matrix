package editor_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
	"github.com/nickheyer/matrix/ui/editor"
)

func TestCodeEditorWidgetDiagnosticsFindReplaceAndMouse(t *testing.T) {
	doc := editor.NewDocument("package main\n\nfunc main() {\n\tfoo()\n}\n")

	app := func(c *matrix.Ctx) matrix.Node {
		th := matrix.UseTheme(c)
		return editor.CodeEditor(editor.Props{
			Document:    doc,
			LineNumbers: true,
			TabIndents:  true,
			AutoFocus:   true,
			Highlighter: editor.GoHighlighter(th),
			Diagnostics: []editor.Diagnostic{
				{Line: 3, StartCol: 1, EndCol: 4, Severity: editor.SeverityError, Message: "undefined: foo"},
			},
			GutterMarks: map[int]editor.GutterMark{
				2: {Sign: '●', SignColor: th.Danger, Diff: editor.DiffAdded},
				3: {Diff: editor.DiffModified},
			},
			Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}

	h, err := testutil.New(app, 60, 12)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}

	// 1. Verify syntax highlighting, breakpoint sign, git diff bar, and curly diagnostic underline!
	buf := h.Engine().ScreenBuffer()
	foundCurly := false
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			cell := buf.At(x, y)
			if cell.Rune == 'f' && cell.Attrs.Has(style.AttrCurlyUnderline) && cell.UnderlineColor == style.TokyoNight.Danger {
				foundCurly = true
			}
		}
	}
	if !foundCurly {
		t.Fatalf("expected native curly red underline (AttrCurlyUnderline + Danger) on 'foo', screen:\n%s", h.ScreenText())
	}
	// Verify SGR 4:3 + 58:2:: was emitted into ANSI output!
	if out := h.Terminal().Output(); !strings.Contains(out, "4:3") || !strings.Contains(out, "58:2::") {
		t.Fatalf("expected SGR 4:3 + 58:2 curly colored underline ANSI escape in output")
	}
	if !strings.Contains(h.ScreenText(), "●") || !strings.Contains(h.ScreenText(), "▎") {
		t.Fatalf("expected gutter breakpoint '●' and git diff '▎' markers:\n%s", h.ScreenText())
	}

	// 2. Move cursor down to diagnostic line 3 -> diagnostic footer displays "undefined: foo".
	h.Press(term.KeyDown)
	h.Press(term.KeyDown)
	h.Press(term.KeyDown)
	if !strings.Contains(h.ScreenText(), "undefined: foo") {
		t.Fatalf("expected inline diagnostic message when cursor is on line 3:\n%s", h.ScreenText())
	}

	// 3. Inline Find & Replace via Ctrl+H: replace "foo" with "bar" via Ctrl+Enter!
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'h', Mod: term.ModCtrl})
	h.Type("foo")
	if !strings.Contains(h.ScreenText(), "1/1") {
		t.Fatalf("expected Find bar to show 1/1 match:\n%s", h.ScreenText())
	}
	h.Press(term.KeyTab) // focus Replace field
	h.Type("bar")
	h.SendKey(term.KeyEvent{Key: term.KeyEnter, Mod: term.ModCtrl}) // Replace All
	h.Press(term.KeyEscape)                                        // close bar
	if !strings.Contains(doc.Text(), "bar()") {
		t.Fatalf("expected Ctrl+H Replace All to update document to bar(), got %q", doc.Text())
	}

	// 4. Undo reverts Replace All cleanly!
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'z', Mod: term.ModCtrl})
	if !strings.Contains(doc.Text(), "foo()") {
		t.Fatalf("expected Ctrl+Z to revert Replace All back to foo(), got %q", doc.Text())
	}

	// 5. Mouse double-click on line 0 word "package" selects "package".
	h.Click(8, 1)
	h.Click(8, 1)
	if sel := doc.SelectedText(); sel != "package" {
		t.Fatalf("expected double-click at (8,1) to select 'package', got %q", sel)
	}
}

func TestCodeEditorHorizontalScrollbarAndShiftWheel(t *testing.T) {
	wideLine := "START_MARKER_" + strings.Repeat("x", 90) + "_END_MARKER"
	doc := editor.NewDocument(wideLine + "\nshort second line\n")

	app := func(c *matrix.Ctx) matrix.Node {
		softWrap, setSoftWrap := matrix.UseState(c, false)
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyF2 {
				ev.StopPropagation()
				setSoftWrap(!softWrap)
			}
		})
		return editor.CodeEditor(editor.Props{
			Document:    doc,
			LineNumbers: true,
			SoftWrap:    softWrap,
			AutoFocus:   true,
			TestID:      "ed",
			Style:       style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}

	h, err := testutil.New(app, 50, 8)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}

	// 1. Wide line overflows horizontally -> shows START_MARKER, hides END_MARKER, draws horizontal scrollbar.
	scr := h.ScreenText()
	if !strings.Contains(scr, "START_MARKER") {
		t.Fatalf("expected START_MARKER initially visible:\n%s", scr)
	}
	if strings.Contains(scr, "_END_MARKER") {
		t.Fatalf("expected _END_MARKER clipped off right edge initially:\n%s", scr)
	}
	if !strings.Contains(scr, "━") || !strings.Contains(scr, "─") {
		t.Fatalf("expected built-in horizontal scrollbar on bottom edge:\n%s", scr)
	}

	// 2. Shift + WheelDown scrolls horizontally right.
	for i := 0; i < 4; i++ {
		h.Engine().InjectEvent(term.MouseEvent{X: 20, Y: 2, Action: term.MouseWheelDown, Mod: term.ModShift})
		h.Flush()
	}
	if strings.Contains(h.ScreenText(), "START_MARKER") {
		t.Fatalf("expected Shift+WheelDown to scroll START_MARKER off the left edge:\n%s", h.ScreenText())
	}

	// 3. Clicking/dragging right end of horizontal scrollbar brings _END_MARKER into view.
	// Border is 1 cell all around in 50x8 viewport -> horizontal scrollbar sits on row y=6.
	h.Click(48, 6)
	if !strings.Contains(h.ScreenText(), "_END_MARKER") {
		t.Fatalf("expected clicking right end of horizontal scrollbar to reveal _END_MARKER:\n%s", h.ScreenText())
	}

	// 4. Dragging horizontal scrollbar back to left edge (x=4 -> LocalX=3 == textStartX) reveals START_MARKER again.
	h.Drag(48, 6, 4, 6)
	if !strings.Contains(h.ScreenText(), "START_MARKER") {
		t.Fatalf("expected dragging horizontal scrollbar left to restore START_MARKER:\n%s", h.ScreenText())
	}

	// 5. Enabling SoftWrap hides the horizontal scrollbar and wraps _END_MARKER into view.
	h.Press(term.KeyF2)
	scrWrap := h.ScreenText()
	if !strings.Contains(scrWrap, "_END_MARKER") {
		t.Fatalf("expected SoftWrap to wrap _END_MARKER onto screen:\n%s", scrWrap)
	}
	if strings.Contains(scrWrap, "━") {
		t.Fatalf("expected horizontal scrollbar hidden when SoftWrap is enabled:\n%s", scrWrap)
	}
}

func TestCodeEditorResetsScrollOnDocumentSwap(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&sb, "TALL_LINE_%03d_%s\n", i, strings.Repeat("z", 80))
	}
	tallDoc := editor.NewDocument(sb.String())
	shortDoc := editor.NewDocument("SHORT_TOP_LINE\nline 2\nline 3\nline 4\nSHORT_BOTTOM_LINE\n")

	// Intentionally mount CodeEditor WITHOUT .WithKey so we verify library-level automatic reset!
	app := func(c *matrix.Ctx) matrix.Node {
		useShort, setUseShort := matrix.UseState(c, false)
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyF3 {
				ev.StopPropagation()
				setUseShort(!useShort)
			}
		})
		doc := tallDoc
		if useShort {
			doc = shortDoc
		}
		return editor.CodeEditor(editor.Props{
			Document:    doc,
			LineNumbers: true,
			AutoFocus:   true,
			Style:       style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}

	h, err := testutil.New(app, 50, 12)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}

	// Scroll deep vertically AND horizontally in tallDoc.
	for i := 0; i < 30; i++ {
		h.WheelDown(20, 4)
	}
	for i := 0; i < 6; i++ {
		h.Engine().InjectEvent(term.MouseEvent{X: 20, Y: 4, Action: term.MouseWheelDown, Mod: term.ModShift})
		h.Flush()
	}
	if strings.Contains(h.ScreenText(), "TALL_LINE_001") {
		t.Fatalf("expected tallDoc to be scrolled well past line 1:\n%s", h.ScreenText())
	}

	// Swap Document -> shortDoc MUST start cleanly at line 1, col 1 (scrollY=0, scrollX=0)!
	h.Press(term.KeyF3)
	scr := h.ScreenText()
	if !strings.Contains(scr, "SHORT_TOP_LINE") {
		t.Fatalf("expected swapping Document to reset scroll to top (SHORT_TOP_LINE visible):\n%s", scr)
	}
}

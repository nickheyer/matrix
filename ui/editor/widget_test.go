package editor_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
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

	h, err := harness.New(app, 60, 12)
	if err != nil {
		t.Fatalf("harness.New failed: %v", err)
	}
	defer h.Close()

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
	h.Press(term.KeyEscape)                                         // close bar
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

	h, err := harness.New(app, 50, 8)
	if err != nil {
		t.Fatalf("harness.New failed: %v", err)
	}
	defer h.Close()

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

	h, err := harness.New(app, 50, 12)
	if err != nil {
		t.Fatalf("harness.New failed: %v", err)
	}
	defer h.Close()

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

// While the Find bar is open it owns text entry and the document caret is hidden: Delete, Ctrl+X
// and Ctrl+V must act on the query, never on the document (whose current match is selected).
func TestCodeEditorFindBarOwnsDeleteCutAndPaste(t *testing.T) {
	doc := editor.NewDocument("foo bar foo")
	h := mountEditor(t, doc, 40, 8, nil)
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f', Mod: term.ModCtrl})
	h.Type("bar")
	h.Press(term.KeyEnter) // selects the match in the document
	h.Press(term.KeyDelete)
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'x', Mod: term.ModCtrl})
	if got := doc.Text(); got != "foo bar foo" {
		t.Fatalf("Delete / Ctrl+X typed into the Find bar edited the document: %q", got)
	}
	if err := h.Terminal().CopyClipboard(" foo"); err != nil {
		t.Fatal(err)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'v', Mod: term.ModCtrl})
	if got := doc.Text(); got != "foo bar foo" {
		t.Fatalf("Ctrl+V in the Find bar pasted into the document: %q", got)
	}
	if !h.Contains("Find: bar foo") || !h.Contains("1/1") {
		t.Fatalf("Ctrl+V did not paste into the query:\n%s", h.ScreenText())
	}
}

// Selections (also ones that start on an earlier row or line), secondary carets (also at a line
// end) and search matches (also "lm" at offset 11, which crosses a soft-wrap boundary) are painted
// on exactly the cells they cover.
func TestCodeEditorPaintsSelectionsCaretsAndMatches(t *testing.T) {
	lines := []string{"abcdefghijklmnopqrstuvwxyz0123", "klmklmklmklmklmklm", "xyz"}
	const textW = 12 // 14 columns minus the border; no vertical scrollbar for 3 lines
	th := &style.TokyoNight
	for _, softWrap := range []bool{false, true} {
		doc := editor.NewDocument(strings.Join(lines, "\n"))
		h := mountEditor(t, doc, textW+2, 12, func(p *editor.Props) { p.SoftWrap = softWrap })
		h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f', Mod: term.ModCtrl})
		h.Type("lm")
		// Assigned out of order on purpose: the editor sorts cursors assigned directly before painting.
		doc.Cursors = []editor.Selection{
			{Anchor: 5, Active: 9},   // inside the first row
			{Anchor: 44, Active: 44}, // caret on a match
			{Anchor: 20, Active: 20}, // caret mid-line
			{Anchor: 26, Active: 22}, // across the second wrap boundary of line 0
			{Anchor: 51, Active: 51}, // caret on line 2
			{Anchor: 34, Active: 28}, // from line 0 into line 1
			{Anchor: 49, Active: 49}, // caret at the end of line 1
		}
		h.WheelDown(3, 3) // repaint
		matches, err := editor.FindAll(doc, editor.SearchQuery{Pattern: "lm"})
		if err != nil || len(matches) != 7 {
			t.Fatalf("FindAll = %d matches, %v", len(matches), err)
		}
		in := func(off int) (sel, match, caret bool) {
			for i, c := range doc.Cursors {
				sel = sel || (c.Start() <= off && off < c.End())
				caret = caret || (i > 0 && c.Empty() && c.Active == off)
			}
			for _, m := range matches {
				match = match || (m.Start <= off && off < m.End)
			}
			return sel, match, caret
		}
		y, lineStart := 2, 0 // below the border and the Find bar
		for _, ln := range lines {
			for rowStart := 0; rowStart == 0 || (softWrap && rowStart < len(ln)); rowStart += textW {
				rowLen := min(textW, len(ln)-rowStart)
				for c := 0; c < rowLen; c++ {
					off := lineStart + rowStart + c
					cell := h.CellAt(1+c, y)
					sel, match, caret := in(off)
					switch {
					case sel && cell.BG != th.SelectionBG:
						t.Errorf("softWrap=%v: offset %d (%q) selected but BG %v", softWrap, off, cell.Rune, cell.BG)
					case !sel && match && cell.BG != th.WarningSubtle:
						t.Errorf("softWrap=%v: offset %d (%q) in a match but BG %v", softWrap, off, cell.Rune, cell.BG)
					case !sel && !match && (cell.BG == th.SelectionBG || cell.BG == th.WarningSubtle):
						t.Errorf("softWrap=%v: offset %d (%q) highlighted (BG %v) outside any selection or match", softWrap, off, cell.Rune, cell.BG)
					}
					if want := caret && !sel; cell.Attrs.Has(style.AttrReverse) != want {
						t.Errorf("softWrap=%v: offset %d (%q) caret mark = %v, want %v", softWrap, off, cell.Rune, !want, want)
					}
				}
				if rowStart+rowLen == len(ln) && rowLen < textW {
					_, _, eol := in(lineStart + len(ln))
					if got := h.CellAt(1+rowLen, y).BG == th.Accent; got != eol {
						t.Errorf("softWrap=%v: end of line at offset %d caret mark = %v, want %v", softWrap, lineStart+len(ln), got, eol)
					}
				}
				y++
			}
			lineStart += len(ln) + 1
		}
		h.Close()
	}
}

// Painting and scrolling with 20,000 offscreen carets preserves exact on-screen caret
// rendering and smooth scrolling across the viewport.
func TestCodeEditorPaintCostIndependentOfCursorCount(t *testing.T) {
	line := strings.Repeat("abcdefghij ", 8) + "\n"
	text := strings.Repeat(line, 20_000)
	doc := editor.NewDocument(text)
	doc.Cursors = nil
	for i := 0; i < 40; i++ { // a caret on every initial line on screen
		off := i*len(line) + i%len(line)
		doc.Cursors = append(doc.Cursors, editor.Selection{Anchor: off, Active: off})
	}
	half := len(text) / 2
	for i := 0; i < 20_000; i++ { // 20,000 carets in the second half of the document
		off := half + (half/20_000)*i
		doc.Cursors = append(doc.Cursors, editor.Selection{Anchor: off, Active: off})
	}

	h := mountEditor(t, doc, 100, 42, func(p *editor.Props) { p.SoftWrap = true })
	defer h.Close()

	// Secondary carets on lines 1..39 (inside the 1-cell border) must have AttrReverse.
	for row := 1; row < 40; row++ {
		col := row % len(line)
		cell := h.CellAt(1+col, 1+row)
		if !cell.Attrs.Has(style.AttrReverse) {
			t.Fatalf("row %d col %d: expected secondary caret AttrReverse, got attrs=%v", row, col, cell.Attrs)
		}
		adj := h.CellAt(1+(col+1)%80, 1+row)
		if adj.Attrs.Has(style.AttrReverse) {
			t.Fatalf("row %d: unexpected AttrReverse on non-caret cell", row)
		}
	}

	// Scroll down and back up; verify viewport renders cleanly and secondary carets remain intact.
	h.WheelDown(10, 10)
	if !strings.Contains(h.ScreenText(), "abcdefghij") {
		t.Fatalf("expected document text after WheelDown:\n%s", h.ScreenText())
	}
	h.WheelUp(10, 10)
	if !h.CellAt(1+1, 1+1).Attrs.Has(style.AttrReverse) {
		t.Fatalf("expected secondary caret on row 1 after scrolling back up")
	}
}

func BenchmarkCodeEditorPaintCursorScaling(b *testing.B) {
	line := strings.Repeat("abcdefghij ", 8) + "\n"
	text := strings.Repeat(line, 20_000)
	for _, offscreen := range []int{1_250, 20_000} {
		b.Run(fmt.Sprintf("offscreen=%d", offscreen), func(b *testing.B) {
			doc := editor.NewDocument(text)
			doc.Cursors = nil
			for i := 0; i < 40; i++ {
				off := i*len(line) + i%len(line)
				doc.Cursors = append(doc.Cursors, editor.Selection{Anchor: off, Active: off})
			}
			half := len(text) / 2
			for i := 0; i < offscreen; i++ {
				off := half + (half/offscreen)*i
				doc.Cursors = append(doc.Cursors, editor.Selection{Anchor: off, Active: off})
			}
			h := mountEditor(b, doc, 100, 42, func(p *editor.Props) { p.SoftWrap = true })
			defer h.Close()

			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				h.WheelDown(10, 10)
				h.WheelUp(10, 10)
			}
		})
	}
}

func BenchmarkCodeEditorPaintMatchScaling(b *testing.B) {
	for _, earlier := range []int{3_750, 60_000} {
		b.Run(fmt.Sprintf("earlier=%d", earlier), func(b *testing.B) {
			doc := editor.NewDocument(strings.Repeat("ab ", earlier+2000))
			doc.SetCursor(doc.Len())
			h := mountEditor(b, doc, 100, 42, func(p *editor.Props) { p.SoftWrap = true })
			defer h.Close()
			h.SendKey(term.KeyEvent{Key: term.KeyEnd, Mod: term.ModCtrl})
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f', Mod: term.ModCtrl})
			h.Type("ab")

			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				h.WheelUp(10, 10)
				h.WheelDown(10, 10)
			}
		})
	}
}

// A tab expands to the next tab stop also when non-ASCII text follows it, so text after a tab lines
// up whatever its script (the expansion was capped at two cells before a non-ASCII cluster).
func TestCodeEditorTabBeforeNonASCIIReachesTabStop(t *testing.T) {
	doc := editor.NewDocument("\tx\n\t世\n\t\u00e9\n.\t世")
	h := mountEditor(t, doc, 30, 8, nil)
	defer h.Close()
	for y, want := range []rune{'x', '世', '\u00e9', '世'} {
		if c := h.CellAt(1+4, 1+y); c.Rune != want {
			t.Errorf("line %d: cell at the first tab stop is %q, want %q:\n%s", y, c.Rune, want, h.ScreenText())
		}
	}
	if vc := editor.VisualColOfRune("\t世x", 2, 4); vc != 6 {
		t.Errorf("VisualColOfRune(\"\\t世x\", 2) = %d, want 6", vc)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyEnd, Mod: term.ModCtrl})
	if cur := editorCursor(t, h); !cur.Active || cur.X != 6 || cur.Y != 3 {
		t.Errorf("caret after \".\\t世\" drawn at %+v, want X=6 Y=3", cur)
	}
}

type wrapHighlightStub struct {
	spans []editor.TokenSpan
}

func (h wrapHighlightStub) HighlightLine(lineIdx int, _ string) []editor.TokenSpan {
	if lineIdx == 0 {
		return h.spans
	}
	return nil
}

func TestCodeEditorSoftWrapSyntaxHighlightMultiSegment(t *testing.T) {
	// Line 0 wraps across 3 segments at 10-cell text width; highlight each segment distinctly.
	hlFG0 := style.RGB(200, 10, 10)
	hlFG1 := style.RGB(10, 200, 10)
	hlFG2 := style.RGB(10, 10, 200)
	doc := editor.NewDocument("aaaaaaaaaabbbbbbbbbbcccccccccc")
	h := mountEditor(t, doc, 12, 6, func(p *editor.Props) {
		p.SoftWrap = true
		p.Highlighter = wrapHighlightStub{
			spans: []editor.TokenSpan{
				{Start: 0, End: 10, FG: hlFG0},
				{Start: 10, End: 20, FG: hlFG1},
				{Start: 20, End: 30, FG: hlFG2},
			},
		}
	})
	defer h.Close()

	for row, want := range []struct {
		ch rune
		fg style.Color
	}{
		{'a', hlFG0},
		{'b', hlFG1},
		{'c', hlFG2},
	} {
		cell := h.CellAt(1, 1+row)
		if cell.Rune != want.ch || cell.FG != want.fg {
			t.Fatalf("wrapped row %d: got rune=%q fg=%+v, want rune=%q fg=%+v", row, cell.Rune, cell.FG, want.ch, want.fg)
		}
	}
}

// screenRow returns the text-area row y (0-based inside the 1-cell border) as plain text.
func screenRow(h *harness.Harness, y int) string {
	lines := strings.Split(h.ScreenText(), "\n")
	if y+1 >= len(lines) {
		return ""
	}
	return lines[y+1]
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

// Revealing the caret horizontally can make the horizontal scrollbar appear, which steals a row, which
// in turn makes the vertical scrollbar appear and steal a column. The caret must still end up visible.
func TestRevealCaretSurvivesScrollbarsAppearing(t *testing.T) {
	// 12 text columns x 4 rows; 4 lines, the last exactly 12 cells wide: no scrollbar of either kind.
	doc := editor.NewDocument("a\nb\nc\n" + strings.Repeat("d", 12))
	h := mountEditor(t, doc, 14, 6, nil)
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyEnd, Mod: term.ModCtrl}) // caret after the 12th 'd'
	if !editorCursor(t, h).Active {
		t.Fatalf("caret at the end of the document is off screen after Ctrl+End:\n%s", h.ScreenText())
	}
	h.Type("e")
	if !editorCursor(t, h).Active || !h.Contains("de") {
		t.Fatalf("typed text / caret not visible:\n%s", h.ScreenText())
	}
}

// Scrolling with the wheel near the top of a soft-wrapped document must cost O(viewport), not
// O(length of the document's last line): the bottom clamp is only relevant near the end.
func TestSoftWrapWheelCostIndependentOfTail(t *testing.T) {
	head := strings.Repeat("short line\n", 1000)
	measure := func(tail int) uint64 {
		doc := editor.NewDocument(head + strings.Repeat("x", tail))
		h := mountEditor(t, doc, 100, 30, func(p *editor.Props) { p.SoftWrap = true })
		defer h.Close()
		h.WheelDown(10, 10) // warm up
		h.WheelUp(10, 10)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < 10; i++ {
			h.WheelDown(10, 10)
			h.WheelUp(10, 10)
		}
		runtime.ReadMemStats(&after)
		return (after.TotalAlloc - before.TotalAlloc) / 20
	}
	small, big := measure(100), measure(2_000_000)
	if big > 4*small+64<<10 {
		t.Fatalf("a wheel tick at the top allocates %d B with a 2MB last line vs %d B with a short one: per-event work scales with the document tail", big, small)
	}
}

// thumbRows returns the text-area rows (0-based) on which the vertical scrollbar's thumb is
// drawn, and whether a scrollbar track is drawn at all.
func thumbRows(h *harness.Harness, w, rows int) (thumb []int, hasBar bool) {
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

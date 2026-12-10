package editor_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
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

	h, err := matrixtest.New(app, 60, 12)
	if err != nil {
		t.Fatalf("matrixtest.New failed: %v", err)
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

	h, err := matrixtest.New(app, 50, 8)
	if err != nil {
		t.Fatalf("matrixtest.New failed: %v", err)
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

	h, err := matrixtest.New(app, 50, 12)
	if err != nil {
		t.Fatalf("matrixtest.New failed: %v", err)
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

// Searching a read-only document is allowed, so a bracketed paste into its Find bar must land.
func TestCodeEditorReadOnlyAcceptsPasteIntoFindBar(t *testing.T) {
	doc := editor.NewDocument("foo bar foo")
	h := mountEditor(t, doc, 40, 8, func(p *editor.Props) { p.ReadOnly = true })
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f', Mod: term.ModCtrl})
	h.Paste("foo")
	if !h.Contains("Find: foo") || !h.Contains("1/2") {
		t.Fatalf("paste into the Find bar of a read-only editor was dropped:\n%s", h.ScreenText())
	}
	if got := doc.Text(); got != "foo bar foo" {
		t.Fatalf("read-only document changed: %q", got)
	}
}

// Double-click detection follows the runtime Clock, so headless tests are deterministic: two
// clicks on one cell two (fake) seconds apart are two single clicks.
func TestCodeEditorMultiClickUsesRuntimeClock(t *testing.T) {
	doc := editor.NewDocument("hello world")
	h := mountEditor(t, doc, 30, 6, nil)
	defer h.Close()
	h.Click(3, 1)
	h.AdvanceClock(2 * time.Second)
	h.Click(3, 1)
	if sel := doc.SelectedText(); sel != "" {
		t.Fatalf("clicks 2s apart on the runtime clock were taken as a double-click (selected %q)", sel)
	}
	h.Click(3, 1) // no time passes: this one completes a double-click
	if sel := doc.SelectedText(); sel != "hello" {
		t.Fatalf("double-click selected %q, want %q", sel, "hello")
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

// Painting and scrolling at the end of a long soft-wrapped line with 60,000 earlier matches
// highlights visible matches accurately across scroll steps.
func TestCodeEditorPaintCostIndependentOfEarlierMatches(t *testing.T) {
	doc := editor.NewDocument(strings.Repeat("ab ", 60_000+2000))
	doc.SetCursor(doc.Len())
	h := mountEditor(t, doc, 100, 42, func(p *editor.Props) { p.SoftWrap = true })
	defer h.Close()

	h.SendKey(term.KeyEvent{Key: term.KeyEnd, Mod: term.ModCtrl}) // reveal the end of the line
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f', Mod: term.ModCtrl})
	h.Type("ab")

	if !h.Contains("/62000") {
		t.Fatalf("expected 62000 matches in Find bar:\n%s", h.ScreenText())
	}
	th := &style.TokyoNight
	foundHighlight := false
	for y := 2; y < 40; y++ {
		for x := 1; x < 99; x++ {
			c := h.CellAt(x, y)
			if c.Rune == 'a' && (c.BG == th.WarningSubtle || c.BG == th.Warning) {
				foundHighlight = true
				break
			}
		}
		if foundHighlight {
			break
		}
	}
	if !foundHighlight {
		t.Fatalf("expected visible match highlights near end of line:\n%s", h.ScreenText())
	}

	h.WheelUp(10, 10)
	h.WheelDown(10, 10)
	if !h.Contains("ab ab") {
		t.Fatalf("expected wrapped matches after scroll:\n%s", h.ScreenText())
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

// Typing is grouped into one undo step only while keys arrive within the coalescing window of the
// runtime Clock, so a pause measured on that clock (a FakeClock here) starts a new step.
func TestCodeEditorTypingUndoGroupsFollowRuntimeClock(t *testing.T) {
	doc := editor.NewDocument("")
	h := mountEditor(t, doc, 30, 6, nil)
	defer h.Close()
	h.Type("ab")
	h.AdvanceClock(2 * time.Second)
	h.Type("cd")
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'z', Mod: term.ModCtrl})
	if got := doc.Text(); got != "ab" {
		t.Fatalf("Ctrl+Z after a 2s pause between \"ab\" and \"cd\" left %q, want %q", got, "ab")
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

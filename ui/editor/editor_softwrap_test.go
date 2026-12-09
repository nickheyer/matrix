package editor_test

import (
	"runtime"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui/editor"
)

// With soft wrap on, the terminal cursor must only be drawn on the visual row that holds the caret.
// Scrolling the viewport (mouse wheel) past the caret's row inside the same long logical line must
// hide it rather than draw it at the top-left of whatever row of that line is now on screen.
func TestSoftWrapCursorHiddenWhenCaretRowScrolledAway(t *testing.T) {
	var sb strings.Builder
	for r := 'a'; r < 'a'+10; r++ {
		sb.WriteString(strings.Repeat(string(r), 12)) // 10 hard-wrapped rows of 12 cells
	}
	doc := editor.NewDocument(sb.String())
	h := mountEditor(t, doc, 14, 6, func(p *editor.Props) { p.SoftWrap = true }) // 12 cols x 4 rows
	defer h.Close()

	h.WheelDown(5, 2)
	if row := screenRow(h, 0); !strings.Contains(row, "dddd") {
		t.Fatalf("the wheel did not scroll the caret's row out of view (top row %q):\n%s", row, h.ScreenText())
	}
	if cur := editorCursor(t, h); cur.Active {
		t.Fatalf("caret (offset 0, on a row scrolled above the viewport) still drawn at (%d,%d):\n%s", cur.X, cur.Y, h.ScreenText())
	}
}

// The Find & Replace counter/highlight tracks the current match. Moving focus to the Replace field
// (Tab) and typing the replacement does not change the matches, so it must not lose the current
// match: the counter must keep pointing at the occurrence the user navigated to, and after a replace
// it must point at the next occurrence (the one the next Enter replaces).
func TestFindReplaceKeepsCurrentMatch(t *testing.T) {
	doc := editor.NewDocument("foo bar foo baz foo")
	h := mountEditor(t, doc, 50, 8, nil)
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'h', Mod: term.ModCtrl})
	h.Type("foo")
	h.Press(term.KeyEnter) // 1/3
	h.Press(term.KeyEnter) // 2/3
	if !h.Contains("2/3") {
		t.Fatalf("expected the second match to be current:\n%s", h.ScreenText())
	}
	h.Press(term.KeyTab) // focus the Replace field
	if !h.Contains("2/3") {
		t.Fatalf("Tab to the Replace field lost the current match:\n%s", h.ScreenText())
	}
	h.Type("X")
	if !h.Contains("2/3") {
		t.Fatalf("typing the replacement lost the current match:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter)
	if got := doc.Text(); got != "foo bar X baz foo" {
		t.Fatalf("replace produced %q", got)
	}
	if !h.Contains("2/2") {
		t.Fatalf("after replacing the 2nd match the counter must point at the next one (2/2):\n%s", h.ScreenText())
	}
}

// Dragging the vertical scrollbar thumb to the bottom must bring the end of the document into view,
// also with soft wrap where the last lines occupy several rows each.
func TestSoftWrapScrollbarDragReachesDocumentEnd(t *testing.T) {
	var lines []string
	for i := 0; i < 10; i++ {
		lines = append(lines, strings.Repeat(string(rune('a'+i)), 15)) // 2 rows each at 12-13 columns
	}
	lines[9] = "LAST" + strings.Repeat("z", 11)
	doc := editor.NewDocument(strings.Join(lines, "\n"))
	h := mountEditor(t, doc, 15, 6, func(p *editor.Props) { p.SoftWrap = true }) // 4 rows, scrollbar
	defer h.Close()
	// Press and drag the thumb (rightmost text column) to the bottom of the track.
	barX := 15 - 2
	h.Engine().InjectEvent(term.MouseEvent{X: barX, Y: 1, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: barX, Y: 4, Button: term.MouseLeft, Action: term.MouseDrag})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: barX, Y: 4, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	if !h.Contains("zzz") {
		t.Fatalf("scrollbar dragged to the bottom does not show the last line:\n%s", h.ScreenText())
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

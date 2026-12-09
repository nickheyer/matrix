package term

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func inlineRenderer(w, h int) *DiffRenderer {
	d := NewDiffRenderer(w, h, style.ProfileTrueColor)
	d.Inline = true
	return d
}

func drawRows(d *DiffRenderer, rows ...string) {
	d.Back.Clear(style.Default)
	for y, s := range rows {
		d.Back.DrawText(0, y, d.Back.Width, s, style.Default, style.Default, style.Default, 0, "")
	}
}

func shellScreen(w, h, lines int) *scrollVT {
	vt := newScrollVT(w, h)
	for i := 0; i < lines; i++ {
		vt.typeLine("$ shell line " + string(rune('a'+i)))
	}
	return vt
}

func expectScreen(t *testing.T, vt *scrollVT, want ...string) {
	t.Helper()
	got := vt.screen()
	for len(want) < len(got) {
		want = append(want, "")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("screen mismatch\n got: %q\nwant: %q", got, want)
	}
	if vt.usedCUP {
		t.Fatalf("an inline frame used absolute cursor addressing")
	}
	if vt.usedAlt {
		t.Fatalf("an inline frame entered the alternate screen")
	}
}

// An inline frame is drawn below what is already on screen and leaves it alone.
func TestInlineBlockIsDrawnBelowExistingOutput(t *testing.T) {
	vt := shellScreen(24, 10, 3)
	d := inlineRenderer(24, 3)

	drawRows(d, "first", "second", "third")
	if _, err := d.DiffAndFlush(vt, false); err != nil {
		t.Fatal(err)
	}
	expectScreen(t, vt, "$ shell line a", "$ shell line b", "$ shell line c", "first", "second", "third")

	// An incremental update only touches the changed cells, still relative to the block.
	drawRows(d, "first", "SECOND", "third")
	_, _ = d.DiffAndFlush(vt, false)
	expectScreen(t, vt, "$ shell line a", "$ shell line b", "$ shell line c", "first", "SECOND", "third")
	if len(vt.scrollback) != 0 {
		t.Fatalf("screen scrolled although the block fits: %q", vt.scrollback)
	}
}

// A block that does not fit below the cursor scrolls the screen up - nothing is overwritten,
// the lines pushed out go to the scrollback.
func TestInlineBlockScrollsWhenItDoesNotFit(t *testing.T) {
	vt := shellScreen(24, 6, 4) // cursor on row 4 of 6: only two rows left
	d := inlineRenderer(24, 4)

	drawRows(d, "one", "two", "three", "four")
	_, _ = d.DiffAndFlush(vt, false)
	expectScreen(t, vt, "$ shell line c", "$ shell line d", "one", "two", "three", "four")
	if !reflect.DeepEqual(vt.scrollback, []string{"$ shell line a", "$ shell line b"}) {
		t.Fatalf("scrollback = %q", vt.scrollback)
	}

	// Updates after the scroll land on the block's rows, wherever they are now.
	drawRows(d, "ONE", "two", "three", "FOUR")
	_, _ = d.DiffAndFlush(vt, false)
	expectScreen(t, vt, "$ shell line c", "$ shell line d", "ONE", "two", "three", "FOUR")
}

// Growing reserves rows below the block; shrinking erases the rows given up.
func TestInlineBlockGrowsAndShrinks(t *testing.T) {
	vt := shellScreen(24, 8, 2)
	d := inlineRenderer(24, 2)
	drawRows(d, "a", "b")
	_, _ = d.DiffAndFlush(vt, false)

	d.SetInlineHeight(4)
	drawRows(d, "a", "b", "c", "d")
	_, _ = d.DiffAndFlush(vt, false)
	expectScreen(t, vt, "$ shell line a", "$ shell line b", "a", "b", "c", "d")

	d.SetInlineHeight(1)
	drawRows(d, "only")
	_, _ = d.DiffAndFlush(vt, false)
	expectScreen(t, vt, "$ shell line a", "$ shell line b", "only")

	// Growing at the bottom of the screen scrolls, and the block stays intact.
	d.SetInlineHeight(7)
	drawRows(d, "r1", "r2", "r3", "r4", "r5", "r6", "r7")
	_, _ = d.DiffAndFlush(vt, false)
	expectScreen(t, vt, "$ shell line b", "r1", "r2", "r3", "r4", "r5", "r6", "r7")
}

// On exit the block stays on screen and the cursor is handed back on the line below it.
func TestInlineExitLeavesBlockAndParksCursorBelow(t *testing.T) {
	vt := shellScreen(24, 8, 2)
	d := inlineRenderer(24, 2)
	d.Cursor = CursorState{X: 3, Y: 0, Visible: true}
	drawRows(d, "name: _", "help")
	_, _ = d.DiffAndFlush(vt, false)
	if vt.x != 3 || vt.y != 2 || !vt.cursorShown {
		t.Fatalf("hardware cursor at (%d,%d) shown=%v, want (3,2) shown", vt.x, vt.y, vt.cursorShown)
	}

	if err := d.ClearGraphics(vt); err != nil {
		t.Fatal(err)
	}
	expectScreen(t, vt, "$ shell line a", "$ shell line b", "name: _", "help")
	if vt.x != 0 || vt.y != 4 {
		t.Fatalf("cursor after exit at (%d,%d), want column 0 of the row below the block (0,4)", vt.x, vt.y)
	}
}

// After a terminal resize the block is repainted from its first row and everything that
// reflowed below it is erased; after a resume a new block starts at the cursor.
func TestInlineResizeAndResume(t *testing.T) {
	vt := shellScreen(24, 8, 1)
	d := inlineRenderer(24, 2)
	drawRows(d, "alpha", "beta")
	_, _ = d.DiffAndFlush(vt, false)

	// Simulate reflow debris below the block's first row, then a resize.
	copy(vt.rows[3], []rune("debris"))
	d.Resize(24, 2)
	drawRows(d, "alpha", "beta")
	_, _ = d.DiffAndFlush(vt, false)
	expectScreen(t, vt, "$ shell line a", "alpha", "beta")

	// Suspend: the shell prints below the block; resume: the block starts over at the cursor.
	_ = d.ClearGraphics(vt)
	vt.typeLine("[1]+  Stopped")
	vt.typeLine("$ fg")
	d.ResetInline()
	drawRows(d, "alpha", "beta")
	_, _ = d.DiffAndFlush(vt, false)
	expectScreen(t, vt, "$ shell line a", "alpha", "beta", "[1]+  Stopped", "$ fg", "alpha", "beta")
}

// An inline block writes its content, not its width: rows are not padded with spaces up to the
// right edge (a terminal re-wraps those into extra lines when the window is narrowed later),
// and a full repaint clears what was on the rows before.
func TestInlineRowsAreNotPaddedToTheRightEdge(t *testing.T) {
	vt := shellScreen(40, 8, 1)
	d := inlineRenderer(40, 2)
	drawRows(d, "a long first line of text", "second")
	out, _ := d.DiffEncode(false)
	if n := bytes.Count(out, []byte(" ")); n > len("a long first line of text") {
		t.Fatalf("inline frame wrote %d spaces for two short rows: rows are padded to the full width", n)
	}
	_, _ = vt.Write(out)
	expectScreen(t, vt, "$ shell line a", "a long first line of text", "second")

	// A forced full repaint with shorter content leaves nothing of the old rows behind.
	d.Resize(40, 2)
	drawRows(d, "short", "")
	_, _ = d.DiffAndFlush(vt, false)
	expectScreen(t, vt, "$ shell line a", "short")
}

// Between frames the hidden cursor rests on the block's last row, so that whatever writes to
// the terminal next behind the renderer's back - the shell's job-control message when the
// program is suspended, a crash report, another process - starts below the block rather than
// on top of it.
func TestInlineCursorRestsOnTheLastRowOfTheBlock(t *testing.T) {
	vt := shellScreen(40, 10, 2)
	d := inlineRenderer(40, 3)
	drawRows(d, "one", "two", "three")
	_, _ = d.DiffAndFlush(vt, false)
	top := vt.y - 2
	// Change only the first row: the cursor still ends on the last one.
	drawRows(d, "ONE", "two", "three")
	_, _ = d.DiffAndFlush(vt, false)
	if vt.y != top+2 {
		t.Fatalf("after a frame that only touched the first row the cursor is on block row %d, want the last row (2)", vt.y-top)
	}
	// What the shell prints on suspend: a line break, then its message.
	_, _ = vt.Write([]byte("\r\n[1]+  Stopped"))
	expectScreen(t, vt, "$ shell line a", "$ shell line b", "ONE", "two", "three", "[1]+  Stopped")

	// A visible cursor (a focused input) is left where the application wants it.
	d2 := inlineRenderer(40, 3)
	vt2 := shellScreen(40, 10, 1)
	drawRows(d2, "name: ", "", "help")
	d2.Cursor = CursorState{Visible: true, X: 6, Y: 0}
	_, _ = d2.DiffAndFlush(vt2, false)
	if !vt2.cursorShown || vt2.x != 6 || vt2.y != 1 {
		t.Fatalf("visible cursor at (%d,%d) shown=%v, want (6,1) shown", vt2.x, vt2.y, vt2.cursorShown)
	}
	// The frame saved the block's last row all the same: the terminal backend goes back to it
	// on suspend, and the shell's message lands below the block, not in the input.
	_, _ = vt2.Write([]byte(SeqRestoreCursor + "\r\n[1]+  Stopped"))
	expectScreen(t, vt2, "$ shell line a", "name:", "", "help", "[1]+  Stopped")
}

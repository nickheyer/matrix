package term

import (
	"reflect"
	"testing"
)

// A window that gets shorter can drop the rows below the cursor: Konsole (Screen::resizeImage)
// and xterm with resizeGravity NorthWest scroll lines into the history only as far as needed to
// keep the CURSOR on screen and cut everything below the new bottom. When the inline block's
// last rows are cut that way, the block no longer has the rows the renderer believes it has:
// relative moves down to them are clamped at the bottom of the screen, the renderer's idea of
// the cursor row is wrong from then on, and every later frame draws its rows too high - over the
// shell output above the block.
func TestInlineResizeCutsRowsBelowCursor(t *testing.T) {
	vt := newRVVT(20, 10)
	vt.typeLine("$ a")
	vt.typeLine("$ b")
	vt.typeLine("$ c")
	blk := startInlineBlock(vt)

	d := inlineRenderer(20, 6)
	d.Cursor = CursorState{X: 2, Y: 0, Visible: true} // a focused input on the block's first row
	drawRows(d, "R0", "R1", "R2", "R3", "R4", "R5")
	out, _ := d.DiffEncode(false)
	_, _ = vt.Write(out)
	inlineCheck(t, vt, d, blk, "first frame")

	// The window is made 3 rows shorter; the block still fits the new height (6 <= 7). The
	// runtime: Resize(width, block height) on the event, SetInlineHeight from the next layout,
	// then a forced frame.
	vt.resize(20, 7)
	d.Resize(20, d.Back.Height)
	d.SetInlineHeight(min(6, vt.h))
	drawRows(d, "R0", "R1", "R2", "R3", "R4", "R5")
	out, _ = d.DiffEncode(true)
	_, _ = vt.Write(out)

	// An ordinary update of the block's first row afterwards.
	drawRows(d, "R0 edited", "R1", "R2", "R3", "R4", "R5")
	out, _ = d.DiffEncode(false)
	_, _ = vt.Write(out)

	want := []string{"$ c", "R0 edited", "R1", "R2", "R3", "R4", "R5"}
	got := make([]string, vt.h)
	for y := range got {
		got[y] = vt.row(y)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("screen after the window got shorter:\n got %q\nwant %q", got, want)
	}
	inlineCheck(t, vt, d, blk, "after resize")
}

// The program learns about a resize only after the terminal has applied it (SIGWINCH, then the
// event loop), so a frame written in between - an animation tick, a frame already in the PTY
// buffer - is interpreted against the new screen. When the window got shorter and cut the
// block's last rows (Konsole, xterm NorthWest gravity), a cursor-down to one of those rows is
// clamped at the bottom of the screen: that frame's update lands on the wrong row, and the
// erase that the resize then triggers starts above the block and wipes the shell output.
func TestInlineFrameWrittenAcrossAResize(t *testing.T) {
	vt := newRVVT(20, 10)
	vt.typeLine("$ a")
	vt.typeLine("$ b")
	vt.typeLine("$ c")
	blk := startInlineBlock(vt)

	d := inlineRenderer(20, 6)
	d.Cursor = CursorState{X: 2, Y: 0, Visible: true}
	drawRows(d, "R0", "R1", "R2", "R3", "R4", "spin -")
	out, _ := d.DiffEncode(false)
	_, _ = vt.Write(out)
	inlineCheck(t, vt, d, blk, "first frame")

	// The terminal shrinks; before the resize event is handled, a spinner frame is written.
	vt.resize(20, 7)
	drawRows(d, "R0", "R1", "R2", "R3", "R4", "spin \\")
	out, _ = d.DiffEncode(false)
	_, _ = vt.Write(out)

	// Then the resize event: Resize, refit (the block still fits: 6 <= 7), forced frame.
	d.Resize(20, d.Back.Height)
	d.SetInlineHeight(min(6, vt.h))
	drawRows(d, "R0", "R1", "R2", "R3", "R4", "spin |")
	out, _ = d.DiffEncode(true)
	_, _ = vt.Write(out)

	// Every shell line is still there - on screen or scrolled into the history - and the
	// block is intact below them.
	var all []string
	all = append(all, vt.history...)
	for y := 0; y < vt.h; y++ {
		all = append(all, vt.row(y))
	}
	want := []string{"$ a", "$ b", "$ c", "R0", "R1", "R2", "R3", "R4", "spin |"}
	if !reflect.DeepEqual(all, want) {
		t.Fatalf("history + screen after a frame crossed the resize:\n got %q\nwant %q", all, want)
	}
	inlineCheck(t, vt, d, blk, "after resize")
}

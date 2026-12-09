package term

import "testing"

// ClearGraphics hands the terminal back below an inline block and forgets the block, so the
// next frame starts a new block on the cursor's line. That new block is empty on the terminal,
// but the renderer still diffed it against the old block's cells and wrote only the cells that
// differ: the new block showed the changed cells and nothing else.
func TestInlineFrameAfterClearGraphics(t *testing.T) {
	vt := newRVVT(24, 10)
	vt.typeLine("$ ./install")

	d := inlineRenderer(24, 2)
	drawRows(d, "status: working", "progress 1/3")
	out, _ := d.DiffEncode(false)
	_, _ = vt.Write(out)

	if err := d.ClearGraphics(vt); err != nil {
		t.Fatal(err)
	}
	blk := startInlineBlock(vt)

	drawRows(d, "status: working", "progress 2/3")
	out, _ = d.DiffEncode(false)
	_, _ = vt.Write(out)
	inlineCheck(t, vt, d, blk, "frame after ClearGraphics")
	if got := vt.row(blk.topAbs - vt.scrolled); got != "status: working" {
		t.Fatalf("new block's first row shows %q, want %q", got, "status: working")
	}
}

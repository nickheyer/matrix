package term

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/rivo/uniseg"
)

var inlinePalette = []style.Color{style.Default, style.RGB(200, 30, 30), style.RGB(30, 200, 30), style.ANSI256(33)}

// inlineScribble writes n random cells (ASCII, spaces, wide glyphs, hyperlinked text; random
// colours) into d.Back.
func inlineScribble(rng *rand.Rand, d *DiffRenderer, n int) {
	b := d.Back
	if b.Width == 0 || b.Height == 0 {
		return
	}
	for i := 0; i < n; i++ {
		x, y := rng.Intn(b.Width), rng.Intn(b.Height)
		c := Cell{Rune: rune('a' + rng.Intn(26)), Width: 1, FG: inlinePalette[rng.Intn(len(inlinePalette))], BG: inlinePalette[rng.Intn(len(inlinePalette))]}
		switch rng.Intn(7) {
		case 0:
			c.Rune, c.FG, c.BG = ' ', style.Default, style.Default
		case 1:
			c.Rune, c.Width = '中', 2
		case 2:
			c.LinkID = b.InternLink(fmt.Sprintf("https://e.x/%d", rng.Intn(3)))
		}
		b.SetCell(x, y, c)
	}
}

// inlineImages replaces d.Back's native image placements with up to two random Kitty or Sixel
// placements inside the block.
func inlineImages(rng *rand.Rand, d *DiffRenderer) {
	b := d.Back
	clear(b.Images)
	b.Images = b.Images[:0]
	for i, n := 0, rng.Intn(3); i < n; i++ {
		pb := NewPixelBuffer(4, 4)
		for p := range pb.Pix {
			pb.Pix[p] = byte(rng.Intn(4) * 80)
		}
		r := Rect{X: rng.Intn(b.Width), Y: rng.Intn(b.Height)}
		r.W, r.H = 1+rng.Intn(b.Width-r.X), 1+rng.Intn(b.Height-r.Y)
		proto := GraphicsKitty
		if rng.Intn(2) == 0 {
			proto = GraphicsSixel
		}
		b.Images = append(b.Images, ImagePlacement{ID: uint32(10 + i), Rect: r, Protocol: proto, Pixels: pb, Hash: pb.ContentHash()})
	}
	b.ExternalDirty = true
}

// TestInlineModelProperty drives an inline renderer through random frames - random
// content, hyperlinks, Kitty and Sixel placements, block height changes, forced repaints, frames
// with nothing to write, cursor visibility and moves, terminal resizes (narrower, wider,
// shorter, taller), and suspend/resume - exactly the calls the runtime makes, and after every
// frame checks the emulated terminal against what the renderer believes.
func TestInlineModelProperty(t *testing.T) {
	seeds := int64(250)
	if raceBuild {
		seeds = 30
	}
	for seed := int64(1); seed <= seeds; seed++ {
		runInlineSeed(t, seed, 200, false)
		runInlineSeed(t, seed, 200, true)
	}
}

// runInlineSeed runs one random sequence. keepBottom selects xterm's resize behaviour (the
// bottom line stays fixed) instead of Konsole's (the cursor line stays, rows below are cut).
func runInlineSeed(t *testing.T, seed int64, steps int, keepBottom bool) {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	W, H := 4+rng.Intn(9), 2+rng.Intn(8)
	vt := newRVVT(W, H)
	vt.keepBottom = keepBottom
	for i, n := 0, rng.Intn(H+2); i < n; i++ {
		vt.typeLine(fmt.Sprintf("$ l%d", i))
	}
	d := NewDiffRenderer(W, H, style.ProfileTrueColor)
	d.Inline = true
	d.SyncOutput = rng.Intn(2) == 0
	d.SyncHold = d.SyncOutput && rng.Intn(3) == 0
	d.SetInlineHeight(1 + rng.Intn(H))
	blk := startInlineBlock(vt)
	inlineScribble(rng, d, W*d.Back.Height)

	for step := 0; step < steps; step++ {
		force := false
		switch op := rng.Intn(16); {
		case op == 0:
			d.SetInlineHeight(1 + rng.Intn(vt.h))
			inlineScribble(rng, d, rng.Intn(vt.w*d.Back.Height+1))
		case op == 1:
			force = true
		case op == 2:
			// A resize event that changes nothing on the terminal.
			d.Resize(vt.w, d.Back.Height)
			inlineScribble(rng, d, rng.Intn(vt.w*d.Back.Height+1))
			force = true
		case op == 3:
			// The window is resized. The terminal adjusts its screen first; then the runtime
			// calls Resize(width, block height), refits the block in the next layout, and
			// forces a frame.
			nw, nh := 4+rng.Intn(9), 2+rng.Intn(8)
			vt.resize(nw, nh)
			for k, s := range blk.shell {
				blk.shell[k] = inlineTruncate(s, nw)
			}
			// The block now starts where the cursor's block row says it does, or at the top
			// of the screen if its first row went into the history.
			blk.topAbs = inlineTopAfterResize(vt, d, blk)
			d.Resize(nw, d.Back.Height)
			d.SetInlineHeight(min(d.Back.Height+rng.Intn(3)-1, nh))
			inlineScribble(rng, d, rng.Intn(nw*d.Back.Height+1))
			force = true
		case op == 4:
			// Suspend: the program hands the terminal back, the shell prints, the program resumes.
			if err := d.ClearGraphics(vt); err != nil {
				t.Fatal(err)
			}
			for i, n := 0, rng.Intn(3); i < n; i++ {
				vt.typeLine(fmt.Sprintf("$ s%d", step))
			}
			d.ResetInline()
			d.Resize(vt.w, d.Back.Height)
			blk = startInlineBlock(vt)
			force = true
		case op == 5:
			d.Cursor = CursorState{X: rng.Intn(vt.w + 1), Y: rng.Intn(d.Back.Height + 1), Visible: rng.Intn(3) > 0, Shape: CursorShape(rng.Intn(3))}
		case op == 6:
			inlineImages(rng, d)
		case op == 7:
			// The renderer hands the terminal back (ClearGraphics) and is then drawn again
			// without a ResetInline: a new block starts below the old one.
			if err := d.ClearGraphics(vt); err != nil {
				t.Fatal(err)
			}
			blk = startInlineBlock(vt)
		case op == 8:
			// The window is resized and frames are written before the program hears of it.
			// (The window keeps room for the block and does not get narrower: narrower
			// windows wrap the old frame's long rows, which no renderer can predict.)
			nw, nh := vt.w+rng.Intn(3), d.Back.Height+rng.Intn(4)
			vt.resize(nw, nh)
			for k := rng.Intn(3); k > 0; k-- {
				inlineScribble(rng, d, 1+rng.Intn(4))
				out, _ := d.DiffEncode(false)
				_, _ = vt.Write(out)
				if top := blk.topAbs - vt.scrolled; !keepBottom && vt.y != top+d.inlineRow {
					t.Fatalf("seed %d step %d: frame across a resize: terminal cursor on block row %d, renderer believes %d", seed, step, vt.y-top, d.inlineRow)
				}
			}
			blk.topAbs = inlineTopAfterResize(vt, d, blk)
			d.Resize(nw, d.Back.Height)
			d.SetInlineHeight(min(d.Back.Height+rng.Intn(3)-1, nh))
			inlineScribble(rng, d, rng.Intn(nw*d.Back.Height+1))
			force = true
		case op <= 10:
			// Nothing changes: the frame must be discarded without losing track of the cursor.
		default:
			inlineScribble(rng, d, 1+rng.Intn(4))
		}
		out, _ := d.DiffEncode(force)
		_, _ = vt.Write(out)
		inlineCheck(t, vt, d, blk, fmt.Sprintf("seed %d step %d (W=%d H=%d h=%d)", seed, step, vt.w, vt.h, d.Back.Height))
	}

	if err := d.ClearGraphics(vt); err != nil {
		t.Fatal(err)
	}
	top := blk.topAbs - vt.scrolled
	want := min(top+d.Front.Height, vt.h-1)
	if vt.y != want || vt.x != 0 {
		t.Fatalf("seed %d: cursor after exit at (%d,%d), want (0,%d) below the block", seed, vt.x, vt.y, want)
	}
	// A second ClearGraphics has nothing left to do.
	var again inlineSink
	if err := d.ClearGraphics(&again); err != nil || len(again) != 0 {
		t.Fatalf("seed %d: second ClearGraphics wrote %q (err %v)", seed, []byte(again), err)
	}
}

// inlineTopAfterResize is the absolute line the block is redrawn from by the frame that follows a
// resize: the line its first row is on, or the top of the screen if that line went into the
// history. On xterm a shorter window can push the cursor's own line into the history, which
// leaves the cursor on the top row, on a line of the block further down or below it: then the
// block is redrawn from wherever the renderer's relative move to its first row ends.
func inlineTopAfterResize(vt *inlineVT, d *DiffRenderer, blk *inlineBlock) int {
	if vt.keepBottom {
		return max(0, vt.y-d.inlineRow) + vt.scrolled
	}
	return max(blk.topAbs, vt.scrolled)
}

// inlineTruncate cuts s to the cells of a w-column line (a wide glyph cut in half is dropped).
func inlineTruncate(s string, w int) string {
	out, used := "", 0
	for _, r := range s {
		rw := uniseg.StringWidth(string(r))
		if used+rw > w {
			break
		}
		out += string(r)
		used += rw
	}
	return strings.TrimRight(out, " ")
}

type inlineSink []byte

func (s *inlineSink) Write(p []byte) (int, error) { *s = append(*s, p...); return len(p), nil }

package term_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// kittyRig drives a DiffRenderer and mirrors every emitted byte into one simulator per terminal
// dialect, asserting after each frame that both terminals show exactly the rendered placements.
type kittyRig struct {
	t     *testing.T
	dr    *term.DiffRenderer
	sims  []*matrixtest.KittySim
	out   bytes.Buffer
	clock time.Time
	caps  term.Capabilities
}

func newKittyRig(t *testing.T, w, h int) *kittyRig {
	t.Helper()
	r := &kittyRig{
		t:     t,
		dr:    term.NewDiffRenderer(w, h, style.ProfileTrueColor),
		clock: time.Unix(1_700_000_000, 0),
		caps:  term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 4, CellHeightPx: 8},
		sims: []*matrixtest.KittySim{
			matrixtest.NewKittySim(matrixtest.KittyDialectKitty),
			matrixtest.NewKittySim(matrixtest.KittyDialectKonsole),
		},
	}
	r.dr.Back.Caps = r.caps
	r.dr.Now = func() time.Time { return r.clock }
	// Like a real application, the renderer draws on the alternate screen.
	r.feed("\x1b[?1049h")
	return r
}

// feed sends raw bytes to every simulated terminal (bytes the renderer itself did not produce:
// mode switches by the terminal backend, or terminal-side events such as a display erase).
func (r *kittyRig) feed(raw string) {
	for _, sim := range r.sims {
		sim.Feed(raw)
	}
}

// only restricts the rig to one terminal dialect.
func (r *kittyRig) only(d matrixtest.KittyDialect) *matrixtest.KittySim {
	for _, sim := range r.sims {
		if sim.Dialect == d {
			r.sims = []*matrixtest.KittySim{sim}
			return sim
		}
	}
	r.t.Fatalf("no %s simulator in the rig", d)
	return nil
}

// resize resizes the renderer the way the engine does on a ResizeEvent.
func (r *kittyRig) resize(w, h int) {
	r.dr.Resize(w, h)
	r.dr.Back.Caps = r.caps
}

// begin clears the back buffer for the next frame.
func (r *kittyRig) begin() *term.Buffer {
	r.dr.Back.Clear(style.RGB(16, 16, 24))
	return r.dr.Back
}

// emit diffs the frame and feeds every simulator, without asserting the outcome.
func (r *kittyRig) emit(phase string, forceFull bool) string {
	r.t.Helper()
	r.clock = r.clock.Add(50 * time.Millisecond)
	r.out.Reset()
	if _, err := r.dr.DiffAndFlush(&r.out, forceFull); err != nil {
		r.t.Fatalf("[%s] flush: %v", phase, err)
	}
	raw := r.out.String()
	for _, sim := range r.sims {
		sim.Consume(r.t, phase, raw)
	}
	return raw
}

// flush diffs the frame, feeds every simulator, and verifies terminal state == rendered state
// with no command rejected by any terminal.
func (r *kittyRig) flush(phase string, forceFull bool) string {
	r.t.Helper()
	raw := r.emit(phase, forceFull)
	for _, sim := range r.sims {
		if rep := sim.TakeReplies(); rep != "" {
			r.t.Fatalf("[%s/%s] the terminal rejected a command: %q", sim.Dialect, phase, rep)
		}
		if err := sim.CheckPlacements(r.dr.Front.Images); err != nil {
			r.t.Fatalf("[%s/%s] terminal placements diverged from the rendered frame: %v", sim.Dialect, phase, err)
		}
	}
	return raw
}

// deliverReplies hands every terminal's error replies to the renderer through the real input
// parser, the way the engine does, and reports whether any concerned a believed-stored image.
func (r *kittyRig) deliverReplies() bool {
	r.t.Helper()
	concerned := false
	for _, sim := range r.sims {
		var p term.InputParser
		for _, ev := range p.Feed([]byte(sim.TakeReplies()), true) {
			ge, ok := ev.(term.KittyGraphicsEvent)
			if !ok {
				r.t.Fatalf("[%s] a graphics reply surfaced as input event %#v", sim.Dialect, ev)
			}
			if !ge.OK && term.IsKittyStoreImageID(uint32(ge.ID)) && r.dr.ReportGraphicsError(uint32(ge.ID)) {
				concerned = true
			}
		}
	}
	return concerned
}

func gradient(w, h int, seed uint8) *term.PixelBuffer {
	pb := term.NewPixelBuffer(w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := (y*w + x) * 4
			pb.Pix[off+0] = uint8(x/4*7) + seed
			pb.Pix[off+1] = uint8(y/4*11) + seed
			pb.Pix[off+2] = seed
			pb.Pix[off+3] = 255
		}
	}
	return pb
}

func countOps(raw string) (uploads, puts, deletes int) {
	return strings.Count(raw, "\x1b_Ga=t,"), strings.Count(raw, "\x1b_Ga=p,"), strings.Count(raw, "\x1b_Ga=d,")
}

func TestKittyStoreUploadsOnceAndReplacesAtomically(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	a := gradient(24, 16, 10) // 6x2 cells
	b := gradient(24, 16, 90)

	// Mount: two placements of the SAME pixels plus one of different pixels -> 2 uploads, 3 puts.
	buf := r.begin()
	buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, a, term.GraphicsKitty)
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, a, term.GraphicsKitty)
	buf.DrawImageWithID(3, term.Rect{X: 20, Y: 1, W: 6, H: 2}, b, term.GraphicsKitty)
	raw := r.flush("mount", false)
	if up, puts, dels := countOps(raw); up != 2 || puts != 3 || dels != 0 {
		t.Fatalf("mount: uploads=%d puts=%d deletes=%d, want 2/3/0", up, puts, dels)
	}
	if !strings.Contains(raw, ",o=z,") {
		t.Fatalf("mount: uploads must be zlib compressed: %q", raw)
	}

	// Steady frame: zero bytes.
	buf = r.begin()
	buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, a, term.GraphicsKitty)
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, a, term.GraphicsKitty)
	buf.DrawImageWithID(3, term.Rect{X: 20, Y: 1, W: 6, H: 2}, b, term.GraphicsKitty)
	if raw = r.flush("steady", false); raw != "" {
		t.Fatalf("steady frame emitted %d bytes: %q", len(raw), raw)
	}

	// Slot 1 swaps to pixels the terminal already stores: one put, then one delete, no upload.
	buf = r.begin()
	buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, b, term.GraphicsKitty)
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, a, term.GraphicsKitty)
	buf.DrawImageWithID(3, term.Rect{X: 20, Y: 1, W: 6, H: 2}, b, term.GraphicsKitty)
	raw = r.flush("swap", false)
	if up, puts, dels := countOps(raw); up != 0 || puts != 1 || dels != 1 {
		t.Fatalf("swap: uploads=%d puts=%d deletes=%d, want 0/1/1", up, puts, dels)
	}
	if strings.Index(raw, "a=p,") > strings.Index(raw, "a=d,") {
		t.Fatalf("swap: the replacement must be placed before the old placement is deleted: %q", raw)
	}

	// Brand-new pixels in slot 2, slot 3 moves and restacks, slot 1 unmounts.
	c := gradient(24, 16, 170)
	buf = r.begin()
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, c, term.GraphicsKitty)
	buf.DrawImageWithID(3, term.Rect{X: 12, Y: 2, W: 6, H: 2}, b, term.GraphicsKitty) // overlaps slot 2 -> z=1
	raw = r.flush("replace_move_unmount", false)
	if up, puts, dels := countOps(raw); up != 1 || puts != 2 || dels != 2 {
		t.Fatalf("replace_move_unmount: uploads=%d puts=%d deletes=%d, want 1/2/2", up, puts, dels)
	}
	if !strings.Contains(raw, ",z=1,") {
		t.Fatalf("overlapping placement must carry z=1: %q", raw)
	}
	if last := strings.LastIndex(raw, "a=p,"); last > strings.Index(raw, "a=d,") {
		t.Fatalf("every put must precede every delete: %q", raw)
	}

	// Forced full cell redraw: all cells rewritten, placements re-put, nothing re-uploaded or deleted.
	buf = r.begin()
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, c, term.GraphicsKitty)
	buf.DrawImageWithID(3, term.Rect{X: 12, Y: 2, W: 6, H: 2}, b, term.GraphicsKitty)
	raw = r.flush("force_full", true)
	if up, puts, dels := countOps(raw); up != 0 || puts != 2 || dels != 0 {
		t.Fatalf("force_full: uploads=%d puts=%d deletes=%d, want 0/2/0", up, puts, dels)
	}

	// Terminal resize: nothing the terminal held can be trusted (the same event follows a
	// suspend/resume, where kitty frees every image). Both placed images are uploaded again
	// under fresh ids and re-put, and only then are the 3 previously stored images freed.
	r.resize(44, 14)
	buf = r.begin()
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, c, term.GraphicsKitty)
	buf.DrawImageWithID(3, term.Rect{X: 12, Y: 2, W: 6, H: 2}, b, term.GraphicsKitty)
	raw = r.flush("resize", false)
	if up, puts, dels := countOps(raw); up != 2 || puts != 2 || dels != 3 {
		t.Fatalf("resize: uploads=%d puts=%d deletes=%d, want 2/2/3", up, puts, dels)
	}
	if strings.Count(raw, "a=d,d=I,") != 3 || strings.LastIndex(raw, "a=p,") > strings.Index(raw, "a=d,") {
		t.Fatalf("resize must free the forgotten images only after every placement is re-put: %q", raw)
	}

	// A text cell rewritten under a placement refreshes that placement with a put only.
	buf = r.begin()
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, c, term.GraphicsKitty)
	buf.DrawImageWithID(3, term.Rect{X: 12, Y: 2, W: 6, H: 2}, b, term.GraphicsKitty)
	buf.SetCell(10, 1, term.Cell{Rune: ' ', Width: 1, FG: style.Default, BG: style.RGB(90, 0, 0)})
	raw = r.flush("touched", false)
	if up, puts, dels := countOps(raw); up != 0 || puts != 1 || dels != 0 {
		t.Fatalf("touched: uploads=%d puts=%d deletes=%d, want 0/1/0", up, puts, dels)
	}

	for _, sim := range r.sims {
		if sim.Stats.DeleteAlls != 0 {
			t.Fatalf("[%s] normal operation must never delete every placement", sim.Dialect)
		}
		if sim.Stats.Uploads != 5 || sim.Stats.CompressedUploads != 5 {
			t.Fatalf("[%s] uploads=%d compressed=%d, want 5/5", sim.Dialect, sim.Stats.Uploads, sim.Stats.CompressedUploads)
		}
	}

	// Shutdown frees every stored image; a real kitty ends with nothing stored and nothing placed.
	var cg bytes.Buffer
	if err := r.dr.ClearGraphics(&cg); err != nil {
		t.Fatal(err)
	}
	for _, sim := range r.sims {
		sim.Consume(t, "clear_graphics", cg.String())
		if sim.PlacementCount() != 0 {
			t.Fatalf("[%s] %d placements survived ClearGraphics", sim.Dialect, sim.PlacementCount())
		}
		if sim.Dialect == matrixtest.KittyDialectKitty && sim.StoredImages() != 0 {
			t.Fatalf("[kitty] %d images still stored after ClearGraphics", sim.StoredImages())
		}
		if sim.Stats.DeleteAlls != 0 {
			t.Fatalf("[%s] ClearGraphics must not blanket-delete other programs' images", sim.Dialect)
		}
	}
	cg.Reset()
	if err := r.dr.ClearGraphics(&cg); err != nil || cg.Len() != 0 {
		t.Fatalf("second ClearGraphics should be a no-op, wrote %q err=%v", cg.String(), err)
	}
	if err := r.dr.ClearGraphics(nil); err != nil {
		t.Fatal(err)
	}
}

func TestKittyStoreClipOcclusionAndLayersReuseStoredPixels(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	strip := gradient(80, 32, 40) // 20x4 cells at 4x8 px

	// Mount unclipped.
	buf := r.begin()
	buf.DrawImagePrehashed(7, term.Rect{X: 2, Y: 2, W: 20, H: 4}, strip, strip.ContentHash(), term.GraphicsKitty)
	raw := r.flush("mount", false)
	if up, _, _ := countOps(raw); up != 1 {
		t.Fatalf("mount uploads=%d, want 1", up)
	}

	// Scrolled half out of a clip: same stored image, source crop only.
	buf = r.begin()
	buf.PushClip(term.Rect{X: 0, Y: 0, W: 12, H: 4})
	buf.DrawImagePrehashed(7, term.Rect{X: 2, Y: 2, W: 20, H: 4}, strip, strip.ContentHash(), term.GraphicsKitty)
	buf.PopClip()
	if got := buf.Images[0]; got.Rect != (term.Rect{X: 2, Y: 2, W: 10, H: 2}) || got.Src != (term.PixelRect{X: 0, Y: 0, W: 40, H: 16}) || got.Pixels != strip {
		t.Fatalf("clipped placement should share pixels with a crop, got rect=%+v src=%+v", got.Rect, got.Src)
	}
	raw = r.flush("clipped", false)
	if up, puts, dels := countOps(raw); up != 0 || puts != 1 || dels != 0 {
		t.Fatalf("clipped: uploads=%d puts=%d deletes=%d, want 0/1/0", up, puts, dels)
	}
	if !strings.Contains(raw, ",x=0,y=0,w=40,h=16,c=10,r=2,") {
		t.Fatalf("clipped put must crop server-side: %q", raw)
	}

	// An opaque overlay card splits the strip into 4 native pieces: still zero uploads.
	buf = r.begin()
	buf.DrawImagePrehashed(7, term.Rect{X: 2, Y: 2, W: 20, H: 4}, strip, strip.ContentHash(), term.GraphicsKitty)
	card := term.Rect{X: 8, Y: 3, W: 6, H: 2}
	buf.OccludeImagesInRect(card)
	buf.FillRect(card, style.RGB(250, 250, 250), ' ')
	if len(buf.Images) != 4 {
		t.Fatalf("expected 4 sub-placements around the card, got %d", len(buf.Images))
	}
	for _, im := range buf.Images {
		if im.Pixels != strip || im.Hash != strip.ContentHash() || !im.Rect.Intersect(card).Empty() {
			t.Fatalf("sub-placement must share the source pixels and avoid the card: %+v", im)
		}
	}
	raw = r.flush("occluded", false)
	if up, puts, dels := countOps(raw); up != 0 || puts != 4 || dels != 1 {
		t.Fatalf("occluded: uploads=%d puts=%d deletes=%d, want 0/4/1", up, puts, dels)
	}

	// The same occlusion next frame is free.
	buf = r.begin()
	buf.DrawImagePrehashed(7, term.Rect{X: 2, Y: 2, W: 20, H: 4}, strip, strip.ContentHash(), term.GraphicsKitty)
	buf.OccludeImagesInRect(card)
	buf.FillRect(card, style.RGB(250, 250, 250), ' ')
	if raw = r.flush("occluded_steady", false); raw != "" {
		t.Fatalf("steady occlusion emitted %q", raw)
	}

	// Layer compositing: an offscreen layer holding the strip is blitted partially off-screen.
	layer := term.NewBuffer(20, 4)
	layer.Caps = r.dr.Back.Caps
	layer.ClearTransparent()
	layer.DrawImagePrehashed(9, term.Rect{X: 0, Y: 0, W: 20, H: 4}, strip, strip.ContentHash(), term.GraphicsKitty)
	buf = r.begin()
	buf.Blit(layer, 30, 9) // only 10x3 cells stay on screen
	if got := buf.Images[0]; got.Rect != (term.Rect{X: 30, Y: 9, W: 10, H: 3}) || got.Src != (term.PixelRect{X: 0, Y: 0, W: 40, H: 24}) || got.Pixels != strip {
		t.Fatalf("blitted layer placement should crop, got rect=%+v src=%+v", got.Rect, got.Src)
	}
	raw = r.flush("layer_clip", false)
	if up, _, _ := countOps(raw); up != 0 {
		t.Fatalf("layer_clip re-uploaded %d images", up)
	}
}

func TestKittyStoreBackdropTintIsCachedAndReused(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	strip := gradient(80, 16, 77) // 20x2 cells
	hash := strip.ContentHash()
	scrim := style.RGBA(0, 0, 0, 96)

	draw := func(tinted bool) *term.Buffer {
		buf := r.begin()
		buf.DrawImagePrehashed(1, term.Rect{X: 0, Y: 0, W: 20, H: 2}, strip, hash, term.GraphicsKitty)
		buf.DrawImagePrehashed(2, term.Rect{X: 0, Y: 4, W: 20, H: 2}, strip, hash, term.GraphicsKitty)
		if tinted {
			buf.FillRect(term.Rect{X: 0, Y: 0, W: 40, H: 12}, scrim, 0)
		}
		return buf
	}

	draw(false)
	r.flush("mount", false)

	// Backdrop opens: both placements share ONE tinted variant -> exactly one upload.
	buf := draw(true)
	if buf.Images[0].Pixels == strip || buf.Images[0].Pixels != buf.Images[1].Pixels || buf.Images[0].Hash == hash {
		t.Fatalf("tinted placements must share one copy-on-write variant")
	}
	tintedPB := buf.Images[0].Pixels
	if strip.Pix[0] != uint8(77) {
		t.Fatalf("tinting mutated the shared source pixels")
	}
	raw := r.flush("open", false)
	if up, puts, dels := countOps(raw); up != 1 || puts != 2 || dels != 2 {
		t.Fatalf("open: uploads=%d puts=%d deletes=%d, want 1/2/2", up, puts, dels)
	}

	// Held open: the tint cache returns the identical buffer, so the frame is free.
	buf = draw(true)
	if buf.Images[0].Pixels != tintedPB {
		t.Fatalf("steady backdrop re-tinted pixels instead of hitting the tint cache")
	}
	if raw = r.flush("held", false); raw != "" {
		t.Fatalf("held backdrop emitted %q", raw)
	}

	// Close, then re-open: both directions reuse pixels the terminal already stores.
	draw(false)
	raw = r.flush("close", false)
	if up, _, _ := countOps(raw); up != 0 {
		t.Fatalf("close re-uploaded %d images", up)
	}
	draw(true)
	raw = r.flush("reopen", false)
	if up, _, _ := countOps(raw); up != 0 {
		t.Fatalf("reopen re-uploaded %d images", up)
	}

	// A scrim covering only part of a placement tints just that pixel region.
	buf = r.begin()
	buf.DrawImagePrehashed(1, term.Rect{X: 0, Y: 0, W: 20, H: 2}, strip, hash, term.GraphicsKitty)
	buf.FillRect(term.Rect{X: 10, Y: 0, W: 10, H: 1}, scrim, 0)
	part := buf.Images[0].Pixels
	if part == strip || part == tintedPB {
		t.Fatalf("partial scrim should produce its own variant")
	}
	// Cells 10..19 of row 0 map to pixels x=40..79, y=0..7.
	if part.Pix[0] != strip.Pix[0] || part.Pix[40*4] == strip.Pix[40*4] || part.Pix[(8*80+40)*4] != strip.Pix[(8*80+40)*4] {
		t.Fatalf("partial scrim tinted the wrong pixel region")
	}
	r.flush("partial", false)

	// Fully transparent and opaque tints, and empty rects, are no-ops.
	before := buf.Images[0].Pixels
	buf.TintImagesInRect(term.Rect{X: 0, Y: 0, W: 40, H: 12}, style.RGBA(0, 0, 0, 0))
	buf.TintImagesInRect(term.Rect{X: 0, Y: 0, W: 40, H: 12}, style.RGB(1, 2, 3))
	buf.TintImagesInRect(term.Rect{}, scrim)
	buf.TintImagesInRect(term.Rect{X: 100, Y: 100, W: 2, H: 2}, scrim)
	if buf.Images[0].Pixels != before {
		t.Fatalf("no-op tints must not replace pixels")
	}
}

func TestKittyStoreEvictsLRUAndRecyclesLowestIDs(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	// Each image is 6x2 cells = 24x16 px = 1536 bytes; allow ~4 stored images.
	r.dr.KittyStoreBudget = 4 * 1536

	const frames = 60
	for i := 0; i < frames; i++ {
		buf := r.begin()
		buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, gradient(24, 16, uint8(i)), term.GraphicsKitty)
		raw := r.flush(fmt.Sprintf("anim_%d", i), false)
		if up, puts, _ := countOps(raw); up != 1 || puts != 1 {
			t.Fatalf("frame %d: uploads=%d puts=%d, want 1/1", i, up, puts)
		}
	}
	for _, sim := range r.sims {
		// Ids are recycled lowest-first, so 60 unique frames never need more than a handful of ids:
		// this is what keeps Konsole (which never frees image data) bounded.
		if span := sim.Stats.MaxImageID - 0x4D580000; span > 6 {
			t.Fatalf("[%s] image ids grew to base+%d over %d frames; the id pool is not recycling", sim.Dialect, span, frames)
		}
		if sim.Stats.PeakStoredImages > 6 {
			t.Fatalf("[%s] terminal stored %d images at once under a 4-image budget", sim.Dialect, sim.Stats.PeakStoredImages)
		}
		if sim.Stats.Uploads != frames {
			t.Fatalf("[%s] uploads=%d, want %d", sim.Dialect, sim.Stats.Uploads, frames)
		}
	}

	// A two-phase animation that fits the budget is uploaded once per phase and then free.
	r2 := newKittyRig(t, 40, 12)
	phases := []*term.PixelBuffer{gradient(24, 16, 1), gradient(24, 16, 2)}
	total := 0
	for i := 0; i < 20; i++ {
		buf := r2.begin()
		buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, phases[i%2], term.GraphicsKitty)
		raw := r2.flush(fmt.Sprintf("phase_%d", i), false)
		up, _, _ := countOps(raw)
		total += up
		if i >= 2 && len(raw) > 200 {
			t.Fatalf("cached animation frame %d cost %d bytes", i, len(raw))
		}
	}
	if total != 2 {
		t.Fatalf("two-phase animation uploaded %d images, want 2", total)
	}
}

func TestKittyStoreDuplicateSlotIDsInvalidPlacementsAndSixelMix(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	r.dr.Back.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, Sixel: true, CellWidthPx: 4, CellHeightPx: 8}
	a := gradient(24, 16, 5)
	b := gradient(24, 16, 50)

	// Hand-built frame: duplicate slot ids, a nil-pixel placement, an empty rect, and a Sixel image.
	r.begin()
	r.dr.Back.Images = []term.ImagePlacement{
		{ID: 9, Rect: term.Rect{X: 0, Y: 0, W: 6, H: 2}, Protocol: term.GraphicsKitty, Pixels: a, Hash: a.ContentHash()},
		{ID: 9, Rect: term.Rect{X: 8, Y: 0, W: 6, H: 2}, Protocol: term.GraphicsKitty, Pixels: b, Hash: b.ContentHash()},
		{ID: 10, Rect: term.Rect{X: 0, Y: 4, W: 2, H: 2}, Protocol: term.GraphicsKitty},
		{ID: 11, Rect: term.Rect{}, Protocol: term.GraphicsKitty, Pixels: a, Hash: a.ContentHash()},
		{ID: 12, Rect: term.Rect{X: 20, Y: 4, W: 6, H: 2}, Protocol: term.GraphicsSixel, Pixels: a, Hash: a.ContentHash(), Src: term.PixelRect{X: 0, Y: 0, W: 12, H: 16}},
	}
	raw := r.flush("mixed", false)
	if up, puts, _ := countOps(raw); up != 2 || puts != 2 {
		t.Fatalf("mixed: uploads=%d puts=%d, want 2/2", up, puts)
	}
	// Sixel resolves its crop and cell-fitted 24x16 raster lazily at emission.
	if !strings.Contains(raw, "\x1bP0;1;0q\"1;1;24;16") {
		t.Fatalf("expected lazily cropped + scaled Sixel raster: %q", raw)
	}
	for _, sim := range r.sims {
		if sim.PlacementCount() != 2 || sim.Stats.SixelImages != 1 {
			t.Fatalf("[%s] placements=%d sixel=%d, want 2/1", sim.Dialect, sim.PlacementCount(), sim.Stats.SixelImages)
		}
	}
}

// TestKittyStoreRandomizedFramesKeepBothTerminalsConsistent throws long random sequences of
// frames (colliding slot ids, overlaps, clips, layer blits, overlay occlusion, backdrop tints,
// forced redraws, resizes, and a tiny store budget that forces constant eviction + id reuse) at
// the renderer and requires, after every single frame, that a real-kitty model and a Konsole
// model both show exactly the rendered placements with no protocol or no-gap violation.
func TestKittyStoreRandomizedFramesKeepBothTerminalsConsistent(t *testing.T) {
	for _, seed := range []uint64{1, 2, 3, 0xC0FFEE} {
		t.Run(fmt.Sprintf("seed_%x", seed), func(t *testing.T) {
			rng := seed*0x9E3779B97F4A7C15 + 1
			next := func(n int) int {
				rng ^= rng << 13
				rng ^= rng >> 7
				rng ^= rng << 17
				return int(rng>>33) % n
			}

			w, h := 40, 20
			r := newKittyRig(t, w, h)
			r.dr.KittyStoreBudget = 24 * 1024 // a handful of images: constant eviction pressure
			caps := r.caps

			// A pool of source images in a few cell sizes (4x8 px cells).
			type srcImg struct {
				pb     *term.PixelBuffer
				cw, ch int
			}
			var pool []srcImg
			for i := 0; i < 14; i++ {
				cw, ch := 2+next(9), 1+next(4)
				pool = append(pool, srcImg{pb: gradient(cw*4, ch*8, uint8(i*17+3)), cw: cw, ch: ch})
			}

			for frame := 0; frame < 220; frame++ {
				if next(25) == 0 {
					w, h = 30+next(20), 14+next(10)
					r.resize(w, h)
				}
				buf := r.begin()
				n := next(9)
				for i := 0; i < n; i++ {
					src := pool[next(len(pool))]
					rect := term.Rect{X: next(w) - 3, Y: next(h) - 1, W: src.cw, H: src.ch}
					id := uint32(1 + next(12)) // deliberately collides across placements and frames
					switch next(4) {
					case 0:
						clip := term.Rect{X: next(w / 2), Y: next(h / 2), W: 4 + next(w), H: 2 + next(h)}
						buf.PushClip(clip)
						buf.DrawImageWithID(id, rect, src.pb, term.GraphicsKitty)
						buf.PopClip()
					case 1:
						layer := term.NewBuffer(src.cw+2, src.ch+1)
						layer.Caps = caps
						layer.ClearTransparent()
						layer.DrawImageWithID(id, term.Rect{X: 1, Y: 0, W: src.cw, H: src.ch}, src.pb, term.GraphicsKitty)
						buf.Blit(layer, rect.X, rect.Y)
					default:
						buf.DrawImagePrehashed(id, rect, src.pb, src.pb.ContentHash(), term.GraphicsKitty)
					}
				}
				if next(3) == 0 {
					buf.FillRect(term.Rect{X: next(w), Y: next(h), W: 1 + next(w), H: 1 + next(h)}, style.RGBA(0, 0, 0, uint8(40+next(3)*40)), 0)
				}
				if next(3) == 0 {
					occ := term.Rect{X: next(w), Y: next(h), W: 1 + next(10), H: 1 + next(5)}
					buf.OccludeImagesInRect(occ)
					buf.FillRect(occ, style.RGB(240, 240, 240), ' ')
				}
				if next(6) == 0 {
					buf.DemoteImagesInRect(term.Rect{X: next(w), Y: next(h), W: 3, H: 2})
				}
				r.flush(fmt.Sprintf("frame_%d", frame), next(10) == 0)
			}

			for _, sim := range r.sims {
				if sim.Stats.DeleteAlls != 0 {
					t.Fatalf("[%s] stream contained a delete-all", sim.Dialect)
				}
				// Under constant eviction the recycled id pool must stay small even though hundreds
				// of distinct images were uploaded over the run (ids forgotten by a resize sit out
				// a 2 s quarantine, i.e. 40 of these 50 ms frames, before they are reused).
				if span := sim.Stats.MaxImageID - term.KittyImageIDBaseForTest; span > 160 {
					t.Fatalf("[%s] image ids grew to base+%d", sim.Dialect, span)
				}
				if sim.Stats.Uploads < 100 {
					t.Fatalf("[%s] expected eviction to force re-uploads, saw only %d uploads", sim.Dialect, sim.Stats.Uploads)
				}
			}
			var cg bytes.Buffer
			if err := r.dr.ClearGraphics(&cg); err != nil {
				t.Fatal(err)
			}
			for _, sim := range r.sims {
				sim.Consume(t, "clear", cg.String())
				if sim.PlacementCount() != 0 || (sim.Dialect == matrixtest.KittyDialectKitty && sim.StoredImages() != 0) {
					t.Fatalf("[%s] ClearGraphics left placements=%d images=%d", sim.Dialect, sim.PlacementCount(), sim.StoredImages())
				}
			}
		})
	}
}

// Suspend / resume (SIGTSTP -> CSI ? 1049 l, SIGCONT -> CSI ? 1049 h + ResizeEvent): kitty frees
// every image stored on the alternate screen when it is re-entered. The renderer must not keep
// believing they are there, or it would only send puts for ids the terminal no longer has.
func TestKittyStoreRecoversAfterSuspendResume(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	a := gradient(24, 16, 10)
	b := gradient(24, 16, 90)
	draw := func(second *term.PixelBuffer) {
		buf := r.begin()
		buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, a, term.GraphicsKitty)
		buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, second, term.GraphicsKitty)
	}
	draw(a)
	r.flush("mount", false)
	draw(b) // a stays placed once, b is new; nothing is cached-only yet
	r.flush("swap", false)
	draw(a) // b becomes a cached, unreferenced image
	r.flush("swap_back", false)

	// The terminal backend restores and re-enters the alternate screen around the stop.
	r.feed("\x1b[?1049l")
	r.feed("\x1b[?1049h")
	r.resize(40, 12) // the engine handles the ResizeEvent that follows SIGCONT

	draw(a)
	raw := r.flush("resume", true)
	if up, puts, _ := countOps(raw); up != 1 || puts != 2 {
		t.Fatalf("resume: uploads=%d puts=%d, want the placed image re-uploaded once and both slots re-put", up, puts)
	}
	// The cached image was forgotten too: showing it again uploads it instead of placing a ghost.
	draw(b)
	raw = r.flush("cached_after_resume", false)
	if up, _, _ := countOps(raw); up != 1 {
		t.Fatalf("an image cached before the resume must be uploaded again, got %d uploads", up)
	}
	for _, sim := range r.sims {
		if sim.Stats.FailedPuts != 0 || sim.Stats.ErrorReplies != 0 {
			t.Fatalf("[%s] resume produced %d failed puts", sim.Dialect, sim.Stats.FailedPuts)
		}
	}
}

// Konsole's "Clear Scrollback" (CSI 3 J) empties its image store without telling anyone while
// the alternate screen keeps showing its placements. The next put of a cached image fails; the
// error reply must heal the store: everything is uploaded again and the surface comes back.
func TestKittyStoreHealsFromErrorRepliesAfterKonsoleClearHistory(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	sim := r.only(matrixtest.KittyDialectKonsole)
	a := gradient(24, 16, 10)
	b := gradient(24, 16, 90)
	steady := gradient(24, 16, 170)
	draw := func(pb *term.PixelBuffer) {
		buf := r.begin()
		buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, pb, term.GraphicsKitty)
		buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, steady, term.GraphicsKitty)
	}
	draw(a)
	r.flush("mount", false)
	draw(b)
	r.flush("swap", false) // a is now cached in the terminal, unreferenced

	sim.Feed("\x1b[3J") // the user picks "Clear Scrollback"
	if sim.StoredImages() != 0 || sim.PlacementCount() != 2 {
		t.Fatalf("clear-history model: images=%d placements=%d, want 0/2", sim.StoredImages(), sim.PlacementCount())
	}

	// A steady frame cannot notice anything (and nothing is wrong on screen yet).
	draw(b)
	if raw := r.flush("steady_after_clear", false); raw != "" {
		t.Fatalf("steady frame wrote %q", raw)
	}

	// Showing the cached image again: its put fails, the terminal says so.
	draw(a)
	raw := r.emit("stale_put", false)
	if up, puts, _ := countOps(raw); up != 0 || puts != 1 {
		t.Fatalf("stale_put: uploads=%d puts=%d, want 0/1 (the renderer still believes the image is stored)", up, puts)
	}
	if sim.Stats.FailedPuts != 1 {
		t.Fatalf("expected exactly one failed put, got %d", sim.Stats.FailedPuts)
	}
	if !r.deliverReplies() || !r.dr.GraphicsLossPending() {
		t.Fatalf("the ENOENT reply must flag a lost image store")
	}
	r.dr.InvalidateGraphics()
	if r.dr.GraphicsLossPending() {
		t.Fatalf("invalidation must clear the pending loss")
	}

	// The heal frame re-uploads both placed images, re-puts both slots, then frees the old ids.
	draw(a)
	raw = r.flush("heal", true)
	if up, puts, _ := countOps(raw); up != 2 || puts != 2 {
		t.Fatalf("heal: uploads=%d puts=%d, want 2/2", up, puts)
	}
	if strings.LastIndex(raw, "a=p,") > strings.Index(raw, "a=d,d=I,") {
		t.Fatalf("heal must free the forgotten images only after every slot is re-put: %q", raw)
	}
	// Replies that are still in flight for the forgotten ids are ignored.
	for id := uint32(1); id <= 3; id++ {
		if r.dr.ReportGraphicsError(term.KittyImageIDBaseForTest + id) {
			t.Fatalf("a late reply for forgotten image id base+%d must be ignored", id)
		}
	}
	if r.dr.ReportGraphicsError(31) || r.dr.ReportGraphicsError(0) {
		t.Fatalf("replies outside the renderer's id range must be ignored")
	}
	draw(a)
	if raw = r.flush("steady_after_heal", false); raw != "" {
		t.Fatalf("steady frame after heal wrote %q", raw)
	}
}

// kitty rejects any image with a side over 10000 px. A tall image clipped by a scroll view must
// therefore upload only its visible region, and keep doing so as it scrolls.
func TestKittyStoreUploadsVisibleRegionOfOversizeImages(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	tall := term.NewPixelBuffer(40, 12000) // 10 x 1500 cells
	for y := 0; y < tall.Height; y++ {
		for x := 0; x < tall.Width; x++ {
			off := (y*tall.Width + x) * 4
			tall.Pix[off+0] = uint8(y / 8)
			tall.Pix[off+1] = uint8(y / 8 >> 8)
			tall.Pix[off+2] = uint8(x / 4 * 9)
			tall.Pix[off+3] = 255
		}
	}
	hash := tall.ContentHash()
	draw := func(scroll int) {
		buf := r.begin()
		buf.PushClip(term.Rect{X: 0, Y: 2, W: 40, H: 4})
		buf.DrawImagePrehashed(1, term.Rect{X: 0, Y: 2 - scroll, W: 10, H: 1500}, tall, hash, term.GraphicsKitty)
		buf.PopClip()
	}

	draw(0)
	raw := r.flush("mount", false)
	if up, puts, _ := countOps(raw); up != 1 || puts != 1 {
		t.Fatalf("mount: uploads=%d puts=%d, want 1/1", up, puts)
	}
	if !strings.Contains(raw, "a=t,f=32,s=40,v=32,") || strings.Contains(raw, "v=12000") {
		t.Fatalf("only the visible 40x32 px region may be uploaded: %q", raw[strings.Index(raw, "\x1b_G"):][:60])
	}
	if strings.Contains(raw, ",x=") {
		t.Fatalf("the resolved region is placed uncropped: %q", raw)
	}

	draw(0)
	if raw = r.flush("steady", false); raw != "" {
		t.Fatalf("steady frame wrote %d bytes", len(raw))
	}

	// Scrolling shows another region: a new small upload, never the whole source.
	draw(7)
	raw = r.flush("scrolled", false)
	if up, puts, dels := countOps(raw); up != 1 || puts != 1 || dels != 1 {
		t.Fatalf("scrolled: uploads=%d puts=%d deletes=%d, want 1/1/1", up, puts, dels)
	}
	// Scrolling back re-places the region the terminal still stores.
	draw(0)
	raw = r.flush("scrolled_back", false)
	if up, _, _ := countOps(raw); up != 0 {
		t.Fatalf("scrolled_back re-uploaded %d images", up)
	}

	// A visible region that itself exceeds the limit is downscaled to it.
	wide := term.NewPixelBuffer(12000, 8) // 3000 px per cell over 4 cells, fully visible
	for i := 0; i < len(wide.Pix); i += 4 {
		wide.Pix[i], wide.Pix[i+1], wide.Pix[i+2], wide.Pix[i+3] = uint8(i/4/50), 40, 90, 255
	}
	buf := r.begin()
	buf.DrawImageWithID(2, term.Rect{X: 20, Y: 8, W: 4, H: 1}, wide, term.GraphicsKitty)
	raw = r.flush("downscaled", false)
	if !strings.Contains(raw, "a=t,f=32,s=10000,v=8,") {
		t.Fatalf("an over-wide visible region must be downscaled to the limit: %q", raw[strings.Index(raw, "\x1b_Ga=t"):][:60])
	}
	for _, sim := range r.sims {
		if sim.Stats.RejectedUploads != 0 || sim.Stats.FailedPuts != 0 {
			t.Fatalf("[%s] rejected=%d failed=%d", sim.Dialect, sim.Stats.RejectedUploads, sim.Stats.FailedPuts)
		}
	}
}

// Two placements carrying the same id in one frame: the duplicate must not be rehashed onto an
// id that a later placement of the same frame still owns, which would move that placement away
// and only re-create it afterwards (a visible hole without DEC 2026 synchronized output).
func TestKittyStoreDuplicateIDNeverStealsALiveSlot(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	r.dr.SyncOutput = false
	a := gradient(24, 16, 5)
	b := gradient(24, 16, 50)
	rehash := func(id uint32) uint32 {
		id = (id*1664525 + 1013904223) & 0x7FFFFFFF
		if id == 0 {
			id = 1
		}
		return id
	}
	f5 := rehash(5)
	r1 := term.Rect{X: 0, Y: 0, W: 6, H: 2}
	r2 := term.Rect{X: 10, Y: 0, W: 6, H: 2}
	r3 := term.Rect{X: 20, Y: 4, W: 6, H: 2}
	place := func(id uint32, rect term.Rect, pb *term.PixelBuffer) term.ImagePlacement {
		return term.ImagePlacement{ID: id, Rect: rect, Protocol: term.GraphicsKitty, Pixels: pb, Hash: pb.ContentHash()}
	}

	r.begin()
	r.dr.Back.Images = []term.ImagePlacement{place(5, r1, a), place(f5, r2, b)}
	r.flush("mount", false)

	// A duplicate of id 5 appears BEFORE the placement that owns the id 5 would be rehashed to.
	r.begin()
	r.dr.Back.Images = []term.ImagePlacement{place(5, r1, a), place(5, r3, b), place(f5, r2, b)}
	raw := r.flush("duplicate", false)
	if strings.Contains(raw, fmt.Sprintf(",p=%d,", f5)) {
		t.Fatalf("the unchanged placement p=%d must not be touched: %q", f5, raw)
	}
	if _, puts, dels := countOps(raw); puts != 1 || dels != 0 {
		t.Fatalf("duplicate: puts=%d deletes=%d, want 1/0", puts, dels)
	}
	// The same frame again is stable.
	r.begin()
	r.dr.Back.Images = []term.ImagePlacement{place(5, r1, a), place(5, r3, b), place(f5, r2, b)}
	if raw = r.flush("duplicate_steady", false); raw != "" {
		t.Fatalf("steady duplicate frame wrote %q", raw)
	}
}

// Sixel pixels live in the cell grid: after an invalidation (resume, heal) every Sixel image is
// emitted again, and ClearGraphics also frees images an invalidation had only scheduled.
func TestInvalidateGraphicsReemitsSixelAndClearFreesForgottenImages(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	r.caps.Sixel = true
	r.dr.Back.Caps = r.caps
	pb := gradient(24, 16, 33)
	draw := func() {
		buf := r.begin()
		buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, pb, term.GraphicsKitty)
		buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, pb, term.GraphicsSixel)
	}
	draw()
	if raw := r.flush("mount", false); strings.Count(raw, "\x1bP0;1;0q") != 1 {
		t.Fatalf("mount must emit the Sixel image once")
	}
	draw()
	if raw := r.flush("steady", false); raw != "" {
		t.Fatalf("steady frame wrote %q", raw)
	}
	r.dr.InvalidateGraphics()
	r.dr.InvalidateGraphics() // idempotent until the next frame
	draw()
	raw := r.flush("invalidated", false)
	if strings.Count(raw, "\x1bP0;1;0q") != 1 || strings.Count(raw, "a=t,") != 1 || strings.Count(raw, "a=d,d=I,") != 1 {
		t.Fatalf("invalidated frame must re-emit Sixel, re-upload Kitty, and free the old image: %q", raw)
	}

	// Invalidate again and shut down before another frame: both the live and the forgotten
	// image must be freed.
	r.dr.InvalidateGraphics()
	var cg bytes.Buffer
	if err := r.dr.ClearGraphics(&cg); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(cg.String(), "a=d,d=I,"); n != 1 {
		t.Fatalf("ClearGraphics freed %d images, want the 1 forgotten image: %q", n, cg.String())
	}
	for _, sim := range r.sims {
		sim.Consume(t, "clear", cg.String())
		if sim.PlacementCount() != 0 {
			t.Fatalf("[%s] placements survived ClearGraphics", sim.Dialect)
		}
	}

	// An invalidation with nothing placed afterwards still frees what was stored.
	r2 := newKittyRig(t, 40, 12)
	buf := r2.begin()
	buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, pb, term.GraphicsKitty)
	r2.flush("mount", false)
	r2.dr.InvalidateGraphics()
	r2.begin()
	raw = r2.flush("empty_after_invalidate", false)
	if strings.Count(raw, "a=d,d=I,") != 1 {
		t.Fatalf("the forgotten image must be freed even when the next frame places nothing: %q", raw)
	}
	for _, sim := range r2.sims {
		if sim.Dialect == matrixtest.KittyDialectKitty && sim.StoredImages() != 0 {
			t.Fatalf("[kitty] %d images still stored", sim.StoredImages())
		}
	}
}

package term_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/graphics/kitty"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/term/termtest"
)

type kittyRig struct {
	t     *testing.T
	dr    *term.DiffRenderer
	sims  []*termtest.KittySim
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
		sims: []*termtest.KittySim{
			termtest.NewKittySim(termtest.KittyDialectKitty),
			termtest.NewKittySim(termtest.KittyDialectKonsole),
		},
	}
	r.dr.Back.Caps = r.caps
	r.dr.Now = func() time.Time { return r.clock }
	r.feed("\x1b[?1049h")
	return r
}

func (r *kittyRig) feed(raw string) {
	for _, sim := range r.sims {
		sim.Feed(raw)
	}
}

func (r *kittyRig) only(d termtest.KittyDialect) *termtest.KittySim {
	for _, sim := range r.sims {
		if sim.Dialect == d {
			r.sims = []*termtest.KittySim{sim}
			return sim
		}
	}
	r.t.Fatalf("no %s simulator in the rig", d)
	return nil
}

func (r *kittyRig) resize(w, h int) {
	r.dr.Resize(w, h)
	r.dr.Back.Caps = r.caps
}

func (r *kittyRig) begin() *term.Buffer {
	r.dr.Back.Clear(style.RGB(16, 16, 24))
	return r.dr.Back
}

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

func (r *kittyRig) flush(phase string, forceFull bool) string {
	r.t.Helper()
	raw := r.emit(phase, forceFull)
	for _, sim := range r.sims {
		if rep := sim.TakeReplies(); rep != "" {
			r.t.Fatalf("[%s/%s] the terminal rejected a command: %q", sim.Dialect, phase, rep)
		}
		if err := sim.CheckPlacements(r.dr.Front.Images); err != nil {
			r.t.Fatalf("[%s/%s] terminal placements diverged from rendered frame: %v", sim.Dialect, phase, err)
		}
	}
	return raw
}

func (r *kittyRig) deliverReplies() bool {
	r.t.Helper()
	concerned := false
	for _, sim := range r.sims {
		var p term.InputParser
		for _, ev := range p.Feed([]byte(sim.TakeReplies()), true) {
			ge, ok := ev.(term.KittyGraphicsEvent)
			if !ok {
				r.t.Fatalf("[%s] graphics reply surfaced as %#v", sim.Dialect, ev)
			}
			if !ge.OK && kitty.IsStoreImageID(uint32(ge.ID)) && r.dr.ReportGraphicsError(uint32(ge.ID)) {
				concerned = true
			}
		}
	}
	return concerned
}

func gradient(w, h int, seed uint8) *graphics.PixelBuffer {
	pb := graphics.NewPixelBuffer(w, h)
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
	a := gradient(24, 16, 10)
	b := gradient(24, 16, 90)

	buf := r.begin()
	buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, a, graphics.ModeKitty)
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, a, graphics.ModeKitty)
	buf.DrawImageWithID(3, term.Rect{X: 20, Y: 1, W: 6, H: 2}, b, graphics.ModeKitty)
	raw := r.flush("mount", false)
	if up, puts, dels := countOps(raw); up != 2 || puts != 3 || dels != 0 {
		t.Fatalf("mount: uploads=%d puts=%d deletes=%d, want 2/3/0", up, puts, dels)
	}
	if !strings.Contains(raw, ",o=z,") {
		t.Fatalf("mount: uploads must be zlib compressed: %q", raw)
	}

	buf = r.begin()
	buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, a, graphics.ModeKitty)
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, a, graphics.ModeKitty)
	buf.DrawImageWithID(3, term.Rect{X: 20, Y: 1, W: 6, H: 2}, b, graphics.ModeKitty)
	if raw = r.flush("steady", false); raw != "" {
		t.Fatalf("steady frame emitted %d bytes: %q", len(raw), raw)
	}

	buf = r.begin()
	buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, b, graphics.ModeKitty)
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, a, graphics.ModeKitty)
	buf.DrawImageWithID(3, term.Rect{X: 20, Y: 1, W: 6, H: 2}, b, graphics.ModeKitty)
	raw = r.flush("swap", false)
	if up, puts, dels := countOps(raw); up != 0 || puts != 1 || dels != 1 {
		t.Fatalf("swap: uploads=%d puts=%d deletes=%d, want 0/1/1", up, puts, dels)
	}
	if strings.Index(raw, "a=p,") > strings.Index(raw, "a=d,") {
		t.Fatalf("swap: replacement must precede delete: %q", raw)
	}

	c := gradient(24, 16, 170)
	buf = r.begin()
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, c, graphics.ModeKitty)
	buf.DrawImageWithID(3, term.Rect{X: 12, Y: 2, W: 6, H: 2}, b, graphics.ModeKitty)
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

	buf = r.begin()
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, c, graphics.ModeKitty)
	buf.DrawImageWithID(3, term.Rect{X: 12, Y: 2, W: 6, H: 2}, b, graphics.ModeKitty)
	raw = r.flush("force_full", true)
	if up, puts, dels := countOps(raw); up != 0 || puts != 2 || dels != 0 {
		t.Fatalf("force_full: uploads=%d puts=%d deletes=%d, want 0/2/0", up, puts, dels)
	}

	r.resize(44, 14)
	buf = r.begin()
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, c, graphics.ModeKitty)
	buf.DrawImageWithID(3, term.Rect{X: 12, Y: 2, W: 6, H: 2}, b, graphics.ModeKitty)
	raw = r.flush("resize", false)
	if up, puts, dels := countOps(raw); up != 2 || puts != 2 || dels != 3 {
		t.Fatalf("resize: uploads=%d puts=%d deletes=%d, want 2/2/3", up, puts, dels)
	}
	if strings.Count(raw, "a=d,d=I,") != 3 || strings.LastIndex(raw, "a=p,") > strings.Index(raw, "a=d,") {
		t.Fatalf("resize must free forgotten images after puts: %q", raw)
	}

	buf = r.begin()
	buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, c, graphics.ModeKitty)
	buf.DrawImageWithID(3, term.Rect{X: 12, Y: 2, W: 6, H: 2}, b, graphics.ModeKitty)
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

	var cg bytes.Buffer
	if err := r.dr.ClearGraphics(&cg); err != nil {
		t.Fatal(err)
	}
	for _, sim := range r.sims {
		sim.Consume(t, "clear_graphics", cg.String())
		if sim.PlacementCount() != 0 {
			t.Fatalf("[%s] %d placements survived ClearGraphics", sim.Dialect, sim.PlacementCount())
		}
		if sim.Dialect == termtest.KittyDialectKitty && sim.StoredImages() != 0 {
			t.Fatalf("[kitty] %d images still stored after ClearGraphics", sim.StoredImages())
		}
		if sim.Stats.DeleteAlls != 0 {
			t.Fatalf("[%s] ClearGraphics must not blanket-delete", sim.Dialect)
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
	strip := gradient(80, 32, 40)

	buf := r.begin()
	buf.DrawImagePrehashed(7, term.Rect{X: 2, Y: 2, W: 20, H: 4}, strip, strip.ContentHash(), graphics.ModeKitty)
	raw := r.flush("mount", false)
	if up, _, _ := countOps(raw); up != 1 {
		t.Fatalf("mount uploads=%d, want 1", up)
	}

	buf = r.begin()
	buf.PushClip(term.Rect{W: 12, H: 4})
	buf.DrawImagePrehashed(7, term.Rect{X: 2, Y: 2, W: 20, H: 4}, strip, strip.ContentHash(), graphics.ModeKitty)
	buf.PopClip()
	if got := buf.Images[0]; got.Rect != (term.Rect{X: 2, Y: 2, W: 10, H: 2}) || got.Src != (graphics.PixelRect{W: 40, H: 16}) || got.Pixels != strip {
		t.Fatalf("clipped placement mismatch: rect=%+v src=%+v", got.Rect, got.Src)
	}
	raw = r.flush("clipped", false)
	if up, puts, dels := countOps(raw); up != 0 || puts != 1 || dels != 0 {
		t.Fatalf("clipped: uploads=%d puts=%d deletes=%d, want 0/1/0", up, puts, dels)
	}
	if !strings.Contains(raw, ",x=0,y=0,w=40,h=16,c=10,r=2,") {
		t.Fatalf("clipped put must crop server-side: %q", raw)
	}

	buf = r.begin()
	buf.DrawImagePrehashed(7, term.Rect{X: 2, Y: 2, W: 20, H: 4}, strip, strip.ContentHash(), graphics.ModeKitty)
	card := term.Rect{X: 8, Y: 3, W: 6, H: 2}
	buf.OccludeImagesInRect(card)
	buf.FillRect(card, style.RGB(250, 250, 250), ' ')
	if len(buf.Images) != 4 {
		t.Fatalf("expected 4 sub-placements around card, got %d", len(buf.Images))
	}
	for _, im := range buf.Images {
		if im.Pixels != strip || im.Hash != strip.ContentHash() || !im.Rect.Intersect(card).Empty() {
			t.Fatalf("sub-placement must share pixels and avoid card: %+v", im)
		}
	}
	raw = r.flush("occluded", false)
	if up, puts, dels := countOps(raw); up != 0 || puts != 4 || dels != 1 {
		t.Fatalf("occluded: uploads=%d puts=%d deletes=%d, want 0/4/1", up, puts, dels)
	}

	buf = r.begin()
	buf.DrawImagePrehashed(7, term.Rect{X: 2, Y: 2, W: 20, H: 4}, strip, strip.ContentHash(), graphics.ModeKitty)
	buf.OccludeImagesInRect(card)
	buf.FillRect(card, style.RGB(250, 250, 250), ' ')
	if raw = r.flush("occluded_steady", false); raw != "" {
		t.Fatalf("steady occlusion emitted %q", raw)
	}

	layer := term.NewBuffer(20, 4)
	layer.Caps = r.dr.Back.Caps
	layer.ClearTransparent()
	layer.DrawImagePrehashed(9, term.Rect{W: 20, H: 4}, strip, strip.ContentHash(), graphics.ModeKitty)
	buf = r.begin()
	buf.Blit(layer, 30, 9)
	if got := buf.Images[0]; got.Rect != (term.Rect{X: 30, Y: 9, W: 10, H: 3}) || got.Src != (graphics.PixelRect{W: 40, H: 24}) || got.Pixels != strip {
		t.Fatalf("blitted layer placement mismatch: rect=%+v src=%+v", got.Rect, got.Src)
	}
	raw = r.flush("layer_clip", false)
	if up, _, _ := countOps(raw); up != 0 {
		t.Fatalf("layer_clip re-uploaded %d images", up)
	}
}

func TestKittyStoreBackdropTintIsCachedAndReused(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	strip := gradient(80, 16, 77)
	hash := strip.ContentHash()
	scrim := style.RGBA(0, 0, 0, 96)

	draw := func(tinted bool) *term.Buffer {
		buf := r.begin()
		buf.DrawImagePrehashed(1, term.Rect{W: 20, H: 2}, strip, hash, graphics.ModeKitty)
		buf.DrawImagePrehashed(2, term.Rect{Y: 4, W: 20, H: 2}, strip, hash, graphics.ModeKitty)
		if tinted {
			buf.FillRect(term.Rect{W: 40, H: 12}, scrim, 0)
		}
		return buf
	}

	draw(false)
	r.flush("mount", false)

	buf := draw(true)
	if buf.Images[0].Pixels == strip || buf.Images[0].Pixels != buf.Images[1].Pixels || buf.Images[0].Hash == hash {
		t.Fatal("tinted placements must share one copy-on-write variant")
	}
	tintedPB := buf.Images[0].Pixels
	if strip.Pix[0] != uint8(77) {
		t.Fatal("tinting mutated shared source pixels")
	}
	raw := r.flush("open", false)
	if up, puts, dels := countOps(raw); up != 1 || puts != 2 || dels != 2 {
		t.Fatalf("open: uploads=%d puts=%d deletes=%d, want 1/2/2", up, puts, dels)
	}

	buf = draw(true)
	if buf.Images[0].Pixels != tintedPB {
		t.Fatal("steady backdrop missed tint cache")
	}
	if raw = r.flush("held", false); raw != "" {
		t.Fatalf("held backdrop emitted %q", raw)
	}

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

	buf = r.begin()
	buf.DrawImagePrehashed(1, term.Rect{W: 20, H: 2}, strip, hash, graphics.ModeKitty)
	buf.FillRect(term.Rect{X: 10, W: 10, H: 1}, scrim, 0)
	part := buf.Images[0].Pixels
	if part == strip || part == tintedPB {
		t.Fatal("partial scrim should produce its own variant")
	}
	if part.Pix[0] != strip.Pix[0] || part.Pix[40*4] == strip.Pix[40*4] || part.Pix[(8*80+40)*4] != strip.Pix[(8*80+40)*4] {
		t.Fatal("partial scrim tinted the wrong pixel region")
	}
	r.flush("partial", false)

	before := buf.Images[0].Pixels
	buf.TintImagesInRect(term.Rect{W: 40, H: 12}, style.RGBA(0, 0, 0, 0))
	buf.TintImagesInRect(term.Rect{W: 40, H: 12}, style.RGB(1, 2, 3))
	buf.TintImagesInRect(term.Rect{}, scrim)
	buf.TintImagesInRect(term.Rect{X: 100, Y: 100, W: 2, H: 2}, scrim)
	if buf.Images[0].Pixels != before {
		t.Fatal("no-op tints must not replace pixels")
	}
}

func TestKittyStoreEvictsLRUAndRecyclesLowestIDs(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	r.dr.KittyStoreBudget = 4 * 1536

	const frames = 60
	for i := range frames {
		buf := r.begin()
		buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, gradient(24, 16, uint8(i)), graphics.ModeKitty)
		raw := r.flush(fmt.Sprintf("anim_%d", i), false)
		if up, puts, _ := countOps(raw); up != 1 || puts != 1 {
			t.Fatalf("frame %d: uploads=%d puts=%d, want 1/1", i, up, puts)
		}
	}
	for _, sim := range r.sims {
		if span := sim.Stats.MaxImageID - kitty.ImageIDBase; span > 6 {
			t.Fatalf("[%s] image ids grew to base+%d", sim.Dialect, span)
		}
		if sim.Stats.PeakStoredImages > 6 {
			t.Fatalf("[%s] terminal stored %d images under 4-image budget", sim.Dialect, sim.Stats.PeakStoredImages)
		}
		if sim.Stats.Uploads != frames {
			t.Fatalf("[%s] uploads=%d, want %d", sim.Dialect, sim.Stats.Uploads, frames)
		}
	}

	r2 := newKittyRig(t, 40, 12)
	phases := []*graphics.PixelBuffer{gradient(24, 16, 1), gradient(24, 16, 2)}
	total := 0
	for i := range 20 {
		buf := r2.begin()
		buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, phases[i%2], graphics.ModeKitty)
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

	r.begin()
	r.dr.Back.Images = []graphics.Placement{
		{ID: 9, Rect: term.Rect{W: 6, H: 2}, Protocol: graphics.ModeKitty, Pixels: a, Hash: a.ContentHash()},
		{ID: 9, Rect: term.Rect{X: 8, W: 6, H: 2}, Protocol: graphics.ModeKitty, Pixels: b, Hash: b.ContentHash()},
		{ID: 10, Rect: term.Rect{Y: 4, W: 2, H: 2}, Protocol: graphics.ModeKitty},
		{ID: 11, Rect: term.Rect{}, Protocol: graphics.ModeKitty, Pixels: a, Hash: a.ContentHash()},
		{ID: 12, Rect: term.Rect{X: 20, Y: 4, W: 6, H: 2}, Protocol: graphics.ModeSixel, Pixels: a, Hash: a.ContentHash(), Src: graphics.PixelRect{W: 12, H: 16}},
	}
	raw := r.flush("mixed", false)
	if up, puts, _ := countOps(raw); up != 2 || puts != 2 {
		t.Fatalf("mixed: uploads=%d puts=%d, want 2/2", up, puts)
	}
	if !strings.Contains(raw, "\x1bP0;1;0q\"1;1;24;16") {
		t.Fatalf("expected lazily cropped + scaled Sixel raster: %q", raw)
	}
	for _, sim := range r.sims {
		if sim.PlacementCount() != 2 || sim.Stats.SixelImages != 1 {
			t.Fatalf("[%s] placements=%d sixel=%d, want 2/1", sim.Dialect, sim.PlacementCount(), sim.Stats.SixelImages)
		}
	}
}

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
			r.dr.KittyStoreBudget = 24 * 1024
			caps := r.caps

			type srcImg struct {
				pb     *graphics.PixelBuffer
				cw, ch int
			}
			var pool []srcImg
			for i := range 14 {
				cw, ch := 2+next(9), 1+next(4)
				pool = append(pool, srcImg{pb: gradient(cw*4, ch*8, uint8(i*17+3)), cw: cw, ch: ch})
			}

			for frame := range 220 {
				if next(25) == 0 {
					w, h = 30+next(20), 14+next(10)
					r.resize(w, h)
				}
				buf := r.begin()
				n := next(9)
				for range n {
					src := pool[next(len(pool))]
					rect := term.Rect{X: next(w) - 3, Y: next(h) - 1, W: src.cw, H: src.ch}
					id := uint32(1 + next(12))
					switch next(4) {
					case 0:
						clip := term.Rect{X: next(w / 2), Y: next(h / 2), W: 4 + next(w), H: 2 + next(h)}
						buf.PushClip(clip)
						buf.DrawImageWithID(id, rect, src.pb, graphics.ModeKitty)
						buf.PopClip()
					case 1:
						layer := term.NewBuffer(src.cw+2, src.ch+1)
						layer.Caps = caps
						layer.ClearTransparent()
						layer.DrawImageWithID(id, term.Rect{X: 1, W: src.cw, H: src.ch}, src.pb, graphics.ModeKitty)
						buf.Blit(layer, rect.X, rect.Y)
					default:
						buf.DrawImagePrehashed(id, rect, src.pb, src.pb.ContentHash(), graphics.ModeKitty)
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
				if span := sim.Stats.MaxImageID - kitty.ImageIDBase; span > 160 {
					t.Fatalf("[%s] image ids grew to base+%d", sim.Dialect, span)
				}
				if sim.Stats.Uploads < 100 {
					t.Fatalf("[%s] expected eviction, saw only %d uploads", sim.Dialect, sim.Stats.Uploads)
				}
			}
			var cg bytes.Buffer
			if err := r.dr.ClearGraphics(&cg); err != nil {
				t.Fatal(err)
			}
			for _, sim := range r.sims {
				sim.Consume(t, "clear", cg.String())
				if sim.PlacementCount() != 0 || (sim.Dialect == termtest.KittyDialectKitty && sim.StoredImages() != 0) {
					t.Fatalf("[%s] ClearGraphics left placements=%d images=%d", sim.Dialect, sim.PlacementCount(), sim.StoredImages())
				}
			}
		})
	}
}

func TestKittyStoreRecoversAfterSuspendResume(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	a := gradient(24, 16, 10)
	b := gradient(24, 16, 90)
	draw := func(second *graphics.PixelBuffer) {
		buf := r.begin()
		buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, a, graphics.ModeKitty)
		buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, second, graphics.ModeKitty)
	}
	draw(a)
	r.flush("mount", false)
	draw(b)
	r.flush("swap", false)
	draw(a)
	r.flush("swap_back", false)

	r.feed("\x1b[?1049l")
	r.feed("\x1b[?1049h")
	r.resize(40, 12)

	draw(a)
	raw := r.flush("resume", true)
	if up, puts, _ := countOps(raw); up != 1 || puts != 2 {
		t.Fatalf("resume: uploads=%d puts=%d, want 1/2", up, puts)
	}
	draw(b)
	raw = r.flush("cached_after_resume", false)
	if up, _, _ := countOps(raw); up != 1 {
		t.Fatalf("cached image after resume must re-upload, got %d", up)
	}
	for _, sim := range r.sims {
		if sim.Stats.FailedPuts != 0 || sim.Stats.ErrorReplies != 0 {
			t.Fatalf("[%s] resume produced %d failed puts", sim.Dialect, sim.Stats.FailedPuts)
		}
	}
}

func TestKittyStoreHealsFromErrorRepliesAfterKonsoleClearHistory(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	sim := r.only(termtest.KittyDialectKonsole)
	a := gradient(24, 16, 10)
	b := gradient(24, 16, 90)
	steady := gradient(24, 16, 170)
	draw := func(pb *graphics.PixelBuffer) {
		buf := r.begin()
		buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, pb, graphics.ModeKitty)
		buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, steady, graphics.ModeKitty)
	}
	draw(a)
	r.flush("mount", false)
	draw(b)
	r.flush("swap", false)

	sim.Feed("\x1b[3J")
	if sim.StoredImages() != 0 || sim.PlacementCount() != 2 {
		t.Fatalf("clear-history model: images=%d placements=%d, want 0/2", sim.StoredImages(), sim.PlacementCount())
	}

	draw(b)
	if raw := r.flush("steady_after_clear", false); raw != "" {
		t.Fatalf("steady frame wrote %q", raw)
	}

	draw(a)
	raw := r.emit("stale_put", false)
	if up, puts, _ := countOps(raw); up != 0 || puts != 1 {
		t.Fatalf("stale_put: uploads=%d puts=%d, want 0/1", up, puts)
	}
	if sim.Stats.FailedPuts != 1 {
		t.Fatalf("expected 1 failed put, got %d", sim.Stats.FailedPuts)
	}
	if !r.deliverReplies() || !r.dr.GraphicsLossPending() {
		t.Fatal("ENOENT reply must flag pending loss")
	}
	r.dr.InvalidateGraphics()
	if r.dr.GraphicsLossPending() {
		t.Fatal("invalidation must clear pending loss")
	}

	draw(a)
	raw = r.flush("heal", true)
	if up, puts, _ := countOps(raw); up != 2 || puts != 2 {
		t.Fatalf("heal: uploads=%d puts=%d, want 2/2", up, puts)
	}
	if strings.LastIndex(raw, "a=p,") > strings.Index(raw, "a=d,d=I,") {
		t.Fatalf("heal must free forgotten images after puts: %q", raw)
	}
	for id := uint32(1); id <= 3; id++ {
		if r.dr.ReportGraphicsError(kitty.ImageIDBase + id) {
			t.Fatalf("late reply for forgotten id base+%d must be ignored", id)
		}
	}
	if r.dr.ReportGraphicsError(31) || r.dr.ReportGraphicsError(0) {
		t.Fatal("replies outside renderer id range must be ignored")
	}
	draw(a)
	if raw = r.flush("steady_after_heal", false); raw != "" {
		t.Fatalf("steady frame after heal wrote %q", raw)
	}
}

func TestKittyStoreUploadsVisibleRegionOfOversizeImages(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	tall := graphics.NewPixelBuffer(40, 12000)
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
		buf.PushClip(term.Rect{Y: 2, W: 40, H: 4})
		buf.DrawImagePrehashed(1, term.Rect{Y: 2 - scroll, W: 10, H: 1500}, tall, hash, graphics.ModeKitty)
		buf.PopClip()
	}

	draw(0)
	raw := r.flush("mount", false)
	if up, puts, _ := countOps(raw); up != 1 || puts != 1 {
		t.Fatalf("mount: uploads=%d puts=%d, want 1/1", up, puts)
	}
	if !strings.Contains(raw, "a=t,f=32,s=40,v=32,") || strings.Contains(raw, "v=12000") {
		t.Fatalf("only visible 40x32 px region may be uploaded: %q", raw)
	}
	if strings.Contains(raw, ",x=") {
		t.Fatalf("resolved region must be placed uncropped: %q", raw)
	}

	draw(0)
	if raw = r.flush("steady", false); raw != "" {
		t.Fatalf("steady frame wrote %d bytes", len(raw))
	}

	draw(7)
	raw = r.flush("scrolled", false)
	if up, puts, dels := countOps(raw); up != 1 || puts != 1 || dels != 1 {
		t.Fatalf("scrolled: uploads=%d puts=%d deletes=%d, want 1/1/1", up, puts, dels)
	}
	draw(0)
	raw = r.flush("scrolled_back", false)
	if up, _, _ := countOps(raw); up != 0 {
		t.Fatalf("scrolled_back re-uploaded %d images", up)
	}

	wide := graphics.NewPixelBuffer(12000, 8)
	for i := 0; i < len(wide.Pix); i += 4 {
		wide.Pix[i], wide.Pix[i+1], wide.Pix[i+2], wide.Pix[i+3] = uint8(i/4/50), 40, 90, 255
	}
	buf := r.begin()
	buf.DrawImageWithID(2, term.Rect{X: 20, Y: 8, W: 4, H: 1}, wide, graphics.ModeKitty)
	raw = r.flush("downscaled", false)
	if !strings.Contains(raw, "a=t,f=32,s=10000,v=8,") {
		t.Fatalf("over-wide visible region must downscale to 10000: %q", raw)
	}
	for _, sim := range r.sims {
		if sim.Stats.RejectedUploads != 0 || sim.Stats.FailedPuts != 0 {
			t.Fatalf("[%s] rejected=%d failed=%d", sim.Dialect, sim.Stats.RejectedUploads, sim.Stats.FailedPuts)
		}
	}
}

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
	r1 := term.Rect{W: 6, H: 2}
	r2 := term.Rect{X: 10, W: 6, H: 2}
	r3 := term.Rect{X: 20, Y: 4, W: 6, H: 2}
	place := func(id uint32, rect term.Rect, pb *graphics.PixelBuffer) graphics.Placement {
		return graphics.Placement{ID: id, Rect: rect, Protocol: graphics.ModeKitty, Pixels: pb, Hash: pb.ContentHash()}
	}

	r.begin()
	r.dr.Back.Images = []graphics.Placement{place(5, r1, a), place(f5, r2, b)}
	r.flush("mount", false)

	r.begin()
	r.dr.Back.Images = []graphics.Placement{place(5, r1, a), place(5, r3, b), place(f5, r2, b)}
	raw := r.flush("duplicate", false)
	if strings.Contains(raw, fmt.Sprintf(",p=%d,", f5)) {
		t.Fatalf("unchanged placement p=%d must not be touched: %q", f5, raw)
	}
	if _, puts, dels := countOps(raw); puts != 1 || dels != 0 {
		t.Fatalf("duplicate: puts=%d deletes=%d, want 1/0", puts, dels)
	}

	r.begin()
	r.dr.Back.Images = []graphics.Placement{place(5, r1, a), place(5, r3, b), place(f5, r2, b)}
	if raw = r.flush("duplicate_steady", false); raw != "" {
		t.Fatalf("steady duplicate frame wrote %q", raw)
	}
}

func TestInvalidateGraphicsReemitsSixelAndClearFreesForgottenImages(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	r.caps.Sixel = true
	r.dr.Back.Caps = r.caps
	pb := gradient(24, 16, 33)
	draw := func() {
		buf := r.begin()
		buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, pb, graphics.ModeKitty)
		buf.DrawImageWithID(2, term.Rect{X: 10, Y: 1, W: 6, H: 2}, pb, graphics.ModeSixel)
	}
	draw()
	if raw := r.flush("mount", false); strings.Count(raw, "\x1bP0;1;0q") != 1 {
		t.Fatal("mount must emit Sixel image once")
	}
	draw()
	if raw := r.flush("steady", false); raw != "" {
		t.Fatalf("steady frame wrote %q", raw)
	}
	r.dr.InvalidateGraphics()
	r.dr.InvalidateGraphics()
	draw()
	raw := r.flush("invalidated", false)
	if strings.Count(raw, "\x1bP0;1;0q") != 1 || strings.Count(raw, "a=t,") != 1 || strings.Count(raw, "a=d,d=I,") != 1 {
		t.Fatalf("invalidated frame unexpected: %q", raw)
	}

	r.dr.InvalidateGraphics()
	var cg bytes.Buffer
	if err := r.dr.ClearGraphics(&cg); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(cg.String(), "a=d,d=I,"); n != 1 {
		t.Fatalf("ClearGraphics freed %d images, want 1: %q", n, cg.String())
	}
	for _, sim := range r.sims {
		sim.Consume(t, "clear", cg.String())
		if sim.PlacementCount() != 0 {
			t.Fatalf("[%s] placements survived ClearGraphics", sim.Dialect)
		}
	}

	r2 := newKittyRig(t, 40, 12)
	buf := r2.begin()
	buf.DrawImageWithID(1, term.Rect{X: 1, Y: 1, W: 6, H: 2}, pb, graphics.ModeKitty)
	r2.flush("mount", false)
	r2.dr.InvalidateGraphics()
	r2.begin()
	raw = r2.flush("empty_after_invalidate", false)
	if strings.Count(raw, "a=d,d=I,") != 1 {
		t.Fatalf("forgotten image must be freed: %q", raw)
	}
	for _, sim := range r2.sims {
		if sim.Dialect == termtest.KittyDialectKitty && sim.StoredImages() != 0 {
			t.Fatalf("[kitty] %d images still stored", sim.StoredImages())
		}
	}
}

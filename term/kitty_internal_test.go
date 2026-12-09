package term

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/style"
)

func TestKittyCommandEncodersRejectUnaddressableTargets(t *testing.T) {
	pb := NewPixelBuffer(2, 2)
	if got := AppendKittyTransmit(nil, pb, 0, true); len(got) != 0 {
		t.Fatalf("transmit without an id must be a no-op, got %q", got)
	}
	if got := AppendKittyTransmit(nil, nil, 3, true); len(got) != 0 {
		t.Fatalf("transmit of nil pixels must be a no-op, got %q", got)
	}
	if got := AppendKittyTransmit(nil, &PixelBuffer{Width: 4, Height: 4, Pix: make([]byte, 8)}, 3, false); len(got) != 0 {
		t.Fatalf("transmit of a short pixel slice must be a no-op, got %q", got)
	}
	if got := AppendKittyPlace(nil, KittyPlaceOptions{PlacementID: 1, Cols: 1, Rows: 1}); len(got) != 0 {
		t.Fatalf("place without an image id must be a no-op, got %q", got)
	}
	if got := AppendKittyDeletePlacement(nil, 0, 1); len(got) != 0 {
		t.Fatalf("delete placement without an image id must be a no-op, got %q", got)
	}
	if got := AppendKittyDeletePlacement(nil, 1, 0); len(got) != 0 {
		t.Fatalf("delete placement without a placement id must be a no-op, got %q", got)
	}

	// Full option set, exact wire format.
	got := string(AppendKittyPlace(nil, KittyPlaceOptions{ImageID: 7, PlacementID: 9, Cols: 3, Rows: 2, ZIndex: -4, SrcX: 1, SrcY: 2, SrcW: 5, SrcH: 6}))
	if want := "\x1b_Ga=p,i=7,p=9,x=1,y=2,w=5,h=6,c=3,r=2,z=-4,C=1,q=1\x1b\\"; got != want {
		t.Fatalf("place = %q, want %q", got, want)
	}
	if got := string(AppendKittyPlace(nil, KittyPlaceOptions{ImageID: 7})); got != "\x1b_Ga=p,i=7,C=1,q=1\x1b\\" {
		t.Fatalf("minimal place = %q", got)
	}
	if got := string(AppendKittyDeletePlacement(nil, 7, 9)); got != "\x1b_Ga=d,d=i,i=7,p=9,q=2\x1b\\" {
		t.Fatalf("delete placement = %q", got)
	}
	// Incompressible pixels are sent raw rather than inflated by zlib framing.
	noise := NewPixelBuffer(4, 4)
	for i := range noise.Pix {
		noise.Pix[i] = uint8(i*97 + i*i*13)
	}
	if raw := AppendKittyTransmit(nil, noise, 5, true); bytes.Contains(raw, []byte("o=z")) {
		t.Fatalf("incompressible payload must not be flagged o=z: %q", raw)
	}
	if out := AppendKittyImage(nil, noise, KittyEncodeOptions{ID: 5, Compress: true, ZIndex: 2}); bytes.Contains(out, []byte("o=z")) || !bytes.Contains(out, []byte(",z=2,")) {
		t.Fatalf("unexpected a=T encoding: %q", out)
	}
}

func TestPlacementSourceRectHelpers(t *testing.T) {
	pb := NewPixelBuffer(40, 20)
	for i := range pb.Pix {
		pb.Pix[i] = uint8(i)
	}

	if got := (ImagePlacement{}).SourceRect(); got != (PixelRect{}) || !got.Empty() {
		t.Fatalf("nil-pixel placement source rect = %+v", got)
	}
	if (ImagePlacement{}).ResolvePixels(4, 4) != nil {
		t.Fatal("nil-pixel placement must resolve to nil")
	}
	full := ImagePlacement{Pixels: pb}
	if got := full.SourceRect(); got != (PixelRect{W: 40, H: 20}) {
		t.Fatalf("full source rect = %+v", got)
	}
	if full.ResolvePixels(0, 0) != pb || full.ResolvePixels(40, 20) != pb {
		t.Fatal("an uncropped, unscaled placement must resolve to the shared buffer itself")
	}
	crop := ImagePlacement{Pixels: pb, Src: PixelRect{X: 10, Y: 5, W: 20, H: 10}}
	if got := crop.ResolvePixels(0, 0); got.Width != 20 || got.Height != 10 || got.Pix[0] != pb.Pix[(5*40+10)*4] {
		t.Fatalf("cropped resolve mismatch: %dx%d", got.Width, got.Height)
	}
	if got := crop.ResolvePixels(40, 30); got.Width != 40 || got.Height != 30 {
		t.Fatalf("scaled resolve = %dx%d, want 40x30", got.Width, got.Height)
	}

	src := PixelRect{W: 40, H: 20}
	cells := Rect{X: 2, Y: 3, W: 4, H: 2}
	// Adjacent cell columns map to adjacent, gap-free pixel crops.
	left := subSourceRect(src, cells, Rect{X: 2, Y: 3, W: 1, H: 2})
	rest := subSourceRect(src, cells, Rect{X: 3, Y: 3, W: 3, H: 2})
	if left != (PixelRect{X: 0, Y: 0, W: 10, H: 20}) || rest != (PixelRect{X: 10, Y: 0, W: 30, H: 20}) {
		t.Fatalf("sub crops = %+v / %+v", left, rest)
	}
	// Degenerate inputs never produce an empty or out-of-range crop.
	tiny := PixelRect{W: 2, H: 1}
	wide := Rect{X: 0, Y: 0, W: 8, H: 4}
	for x := 0; x < 8; x++ {
		for y := 0; y < 4; y++ {
			got := subSourceRect(tiny, wide, Rect{X: x, Y: y, W: 1, H: 1})
			if got.W < 1 || got.H < 1 || got.X < 0 || got.Y < 0 || got.X+got.W > 2 || got.Y+got.H > 1 {
				t.Fatalf("cell (%d,%d) mapped to invalid crop %+v", x, y, got)
			}
		}
	}
	if got := subSourceRect(src, Rect{}, Rect{W: 1, H: 1}); got != src {
		t.Fatalf("empty full rect must return src unchanged, got %+v", got)
	}
	if got := subSourceRect(PixelRect{}, cells, cells); got != (PixelRect{}) {
		t.Fatalf("empty src must return src unchanged, got %+v", got)
	}
	if normalizeSourceRect(nil, src) != (PixelRect{}) || normalizeSourceRect(pb, PixelRect{W: 40, H: 20}) != (PixelRect{}) ||
		normalizeSourceRect(pb, PixelRect{X: 1, W: 39, H: 20}) != (PixelRect{X: 1, W: 39, H: 20}) {
		t.Fatal("normalizeSourceRect mismatch")
	}
}

func TestOccludeAndDemoteHandleCropsFullCoverAndPixelLessPlacements(t *testing.T) {
	b := NewBuffer(20, 8)
	b.Clear(style.RGB(10, 10, 10))
	pb := NewPixelBuffer(40, 32) // 10x4 cells at 4x8
	pb.Clear(style.RGB(200, 50, 50))
	b.Images = []ImagePlacement{
		{ID: 1, Rect: Rect{0, 0, 10, 4}, Protocol: GraphicsKitty, Pixels: pb, Hash: 1},
		{ID: 2, Rect: Rect{12, 0, 2, 2}, Protocol: GraphicsKitty}, // no pixels
		{ID: 3, Rect: Rect{15, 5, 4, 2}, Protocol: GraphicsKitty, Pixels: pb, Hash: 1, Src: PixelRect{X: 0, Y: 0, W: 16, H: 16}},
	}
	// Fully covering a placement removes it and leaves HalfBlock-coloured cells behind.
	b.OccludeImagesInRect(Rect{15, 5, 4, 2})
	if len(b.Images) != 2 {
		t.Fatalf("fully occluded placement should be removed, have %d", len(b.Images))
	}
	if bg := b.At(16, 5).BG; bg != style.RGB(200, 50, 50) {
		t.Fatalf("occluded cell should carry the image colour, got %+v", bg)
	}
	// Occluding a pixel-less placement just drops it.
	b.OccludeImagesInRect(Rect{12, 0, 1, 1})
	if len(b.Images) != 1 || b.Images[0].ID != 1 {
		t.Fatalf("pixel-less placement should be dropped, have %+v", b.Images)
	}
	// Out-of-buffer and empty occluders are no-ops.
	b.OccludeImagesInRect(Rect{100, 100, 2, 2})
	b.OccludeImagesInRect(Rect{})
	if len(b.Images) != 1 {
		t.Fatalf("no-op occluders changed placements: %+v", b.Images)
	}
	// A left-edge occluder leaves one cropped piece that covers the remainder exactly.
	b.OccludeImagesInRect(Rect{0, 0, 4, 4})
	if len(b.Images) != 1 || b.Images[0].Rect != (Rect{4, 0, 6, 4}) || b.Images[0].Src != (PixelRect{X: 16, Y: 0, W: 24, H: 32}) {
		t.Fatalf("unexpected piece after left-edge occlusion: %+v", b.Images)
	}
	// Demoting a cropped placement rasterizes only its visible crop.
	b.DemoteImagesInRect(Rect{4, 0, 1, 1})
	if len(b.Images) != 0 || b.At(9, 3).BG != style.RGB(200, 50, 50) {
		t.Fatalf("demote should rasterize the crop and drop the placement")
	}
	b.DemoteImagesInRect(Rect{})
}

func TestTintCacheEvictsLeastRecentlyUsedVariants(t *testing.T) {
	src := NewPixelBuffer(1, 1)
	src.Pix[0], src.Pix[1], src.Pix[2], src.Pix[3] = 200, 100, 50, 255
	hash := src.ContentHash()
	region := PixelRect{W: 1, H: 1}

	first, firstHash := tintedPixels(src, hash, region, 0, 0, 0, 128)
	if first == src || first.Pix[0] == 200 || firstHash == hash {
		t.Fatalf("tint must produce a distinct copy-on-write variant")
	}
	if again, againHash := tintedPixels(src, hash, region, 0, 0, 0, 128); again != first || againHash != firstHash {
		t.Fatalf("identical tint recipe must hit the cache")
	}
	// Transparent pixels stay untouched.
	clearPB := NewPixelBuffer(1, 1)
	if got, _ := tintedPixels(clearPB, clearPB.ContentHash(), region, 255, 255, 255, 200); got.Pix[0] != 0 || got.Pix[3] != 0 {
		t.Fatalf("transparent pixel was tinted: %v", got.Pix)
	}

	// Overflow the entry cap: the cache must shrink instead of growing without bound.
	for i := 0; i < tintCacheMaxEntries+64; i++ {
		tintedPixels(src, hash, region, uint8(i), uint8(i>>8), 7, 99)
	}
	tintCache.Lock()
	n, sz := len(tintCache.m), tintCache.bytes
	tintCache.Unlock()
	if n > tintCacheMaxEntries || n < tintCacheMaxEntries/4 || sz <= 0 {
		t.Fatalf("tint cache holds %d entries (%d bytes) after overflow, cap %d", n, sz, tintCacheMaxEntries)
	}
	// An evicted recipe is simply recomputed with the same identity.
	if _, h := tintedPixels(src, hash, region, 0, 0, 0, 128); h != firstHash {
		t.Fatalf("recomputed tint changed identity")
	}
}

// rejectRig drives a DiffRenderer with a manual clock for store-bookkeeping tests.
type rejectRig struct {
	dr    *DiffRenderer
	clock time.Time
	out   bytes.Buffer
}

func newRejectRig() *rejectRig {
	r := &rejectRig{dr: NewDiffRenderer(30, 8, style.ProfileTrueColor), clock: time.Unix(1_700_000_000, 0)}
	r.dr.Back.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 4, CellHeightPx: 8}
	r.dr.Now = func() time.Time { return r.clock }
	return r
}

func (r *rejectRig) frame(draw func(b *Buffer)) string {
	r.clock = r.clock.Add(20 * time.Millisecond)
	r.dr.Back.Clear(style.RGB(8, 8, 12))
	draw(r.dr.Back)
	r.out.Reset()
	_, _ = r.dr.DiffAndFlush(&r.out, false)
	return r.out.String()
}

// lastUploadID returns the terminal image id of the last a=t in raw.
func lastUploadID(t *testing.T, raw string) uint32 {
	t.Helper()
	i := strings.LastIndex(raw, "\x1b_Ga=t,")
	if i < 0 {
		t.Fatalf("no upload in %q", raw)
	}
	rest := raw[i:]
	j := strings.Index(rest, ",i=")
	end := j + 3
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	id, err := strconv.ParseUint(rest[j+3:end], 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	return uint32(id)
}

func TestKittyStoreStopsRetryingAnImageTheTerminalKeepsRejecting(t *testing.T) {
	r := newRejectRig()
	bad := NewPixelBuffer(8, 16) // 2x2 cells
	bad.Clear(style.RGB(200, 40, 40))
	good := NewPixelBuffer(8, 16)
	good.Clear(style.RGB(40, 200, 40))
	draw := func(b *Buffer) {
		b.DrawImageWithID(1, Rect{X: 1, Y: 1, W: 2, H: 2}, bad, GraphicsKitty)
		b.DrawImageWithID(2, Rect{X: 6, Y: 1, W: 2, H: 2}, good, GraphicsKitty)
	}

	raw := r.frame(draw)
	if strings.Count(raw, "a=t,") != 2 {
		t.Fatalf("mount must upload both images")
	}
	badID := lastUploadIDOf(t, raw, 0)

	// Strike 1: the terminal rejects the image right after its upload -> heal and retry.
	if !r.dr.ReportGraphicsError(badID) || !r.dr.GraphicsLossPending() {
		t.Fatalf("an error for a stored image must flag a loss")
	}
	// A second reply about the same upload (kitty reports the failed upload AND the failed put)
	// is not a second strike.
	if !r.dr.ReportGraphicsError(badID) {
		t.Fatalf("repeat replies for a still-believed image keep the loss pending")
	}
	r.dr.InvalidateGraphics()
	raw = r.frame(draw)
	if strings.Count(raw, "a=t,") != 2 || strings.Count(raw, "a=d,d=I,") != 2 {
		t.Fatalf("heal 1 must re-upload both images and free the old ones: %q", raw)
	}
	// The old id is quarantined: a late reply naming it cannot hit the new upload.
	if r.dr.ReportGraphicsError(badID) {
		t.Fatalf("the forgotten id must be ignored")
	}
	retryID := lastUploadIDOf(t, raw, 0)
	if retryID == badID {
		t.Fatalf("the retry must use an id that was not in use")
	}

	// Strike 2: rejected again right after the fresh upload -> the image is poisoned.
	if !r.dr.ReportGraphicsError(retryID) {
		t.Fatalf("second rejection must be accepted")
	}
	r.dr.InvalidateGraphics()
	raw = r.frame(draw)
	if strings.Count(raw, "a=t,") != 1 || strings.Count(raw, "a=p,") != 1 {
		t.Fatalf("after two rejections only the healthy image may be uploaded/placed natively: %q", raw)
	}
	if len(r.dr.Front.Images) != 1 || r.dr.Front.Images[0].Pixels != good {
		t.Fatalf("the rejected image must lose its native placement: %+v", r.dr.Front.Images)
	}
	// ...and is drawn with the HalfBlock text fallback instead of vanishing.
	if c := r.dr.Front.At(1, 1); c.BG != style.RGB(200, 40, 40) && c.FG != style.RGB(200, 40, 40) {
		t.Fatalf("rejected image must fall back to HalfBlock cells, got %+v", c)
	}
	// Steady frames stay quiet: no retry loop.
	for i := 0; i < 5; i++ {
		if raw = r.frame(draw); strings.Contains(raw, "\x1b_G") {
			t.Fatalf("frame %d retried the rejected image: %q", i, raw)
		}
	}
	// After the cool-down the image is given another chance natively.
	r.clock = r.clock.Add(kittyRejectTTL + time.Second)
	raw = r.frame(draw)
	if strings.Count(raw, "a=t,") != 1 || strings.Count(raw, "a=p,") != 1 || len(r.dr.Front.Images) != 2 {
		t.Fatalf("after the cool-down the image must be retried natively: %q", raw)
	}
}

// lastUploadIDOf returns the terminal image id of the n-th a=t in raw.
func lastUploadIDOf(t *testing.T, raw string, n int) uint32 {
	t.Helper()
	parts := strings.Split(raw, "\x1b_Ga=t,")
	if len(parts) < n+2 {
		t.Fatalf("no upload #%d in %q", n, raw)
	}
	return lastUploadID(t, "\x1b_Ga=t,"+parts[n+1])
}

func TestKittyStoreTreatsLateErrorsAsLossNotRejection(t *testing.T) {
	r := newRejectRig()
	pb := NewPixelBuffer(8, 16)
	pb.Clear(style.RGB(10, 90, 200))
	draw := func(b *Buffer) { b.DrawImageWithID(1, Rect{X: 1, Y: 1, W: 2, H: 2}, pb, GraphicsKitty) }

	// The terminal loses its store again and again, but always long after the upload: that is a
	// loss to heal every time, never a reason to give up on the image.
	for round := 0; round < 4; round++ {
		raw := r.frame(draw)
		if strings.Count(raw, "a=t,") != 1 {
			t.Fatalf("round %d: expected one upload, got %q", round, raw)
		}
		id := lastUploadID(t, raw)
		r.clock = r.clock.Add(kittyRejectWindow + time.Second)
		if !r.dr.ReportGraphicsError(id) {
			t.Fatalf("round %d: loss not recognised", round)
		}
		r.dr.InvalidateGraphics()
	}
	if len(r.dr.kitty.rejects) != 0 {
		t.Fatalf("late errors must not count as rejections: %+v", r.dr.kitty.rejects)
	}
	// A single rejection that is never repeated is forgotten.
	raw := r.frame(draw)
	id := lastUploadID(t, raw)
	r.dr.ReportGraphicsError(id)
	r.dr.InvalidateGraphics()
	r.frame(draw)
	if len(r.dr.kitty.rejects) != 1 {
		t.Fatalf("expected one pending strike")
	}
	r.clock = r.clock.Add(kittyStrikeDecay + time.Second)
	r.frame(draw)
	if r.dr.kitty.rejected(planKittyUpload(&r.dr.Front.Images[0]).key, r.clock) || len(r.dr.kitty.rejects) != 0 {
		t.Fatalf("a lone strike must decay: %+v", r.dr.kitty.rejects)
	}
}

func TestKittyStoreQuarantinesInvalidatedIDsAndClampsBudget(t *testing.T) {
	r := newRejectRig()
	a := NewPixelBuffer(8, 16)
	a.Clear(style.RGB(1, 2, 3))
	b := NewPixelBuffer(8, 16)
	b.Clear(style.RGB(4, 5, 6))
	c := NewPixelBuffer(8, 16)
	c.Clear(style.RGB(7, 8, 9))
	at := func(pb *PixelBuffer) func(*Buffer) {
		return func(buf *Buffer) { buf.DrawImageWithID(1, Rect{X: 1, Y: 1, W: 2, H: 2}, pb, GraphicsKitty) }
	}

	// Replies naming a forgotten id may still be in flight (a frame can be on its way to the
	// terminal when it drops its images), so the id sits out a quarantine before it is reused.
	first := lastUploadID(t, r.frame(at(a)))
	r.dr.InvalidateGraphics()
	second := lastUploadID(t, r.frame(at(a)))
	if second == first {
		t.Fatalf("an invalidated image must be re-uploaded under an id that is not in use")
	}
	third := lastUploadID(t, r.frame(at(b)))
	if third == first || third == second {
		t.Fatalf("quarantined id reused too early: first=%d second=%d third=%d", first, second, third)
	}
	// Once the quarantine has passed the lowest id is recycled.
	r.clock = r.clock.Add(kittyIDQuarantine + time.Second)
	fourth := lastUploadID(t, r.frame(at(c)))
	if fourth != first {
		t.Fatalf("after the quarantine the freed id must be reused: first=%d fourth=%d", first, fourth)
	}

	// The quarantine is bounded: dragging a window edge invalidates on every resize event, and
	// that must not grow the id range without limit (Konsole keeps a pixmap per id ever used).
	rz := newRejectRig()
	rz.dr.Now = func() time.Time { return rz.clock } // frames 20ms apart, but the clock...
	frozen := rz.clock
	maxID := uint32(0)
	for i := 0; i < 3*kittyQuarantineMax; i++ {
		rz.dr.Resize(30, 8)
		rz.dr.Back.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 4, CellHeightPx: 8}
		raw := rz.frame(at(a))
		rz.clock = frozen // ...never advances, so nothing ever leaves quarantine by age
		maxID = max(maxID, lastUploadID(t, raw))
	}
	if span := maxID - kittyImageIDBase; span > kittyQuarantineMax+4 {
		t.Fatalf("%d resizes grew image ids to base+%d, want at most the quarantine bound %d", 3*kittyQuarantineMax, span, kittyQuarantineMax)
	}

	// Budget: values above the cap are clamped (kitty frees unreferenced images past 320 MiB).
	k := &kittyStore{}
	k.init()
	const mib = 1 << 20
	for i := 0; i < 5; i++ {
		im := &kittyStoredImage{id: k.allocID(), key: kittyImageKey{hash: uint64(i + 1), w: 1, h: 1}, size: 40 * mib, lastUse: uint64(i)}
		k.images[im.key] = im
		k.bytes += im.size
	}
	out, evicted := k.evict(nil, 1<<40) // "unlimited" request
	if !evicted || k.bytes > MaxKittyStoreBudget || len(k.images) != 2 {
		t.Fatalf("store must be clamped to MaxKittyStoreBudget: bytes=%d images=%d", k.bytes, len(k.images))
	}
	if !bytes.Contains(out, []byte("a=d,d=I,i=")) {
		t.Fatalf("eviction must free the images on the terminal: %q", out)
	}
	if MaxKittyStoreBudget*2 >= 320*mib {
		t.Fatalf("an invalidated frame holds old+new copies: 2x the cap must stay below kitty's 320 MiB quota")
	}
	if !IsKittyStoreImageID(kittyImageIDBase+1) || IsKittyStoreImageID(kittyImageIDBase) || IsKittyStoreImageID(31) || IsKittyStoreImageID(kittyImageIDBase+kittyImageIDSpan+1) {
		t.Fatalf("IsKittyStoreImageID range mismatch")
	}
}

func TestImageCoverRoundsCellEndBoundsUpAndCacheIsByteBounded(t *testing.T) {
	// 10 px over 4 cells: cell 0 spans [0, 2.5) px, so it overlaps pixel column 2.
	img := NewPixelBuffer(10, 4)
	for i := 0; i < 10*4; i++ {
		img.Pix[i*4+3] = 255
	}
	for y := 0; y < 4; y++ {
		img.Pix[(y*10+2)*4+3] = 0 // transparent column straddling cells 0 and 1
	}
	m := computeImageCover(img, 4, 1)
	if m.opaqueAt(0, 0) || m.opaqueAt(1, 0) {
		t.Fatalf("both cells touching the transparent column must keep their glyphs: %v %v", m.opaqueAt(0, 0), m.opaqueAt(1, 0))
	}
	if !m.opaqueAt(2, 0) || !m.opaqueAt(3, 0) {
		t.Fatalf("fully opaque cells must be covered")
	}
	// Same for a transparent row straddling a cell boundary: 10 px over 4 rows.
	tall := NewPixelBuffer(4, 10)
	for i := 0; i < 4*10; i++ {
		tall.Pix[i*4+3] = 255
	}
	for x := 0; x < 4; x++ {
		tall.Pix[(7*4+x)*4+3] = 0 // row 7: cells 2 ([5,7.5)) and 3 ([7.5,10))
	}
	m = computeImageCover(tall, 1, 4)
	if m.opaqueAt(0, 2) || m.opaqueAt(0, 3) || !m.opaqueAt(0, 0) || !m.opaqueAt(0, 1) {
		t.Fatalf("row straddling a cell boundary handled wrong")
	}
	// Fewer pixels than cells: every cell maps onto at least one pixel.
	one := NewPixelBuffer(1, 1)
	one.Pix[3] = 255
	if m = computeImageCover(one, 3, 2); !m.all {
		t.Fatalf("1x1 opaque image must cover every cell")
	}

	// The cache is bounded by bytes: masks cost a byte per cell.
	imageCoverCache.Lock()
	clear(imageCoverCache.m)
	imageCoverCache.bytes = 0
	imageCoverCache.Unlock()
	big := NewPixelBuffer(2, 2) // translucent, stretched over many cells -> large non-trivial masks
	for i := 0; i < 4; i++ {
		big.Pix[i*4+3] = 128
	}
	const cols, rows = 512, 512 // 256 KiB per mask
	for i := 0; i < 40; i++ {
		imageCoverFor(big, uint64(1000+i), cols, rows)
	}
	imageCoverCache.Lock()
	n, sz := len(imageCoverCache.m), imageCoverCache.bytes
	imageCoverCache.Unlock()
	if sz > imageCoverCacheMaxBytes || n == 0 || n >= 40 {
		t.Fatalf("cover cache holds %d masks / %d bytes, cap %d bytes", n, sz, imageCoverCacheMaxBytes)
	}
	// Entry-count overflow still evicts.
	tiny := NewPixelBuffer(1, 1)
	tiny.Pix[3] = 7
	for i := 0; i < imageCoverCacheMaxEntries+16; i++ {
		imageCoverFor(tiny, uint64(50000+i), 1, 1)
	}
	imageCoverCache.Lock()
	n = len(imageCoverCache.m)
	imageCoverCache.Unlock()
	if n > imageCoverCacheMaxEntries {
		t.Fatalf("cover cache holds %d entries, cap %d", n, imageCoverCacheMaxEntries)
	}
	if imageCoverFor(nil, 1, 1, 1) != opaqueImageCover || imageCoverFor(tiny, 50000+uint64(imageCoverCacheMaxEntries)+15, 1, 1).all {
		t.Fatalf("cover lookups returned the wrong mask")
	}
}

func TestOccludeProtocolImagesInRectFiltersByProtocol(t *testing.T) {
	b := NewBuffer(20, 6)
	b.Clear(style.RGB(10, 10, 10))
	pb := NewPixelBuffer(40, 12)
	pb.Clear(style.RGB(100, 100, 100))
	b.Images = []ImagePlacement{
		{ID: 1, Rect: Rect{0, 0, 20, 3}, Protocol: GraphicsKitty, Pixels: pb, Hash: 1},
		{ID: 2, Rect: Rect{0, 3, 20, 3}, Protocol: GraphicsSixel, Pixels: pb, Hash: 1},
	}
	b.OccludeProtocolImagesInRect(Rect{5, 0, 4, 6}, GraphicsSixel)
	kitty, sixel := 0, 0
	for _, im := range b.Images {
		if im.Protocol == GraphicsKitty {
			kitty++
			if im.Rect != (Rect{0, 0, 20, 3}) {
				t.Fatalf("Kitty placement must be untouched by a Sixel-only cut: %+v", im.Rect)
			}
		} else {
			sixel++
			if !im.Rect.Intersect(Rect{5, 0, 4, 6}).Empty() {
				t.Fatalf("Sixel piece %+v overlaps the cut", im.Rect)
			}
		}
	}
	if kitty != 1 || sixel != 2 {
		t.Fatalf("kitty=%d sixel=%d, want 1/2", kitty, sixel)
	}
	b.OccludeProtocolImagesInRect(Rect{5, 0, 4, 6}, GraphicsKitty)
	if len(b.Images) != 4 {
		t.Fatalf("Kitty cut must split the Kitty placement too, have %d", len(b.Images))
	}
}

// A placement whose visible part resolves to no pixels at all is neither registered as stored
// nor placed: no command names an image the terminal was never sent.
func TestKittyStoreSkipsPlacementsThatResolveToNothing(t *testing.T) {
	k := &kittyStore{}
	// Wider than the terminal accepts, so only the visible crop is uploaded - and that crop
	// lies outside the pixels.
	wide := NewPixelBuffer(kittyMaxImageDimension+1, 1)
	bad := ImagePlacement{
		ID: 5, Rect: Rect{X: 1, Y: 1, W: 4, H: 1}, Protocol: GraphicsKitty,
		Pixels: wide, Hash: 0xBAD, Src: PixelRect{X: 2 * kittyMaxImageDimension, Y: 0, W: 8, H: 1},
	}
	good := NewPixelBuffer(4, 4)
	fill(good, 255)
	ok := ImagePlacement{ID: 6, Rect: Rect{X: 1, Y: 3, W: 2, H: 1}, Protocol: GraphicsKitty, Pixels: good, Hash: good.ContentHash()}

	out, emitted := k.encode(nil, []ImagePlacement{bad}, DefaultKittyStoreBudget, time.Unix(0, 0), nil)
	if len(out) != 0 || emitted {
		t.Fatalf("a placement with nothing to show produced %d bytes (emitted=%v): %q", len(out), emitted, out)
	}
	if len(k.images) != 0 || len(k.slots) != 0 || k.bytes != 0 {
		t.Fatalf("store recorded %d images, %d slots, %d bytes for it", len(k.images), len(k.slots), k.bytes)
	}

	// It does not get in the way of the placements around it.
	out, emitted = k.encode(nil, []ImagePlacement{bad, ok}, DefaultKittyStoreBudget, time.Unix(1, 0), nil)
	if !emitted || strings.Count(string(out), "\x1b_Ga=t,") != 1 || strings.Count(string(out), "\x1b_Ga=p,") != 1 {
		t.Fatalf("expected exactly one upload and one put for the valid placement: %q", out)
	}
	if len(k.images) != 1 || len(k.slots) != 1 {
		t.Fatalf("store holds %d images and %d slots, want 1 and 1", len(k.images), len(k.slots))
	}
}

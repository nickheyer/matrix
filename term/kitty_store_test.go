package term

import (
	"bytes"
	"testing"
	"time"

	"github.com/nickheyer/matrix/style"
)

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

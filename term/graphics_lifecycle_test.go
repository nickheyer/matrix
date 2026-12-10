package term

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/graphics/kitty"
	"github.com/nickheyer/matrix/style"
)

type rejectRig struct {
	dr    *DiffRenderer
	clock time.Time
}

func newRejectRig() *rejectRig {
	dr := NewDiffRenderer(30, 8, style.ProfileTrueColor)
	r := &rejectRig{dr: dr, clock: time.Unix(1000, 0)}
	dr.Now = func() time.Time { return r.clock }
	return r
}

func (r *rejectRig) frame(draw func(*Buffer)) string {
	r.clock = r.clock.Add(20 * time.Millisecond)
	r.dr.Back.Clear(style.RGB(16, 16, 24))
	r.dr.Back.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 4, CellHeightPx: 8}
	if draw != nil {
		draw(r.dr.Back)
	}
	var out bytes.Buffer
	_, _ = r.dr.DiffAndFlush(&out, false)
	return out.String()
}

func lastUploadID(t *testing.T, raw string) uint32 {
	t.Helper()
	idx := strings.LastIndex(raw, "\x1b_Ga=t,")
	if idx < 0 {
		t.Fatalf("no Kitty upload found in %q", raw)
	}
	rest := raw[idx:]
	iIdx := strings.Index(rest, ",i=")
	if iIdx < 0 {
		t.Fatalf("upload missing i= in %q", rest)
	}
	rest = rest[iIdx+3:]
	end := strings.IndexAny(rest, ",;")
	if end < 0 {
		t.Fatalf("malformed i= field in %q", rest)
	}
	id, err := strconv.ParseUint(rest[:end], 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	return uint32(id)
}

func lastUploadIDOf(t *testing.T, raw string, n int) uint32 {
	t.Helper()
	parts := strings.Split(raw, "\x1b_Ga=t,")
	if len(parts) < n+2 {
		t.Fatalf("no upload #%d in %q", n, raw)
	}
	return lastUploadID(t, "\x1b_Ga=t,"+parts[n+1])
}

func TestDiffRendererKittyAndSixelDiffLifecycle(t *testing.T) {
	dr := NewDiffRenderer(20, 10, style.ProfileTrueColor)
	dr.Back.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true}

	pb := graphics.NewPixelBuffer(8, 8)
	pb.Clear(style.RGB(100, 150, 200))

	var out bytes.Buffer
	imgID := strconv.FormatUint(uint64(kitty.ImageIDBase+1), 10)
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawImageWithID(42, Rect{X: 2, Y: 2, W: 6, H: 4}, pb, graphics.ModeAuto)
	_, _ = dr.DiffAndFlush(&out, false)
	if !strings.Contains(out.String(), "\x1b_Ga=t,f=32,s=8,v=8,i="+imgID+",o=z,q=1,m=0;") {
		t.Fatalf("frame 1 missing Kitty upload: %q", out.String())
	}
	if !strings.Contains(out.String(), "\x1b[3;3H\x1b_Ga=p,i="+imgID+",p=42,c=6,r=4,C=1,q=1\x1b\\") {
		t.Fatalf("frame 1 missing Kitty placement: %q", out.String())
	}
	if strings.Contains(out.String(), "a=d") {
		t.Fatalf("frame 1 must not delete anything: %q", out.String())
	}

	// Frame 2: unchanged image, text outside image changes -> zero Kitty traffic.
	out.Reset()
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawText(0, 0, 10, "Tick 2", style.RGB(255, 255, 255), style.NoColor, style.NoColor, style.AttrNone, "")
	dr.Back.DrawImageWithID(42, Rect{X: 2, Y: 2, W: 6, H: 4}, pb, graphics.ModeAuto)
	_, _ = dr.DiffAndFlush(&out, false)
	if strings.Contains(out.String(), "\x1b_G") {
		t.Fatalf("frame 2 unexpectedly retransmitted: %q", out.String())
	}

	// Frame 3: moved image -> re-placed atomically without delete or upload.
	out.Reset()
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawImageWithID(42, Rect{X: 8, Y: 2, W: 6, H: 4}, pb, graphics.ModeAuto)
	_, _ = dr.DiffAndFlush(&out, false)
	if !strings.Contains(out.String(), "\x1b[3;9H\x1b_Ga=p,i="+imgID+",p=42,c=6,r=4,C=1,q=1\x1b\\") {
		t.Fatalf("frame 3 move missing reposition: %q", out.String())
	}
	if strings.Contains(out.String(), "a=d") || strings.Contains(out.String(), "a=t") {
		t.Fatalf("frame 3 move must not delete or retransmit: %q", out.String())
	}

	// Frame 4: forced redraw -> re-put without retransmit.
	out.Reset()
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawImageWithID(42, Rect{X: 8, Y: 2, W: 6, H: 4}, pb, graphics.ModeAuto)
	_, _ = dr.DiffAndFlush(&out, true)
	if strings.Contains(out.String(), "a=d") || strings.Contains(out.String(), "a=t") || !strings.Contains(out.String(), "a=p,i="+imgID+",p=42") {
		t.Fatalf("frame 4 forced redraw unexpected: %q", out.String())
	}

	// Frame 5: unmount deletes placement, keeps uploaded image cached.
	out.Reset()
	dr.Back.Clear(style.RGB(16, 16, 24))
	_, _ = dr.DiffAndFlush(&out, false)
	if !strings.Contains(out.String(), "\x1b_Ga=d,d=i,i="+imgID+",p=42,q=2\x1b\\") {
		t.Fatalf("frame 5 unmount missing delete: %q", out.String())
	}

	// Frame 6: remount reuses cached upload.
	out.Reset()
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawImageWithID(42, Rect{X: 2, Y: 2, W: 6, H: 4}, pb, graphics.ModeAuto)
	_, _ = dr.DiffAndFlush(&out, false)
	if strings.Contains(out.String(), "a=t") || !strings.Contains(out.String(), "a=p,i="+imgID+",p=42") {
		t.Fatalf("frame 6 remount unexpected: %q", out.String())
	}

	// Overlapping placements, backdrop tinting, and opaque card occlusion.
	dr.Back.Clear(style.RGB(16, 16, 24))
	dr.Back.DrawImageWithID(100, Rect{W: 12, H: 4}, pb, graphics.ModeKitty)
	dr.Back.DrawImageWithID(100, Rect{X: 2, Y: 0, W: 4, H: 4}, pb, graphics.ModeKitty)
	if len(dr.Back.Images) != 2 || dr.Back.Images[0].ID == dr.Back.Images[1].ID || dr.Back.Images[1].ZIndex != 1 {
		t.Fatalf("unexpected overlap handling: %+v", dr.Back.Images)
	}
	origHash := dr.Back.Images[0].Hash
	dr.Back.FillRect(Rect{W: 20, H: 10}, style.RGBA(0, 0, 0, 80), 0)
	if len(dr.Back.Images) != 2 || dr.Back.Images[0].Hash == origHash {
		t.Fatal("translucent backdrop should tint without demoting")
	}
	occ := Rect{X: 4, Y: 1, W: 4, H: 2}
	dr.Back.OccludeImagesInRect(occ)
	if len(dr.Back.Images) < 4 {
		t.Fatalf("expected occluded image split into >=4 pieces, got %d", len(dr.Back.Images))
	}
	out.Reset()
	_, _ = dr.DiffAndFlush(&out, false)
	if !strings.Contains(out.String(), ",z=1,") {
		t.Fatalf("expected z=1 in overlap output: %q", out.String())
	}

	// Sixel lifecycle.
	sDR := NewDiffRenderer(20, 10, style.ProfileTrueColor)
	sDR.Back.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, Sixel: true, CellWidthPx: 8, CellHeightPx: 16}
	out.Reset()
	sDR.Back.Clear(style.RGB(16, 16, 24))
	sDR.Back.DrawImageWithID(5, Rect{X: 1, Y: 1, W: 4, H: 2}, pb, graphics.ModeAuto)
	_, _ = sDR.DiffAndFlush(&out, false)
	if !strings.Contains(out.String(), "\x1bP0;1;0q\"1;1;32;32") {
		t.Fatalf("frame 1 Sixel missing 32x32 raster: %q", out.String())
	}
	out.Reset()
	sDR.Back.Clear(style.RGB(16, 16, 24))
	sDR.Back.DrawText(0, 0, 10, "Tick 2", style.RGB(255, 255, 255), style.NoColor, style.NoColor, style.AttrNone, "")
	sDR.Back.DrawImageWithID(5, Rect{X: 1, Y: 1, W: 4, H: 2}, pb, graphics.ModeAuto)
	_, _ = sDR.DiffAndFlush(&out, false)
	if strings.Contains(out.String(), "\x1bP0;1;0q") {
		t.Fatal("frame 2 unexpectedly re-emitted unchanged Sixel")
	}
	out.Reset()
	sDR.Back.Clear(style.RGB(16, 16, 24))
	st, _ := sDR.DiffAndFlush(&out, false)
	if st.CellsChanged < 8 {
		t.Fatalf("expected vacated 4x2 Sixel rect to repaint >=8 cells, got %d", st.CellsChanged)
	}
}

func TestKittyStoreQuarantineAndRejectionCooldown(t *testing.T) {
	r := newRejectRig()
	a := graphics.NewPixelBuffer(8, 16)
	a.Clear(style.RGB(1, 2, 3))
	b := graphics.NewPixelBuffer(8, 16)
	b.Clear(style.RGB(4, 5, 6))
	c := graphics.NewPixelBuffer(8, 16)
	c.Clear(style.RGB(7, 8, 9))
	at := func(pb *graphics.PixelBuffer) func(*Buffer) {
		return func(buf *Buffer) { buf.DrawImageWithID(1, Rect{X: 1, Y: 1, W: 2, H: 2}, pb, graphics.ModeKitty) }
	}

	first := lastUploadID(t, r.frame(at(a)))
	r.dr.InvalidateGraphics()
	second := lastUploadID(t, r.frame(at(a)))
	if second == first {
		t.Fatal("invalidated image must upload under unused id")
	}
	third := lastUploadID(t, r.frame(at(b)))
	if third == first || third == second {
		t.Fatal("quarantined id reused too early")
	}
	r.clock = r.clock.Add(kitty.IDQuarantine + time.Second)
	fourth := lastUploadID(t, r.frame(at(c)))
	if fourth != first {
		t.Fatalf("quarantine expired: fourth=%d, want %d", fourth, first)
	}

	// Poisoning after 2 immediate strikes and healing after RejectTTL.
	r2 := newRejectRig()
	bad := graphics.NewPixelBuffer(8, 16)
	bad.Clear(style.RGB(200, 40, 40))
	good := graphics.NewPixelBuffer(8, 16)
	good.Clear(style.RGB(40, 200, 40))
	draw := func(buf *Buffer) {
		buf.DrawImageWithID(1, Rect{X: 1, Y: 1, W: 2, H: 2}, bad, graphics.ModeKitty)
		buf.DrawImageWithID(2, Rect{X: 6, Y: 1, W: 2, H: 2}, good, graphics.ModeKitty)
	}
	raw := r2.frame(draw)
	badID := lastUploadIDOf(t, raw, 0)
	if !r2.dr.ReportGraphicsError(badID) || !r2.dr.GraphicsLossPending() {
		t.Fatal("strike 1 must flag loss")
	}
	r2.dr.InvalidateGraphics()
	raw = r2.frame(draw)
	retryID := lastUploadIDOf(t, raw, 0)
	if !r2.dr.ReportGraphicsError(retryID) {
		t.Fatal("strike 2 must be accepted")
	}
	r2.dr.InvalidateGraphics()
	raw = r2.frame(draw)
	if strings.Count(raw, "a=t,") != 1 || len(r2.dr.Front.Images) != 1 || r2.dr.Front.Images[0].Pixels != good {
		t.Fatalf("poisoned image should fall back cleanly: %q", raw)
	}
	if cl := r2.dr.Front.At(1, 1); cl.BG != style.RGB(200, 40, 40) && cl.FG != style.RGB(200, 40, 40) {
		t.Fatalf("expected HalfBlock fallback cell, got %+v", cl)
	}
	r2.clock = r2.clock.Add(kitty.RejectTTL + time.Second)
	raw = r2.frame(draw)
	if strings.Count(raw, "a=t,") != 1 || len(r2.dr.Front.Images) != 2 {
		t.Fatalf("after TTL cooldown, rejected image must retry natively: %q", raw)
	}

	// Late errors never count as strikes, and single strikes decay.
	r3 := newRejectRig()
	pb := graphics.NewPixelBuffer(8, 16)
	pb.Clear(style.RGB(10, 90, 200))
	drawOne := func(buf *Buffer) { buf.DrawImageWithID(1, Rect{X: 1, Y: 1, W: 2, H: 2}, pb, graphics.ModeKitty) }
	for range 4 {
		raw := r3.frame(drawOne)
		id := lastUploadID(t, raw)
		r3.clock = r3.clock.Add(kitty.RejectWindow + time.Second)
		if !r3.dr.ReportGraphicsError(id) {
			t.Fatal("loss not recognized")
		}
		r3.dr.InvalidateGraphics()
	}
	if r3.dr.kitty.RejectCount() != 0 {
		t.Fatal("late errors must not record strikes")
	}
	raw = r3.frame(drawOne)
	r3.dr.ReportGraphicsError(lastUploadID(t, raw))
	r3.dr.InvalidateGraphics()
	r3.frame(drawOne)
	if r3.dr.kitty.RejectCount() != 1 {
		t.Fatal("expected 1 strike recorded")
	}
	r3.clock = r3.clock.Add(kitty.StrikeDecay + time.Second)
	r3.frame(drawOne)
	if r3.dr.kitty.RejectCount() != 0 {
		t.Fatal("lone strike must decay")
	}
}

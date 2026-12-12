package matrix_test

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestKittyImageLifecycleWritesOnlyWhatChanged(t *testing.T) {
	r := newKittyRig(t, 20, 10)
	pb := ui.NewPixelBuffer(8, 8)
	pb.Clear(ui.RGB(100, 150, 200))
	at, shown, label := ui.Rect{X: 2, Y: 2, W: 6, H: 4}, true, ""
	r.draw = func(frame *ui.Buffer) {
		frame.DrawText(0, 0, 10, label, ui.RGB(255, 255, 255), ui.NoColor, ui.NoColor, ui.AttrNone, "")
		if shown {
			frame.DrawImageWithID(42, at, pb, ui.GraphicsAuto)
		}
	}

	raw := r.frame("mount")
	id := strconv.FormatUint(uint64(kittyUploadID(t, raw, 0)), 10)
	if !strings.Contains(raw, "\x1b_Ga=t,f=32,s=8,v=8,i="+id+",o=z,q=1,m=0;") {
		t.Fatalf("mount: no single-chunk compressed RGBA upload: %q", raw)
	}
	if !strings.Contains(raw, "\x1b[3;3H\x1b_Ga=p,i="+id+",p=42,c=6,r=4,C=1,q=1\x1b\\") {
		t.Fatalf("mount: no placement at row 3 column 3: %q", raw)
	}
	if strings.Contains(raw, "a=d") {
		t.Fatalf("mount deleted something: %q", raw)
	}

	label = "Tick 2"
	if raw = r.frame("text changed"); strings.Contains(raw, "\x1b_G") {
		t.Fatalf("a frame that only changed text sent graphics commands: %q", raw)
	}

	at.X = 8
	raw = r.frame("moved")
	if !strings.Contains(raw, "\x1b[3;9H\x1b_Ga=p,i="+id+",p=42,c=6,r=4,C=1,q=1\x1b\\") {
		t.Fatalf("moved: the placement was not put at its new position: %q", raw)
	}
	if strings.Contains(raw, "a=d") || strings.Contains(raw, "a=t") {
		t.Fatalf("moving a placement deleted or retransmitted: %q", raw)
	}

	raw = r.repaint("repainted")
	if strings.Contains(raw, "a=d") || strings.Contains(raw, "a=t") || !strings.Contains(raw, "a=p,i="+id+",p=42") {
		t.Fatalf("a full repaint must put the placement again without deleting or retransmitting: %q", raw)
	}

	shown = false
	if raw = r.frame("unmounted"); !strings.Contains(raw, "\x1b_Ga=d,d=i,i="+id+",p=42,q=2\x1b\\") {
		t.Fatalf("unmounting did not delete the placement: %q", raw)
	}

	shown, at.X = true, 2
	raw = r.frame("remounted")
	if strings.Contains(raw, "a=t") || !strings.Contains(raw, "a=p,i="+id+",p=42") {
		t.Fatalf("remounting an image the terminal still stores must only place it: %q", raw)
	}
}

func TestKittyUploadsEachImageOnceAndReplacesWithoutAGap(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	a, b, c := kittyGradient(24, 16, 10), kittyGradient(24, 16, 90), kittyGradient(24, 16, 170)
	type slot struct {
		id   uint32
		rect ui.Rect
		img  *ui.PixelBuffer
	}
	left, mid, right := ui.Rect{X: 1, Y: 1, W: 6, H: 2}, ui.Rect{X: 10, Y: 1, W: 6, H: 2}, ui.Rect{X: 20, Y: 1, W: 6, H: 2}
	slots := []slot{{1, left, a}, {2, mid, a}, {3, right, b}}
	var touch func(frame *ui.Buffer)
	r.draw = func(frame *ui.Buffer) {
		for _, s := range slots {
			frame.DrawImageWithID(s.id, s.rect, s.img, ui.GraphicsKitty)
		}
		if touch != nil {
			touch(frame)
		}
	}
	expect := func(phase string, raw string, uploads, puts, deletes int) {
		t.Helper()
		if up, p, d := kittyOps(raw); up != uploads || p != puts || d != deletes {
			t.Fatalf("%s: uploads=%d puts=%d deletes=%d, want %d/%d/%d: %q", phase, up, p, d, uploads, puts, deletes, raw)
		}
	}

	raw := r.frame("mount")
	expect("mount", raw, 2, 3, 0)
	if strings.Count(raw, ",o=z,") != 2 {
		t.Fatalf("mount: compressible uploads must be zlib compressed: %q", raw)
	}
	if raw = r.frame("steady"); raw != "" {
		t.Fatalf("a steady frame wrote %d bytes: %q", len(raw), raw)
	}

	slots[0].img = b
	raw = r.frame("swap")
	expect("swap", raw, 0, 1, 1)
	if strings.Index(raw, "a=p,") > strings.Index(raw, "a=d,") {
		t.Fatalf("swap: the replacement must be placed before the old placement is deleted: %q", raw)
	}

	slots = []slot{{2, mid, c}, {3, ui.Rect{X: 12, Y: 2, W: 6, H: 2}, b}}
	raw = r.frame("replace, move and unmount")
	expect("replace, move and unmount", raw, 1, 2, 2)
	if !strings.Contains(raw, ",z=1,") {
		t.Fatalf("a placement overlapping an earlier one must be stacked above it with z=1: %q", raw)
	}
	if strings.LastIndex(raw, "a=p,") > strings.Index(raw, "a=d,") {
		t.Fatalf("every put must precede every delete: %q", raw)
	}

	expect("full repaint", r.repaint("full repaint"), 0, 2, 0)

	raw = r.resize("resize", 44, 14)
	expect("resize", raw, 2, 2, 3)
	if strings.Count(raw, "a=d,d=I,") != 3 || strings.LastIndex(raw, "a=p,") > strings.Index(raw, "a=d,") {
		t.Fatalf("after a resize the images the terminal may have dropped must be freed, after the new puts: %q", raw)
	}

	touch = func(frame *ui.Buffer) {
		frame.SetCell(10, 1, ui.Cell{Rune: ' ', Width: 1, FG: ui.DefaultColor, BG: ui.RGB(90, 0, 0)})
	}
	expect("cell under an image rewritten", r.frame("cell under an image rewritten"), 0, 1, 0)

	for _, sim := range r.sims {
		if sim.Stats.DeleteAlls != 0 {
			t.Fatalf("[%s] normal operation deleted every placement at once", sim.Dialect)
		}
		if sim.Stats.Uploads != 5 || sim.Stats.CompressedUploads != 5 {
			t.Fatalf("[%s] uploads=%d compressed=%d, want 5/5", sim.Dialect, sim.Stats.Uploads, sim.Stats.CompressedUploads)
		}
	}
}

func TestKittyCropsClippedImagesOnTheTerminal(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	strip := kittyGradient(80, 32, 40)
	full := ui.Rect{X: 2, Y: 2, W: 20, H: 4}
	clip := ui.Rect{}
	r.draw = func(frame *ui.Buffer) {
		if !clip.Empty() {
			frame.PushClip(clip)
			defer frame.PopClip()
		}
		frame.DrawImagePrehashed(7, full, strip, strip.ContentHash(), ui.GraphicsKitty)
	}
	if up, _, _ := kittyOps(r.frame("mount")); up != 1 {
		t.Fatalf("mount uploads=%d, want 1", up)
	}

	clip = ui.Rect{W: 12, H: 4}
	raw := r.frame("clipped")
	if up, puts, dels := kittyOps(raw); up != 0 || puts != 1 || dels != 0 {
		t.Fatalf("clipped: uploads=%d puts=%d deletes=%d, want 0/1/0", up, puts, dels)
	}
	if !strings.Contains(raw, ",x=0,y=0,w=40,h=16,c=10,r=2,") {
		t.Fatalf("a clipped image must be cropped by the terminal from the pixels it already has: %q", raw)
	}
	visible := ui.Rect{X: 2, Y: 2, W: 10, H: 2}
	for _, sim := range r.sims {
		pls := sim.PlacementsAt(visible)
		if len(pls) != 1 || !bytes.Equal(pls[0].Pixels().Pix, strip.SubImage(0, 0, 40, 16).Pix) {
			t.Fatalf("[%s] the visible part %+v does not show the image's top-left 40x16 pixels: %+v", sim.Dialect, visible, sim.Placements())
		}
	}
}

func TestKittyImageInABlittedLayerReusesStoredPixels(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	strip := kittyGradient(80, 32, 40)
	inLayer := false
	r.draw = func(frame *ui.Buffer) {
		if !inLayer {
			frame.DrawImagePrehashed(7, ui.Rect{X: 2, Y: 2, W: 20, H: 4}, strip, strip.ContentHash(), ui.GraphicsKitty)
			return
		}
		layer := ui.NewBuffer(20, 4)
		layer.Caps = r.caps
		layer.ClearTransparent()
		layer.DrawImagePrehashed(9, ui.Rect{W: 20, H: 4}, strip, strip.ContentHash(), ui.GraphicsKitty)
		frame.Blit(layer, 30, 9)
	}
	r.frame("mount")

	inLayer = true
	if up, _, _ := kittyOps(r.frame("layer blitted across the corner")); up != 0 {
		t.Fatalf("an image the terminal already stores was uploaded again (%d uploads) when drawn through a layer", up)
	}
	visible := ui.Rect{X: 30, Y: 9, W: 10, H: 3}
	for _, sim := range r.sims {
		pls := sim.PlacementsAt(visible)
		if len(pls) != 1 || !bytes.Equal(pls[0].Pixels().Pix, strip.SubImage(0, 0, 40, 24).Pix) {
			t.Fatalf("[%s] the on-screen part %+v of the layer's image does not show its top-left 40x24 pixels: %+v", sim.Dialect, visible, sim.Placements())
		}
	}
}

func TestKittyImageUnderAnOverlayIsCutAroundIt(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	strip := kittyGradient(80, 32, 40)
	image := ui.Rect{X: 2, Y: 2, W: 20, H: 4}
	r.draw = func(frame *ui.Buffer) {
		frame.DrawImagePrehashed(7, image, strip, strip.ContentHash(), ui.GraphicsKitty)
	}
	r.frame("mount")

	card := ui.Rect{X: 8, Y: 3, W: 6, H: 2}
	r.overlay = ui.Box(ui.Props{Style: ui.Style{
		Position: ui.PositionAbsolute, Left: ui.Int(card.X), Top: ui.Int(card.Y), Width: ui.Cells(card.W), Height: ui.Cells(card.H),
		BG: ui.RGB(250, 250, 250),
	}})
	raw := r.frame("overlay opened")
	if up, puts, dels := kittyOps(raw); up != 0 || puts != 4 || dels != 1 {
		t.Fatalf("overlay opened: uploads=%d puts=%d deletes=%d, want 0/4/1: %q", up, puts, dels, raw)
	}
	for _, sim := range r.sims {
		covered := 0
		for _, p := range sim.Placements() {
			if !p.Rect.Intersect(card).Empty() {
				t.Fatalf("[%s] placement %+v still covers the overlay at %+v", sim.Dialect, p.Rect, card)
			}
			covered += p.Rect.W * p.Rect.H
		}
		if want := image.W*image.H - card.W*card.H; covered != want {
			t.Fatalf("[%s] the pieces around the overlay cover %d cells, want %d", sim.Dialect, covered, want)
		}
	}
	if raw = r.frame("overlay held"); raw != "" {
		t.Fatalf("a steady frame with an overlay over an image wrote %q", raw)
	}
}

func TestKittyTintedImagesAreUploadedOnceAndReused(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	strip := kittyGradient(80, 16, 77)
	hash := strip.ContentHash()
	top, lower := ui.Rect{W: 20, H: 2}, ui.Rect{Y: 4, W: 20, H: 2}
	scrim := ui.RGBA(0, 0, 0, 96)
	var dimmed ui.Rect
	r.draw = func(frame *ui.Buffer) {
		frame.DrawImagePrehashed(1, top, strip, hash, ui.GraphicsKitty)
		frame.DrawImagePrehashed(2, lower, strip, hash, ui.GraphicsKitty)
		frame.FillRect(dimmed, scrim, 0)
	}
	r.frame("mount")

	dimmed = ui.Rect{W: 40, H: 12}
	raw := r.frame("scrim opened")
	if up, puts, dels := kittyOps(raw); up != 1 || puts != 2 || dels != 2 {
		t.Fatalf("scrim opened: uploads=%d puts=%d deletes=%d, want one shared tinted upload, 2 puts, 2 deletes", up, puts, dels)
	}
	for _, sim := range r.sims {
		a, b := sim.PlacementsAt(top), sim.PlacementsAt(lower)
		if len(a) != 1 || len(b) != 1 || a[0].ImageID != b[0].ImageID {
			t.Fatalf("[%s] the two tinted placements do not share one uploaded image: %+v", sim.Dialect, sim.Placements())
		}
		if got := a[0].Pixels().Pix; got[0] >= strip.Pix[0] || got[3] != 255 {
			t.Fatalf("[%s] the placement under the scrim is not darkened: first pixel %v, source %v", sim.Dialect, got[:4], strip.Pix[:4])
		}
	}
	if strip.Pix[0] != 77 {
		t.Fatal("tinting changed the application's own pixels")
	}
	if raw = r.frame("scrim held"); raw != "" {
		t.Fatalf("a steady frame under a scrim wrote %q", raw)
	}

	dimmed = ui.Rect{}
	if up, _, _ := kittyOps(r.frame("scrim closed")); up != 0 {
		t.Fatalf("closing the scrim uploaded %d images", up)
	}
	dimmed = ui.Rect{W: 40, H: 12}
	if up, _, _ := kittyOps(r.frame("scrim reopened")); up != 0 {
		t.Fatalf("reopening the scrim uploaded %d images although the tinted variant was sent before", up)
	}

	dimmed = ui.Rect{X: 10, W: 10, H: 1}
	r.frame("scrim over the top image's upper right quarter")
	for _, sim := range r.sims {
		pls := sim.PlacementsAt(top)
		if len(pls) != 1 {
			t.Fatalf("[%s] placements at %+v: %+v", sim.Dialect, top, pls)
		}
		got := pls[0].Pixels()
		if !bytes.Equal(got.Pix[:4], strip.Pix[:4]) {
			t.Fatalf("[%s] a pixel outside the scrim was tinted", sim.Dialect)
		}
		if bytes.Equal(got.Pix[40*4:41*4], strip.Pix[40*4:41*4]) {
			t.Fatalf("[%s] a pixel under the scrim was not tinted", sim.Dialect)
		}
		below := (8*80 + 40) * 4
		if !bytes.Equal(got.Pix[below:below+4], strip.Pix[below:below+4]) {
			t.Fatalf("[%s] a pixel below the one-row scrim was tinted", sim.Dialect)
		}
	}
}

func TestKittyKeepsTheTerminalImageStoreWithinBudget(t *testing.T) {
	const side, frames = 1024, 16 // 4 MiB of pixels per image against a 48 MiB store budget
	r := newKittyRig(t, 40, 12)
	r.compareWithFresh = false
	current := ui.NewPixelBuffer(side, side)
	r.draw = func(frame *ui.Buffer) {
		frame.DrawImageWithID(1, ui.Rect{X: 1, Y: 1, W: 6, H: 2}, current, ui.GraphicsKitty)
	}
	var firstID uint32
	for i := range frames {
		current = ui.NewPixelBuffer(side, side)
		current.Clear(ui.RGB(uint8(i), 20, 30))
		raw := r.frame(fmt.Sprintf("image %d", i))
		if up, puts, _ := kittyOps(raw); up != 1 || puts != 1 {
			t.Fatalf("image %d: uploads=%d puts=%d, want 1/1", i, up, puts)
		}
		if i == 0 {
			firstID = kittyUploadID(t, raw, 0)
		}
	}
	const budget = 48 << 20
	imageBytes := side * side * 4
	for _, sim := range r.sims {
		if sim.Stats.Uploads != frames {
			t.Fatalf("[%s] uploads=%d, want %d", sim.Dialect, sim.Stats.Uploads, frames)
		}
		if sim.Stats.PeakStoredBytes > budget+imageBytes {
			t.Fatalf("[%s] the terminal held %d MiB of images, the store budget is %d MiB", sim.Dialect, sim.Stats.PeakStoredBytes>>20, budget>>20)
		}
		if used := int(sim.Stats.MaxImageID-firstID) + 1; used >= frames {
			t.Fatalf("[%s] %d uploads used %d image ids: the ids of evicted images were never reused", sim.Dialect, frames, used)
		}
	}
}

func TestKittyNeverFreesAnImageThatIsStillShown(t *testing.T) {
	// The store keeps at most 4096 images on the terminal: here more than that are on screen.
	const cols, rows = 100, 42
	images := make([]*ui.PixelBuffer, cols*rows)
	for i := range images {
		images[i] = ui.NewPixelBuffer(1, 1)
		images[i].Clear(ui.RGB(uint8(i), uint8(i>>8), 200))
	}
	extra := kittyGradient(8, 8, 3)
	withExtra := false
	r := newKittyRig(t, cols, rows+1)
	r.compareWithFresh = false
	r.draw = func(frame *ui.Buffer) {
		for i, img := range images {
			frame.DrawImageWithID(uint32(i+1), ui.Rect{X: i % cols, Y: i / cols, W: 1, H: 1}, img, ui.GraphicsKitty)
		}
		if withExtra {
			frame.DrawImageWithID(uint32(len(images)+1), ui.Rect{Y: rows, W: 2, H: 1}, extra, ui.GraphicsKitty)
		}
	}
	for _, phase := range []string{"all shown", "one more image arrives"} {
		r.frame(phase)
		want := len(images)
		if withExtra {
			want++
		}
		for _, sim := range r.sims {
			if sim.PlacementCount() != want || sim.StoredImages() != want {
				t.Fatalf("[%s] %s: the terminal shows %d placements of %d stored images, want %d of each", sim.Dialect, phase, sim.PlacementCount(), sim.StoredImages(), want)
			}
		}
		withExtra = true
	}
}

func TestKittyAnimationOverCachedFramesOnlyMovesPlacements(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	phases := []*ui.PixelBuffer{kittyGradient(24, 16, 1), kittyGradient(24, 16, 2)}
	phase := 0
	r.draw = func(frame *ui.Buffer) {
		frame.DrawImageWithID(1, ui.Rect{X: 1, Y: 1, W: 6, H: 2}, phases[phase], ui.GraphicsKitty)
	}
	uploads := 0
	for i := range 20 {
		phase = i % 2
		raw := r.frame(fmt.Sprintf("phase %d", i))
		up, _, _ := kittyOps(raw)
		uploads += up
		if i >= 2 && len(raw) > 200 {
			t.Fatalf("frame %d of a two-image animation cost %d bytes although both images were already uploaded", i, len(raw))
		}
	}
	if uploads != 2 {
		t.Fatalf("a two-image animation uploaded %d images, want 2", uploads)
	}
}

func TestKittyIDsOfDroppedImagesAreNotReusedAtOnce(t *testing.T) {
	r := newKittyRig(t, 30, 8)
	solid := func(c ui.Color) *ui.PixelBuffer {
		pb := ui.NewPixelBuffer(8, 16)
		pb.Clear(c)
		return pb
	}
	a, b, c := solid(ui.RGB(1, 2, 3)), solid(ui.RGB(4, 5, 6)), solid(ui.RGB(7, 8, 9))
	current := a
	r.draw = func(frame *ui.Buffer) {
		frame.DrawImageWithID(1, ui.Rect{X: 1, Y: 1, W: 2, H: 2}, current, ui.GraphicsKitty)
	}
	first := kittyUploadID(t, r.frame("mount"), 0)

	// A resize makes the root assume the terminal dropped its images: it uploads again under a
	// new id and frees the old one, whose late replies must not be mistaken for the new image's.
	second := kittyUploadID(t, r.resize("resize", 30, 8), 0)
	if second == first {
		t.Fatalf("the image was uploaded again under the id %d it had before the terminal's store was dropped", first)
	}
	current = b
	third := kittyUploadID(t, r.frame("next image"), 0)
	if third == first || third == second {
		t.Fatalf("id %d was reused for a new image right after it was freed (ids so far: %d, %d)", third, first, second)
	}

	r.h.Clock().Advance(3 * time.Second)
	current = c
	if fourth := kittyUploadID(t, r.frame("after the quarantine"), 0); fourth != first {
		t.Fatalf("after the quarantine the lowest free id %d should be reused, got %d", first, fourth)
	}
}

func TestKittyUploadsOnlyTheVisibleRegionOfOversizeImages(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	tall := ui.NewPixelBuffer(40, 12000)
	for y := range tall.Height {
		for x := range tall.Width {
			off := (y*tall.Width + x) * 4
			tall.Pix[off], tall.Pix[off+1], tall.Pix[off+2], tall.Pix[off+3] = uint8(y/8), uint8(y/8>>8), uint8(x/4*9), 255
		}
	}
	hash := tall.ContentHash()
	wide := ui.NewPixelBuffer(12000, 8)
	for i := 0; i < len(wide.Pix); i += 4 {
		wide.Pix[i], wide.Pix[i+1], wide.Pix[i+2], wide.Pix[i+3] = uint8(i/4/50), 40, 90, 255
	}
	scroll, showWide := 0, false
	r.draw = func(frame *ui.Buffer) {
		frame.PushClip(ui.Rect{Y: 2, W: 40, H: 4})
		frame.DrawImagePrehashed(1, ui.Rect{Y: 2 - scroll, W: 10, H: 1500}, tall, hash, ui.GraphicsKitty)
		frame.PopClip()
		if showWide {
			frame.DrawImageWithID(2, ui.Rect{X: 20, Y: 8, W: 4, H: 1}, wide, ui.GraphicsKitty)
		}
	}

	raw := r.frame("mount")
	if up, puts, _ := kittyOps(raw); up != 1 || puts != 1 {
		t.Fatalf("mount: uploads=%d puts=%d, want 1/1", up, puts)
	}
	if !strings.Contains(raw, "a=t,f=32,s=40,v=32,") || strings.Contains(raw, "v=12000") {
		t.Fatalf("only the visible 40x32 pixel region of a 12000 pixel tall image may be uploaded: %q", raw[:min(len(raw), 200)])
	}
	if strings.Contains(raw, ",x=") {
		t.Fatalf("an uploaded region is already cropped and must be placed whole: %q", raw[:min(len(raw), 200)])
	}
	if raw = r.frame("steady"); raw != "" {
		t.Fatalf("a steady frame wrote %d bytes", len(raw))
	}

	scroll = 7
	if up, puts, dels := kittyOps(r.frame("scrolled")); up != 1 || puts != 1 || dels != 1 {
		t.Fatalf("scrolled: uploads=%d puts=%d deletes=%d, want 1/1/1", up, puts, dels)
	}
	scroll = 0
	if up, _, _ := kittyOps(r.frame("scrolled back")); up != 0 {
		t.Fatalf("scrolling back to a region that was uploaded before uploaded %d images", up)
	}

	showWide = true
	if raw = r.frame("wider than the terminal accepts"); !strings.Contains(raw, "a=t,f=32,s=10000,v=8,") {
		t.Fatalf("a visible region wider than 10000 pixels must be scaled down to 10000: %q", raw[:min(len(raw), 200)])
	}
	for _, sim := range r.sims {
		if sim.Stats.RejectedUploads != 0 || sim.Stats.FailedPuts != 0 {
			t.Fatalf("[%s] rejected uploads=%d failed puts=%d", sim.Dialect, sim.Stats.RejectedUploads, sim.Stats.FailedPuts)
		}
	}
}

func TestKittyEncodesIncompressiblePixelsRawAndLargeImagesInChunks(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	noise := ui.NewPixelBuffer(4, 4)
	for i := range noise.Pix {
		noise.Pix[i] = uint8(i*97 + i*i*13)
	}
	large := ui.NewPixelBuffer(64, 64)
	for i := 0; i < len(large.Pix); i += 4 {
		large.Pix[i], large.Pix[i+1], large.Pix[i+2], large.Pix[i+3] = uint8(i*31), uint8(i*i>>3), uint8(i>>5^i), 255
	}
	current := noise
	r.draw = func(frame *ui.Buffer) {
		frame.DrawImageWithID(5, ui.Rect{X: 1, Y: 1, W: 8, H: 4}, current, ui.GraphicsKitty)
	}
	if raw := r.frame("noise"); strings.Contains(raw, "o=z") {
		t.Fatalf("pixels that zlib cannot shrink were sent flagged as compressed: %q", raw)
	}
	current = large
	raw := r.frame("large")
	if chunks := strings.Count(raw, "\x1b_G") - 2; chunks < 2 {
		t.Fatalf("a %d byte image was sent in %d chunk(s); the protocol limits a chunk to 4096 bytes", len(large.Pix), chunks)
	}
	for _, sim := range r.sims {
		pls := sim.PlacementsAt(ui.Rect{X: 1, Y: 1, W: 8, H: 4})
		if len(pls) != 1 || !bytes.Equal(pls[0].Pixels().Pix, large.Pix) {
			t.Fatalf("[%s] the chunked upload did not arrive intact", sim.Dialect)
		}
	}
}

func TestKittyIgnoresImagesThatCannotBeShown(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	ok := kittyGradient(24, 16, 5)
	r.draw = func(frame *ui.Buffer) {
		frame.DrawImageWithID(1, ui.Rect{X: 1, Y: 1, W: 6, H: 2}, nil, ui.GraphicsKitty)
		frame.DrawImageWithID(2, ui.Rect{X: 1, Y: 1, W: 6, H: 2}, ui.NewPixelBuffer(0, 0), ui.GraphicsKitty)
		frame.DrawImageWithID(3, ui.Rect{X: 1, Y: 1, W: 6, H: 2}, &ui.PixelBuffer{Width: 4, Height: 4, Pix: make([]byte, 8)}, ui.GraphicsKitty)
		frame.DrawImageWithID(4, ui.Rect{X: 1, Y: 1}, ok, ui.GraphicsKitty)
		frame.DrawImageWithID(5, ui.Rect{X: 100, Y: 100, W: 6, H: 2}, ok, ui.GraphicsKitty)
		frame.DrawImageWithID(6, ui.Rect{X: 20, Y: 4, W: 6, H: 2}, ok, ui.GraphicsKitty)
	}
	if up, puts, dels := kittyOps(r.frame("mixed")); up != 1 || puts != 1 || dels != 0 {
		t.Fatalf("uploads=%d puts=%d deletes=%d, want only the one drawable image: 1/1/0", up, puts, dels)
	}
}

func TestKittySameIDDrawnTwiceShowsBothWithoutDisturbingTheFirst(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	a, b := kittyGradient(24, 16, 5), kittyGradient(24, 16, 50)
	first, second := ui.Rect{W: 6, H: 2}, ui.Rect{X: 20, Y: 4, W: 6, H: 2}
	twice := false
	r.draw = func(frame *ui.Buffer) {
		frame.DrawImageWithID(5, first, a, ui.GraphicsKitty)
		if twice {
			frame.DrawImageWithID(5, second, b, ui.GraphicsKitty)
		}
	}
	r.frame("mount")

	twice = true
	if _, puts, dels := kittyOps(r.frame("same id drawn again")); puts != 1 || dels != 0 {
		t.Fatalf("drawing a second image with an id in use: puts=%d deletes=%d, want 1/0 (the first placement untouched)", puts, dels)
	}
	for _, sim := range r.sims {
		if len(sim.PlacementsAt(first)) != 1 || len(sim.PlacementsAt(second)) != 1 {
			t.Fatalf("[%s] both images must be shown: %+v", sim.Dialect, sim.Placements())
		}
	}
	if raw := r.frame("steady"); raw != "" {
		t.Fatalf("a steady frame with a reused id wrote %q", raw)
	}
}

func TestKittyAndSixelImagesShareAFrame(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	r.caps.Sixel = true
	a, b := kittyGradient(24, 16, 5), kittyGradient(24, 16, 50)
	r.draw = func(frame *ui.Buffer) {
		frame.DrawImageWithID(9, ui.Rect{W: 6, H: 2}, a, ui.GraphicsKitty)
		frame.DrawImageWithID(10, ui.Rect{X: 8, W: 6, H: 2}, b, ui.GraphicsKitty)
		frame.DrawImageWithID(12, ui.Rect{X: 20, Y: 4, W: 6, H: 2}, a.SubImage(0, 0, 12, 16), ui.GraphicsSixel)
	}
	raw := r.frame("mixed")
	if up, puts, _ := kittyOps(raw); up != 2 || puts != 2 {
		t.Fatalf("uploads=%d puts=%d, want 2/2", up, puts)
	}
	if !strings.Contains(raw, "\x1bP0;1;0q\"1;1;24;16") {
		t.Fatalf("the Sixel image was not scaled to its 6x2 cells of 4x8 pixels (24x16): %q", raw)
	}
	for _, sim := range r.sims {
		if sim.PlacementCount() != 2 || sim.Stats.SixelImages != 1 {
			t.Fatalf("[%s] placements=%d sixel images=%d, want 2/1", sim.Dialect, sim.PlacementCount(), sim.Stats.SixelImages)
		}
	}
	if raw = r.frame("steady"); raw != "" {
		t.Fatalf("a steady frame with both protocols wrote %q", raw)
	}

	raw = r.resize("resize", 40, 12)
	if strings.Count(raw, "\x1bP0;1;0q") != 1 || strings.Count(raw, "a=t,") != 2 || strings.Count(raw, "a=d,d=I,") != 2 {
		t.Fatalf("after a resize every image must be sent again and the old Kitty images freed: %q", raw)
	}
}

func TestSixelImageIsSentOnceAndItsCellsRepaintedWhenItGoes(t *testing.T) {
	const begin = "\x1bP0;1;0q"
	caps := ui.Capabilities{ColorProfile: ui.ProfileTrueColor, Sixel: true, CellWidthPx: 8, CellHeightPx: 16}
	st := utils.NewStage(t, utils.NewVT(20, 10), utils.WithCapabilities(caps))
	st.Buffer.Clear(ui.RGB(16, 16, 24))
	pb := ui.NewPixelBuffer(8, 8)
	pb.Clear(ui.RGB(100, 150, 200))
	shown := true
	st.Draw = func(frame *ui.Buffer, _ ui.Rect) {
		if shown {
			frame.DrawImageWithID(5, ui.Rect{X: 1, Y: 1, W: 4, H: 2}, pb, ui.GraphicsAuto)
		}
	}
	if raw := st.Frame(); !strings.Contains(raw, "\x1b[2;2H"+begin+"\"1;1;32;32") {
		t.Fatalf("no 32x32 pixel Sixel image at row 2 column 2: %q", raw)
	}

	st.Buffer.DrawText(0, 0, 10, "Tick 2", ui.RGB(255, 255, 255), ui.NoColor, ui.NoColor, ui.AttrNone, "")
	if raw := st.Frame(); strings.Contains(raw, begin) {
		t.Fatal("an unchanged Sixel image was sent again when text elsewhere changed")
	}

	shown = false
	raw := st.Frame()
	for _, row := range []string{"\x1b[2;2H", "\x1b[3;2H"} {
		if i := strings.Index(raw, row); i < 0 || !strings.Contains(raw[i:], "    ") {
			t.Fatalf("the cells the Sixel image covered were not repainted (looking for %q followed by four blanks): %q", row, raw)
		}
	}
}

func TestKittyRandomFramesMatchAFreshTerminal(t *testing.T) {
	for _, seed := range []uint64{1, 2, 3, 0xC0FFEE} {
		t.Run(fmt.Sprintf("seed %x", seed), func(t *testing.T) {
			rng := seed*0x9E3779B97F4A7C15 + 1
			next := func(n int) int {
				rng ^= rng << 13
				rng ^= rng >> 7
				rng ^= rng << 17
				return int(rng>>33) % n
			}
			w, h := 40, 20
			r := newKittyRig(t, w, h)
			type source struct {
				pb     *ui.PixelBuffer
				cw, ch int
			}
			var pool []source
			for i := range 14 {
				cw, ch := 2+next(9), 1+next(4)
				pool = append(pool, source{kittyGradient(cw*4, ch*8, uint8(i*17+3)), cw, ch})
			}
			var ops []func(frame *ui.Buffer)
			r.draw = func(frame *ui.Buffer) {
				for _, op := range ops {
					op(frame)
				}
			}
			frames := 160
			if testing.Short() {
				frames = 40
			}
			r.frame("mount")
			for frame := range frames {
				if next(25) == 0 {
					w, h = 30+next(20), 14+next(10)
					r.resize(fmt.Sprintf("resize before frame %d", frame), w, h)
				}
				if next(10) == 0 {
					r.repaint(fmt.Sprintf("repaint before frame %d", frame))
				}
				ops, r.overlay = ops[:0], nil
				for range next(9) {
					src := pool[next(len(pool))]
					rect := ui.Rect{X: next(w) - 3, Y: next(h) - 1, W: src.cw, H: src.ch}
					id := uint32(1 + next(12))
					switch next(4) {
					case 0:
						clip := ui.Rect{X: next(w / 2), Y: next(h / 2), W: 4 + next(w), H: 2 + next(h)}
						ops = append(ops, func(frame *ui.Buffer) {
							frame.PushClip(clip)
							frame.DrawImageWithID(id, rect, src.pb, ui.GraphicsKitty)
							frame.PopClip()
						})
					case 1:
						ops = append(ops, func(frame *ui.Buffer) {
							layer := ui.NewBuffer(src.cw+2, src.ch+1)
							layer.Caps = r.caps
							layer.ClearTransparent()
							layer.DrawImageWithID(id, ui.Rect{X: 1, W: src.cw, H: src.ch}, src.pb, ui.GraphicsKitty)
							frame.Blit(layer, rect.X, rect.Y)
						})
					default:
						ops = append(ops, func(frame *ui.Buffer) {
							frame.DrawImagePrehashed(id, rect, src.pb, src.pb.ContentHash(), ui.GraphicsKitty)
						})
					}
				}
				if next(3) == 0 {
					scrim, tint := ui.Rect{X: next(w), Y: next(h), W: 1 + next(w), H: 1 + next(h)}, ui.RGBA(0, 0, 0, uint8(40+next(3)*40))
					ops = append(ops, func(frame *ui.Buffer) { frame.FillRect(scrim, tint, 0) })
				}
				if next(3) == 0 {
					r.overlay = ui.Box(ui.Props{Style: ui.Style{
						Position: ui.PositionAbsolute, Left: ui.Int(next(w)), Top: ui.Int(next(h)), Width: ui.Cells(1 + next(10)), Height: ui.Cells(1 + next(5)),
						BG: ui.RGB(240, 240, 240),
					}})
				}
				r.frame(fmt.Sprintf("frame %d", frame))
			}
			for _, sim := range r.sims {
				if sim.Stats.DeleteAlls != 0 {
					t.Fatalf("[%s] the stream deleted every placement at once", sim.Dialect)
				}
				if sim.Stats.Uploads < 14 {
					t.Fatalf("[%s] only %d uploads: the frames no longer exercise the image store", sim.Dialect, sim.Stats.Uploads)
				}
			}
		})
	}
}

func TestKittyReuploadsWhatTheTerminalLostAcrossSuspendAndResume(t *testing.T) {
	r := newKittyRig(t, 40, 12)
	a, b := kittyGradient(24, 16, 10), kittyGradient(24, 16, 90)
	second := a
	r.draw = func(frame *ui.Buffer) {
		frame.DrawImageWithID(1, ui.Rect{X: 1, Y: 1, W: 6, H: 2}, a, ui.GraphicsKitty)
		frame.DrawImageWithID(2, ui.Rect{X: 10, Y: 1, W: 6, H: 2}, second, ui.GraphicsKitty)
	}
	r.frame("mount")
	second = b
	r.frame("swap")
	second = a
	r.frame("swap back")

	// The terminal driver leaves and re-enters the alternate screen around a suspension, which
	// drops the placements (and, in kitty, the images) the terminal held for it.
	for _, sim := range r.sims {
		sim.Feed("\x1b[?1049l\x1b[?1049h")
	}
	r.h.Dispatch(ui.ResizeEvent{Width: 40, Height: 12, Resumed: true})
	raw := r.settle("resume")
	if up, puts, _ := kittyOps(raw); up != 1 || puts != 2 {
		t.Fatalf("resume: uploads=%d puts=%d, want the one image on screen uploaded once and placed twice", up, puts)
	}
	second = b
	if up, _, _ := kittyOps(r.frame("image cached before the suspension")); up != 1 {
		t.Fatalf("an image uploaded before the suspension must be uploaded again when it is next shown, got %d uploads", up)
	}
	for _, sim := range r.sims {
		if sim.Stats.FailedPuts != 0 || sim.Stats.ErrorReplies != 0 {
			t.Fatalf("[%s] resume placed images the terminal no longer had: %d failed puts", sim.Dialect, sim.Stats.FailedPuts)
		}
	}
}

func TestKittyExitRemovesEveryPlacementAndFreesEveryImage(t *testing.T) {
	a, b := kittyGradient(24, 16, 10), kittyGradient(24, 16, 90)
	app := kittyCanvas(func(frame *ui.Buffer) {
		frame.DrawImageWithID(1, ui.Rect{X: 1, Y: 1, W: 6, H: 2}, a, ui.GraphicsKitty)
		frame.DrawImageWithID(2, ui.Rect{X: 10, Y: 1, W: 6, H: 2}, a, ui.GraphicsKitty)
		frame.DrawImageWithID(3, ui.Rect{X: 20, Y: 1, W: 6, H: 2}, b, ui.GraphicsKitty)
	})
	l := utils.Run(t, app, utils.WithSize(40, 12), utils.WithCapabilities(kittyCaps))
	l.WaitFor(func() bool { return strings.Count(l.Terminal().Output(), "\x1b_Ga=p,") == 3 }, 0)
	_ = l.Stop()

	for _, dialect := range []utils.KittyDialect{utils.KittyDialectKitty, utils.KittyDialectKonsole} {
		sim := utils.NewKittySim(dialect)
		sim.Consume(t, "whole session", "\x1b[?1049h"+l.Terminal().Output())
		if sim.Stats.Puts != 3 {
			t.Fatalf("[%s] %d puts reached the terminal, want 3", dialect, sim.Stats.Puts)
		}
		if sim.PlacementCount() != 0 {
			t.Fatalf("[%s] %d placements are still shown after the application exited", dialect, sim.PlacementCount())
		}
		if dialect == utils.KittyDialectKitty && sim.StoredImages() != 0 {
			t.Fatalf("[kitty] %d images are still stored after the application exited", sim.StoredImages())
		}
		if sim.Stats.DeleteAlls != 0 {
			t.Fatalf("[%s] exit deleted every placement on the terminal, including other programs'", dialect)
		}
	}
}

func TestKittyHealsAfterTheTerminalDropsItsImages(t *testing.T) {
	a, b, steady := kittyGradient(24, 16, 10), kittyGradient(24, 16, 90), kittyGradient(24, 16, 170)
	slot := ui.Rect{X: 1, Y: 1, W: 6, H: 2}
	var show func(first *ui.PixelBuffer, tick int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		type state struct {
			first *ui.PixelBuffer
			tick  int
		}
		s, set := ui.UseState(c, state{a, 0})
		show = func(first *ui.PixelBuffer, tick int) { set(state{first, tick}) }
		return ui.Col(ui.Props{},
			ui.Textf(ui.Style{}, "tick=%d", s.tick),
			ui.Canvas(func(frame *ui.Buffer, rect ui.Rect) {
				frame.DrawImageWithID(1, ui.Rect{X: slot.X, Y: rect.Y + slot.Y, W: slot.W, H: slot.H}, s.first, ui.GraphicsKitty)
				frame.DrawImageWithID(2, ui.Rect{X: 10, Y: rect.Y + slot.Y, W: 6, H: 2}, steady, ui.GraphicsKitty)
			}, ui.Props{Style: ui.Style{Width: ui.Cells(40), Height: ui.Cells(8)}}),
		)
	})
	onScreen := ui.Rect{X: slot.X, Y: 1 + slot.Y, W: slot.W, H: slot.H}

	var mu sync.Mutex
	sim := utils.NewKittySim(utils.KittyDialectKonsole)
	sim.Feed("\x1b[?1049h")
	inSim := func(fn func()) {
		mu.Lock()
		defer mu.Unlock()
		fn()
	}
	shows := func(pb *ui.PixelBuffer) func() bool {
		return func() (ok bool) {
			inSim(func() {
				pls := sim.PlacementsAt(onScreen)
				ok = sim.Err() == nil && len(pls) == 1 && bytes.Equal(pls[0].Pixels().Pix, pb.Pix)
			})
			return ok
		}
	}
	term := utils.NewTerminal(40, 12)
	term.Respond(func(written []byte) (replies []byte) {
		inSim(func() {
			sim.Feed(string(written))
			replies = []byte(sim.TakeReplies())
		})
		return replies
	})

	clk := utils.NewClock(time.Time{})
	l := utils.Run(t, app(), utils.WithTerminal(term), utils.WithCapabilities(kittyCaps), utils.WithClock(clk))
	l.WaitFor(shows(a), 0)
	show(b, 0)
	l.WaitFor(shows(b), 0)

	// Konsole's "clear scrollback" forgets every stored image but keeps drawing the placements.
	inSim(func() { sim.Feed("\x1b[3J") })
	before := len(term.Output())
	show(b, 1)
	l.WaitText("tick=1")
	if out := term.Output()[before:]; strings.Contains(out, "\x1b_G") {
		t.Fatalf("a frame that changed no image sent graphics commands: %q", out)
	}

	show(a, 1)
	l.WaitFor(func() (healed bool) {
		if !shows(a)() {
			return false
		}
		inSim(func() { healed = sim.StoredImages() == 2 && sim.PlacementCount() == 2 })
		return healed
	}, 0)
	inSim(func() {
		if err := sim.Err(); err != nil {
			t.Fatal(err)
		}
		if sim.Stats.FailedPuts != 1 || sim.Stats.ErrorReplies != 1 {
			t.Fatalf("failed puts=%d error replies=%d, want exactly the one put of the image the terminal had lost", sim.Stats.FailedPuts, sim.Stats.ErrorReplies)
		}
	})

	// A terminal that loses its images again at once is not sent everything a second time
	// before a quarter of a second has passed.
	c := kittyGradient(24, 16, 250)
	show(c, 2)
	l.WaitFor(shows(c), 0)
	inSim(func() { sim.Feed("\x1b[3J") })
	show(b, 3)
	l.WaitFor(shows(b), 0)
	show(c, 4)
	l.WaitFor(func() (failed bool) {
		inSim(func() { failed = sim.Stats.ErrorReplies == 2 })
		return failed
	}, 0)
	show(c, 5)
	l.WaitText("tick=5")
	if shows(c)() {
		t.Fatal("the images were sent again at once after the terminal lost them a second time")
	}
	clk.Advance(250 * time.Millisecond)
	l.WaitFor(shows(c), 0)
}

func TestKittyImageRejectedTwiceFallsBackToCellsUntilACooldownPasses(t *testing.T) {
	rej := newKittyRejectionRig(t)
	rej.rejectLatestUpload()
	rej.waitUploads(2)
	rej.rejectLatestUpload()
	rej.clock.Advance(300 * time.Millisecond)
	rej.l.WaitFor(func() bool { return rej.goodUploads() == 3 }, 0)
	if got := rej.badUploads(); got != 2 {
		t.Fatalf("an image the terminal rejected twice was uploaded %d times, want it left alone after the second rejection", got)
	}
	rej.l.WaitFor(func() bool {
		c := rej.l.Screen().At(1, 1)
		return c.FG == kittyRejectedColor || c.BG == kittyRejectedColor
	}, 0)

	rej.clock.Advance(61 * time.Second)
	rej.rerender()
	rej.waitUploads(3)
}

func TestKittyErrorsLongAfterAnUploadNeverCountAgainstTheImage(t *testing.T) {
	rej := newKittyRejectionRig(t)
	for n := 1; n <= 4; n++ {
		rej.clock.Advance(4 * time.Second)
		rej.rejectLatestUpload()
		rej.waitUploads(n + 1)
	}

	// One prompt rejection is a strike; it is forgotten when no second one follows soon.
	rej.rejectLatestUpload()
	rej.clock.Advance(300 * time.Millisecond)
	rej.waitUploads(6)
	rej.clock.Advance(31 * time.Second)
	rej.rejectLatestUpload()
	rej.waitUploads(7)
}

func FuzzKittyEncode(f *testing.F) {
	f.Add(uint8(4), uint8(4), []byte{255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 255, 255, 255, 255}, uint32(1))
	f.Add(uint8(32), uint8(16), []byte{10, 20, 30, 255, 200, 150, 80, 255, 90, 40, 220, 200}, uint32(99))
	f.Add(uint8(39), uint8(27), []byte{200, 150, 129, 255}, uint32(1<<32-1))
	f.Add(uint8(2), uint8(2), []byte{0, 0, 0, 0}, uint32(0))

	f.Fuzz(func(t *testing.T, w8, h8 uint8, seed []byte, id uint32) {
		w, h := int(w8%40)+1, int(h8%28)+1
		img := ui.NewPixelBuffer(w, h)
		if len(seed) > 0 {
			for i := 0; i < len(img.Pix); i += 4 {
				p := i / 4
				img.Pix[i+0] = seed[p%len(seed)] ^ uint8(i)
				img.Pix[i+1] = seed[(p+1)%len(seed)] ^ uint8(i>>3)
				img.Pix[i+2] = seed[(p+2)%len(seed)] ^ uint8(i>>5)
				img.Pix[i+3] = seed[(p+3)%len(seed)]
			}
		}
		// As many cells as the image has pixels at 4x8 pixels to a cell, rounded up.
		rect := ui.Rect{X: 1, Y: 1, W: (w + 3) / 4, H: (h + 7) / 8}
		r := newKittyRig(t, rect.W+2, rect.H+2)
		r.draw = func(frame *ui.Buffer) { frame.DrawImageWithID(id, rect, img, ui.GraphicsKitty) }
		r.frame("mount")
		for _, sim := range r.sims {
			pls := sim.PlacementsAt(rect)
			if len(pls) != 1 || pls[0].Rect != rect {
				t.Fatalf("[%s] placements at %+v: %+v, want one covering it", sim.Dialect, rect, pls)
			}
			if got := pls[0].Pixels(); got.Width != w || got.Height != h || !bytes.Equal(got.Pix, img.Pix) {
				t.Fatalf("[%s] the terminal shows a %dx%d image that differs from the %dx%d one drawn", sim.Dialect, got.Width, got.Height, w, h)
			}
		}
	})
}

var kittyCaps = ui.Capabilities{ColorProfile: ui.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 4, CellHeightPx: 8}

// kittyRig renders frames on a terminal with Kitty graphics and plays everything the root writes
// to two simulated terminals, one per protocol dialect. After every frame it requires that neither
// terminal saw a protocol violation or sent an error reply, and that both show exactly what a new
// terminal shows after the same frame is rendered once by a new root.
type kittyRig struct {
	t                *testing.T
	cols, rows       int
	caps             ui.Capabilities
	h                *utils.Harness
	sims             []*utils.KittySim
	draw             func(frame *ui.Buffer)
	overlay          ui.Node
	themes           int
	compareWithFresh bool
}

func newKittyRig(t *testing.T, w, h int) *kittyRig {
	t.Helper()
	return &kittyRig{t: t, cols: w, rows: h, caps: kittyCaps, compareWithFresh: true}
}

// kittyCanvas is a full-screen canvas on a dark background painted by draw.
func kittyCanvas(draw func(frame *ui.Buffer)) ui.Node {
	return ui.Canvas(func(frame *ui.Buffer, _ ui.Rect) { draw(frame) },
		ui.Props{Style: ui.Style{Width: ui.Pct(100), Height: ui.Pct(100), BG: ui.RGB(16, 16, 24)}})
}

func (r *kittyRig) scene() ui.Node {
	draw := r.draw
	canvas := kittyCanvas(func(frame *ui.Buffer) {
		if draw != nil {
			draw(frame)
		}
	})
	if r.overlay == nil {
		return canvas
	}
	return ui.Fragment(canvas, ui.Portal(ui.PortalProps{ZIndex: 10}, r.overlay))
}

func (r *kittyRig) options() []utils.Option {
	return []utils.Option{utils.WithSize(r.cols, r.rows), utils.WithCapabilities(r.caps)}
}

// frame renders the scene and returns what the root wrote for it.
func (r *kittyRig) frame(phase string) string {
	r.t.Helper()
	if r.h == nil {
		r.h = utils.Render(r.t, r.scene(), r.options()...)
		for _, dialect := range []utils.KittyDialect{utils.KittyDialectKitty, utils.KittyDialectKonsole} {
			sim := utils.NewKittySim(dialect)
			sim.Feed("\x1b[?1049h")
			r.sims = append(r.sims, sim)
		}
	} else {
		r.h.Clock().Advance(50 * time.Millisecond)
		r.h.ReRender(r.scene())
	}
	return r.settle(phase)
}

// repaint makes the root repaint the whole screen without assuming the terminal lost anything,
// as it does when the theme changes.
func (r *kittyRig) repaint(phase string) string {
	r.t.Helper()
	r.themes++
	r.h.Root().SetTheme(ui.AllThemes()[r.themes%2])
	r.h.Flush()
	return r.settle(phase)
}

// resize resizes the terminal, after which the root assumes its images are gone.
func (r *kittyRig) resize(phase string, w, h int) string {
	r.t.Helper()
	r.cols, r.rows = w, h
	r.h.Resize(w, h)
	return r.settle(phase)
}

func (r *kittyRig) settle(phase string) string {
	r.t.Helper()
	raw := r.h.Terminal().TakeOutput()
	for _, sim := range r.sims {
		sim.Consume(r.t, phase, raw)
		if rep := sim.TakeReplies(); rep != "" {
			r.t.Fatalf("[%s/%s] the terminal rejected a command: %q", sim.Dialect, phase, rep)
		}
	}
	if !r.compareWithFresh {
		return raw
	}
	fresh := utils.Render(r.t, r.scene(), r.options()...)
	defer fresh.Unmount()
	out := fresh.Terminal().TakeOutput()
	for _, sim := range r.sims {
		want := utils.NewKittySim(sim.Dialect)
		want.Consume(r.t, phase+" on a new terminal", "\x1b[?1049h"+out)
		if got, want := sim.Shown(), want.Shown(); !slices.Equal(got, want) {
			r.t.Fatalf("[%s/%s] the terminal does not show what a new terminal shows for this frame:\n got:\n  %s\nwant:\n  %s",
				sim.Dialect, phase, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}
	return raw
}

// kittyOps counts the image uploads, placement puts and deletes in raw.
func kittyOps(raw string) (uploads, puts, deletes int) {
	return strings.Count(raw, "\x1b_Ga=t,"), strings.Count(raw, "\x1b_Ga=p,"), strings.Count(raw, "\x1b_Ga=d,")
}

// kittyUploadID returns the image id of the n-th upload in raw.
func kittyUploadID(t *testing.T, raw string, n int) uint32 {
	t.Helper()
	parts := strings.Split(raw, "\x1b_Ga=t,")
	if len(parts) < n+2 {
		t.Fatalf("no upload #%d in %q", n, raw)
	}
	_, rest, _ := strings.Cut(parts[n+1], "i=")
	id, err := strconv.ParseUint(rest[:strings.IndexAny(rest, ",;")], 10, 32)
	if err != nil {
		t.Fatalf("upload #%d has no image id: %q", n, parts[n+1][:min(len(parts[n+1]), 80)])
	}
	return uint32(id)
}

func kittyGradient(w, h int, seed uint8) *ui.PixelBuffer {
	pb := ui.NewPixelBuffer(w, h)
	for y := range h {
		for x := range w {
			off := (y*w + x) * 4
			pb.Pix[off], pb.Pix[off+1], pb.Pix[off+2], pb.Pix[off+3] = uint8(x/4*7)+seed, uint8(y/4*11)+seed, seed, 255
		}
	}
	return pb
}

var kittyRejectedColor = utils.VTColor{Kind: 1, R: 200, G: 40, B: 40}

// kittyRejectionRig runs an application showing an 8x16 pixel image the test rejects on the
// terminal's behalf, next to a 6x12 pixel image the terminal accepts, on a virtual clock.
type kittyRejectionRig struct {
	t      *testing.T
	l      *utils.Live
	clock  *utils.Clock
	bump   func()
	bumped atomic.Int32
}

func newKittyRejectionRig(t *testing.T) *kittyRejectionRig {
	t.Helper()
	bad, good := ui.NewPixelBuffer(8, 16), ui.NewPixelBuffer(6, 12)
	bad.Clear(ui.RGB(200, 40, 40))
	good.Clear(ui.RGB(40, 200, 40))
	rej := &kittyRejectionRig{t: t, clock: utils.NewClock(time.Time{})}
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		rej.bump = func() { set(int(rej.bumped.Add(1))) }
		_ = n
		return kittyCanvas(func(frame *ui.Buffer) {
			frame.DrawImageWithID(1, ui.Rect{X: 1, Y: 1, W: 2, H: 2}, bad, ui.GraphicsKitty)
			frame.DrawImageWithID(2, ui.Rect{X: 6, Y: 1, W: 2, H: 2}, good, ui.GraphicsKitty)
		})
	})
	rej.l = utils.Run(t, app(), utils.WithSize(30, 8), utils.WithCapabilities(kittyCaps), utils.WithClock(rej.clock))
	rej.waitUploads(1)
	return rej
}

func (rej *kittyRejectionRig) badUploads() int {
	return strings.Count(rej.l.Terminal().Output(), "\x1b_Ga=t,f=32,s=8,v=16,")
}

func (rej *kittyRejectionRig) goodUploads() int {
	return strings.Count(rej.l.Terminal().Output(), "\x1b_Ga=t,f=32,s=6,v=12,")
}

// waitUploads waits until the rejected image has been uploaded n times in total.
func (rej *kittyRejectionRig) waitUploads(n int) {
	rej.t.Helper()
	rej.l.WaitFor(func() bool { return rej.badUploads() >= n }, 0)
	if got := rej.badUploads(); got != n {
		rej.t.Fatalf("the image was uploaded %d times, want %d", got, n)
	}
}

// rejectLatestUpload answers the most recent upload of the image with an error, as a terminal
// that cannot decode it does.
func (rej *kittyRejectionRig) rejectLatestUpload() {
	rej.t.Helper()
	out := rej.l.Terminal().Output()
	i := strings.LastIndex(out, "\x1b_Ga=t,f=32,s=8,v=16,")
	id := kittyUploadID(rej.t, out[i:], 0)
	rej.l.Input(fmt.Sprintf("\x1b_Gi=%d;EINVAL:could not decode\x1b\\", id))
}

func (rej *kittyRejectionRig) rerender() { rej.bump() }

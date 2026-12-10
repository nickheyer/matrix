package kitty

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
)

func TestCommandEncodersRejectUnaddressableTargets(t *testing.T) {
	pb := graphics.NewPixelBuffer(2, 2)
	if got := AppendTransmit(nil, pb, 0, true); len(got) != 0 {
		t.Fatalf("transmit without id must be no-op, got %q", got)
	}
	if got := AppendTransmit(nil, nil, 3, true); len(got) != 0 {
		t.Fatalf("transmit of nil pixels must be no-op, got %q", got)
	}
	if got := AppendTransmit(nil, &graphics.PixelBuffer{Width: 4, Height: 4, Pix: make([]byte, 8)}, 3, false); len(got) != 0 {
		t.Fatalf("short pixel slice must be no-op, got %q", got)
	}
	if got := AppendPlace(nil, PlaceOptions{PlacementID: 1, Cols: 1, Rows: 1}); len(got) != 0 {
		t.Fatalf("place without image id must be no-op, got %q", got)
	}
	if got := AppendDeletePlacement(nil, 0, 1); len(got) != 0 {
		t.Fatalf("delete placement without image id must be no-op, got %q", got)
	}
	if got := AppendDeletePlacement(nil, 1, 0); len(got) != 0 {
		t.Fatalf("delete placement without placement id must be no-op, got %q", got)
	}

	got := string(AppendPlace(nil, PlaceOptions{
		ImageID: 7, PlacementID: 9, Cols: 3, Rows: 2, ZIndex: -4,
		SrcX: 1, SrcY: 2, SrcW: 5, SrcH: 6,
	}))
	if want := "\x1b_Ga=p,i=7,p=9,x=1,y=2,w=5,h=6,c=3,r=2,z=-4,C=1,q=1\x1b\\"; got != want {
		t.Fatalf("place = %q, want %q", got, want)
	}
	if got := string(AppendPlace(nil, PlaceOptions{ImageID: 7})); got != "\x1b_Ga=p,i=7,C=1,q=1\x1b\\" {
		t.Fatalf("minimal place = %q", got)
	}
	if got := string(AppendDeletePlacement(nil, 7, 9)); got != "\x1b_Ga=d,d=i,i=7,p=9,q=2\x1b\\" {
		t.Fatalf("delete placement = %q", got)
	}
	if len(AppendDelete(nil, 0)) != 0 {
		t.Fatal("AppendDelete id=0 should be a no-op")
	}
	if !bytes.Contains(AppendDeleteAll(nil), []byte("d=A")) {
		t.Fatal("expected AppendDeleteAll command")
	}

	noise := graphics.NewPixelBuffer(4, 4)
	for i := range noise.Pix {
		noise.Pix[i] = uint8(i*97 + i*i*13)
	}
	if raw := AppendTransmit(nil, noise, 5, true); bytes.Contains(raw, []byte("o=z")) {
		t.Fatalf("incompressible payload must not be flagged o=z: %q", raw)
	}
	if out := AppendImage(nil, noise, EncodeOptions{ID: 5, Compress: true, ZIndex: 2}); bytes.Contains(out, []byte("o=z")) || !bytes.Contains(out, []byte(",z=2,")) {
		t.Fatalf("unexpected a=T encoding: %q", out)
	}

	large := graphics.NewPixelBuffer(64, 64)
	for i := 0; i < len(large.Pix); i += 4 {
		large.Pix[i] = uint8(i)
		large.Pix[i+1] = uint8(i >> 3)
		large.Pix[i+2] = uint8(i >> 5)
		large.Pix[i+3] = 255
	}
	raw := EncodeImage(large, EncodeOptions{ID: 5, Cols: 8, Rows: 4})
	if bytes.Count(raw, []byte("\x1b_G")) < 2 {
		t.Fatal("expected multi-chunk Kitty transmission")
	}
}

func TestStoreQuarantineBudgetAndUnresolvablePlacements(t *testing.T) {
	if !IsStoreImageID(ImageIDBase+1) || IsStoreImageID(ImageIDBase) || IsStoreImageID(31) || IsStoreImageID(ImageIDBase+ImageIDSpan+1) {
		t.Fatal("IsStoreImageID range mismatch")
	}

	k := &Store{}
	k.init()
	const mib = 1 << 20
	for i := range 5 {
		im := &storedImage{id: k.allocID(), key: ImageKey{Hash: uint64(i + 1), W: 1, H: 1}, size: 40 * mib, lastUse: uint64(i)}
		k.images[im.key] = im
		k.bytes += im.size
	}
	out, evicted := k.Evict(nil, 1<<40)
	if !evicted || k.bytes > MaxStoreBudget || len(k.images) != 2 {
		t.Fatalf("store must be clamped to MaxStoreBudget: bytes=%d images=%d", k.bytes, len(k.images))
	}
	if !bytes.Contains(out, []byte("a=d,d=I,i=")) {
		t.Fatalf("eviction must free images: %q", out)
	}

	k2 := &Store{}
	wide := graphics.NewPixelBuffer(MaxImageDimension+1, 1)
	bad := graphics.Placement{
		ID: 5, Rect: style.Rect{X: 1, Y: 1, W: 4, H: 1}, Protocol: graphics.ModeKitty,
		Pixels: wide, Hash: 0xBAD, Src: graphics.PixelRect{X: 2 * MaxImageDimension, Y: 0, W: 8, H: 1},
	}
	good := graphics.NewPixelBuffer(4, 4)
	good.Clear(style.RGB(255, 255, 255))
	ok := graphics.Placement{ID: 6, Rect: style.Rect{X: 1, Y: 3, W: 2, H: 1}, Protocol: graphics.ModeKitty, Pixels: good, Hash: good.ContentHash()}

	res, emitted := k2.Encode(nil, []graphics.Placement{bad}, DefaultStoreBudget, time.Unix(0, 0), nil)
	if len(res) != 0 || emitted || k2.ImageCount() != 0 || k2.SlotCount() != 0 || k2.Bytes() != 0 {
		t.Fatalf("unresolvable placement should emit nothing and store nothing")
	}
	res, emitted = k2.Encode(nil, []graphics.Placement{bad, ok}, DefaultStoreBudget, time.Unix(1, 0), nil)
	if !emitted || strings.Count(string(res), "\x1b_Ga=t,") != 1 || strings.Count(string(res), "\x1b_Ga=p,") != 1 {
		t.Fatalf("expected single upload and placement for ok image: %q", res)
	}
	if k2.ImageCount() != 1 || k2.SlotCount() != 1 {
		t.Fatalf("unexpected store counts: images=%d slots=%d", k2.ImageCount(), k2.SlotCount())
	}
}

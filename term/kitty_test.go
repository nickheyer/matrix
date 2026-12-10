package term

import (
	"bytes"
	"testing"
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

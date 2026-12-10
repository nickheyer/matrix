package image_test

import (
	"bytes"
	stdimage "image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/nickheyer/matrix/graphics"
	gimg "github.com/nickheyer/matrix/graphics/image"
	"github.com/nickheyer/matrix/term"
)

func TestContainCropCoalesceAndDecode(t *testing.T) {
	if got := gimg.CellAspect(term.Capabilities{}); got != 2.0 {
		t.Fatalf("default CellAspect = %v, want 2.0", got)
	}
	if got := gimg.CellAspect(term.Capabilities{CellWidthPx: 10, CellHeightPx: 25}); got != 2.5 {
		t.Fatalf("CellAspect(10x25) = %v, want 2.5", got)
	}

	raw := stdimage.NewRGBA(stdimage.Rect(0, 0, 40, 10))
	raw.Set(0, 0, color.RGBA{R: 255, A: 255})
	wide := graphics.PixelBufferFromImage(raw)
	tall := graphics.NewPixelBuffer(10, 40)

	if cw := gimg.CropForCover(wide, 10, 10, 2.0); cw.Width >= wide.Width {
		t.Fatalf("expected wide cropped, got width %d", cw.Width)
	}
	if ch := gimg.CropForCover(tall, 20, 5, 2.0); ch.Height >= tall.Height {
		t.Fatalf("expected tall cropped, got height %d", ch.Height)
	}
	if gimg.CropForCover(nil, 10, 10, 2.0) != nil {
		t.Fatal("expected nil on nil buffer")
	}

	if r := gimg.ContainRect(term.Rect{X: 0, Y: 0, W: 20, H: 10}, 10, 40, 2.0); r.H != 10 || r.W >= 20 || r.X <= 0 {
		t.Fatalf("ContainRect(tall) = %+v", r)
	}
	if r := gimg.ContainRect(term.Rect{}, 10, 10, 2.0); !r.Empty() {
		t.Fatalf("ContainRect(empty) = %+v", r)
	}

	// Half-block noise coalescing snaps near-identical neighbors.
	pb := graphics.NewPixelBuffer(4, 4)
	for i := 0; i < len(pb.Pix); i += 4 {
		pb.Pix[i], pb.Pix[i+1], pb.Pix[i+2], pb.Pix[i+3] = 100, 100, 100, 255
	}
	pb.Pix[4] = 102
	gimg.CoalesceHalfBlockNoise(pb, 8, 6)
	if pb.Pix[4] != 100 {
		t.Fatalf("expected coalesced R=100, got %d", pb.Pix[4])
	}

	// Decode & LoadFile round-trip.
	var buf bytes.Buffer
	if err := png.Encode(&buf, raw); err != nil {
		t.Fatal(err)
	}
	pngBytes := buf.Bytes()
	decoded, err := gimg.Decode(bytes.NewReader(pngBytes))
	if err != nil || decoded.Width != 40 || decoded.Height != 10 {
		t.Fatalf("Decode = (%+v, %v)", decoded, err)
	}
	p := filepath.Join(t.TempDir(), "test.png")
	if err := os.WriteFile(p, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := gimg.LoadFile(p)
	if err != nil || loaded.Width != 40 {
		t.Fatalf("LoadFile = (%+v, %v)", loaded, err)
	}

	v := (gimg.ViewState{}).ZoomBy(2).PanBy(3, -1).Reset()
	if v.Zoom != 1.0 || v.PanX != 0 || v.PanY != 0 {
		t.Fatalf("unexpected ViewState after Reset: %+v", v)
	}
}

package ui_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// A frame in which only an unrelated label changes, next to a large native-protocol image.
func BenchmarkFrameNextToLargeKittyImage(b *testing.B) {
	pb := term.NewPixelBuffer(1920, 1080)
	for i := range pb.Pix {
		pb.Pix[i] = uint8(i * 31)
	}
	var setN func(func(int) int)
	app := func(c *matrix.Ctx) matrix.Node {
		n, set := matrix.UseStateFunc(c, 0)
		setN = set
		return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text(fmt.Sprintf("tick %d", n)),
			ui.Image(ui.ImageProps{Pixels: pb, Mode: term.GraphicsKitty, Fit: ui.FitFill, Style: style.Style{FlexGrow: 1}}),
		)
	}
	h, err := matrixtest.New(app, 120, 40)
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()
	caps := h.Terminal().Capabilities()
	caps.KittyGraphics = true
	h.Terminal().SetCapabilities(caps)
	h.Resize(120, 40)
	h.Flush()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		setN(func(v int) int { return v + 1 })
		h.Flush()
		h.Terminal().ResetOutput()
	}
}

// The cached hash must follow the pixels: a different buffer (same size) is uploaded again
// under Kitty, and under Sixel a resized box (which refills the scaled copy) is re-encoded.
func TestImageHashCacheFollowsPixels(t *testing.T) {
	mk := func(seed int) *term.PixelBuffer {
		pb := term.NewPixelBuffer(64, 32)
		for i := range pb.Pix {
			pb.Pix[i] = uint8(i*7 + seed)
		}
		return pb
	}
	a, b2 := mk(1), mk(99)
	for _, mode := range []term.GraphicsMode{term.GraphicsKitty, term.GraphicsSixel} {
		var setPB func(*term.PixelBuffer)
		var setW func(int)
		app := func(c *matrix.Ctx) matrix.Node {
			pb, set := matrix.UseState(c, a)
			w, sw := matrix.UseState(c, 16)
			setPB, setW = set, sw
			return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
				ui.Image(ui.ImageProps{Pixels: pb, Mode: mode, Fit: ui.FitFill, Style: style.Style{Width: style.Cells(w), Height: style.Cells(8)}}),
			)
		}
		h, err := matrixtest.New(app, 60, 20)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(h.Close)
		caps := h.Terminal().Capabilities()
		caps.KittyGraphics = mode == term.GraphicsKitty
		caps.Sixel = mode == term.GraphicsSixel
		caps.CellWidthPx, caps.CellHeightPx = 8, 16
		h.Terminal().SetCapabilities(caps)
		h.Resize(60, 20)
		h.Flush()
		images := func() []term.ImagePlacement { return h.Engine().ScreenBuffer().Images }
		if len(images()) != 1 {
			t.Fatalf("mode %v: %d placements, want 1", mode, len(images()))
		}
		first := images()[0].Hash

		// Repaint without any change to the image: same content, same hash.
		h.Resize(60, 21)
		h.Flush()
		if got := images()[0].Hash; got != first {
			t.Fatalf("mode %v: hash changed on an unchanged repaint: %x -> %x", mode, first, got)
		}

		setPB(b2)
		h.Flush()
		second := images()[0].Hash
		if second == first {
			t.Fatalf("mode %v: a different pixel buffer kept the old content hash %x: the terminal would keep showing the old image", mode, first)
		}
		if want := images()[0].Pixels.ContentHash(); second != want {
			t.Fatalf("mode %v: placement hash %x does not match its pixels %x", mode, second, want)
		}

		setW(24) // Sixel rescales into its reusable copy; Kitty keeps the source
		h.Flush()
		if got, want := images()[0].Hash, images()[0].Pixels.ContentHash(); got != want {
			t.Fatalf("mode %v: after resize the placement hash %x does not match its pixels %x", mode, got, want)
		}
	}
}

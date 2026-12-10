package ui_test

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func makeTestRGBAImage(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func TestUIImageFitModesAndPixelCanvas(t *testing.T) {
	// Wide 40x10 red banner inside a 20x10 box: FitContain should vertically letterbox it.
	banner := makeTestRGBAImage(40, 10, color.RGBA{R: 220, G: 40, B: 60, A: 255})

	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Row(matrix.HostProps{Style: style.Style{Width: style.Cells(40), Height: style.Cells(10)}},
			ui.Image(ui.ImageProps{
				Source: banner,
				Fit:    ui.FitContain,
				BG:     style.RGB(10, 10, 20),
				Style:  style.Style{Width: style.Cells(20), Height: style.Cells(10)},
			}),
			matrix.PixelCanvas(matrix.GraphicsHalfBlock, func(pb *matrix.PixelBuffer) {
				pb.Clear(style.RGB(20, 40, 80))
				pb.FillCircle(pb.Width/2, pb.Height/2, 4, style.RGB(0, 245, 160))
			}, matrix.HostProps{Style: style.Style{Width: style.Cells(20), Height: style.Cells(10)}}),
		)
	}

	h, err := matrix.NewTestApp(app, 40, 10)
	if err != nil {
		t.Fatalf("harness.New failed: %v", err)
	}
	defer h.Close()

	buf := h.Engine().ScreenBuffer()
	// Top row (y=0) of FitContain box should be letterbox BG (10,10,20), middle row (y=5) red!
	if got := buf.At(10, 0).BG; got != style.RGB(10, 10, 20) {
		t.Fatalf("expected FitContain top letterbox BG (10,10,20), got %+v", got)
	}
	if got := buf.At(10, 5).BG; got != style.RGB(220, 40, 60) {
		t.Fatalf("expected FitContain center pixel red (220,40,60), got %+v", got)
	}

	// Right-half PixelCanvas center (x=30, y=5) should be circle emerald green (0,245,160).
	centerCell := buf.At(30, 5)
	if centerCell.FG != style.RGB(0, 245, 160) && centerCell.BG != style.RGB(0, 245, 160) {
		t.Fatalf("expected PixelCanvas circle emerald at (30,5), got %+v", centerCell)
	}
}

func TestUIImageSixelAutoSelection(t *testing.T) {
	img := makeTestRGBAImage(16, 16, color.RGBA{R: 50, G: 180, B: 220, A: 255})
	app := func(c *matrix.Ctx) matrix.Node {
		return ui.Image(ui.ImageProps{
			Source: img,
			Mode:   matrix.GraphicsAuto,
			Fit:    ui.FitFill,
			Style:  style.Style{Width: style.Cells(10), Height: style.Cells(4)},
		})
	}

	h, err := matrix.NewTestApp(app, 40, 12)
	if err != nil {
		t.Fatalf("harness.New failed: %v", err)
	}
	defer h.Close()
	caps := term.Capabilities{
		ColorProfile: style.ProfileTrueColor,
		Sixel:        true,
		CellWidthPx:  8,
		CellHeightPx: 16,
	}
	h.Terminal().SetCapabilities(caps)
	h.Terminal().ResetOutput()
	h.Resize(40, 12)

	if out := h.Terminal().Output(); !strings.Contains(out, "\x1bP0;1;0q\"1;1;80;64") {
		t.Fatalf("expected auto-selected 80x64 Sixel output, got len=%d", len(out))
	}
}

func TestUIImageInteractiveHalfBlockDraftAndRefine(t *testing.T) {
	// Gradient 200x200 image so top != bottom pixels (distinct '▀' half-block cells at full-res).
	pb := graphics.NewPixelBuffer(200, 200)
	for y := 0; y < 200; y++ {
		for x := 0; x < 200; x++ {
			pb.SetPixel(x, y, style.RGB(uint8((x*255)/200), uint8((y*255)/200), uint8(((x+y)*127)/200)))
		}
	}

	app := func(c *matrix.Ctx) matrix.Node {
		return ui.Image(ui.ImageProps{
			Pixels: pb,
			Mode:   graphics.ModeHalfBlock,
			Fit:    ui.FitFill,
			Style:  style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}

	h, err := matrix.NewTestApp(app, 60, 20)
	if err != nil {
		t.Fatalf("harness.New failed: %v", err)
	}
	defer h.Close()

	// 1. Initial mount must render crisp full-resolution '▀' half-block cells.
	if !strings.Contains(h.ScreenText(), "▀") {
		t.Fatalf("expected initial mount to render full-res '▀' half-blocks")
	}

	// 2. Single isolated resize (first move) stays full-res!
	h.Resize(58, 20)
	if !strings.Contains(h.ScreenText(), "▀") {
		t.Fatalf("expected single isolated resize to stay full-res '▀'")
	}
	fullBytes := h.Engine().MetricsSnapshot().LastFrame.BytesWritten

	// 3. Rapid consecutive resize (16ms later) enters compact 4x1 draft mode (~4-7x smaller ANSI).
	h.AdvanceClock(16 * time.Millisecond)
	h.Resize(56, 20)
	if strings.Contains(h.ScreenText(), "▀") {
		t.Fatalf("expected rapid consecutive resize to enter compact block-run draft mode")
	}
	draftBytes := h.Engine().MetricsSnapshot().LastFrame.BytesWritten
	if draftBytes >= fullBytes/2 {
		t.Fatalf("expected draft ANSI payload (%d B) to be less than half of full-res (%d B)", draftBytes, fullBytes)
	}

	// 4. After drag settles (>110ms), image automatically refines back to crisp full-res '▀'!
	h.AdvanceClock(150 * time.Millisecond)
	if !strings.Contains(h.ScreenText(), "▀") {
		t.Fatalf("expected image to refine back to full-res '▀' after resize settles")
	}
}

// A frame in which only an unrelated label changes, next to a large native-protocol image.
func BenchmarkFrameNextToLargeKittyImage(b *testing.B) {
	pb := graphics.NewPixelBuffer(1920, 1080)
	for i := range pb.Pix {
		pb.Pix[i] = uint8(i * 31)
	}
	var setN func(func(int) int)
	app := func(c *matrix.Ctx) matrix.Node {
		n, set := matrix.UseStateFunc(c, 0)
		setN = set
		return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text(fmt.Sprintf("tick %d", n)),
			ui.Image(ui.ImageProps{Pixels: pb, Mode: graphics.ModeKitty, Fit: ui.FitFill, Style: style.Style{FlexGrow: 1}}),
		)
	}
	h, err := matrix.NewTestApp(app, 120, 40)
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
	mk := func(seed int) *graphics.PixelBuffer {
		pb := graphics.NewPixelBuffer(64, 32)
		for i := range pb.Pix {
			pb.Pix[i] = uint8(i*7 + seed)
		}
		return pb
	}
	a, b2 := mk(1), mk(99)
	for _, mode := range []graphics.Mode{graphics.ModeKitty, graphics.ModeSixel} {
		var setPB func(*graphics.PixelBuffer)
		var setW func(int)
		app := func(c *matrix.Ctx) matrix.Node {
			pb, set := matrix.UseState(c, a)
			w, sw := matrix.UseState(c, 16)
			setPB, setW = set, sw
			return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
				ui.Image(ui.ImageProps{Pixels: pb, Mode: mode, Fit: ui.FitFill, Style: style.Style{Width: style.Cells(w), Height: style.Cells(8)}}),
			)
		}
		h, err := matrix.NewTestApp(app, 60, 20)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(h.Close)
		caps := h.Terminal().Capabilities()
		caps.KittyGraphics = mode == graphics.ModeKitty
		caps.Sixel = mode == graphics.ModeSixel
		caps.CellWidthPx, caps.CellHeightPx = 8, 16
		h.Terminal().SetCapabilities(caps)
		h.Resize(60, 20)
		h.Flush()
		images := func() []graphics.Placement { return h.Engine().ScreenBuffer().Images }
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

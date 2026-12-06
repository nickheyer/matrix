package ui_test

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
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

	h, err := testutil.New(app, 40, 10)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}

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

func TestUIImagePortalOcclusionDemotesNativeKittyToHalfBlock(t *testing.T) {
	img := makeTestRGBAImage(32, 32, color.RGBA{R: 200, G: 80, B: 40, A: 255})
	var setModal func(bool)

	app := func(c *matrix.Ctx) matrix.Node {
		open, setOpen := matrix.UseState(c, false)
		setModal = setOpen

		return matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			ui.Image(ui.ImageProps{
				Source: img,
				Mode:   matrix.GraphicsAuto,
				Fit:    ui.FitFill,
				Style:  style.Style{Width: style.Cells(20), Height: style.Cells(10)},
			}),
			ui.Modal(ui.ModalProps{
				Open:    open,
				Title:   "Overlay",
				Width:   style.Cells(24),
				OnClose: func() { setOpen(false) },
			}, matrix.Text("Modal on top")),
		)
	}

	h, err := testutil.New(app, 60, 20)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}

	// Enable Kitty Graphics capability and trigger a clean redraw.
	caps := h.Terminal().Capabilities()
	caps.KittyGraphics = true
	h.Terminal().SetCapabilities(caps)
	h.Terminal().ResetOutput()
	h.Resize(60, 20)

	// 1. Modal closed: image renders via native Kitty Graphics Protocol!
	if out := h.Terminal().Output(); !strings.Contains(out, "\x1b_Ga=T,f=32") {
		t.Fatalf("expected native Kitty Graphics placement when modal is closed, output len=%d", len(out))
	}

	// 2. Open modal over image: native Kitty placement must be deleted & demoted to HalfBlock
	//    so the modal backdrop + card composite cleanly on top!
	h.Terminal().ResetOutput()
	setModal(true)
	h.Engine().FlushSync()

	out := h.Terminal().Output()
	if !strings.Contains(out, "\x1b_Ga=d,d=i,") {
		t.Fatalf("expected Kitty image to be deleted when occluded by Modal Portal")
	}
	if strings.Contains(out, "\x1b_Ga=T") {
		t.Fatalf("occluded Kitty image must not be emitted on top of Modal Portal")
	}
	if !strings.Contains(h.ScreenText(), "Modal on top") {
		t.Fatalf("expected Modal text visible over demoted image:\n%s", h.ScreenText())
	}

	// 3. Close modal: native Kitty placement returns automatically!
	h.Terminal().ResetOutput()
	setModal(false)
	h.Engine().FlushSync()
	if out := h.Terminal().Output(); !strings.Contains(out, "\x1b_Ga=T,f=32") {
		t.Fatalf("expected native Kitty placement to restore after Modal closed")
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

	h, err := testutil.New(app, 40, 12)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}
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
	pb := term.NewPixelBuffer(200, 200)
	for y := 0; y < 200; y++ {
		for x := 0; x < 200; x++ {
			pb.SetPixel(x, y, style.RGB(uint8((x*255)/200), uint8((y*255)/200), uint8(((x+y)*127)/200)))
		}
	}

	app := func(c *matrix.Ctx) matrix.Node {
		return ui.Image(ui.ImageProps{
			Pixels: pb,
			Mode:   term.GraphicsHalfBlock,
			Fit:    ui.FitFill,
			Style:  style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}

	h, err := testutil.New(app, 60, 20)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}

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

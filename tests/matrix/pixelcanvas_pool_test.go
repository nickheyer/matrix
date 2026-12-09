package matrix_test

import (
	"os"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// A PixelCanvas that repaints every frame recycles its framebuffers, in native and in
// cell-glyph graphics modes alike, and every frame still shows exactly what was drawn for it.
func TestPixelCanvasRecyclesFramebuffersWithoutCorruptingFrames(t *testing.T) {
	for _, tc := range []struct {
		name       string
		kitty      bool
		maxBuffers int
	}{
		{"kitty placements", true, 2},
		{"half blocks", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mem := term.NewMemoryTerminal(30, 10)
			caps := mem.Capabilities()
			caps.KittyGraphics = tc.kitty
			caps.CellWidthPx, caps.CellHeightPx = 8, 16
			mem.SetCapabilities(caps)

			var setFrame func(int)
			seen := map[*matrix.PixelBuffer]bool{}
			var last *matrix.PixelBuffer
			root := func(c *matrix.Ctx) matrix.Node {
				frame, set := matrix.UseState(c, 0)
				setFrame = set
				return matrix.PixelCanvas(matrix.GraphicsAuto, func(pb *matrix.PixelBuffer) {
					for _, v := range pb.Pix {
						if v != 0 {
							t.Errorf("frame %d was handed a buffer that is not transparent", frame)
							break
						}
					}
					seen[pb] = true
					last = pb
					pb.Clear(style.RGB(uint8(frame), 100, 200))
				}, matrix.HostProps{Style: matrix.Style{Width: style.Cells(20), Height: style.Cells(6)}})
			}
			opts := matrix.DefaultOptions()
			opts.Terminal = mem
			opts.Headless = true
			eng, err := matrix.NewEngine(root, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer eng.Quit()
			eng.FlushSync()

			for frame := 1; frame <= 60; frame++ {
				setFrame(frame)
				eng.FlushSync()
				if tc.kitty {
					imgs := eng.ScreenBuffer().Images
					if len(imgs) != 1 {
						t.Fatalf("frame %d: %d placements on screen, want 1", frame, len(imgs))
					}
					px := imgs[0].Pixels
					if px != last || px.Pix[0] != uint8(frame) || imgs[0].Hash != px.ContentHash() {
						t.Fatalf("frame %d: the placement on screen does not hold this frame's pixels (first byte %d)", frame, px.Pix[0])
					}
				} else if c := eng.ScreenBuffer().At(2, 2); c.FG.R != uint8(frame) && c.BG.R != uint8(frame) {
					t.Fatalf("frame %d: the cells on screen do not show this frame's color: %+v", frame, c)
				}
			}
			// MATRIX_PAINT=verify paints every frame a second time, into a throwaway buffer with
			// a pool of its own: what those paints are handed says nothing about recycling.
			if os.Getenv("MATRIX_PAINT") != "verify" && len(seen) > tc.maxBuffers {
				t.Fatalf("61 paints used %d framebuffers, want at most %d", len(seen), tc.maxBuffers)
			}
			if tc.kitty && strings.Count(mem.Output(), "\x1b_Ga=t,") < 60 {
				t.Fatalf("expected every distinct frame to be uploaded")
			}
		})
	}
}

// The Options-struct entry points take one Options value. Several used to be accepted with all
// but the first silently ignored.
func TestOptionsEntryPointsRejectSeveralOptionsValues(t *testing.T) {
	root := func(c *matrix.Ctx) matrix.Node { return matrix.Text("x") }
	a, b := matrix.DefaultOptions(), matrix.DefaultOptions()
	a.Headless, b.Headless = true, true
	a.Terminal, b.Terminal = term.NewMemoryTerminal(10, 2), term.NewMemoryTerminal(10, 2)

	if eng, err := matrix.NewEngine(root, a, b); err == nil || eng != nil || !strings.Contains(err.Error(), "at most one Options") {
		t.Fatalf("NewEngine with two Options values: engine=%v err=%v", eng, err)
	}
	if err := matrix.Run(root, a, b); err == nil || !strings.Contains(err.Error(), "at most one Options") {
		t.Fatalf("Run with two Options values: err=%v", err)
	}
	if err := matrix.RunContext(t.Context(), root, a, b); err == nil || !strings.Contains(err.Error(), "at most one Options") {
		t.Fatalf("RunContext with two Options values: err=%v", err)
	}
	eng, err := matrix.NewEngine(root, a)
	if err != nil {
		t.Fatalf("NewEngine with one Options value: %v", err)
	}
	eng.Quit()
}

// Everything the root package's own signatures mention can be named through it.
func TestRootPackageReExportsTypesItsSignaturesUse(t *testing.T) {
	var cfg matrix.SpringConfig = matrix.SpringSnappy
	if cfg.Stiffness == 0 || matrix.SpringSmooth.Stiffness == 0 || matrix.SpringBouncy.Stiffness == 0 || matrix.SpringGentle.Stiffness == 0 {
		t.Fatalf("spring presets are not re-exported with their values")
	}
	var mt matrix.Terminal = term.NewMemoryTerminal(10, 2)
	_ = matrix.WithTerminal(mt)
	draw := func(buf *matrix.Buffer, rect matrix.Rect) { buf.FillRect(rect, style.NoColor, 'x') }
	if matrix.Canvas(draw, matrix.HostProps{}) == nil {
		t.Fatalf("Canvas returned nil")
	}
	_ = func(c *matrix.Ctx) float64 { return matrix.UseSpring(c, 1, cfg) }
}

// Keyed keys whatever element a widget returned, and passes everything else through.
func TestKeyedSetsTheKeyOfAnElementNode(t *testing.T) {
	var n matrix.Node = matrix.Text("x")
	keyed := matrix.Keyed("k1", n)
	if el, ok := keyed.(*matrix.Element); !ok || el.Key != "k1" {
		t.Fatalf("Keyed did not key the element: %+v", keyed)
	}
	if matrix.Keyed("k", nil) != nil {
		t.Fatalf("Keyed(nil) is not nil")
	}
	var typedNil *matrix.Element
	if got := matrix.Keyed("k", typedNil); got != matrix.Node(typedNil) {
		t.Fatalf("Keyed changed a nil element")
	}
}

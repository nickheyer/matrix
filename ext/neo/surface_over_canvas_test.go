package neo_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// repaintingBackdrop is a full-window canvas whose glyphs change on every tick, with glass
// surfaces above it: what cmd/neodos does with its console over the digital rain.
func repaintingBackdrop(c *matrix.Ctx) matrix.Node {
	return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeDark}, matrix.FC0(repaintingStage))
}

func repaintingStage(c *matrix.Ctx) matrix.Node {
	tick, setTick := matrix.UseStateFunc(c, 0)
	matrix.UseInterval(c, 33*time.Millisecond, func() { setTick(func(n int) int { return n + 1 }) })

	backdrop := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		for y := 0; y < r.H; y++ {
			for x := 0; x < r.W; x++ {
				if (x*7+y*3+tick)%5 == 0 {
					buf.SetCell(r.X+x, r.Y+y, term.Cell{Rune: rune('a' + (x+y+tick)%26), Width: 1, FG: style.Hex("#00d856")})
				}
			}
		}
	}, matrix.HostProps{
		TestID: "backdrop",
		Style: style.Style{
			Position: style.PositionAbsolute, Top: style.IntPtr(0), Left: style.IntPtr(0),
			Width: style.Pct(100), Height: style.Pct(100), BG: style.Hex("#030805"),
		},
	})
	return matrix.Box(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
		backdrop,
		matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1, AlignItems: style.AlignCenter, PointerEvents: style.PointerNone}},
			neo.Pill(neo.PillProps{Label: "status", Glass: true, TestID: "pill"}),
			neo.Card(
				neo.CardProps{Title: "console", Glass: true, Shadow: true, Width: style.Cells(40), Padding: style.PadXY(2, 1), TestID: "card"},
				neo.Text(neo.TextProps{Content: "above the rain"}),
				neo.Switch(neo.SwitchProps{Label: "stream", Checked: true}),
			),
			neo.Button(neo.ButtonProps{Label: "pulse", Filled: true, Color: neo.ColorSuccess}),
		),
	)
}

// Surfaces above a canvas that repaints on every frame are uploaded to a Kitty terminal
// once. The frames after that change text only: no image is sent again, and the placements
// the terminal shows stay the ones that were painted.
func TestKittySurfacesAboveARepaintingCanvasAreUploadedOnce(t *testing.T) {
	mem := term.NewMemoryTerminal(90, 28)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx, caps.CellHeightPx = 10, 20
	mem.SetCapabilities(caps)
	h, err := matrixtest.NewWithOptions(repaintingBackdrop, 90, 28, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	sim := matrixtest.NewKittySim(matrixtest.KittyDialectKitty)

	run := func(phase string, d time.Duration) (uploads int) {
		for elapsed := time.Duration(0); elapsed < d; elapsed += 16 * time.Millisecond {
			h.AdvanceClock(16 * time.Millisecond)
			out := mem.Output()
			mem.ResetOutput()
			sim.Consume(t, phase, out)
			uploads += strings.Count(out, "\x1b_Ga=t,")
		}
		sim.Require(t, phase)
		if err := sim.CheckPlacements(h.Engine().ScreenBuffer().Images); err != nil {
			t.Fatalf("[%s] the terminal shows other placements than the frame painted: %v", phase, err)
		}
		return uploads
	}

	if n := run("mount", 500*time.Millisecond); n == 0 {
		t.Fatal("no surface was uploaded: the test is not running in pixel mode")
	}
	placed := sim.PlacementCount()
	before := h.ScreenText()
	if n := run("steady", 2*time.Second); n != 0 {
		t.Fatalf("%d images were uploaded while only the canvas below the surfaces changed", n)
	}
	if h.ScreenText() == before {
		t.Fatal("the canvas did not repaint: the test measured an idle screen")
	}
	if got := sim.PlacementCount(); got != placed {
		t.Fatalf("placements went from %d to %d while only the canvas changed", placed, got)
	}
	if !h.Contains("above the rain") || !h.Contains("console") {
		t.Fatalf("surface content was lost to the canvas:\n%s", h.ScreenText())
	}
}

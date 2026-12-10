package matrixtest

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// kittyApp mounts a two-image application on a Kitty-graphics MemoryTerminal and mirrors the
// engine's output into one simulated terminal, closing the loop by feeding the terminal's
// replies back through the real input parser into the engine.
type kittyApp struct {
	t       *testing.T
	h       *Harness
	mem     *term.MemoryTerminal
	sim     *KittySim
	show    func(rune)
	keys    []rune
	uploads int
}

func newKittyApp(t *testing.T, dialect KittyDialect) *kittyApp {
	t.Helper()
	mem := term.NewMemoryTerminal(40, 12)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 8
	caps.CellHeightPx = 16
	mem.SetCapabilities(caps)

	images := map[rune]*term.PixelBuffer{}
	for i, r := range []rune{'a', 'b', 's'} {
		pb := term.NewPixelBuffer(48, 32) // 6x2 cells
		pb.Clear(style.RGB(uint8(40+i*90), 120, 200))
		images[r] = pb
	}

	app := &kittyApp{t: t, mem: mem, sim: NewKittySim(dialect)}
	app.sim.CellWidthPx, app.sim.CellHeightPx = 8, 16
	root := func(c *matrix.Ctx) matrix.Node {
		which, setWhich := matrix.UseState(c, 'a')
		app.show = setWhich
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) { app.keys = append(app.keys, ev.Rune) })
		return matrix.Canvas(func(buf *term.Buffer, rect term.Rect) {
			buf.DrawImageWithID(1, term.Rect{X: rect.X + 1, Y: rect.Y + 1, W: 6, H: 2}, images[which], term.GraphicsAuto)
			buf.DrawImageWithID(2, term.Rect{X: rect.X + 10, Y: rect.Y + 1, W: 6, H: 2}, images['s'], term.GraphicsAuto)
		}, matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}})
	}
	h, err := NewWithOptions(root, 40, 12, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	app.h = h
	// A real backend enters the alternate screen before the first frame.
	app.sim.Feed("\x1b[?1049h")
	return app
}

// pump feeds everything the engine wrote into the terminal model and returns the upload count
// of that output.
func (a *kittyApp) pump(phase string) int {
	a.t.Helper()
	out := a.mem.Output()
	a.mem.ResetOutput()
	a.sim.Consume(a.t, phase, out)
	n := strings.Count(out, "\x1b_Ga=t,")
	a.uploads += n
	return n
}

// consistent asserts the terminal shows exactly what the engine rendered.
func (a *kittyApp) consistent(phase string) {
	a.t.Helper()
	if err := a.sim.CheckPlacements(a.h.Engine().ScreenBuffer().Images); err != nil {
		a.t.Fatalf("[%s/%s] terminal diverged from the rendered frame: %v", a.sim.Dialect, phase, err)
	}
}

// deliverReplies sends the terminal's replies to the engine through the real input parser and
// returns how many graphics replies there were.
func (a *kittyApp) deliverReplies() int {
	a.t.Helper()
	var p term.InputParser
	n := 0
	for _, ev := range p.Feed([]byte(a.sim.TakeReplies()), true) {
		if _, ok := ev.(term.KittyGraphicsEvent); ok {
			n++
		}
		a.h.Engine().InjectEvent(ev)
	}
	a.h.Flush()
	return n
}

// TestEngineHealsKonsoleClearHistoryFromErrorReplies is the end-to-end proof for losses nobody
// signals: Konsole's "Clear Scrollback" empties its image store behind the application's back;
// the next placement of a cached image fails, Konsole says so, and the engine re-uploads.
func TestEngineHealsKonsoleClearHistoryFromErrorReplies(t *testing.T) {
	a := newKittyApp(t, KittyDialectKonsole)
	a.pump("mount")
	a.consistent("mount")
	a.show('b')
	a.h.Flush()
	a.pump("show_b")
	a.consistent("show_b")
	a.h.AdvanceClock(10 * time.Second) // the images have been stored for a while

	a.sim.Feed("\x1b[3J") // "Clear Scrollback"
	if a.sim.StoredImages() != 0 {
		t.Fatalf("clear-history must empty Konsole's image store")
	}
	a.consistent("after_clear") // the alternate screen still shows its placements

	// Showing the cached image again: Konsole no longer has it.
	a.show('a')
	a.h.Flush()
	if n := a.pump("stale_put"); n != 0 {
		t.Fatalf("the renderer cannot know yet: expected no upload, got %d", n)
	}
	if a.sim.Stats.FailedPuts != 1 {
		t.Fatalf("expected one failed put, got %d", a.sim.Stats.FailedPuts)
	}
	if err := a.sim.CheckPlacements(a.h.Engine().ScreenBuffer().Images); err == nil {
		t.Fatalf("the failed put must leave the surface missing until the heal")
	}

	// Konsole's ENOENT travels back through the input parser into the engine, which heals.
	if n := a.deliverReplies(); n != 1 {
		t.Fatalf("expected 1 graphics reply, got %d", n)
	}
	if n := a.pump("heal"); n != 2 {
		t.Fatalf("heal must re-upload both placed images, got %d uploads", n)
	}
	a.consistent("heal")
	if a.sim.TakeReplies() != "" {
		t.Fatalf("the heal frame itself must be accepted by the terminal")
	}
	if len(a.keys) != 0 {
		t.Fatalf("graphics replies surfaced as key input: %q", string(a.keys))
	}

	// The store works normally again: b was forgotten too and is uploaded when shown.
	a.show('b')
	a.h.Flush()
	if n := a.pump("show_b_again"); n != 1 {
		t.Fatalf("expected b to be uploaded again after the heal, got %d uploads", n)
	}
	a.consistent("show_b_again")
	a.h.Step(0)
	if n := a.pump("steady"); n != 0 || a.mem.Output() != "" {
		t.Fatalf("steady frame after the heal must be free")
	}
}

// TestEngineReuploadsAfterKittySuspendResume is the end-to-end proof for the signalled loss:
// kitty frees every alternate-screen image when the application is resumed (CSI ? 1049 h), and
// the ResizeEvent the backend emits after SIGCONT must make the engine upload everything again.
func TestEngineReuploadsAfterKittySuspendResume(t *testing.T) {
	a := newKittyApp(t, KittyDialectKitty)
	a.pump("mount")
	a.consistent("mount")
	a.show('b')
	a.h.Flush()
	a.pump("show_b")
	a.consistent("show_b")

	// SIGTSTP: the backend leaves the alternate screen. SIGCONT: it re-enters it, then reports
	// the current size.
	a.sim.Feed("\x1b[?1049l")
	a.sim.Feed("\x1b[?1049h")
	if a.sim.StoredImages() != 0 || a.sim.PlacementCount() != 0 {
		t.Fatalf("kitty must have freed everything on resume")
	}
	a.h.Resize(40, 12)
	if n := a.pump("resume"); n != 2 {
		t.Fatalf("resume must re-upload both placed images, got %d uploads", n)
	}
	a.consistent("resume")
	if a.sim.Stats.FailedPuts != 0 || a.sim.TakeReplies() != "" {
		t.Fatalf("resume must not place images kitty no longer stores (failed puts=%d)", a.sim.Stats.FailedPuts)
	}
	// The image that was only cached before the stop was forgotten as well.
	a.show('a')
	a.h.Flush()
	if n := a.pump("show_a"); n != 1 {
		t.Fatalf("expected the previously cached image to be uploaded again, got %d", n)
	}
	a.consistent("show_a")
}

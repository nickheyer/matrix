package render3d

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// recorder collects what a viewport reports.
type recorder struct {
	mu      sync.Mutex
	cams    []Camera
	stats   []ViewportStats
	setCam  func(Camera)
	current Camera
}

func (r *recorder) camera(c Camera) {
	r.mu.Lock()
	r.cams = append(r.cams, c)
	r.current = c
	set := r.setCam
	r.mu.Unlock()
	if set != nil {
		set(c)
	}
}

func (r *recorder) stat(s ViewportStats) {
	r.mu.Lock()
	r.stats = append(r.stats, s)
	r.mu.Unlock()
}

func (r *recorder) last() (Camera, ViewportStats, int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var s ViewportStats
	if len(r.stats) > 0 {
		s = r.stats[len(r.stats)-1]
	}
	return r.current, s, len(r.cams), len(r.stats)
}

type vpOptions struct {
	props      ViewportProps
	controlled bool
	w, h       int
	caps       *term.Capabilities
}

func mountViewport(t *testing.T, o vpOptions) (*matrixtest.Harness, *recorder, *term.MemoryTerminal) {
	t.Helper()
	rec := &recorder{current: DefaultCamera()}
	w, h := max(o.w, 100), max(o.h, 30)
	mem := term.NewMemoryTerminal(w, h)
	if o.caps != nil {
		mem.SetCapabilities(*o.caps)
	}
	app := func(c *matrix.Ctx) matrix.Node {
		p := o.props
		if p.Mesh == nil {
			p.Mesh = Torus()
		}
		p.TestID = "vp"
		p.FocusID = "vp"
		p.OnStats = rec.stat
		if o.controlled {
			cam, setCam := matrix.UseState(c, DefaultCamera())
			rec.mu.Lock()
			rec.setCam = setCam
			rec.mu.Unlock()
			p.Camera = &cam
		}
		p.OnCamera = rec.camera
		return matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}}, Viewport(p))
	}
	hn, err := matrixtest.NewWithOptions(app, w, h, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hn.Close)
	return hn, rec, mem
}

func kittyCaps() *term.Capabilities {
	c := term.Capabilities{KittyGraphics: true, CellWidthPx: 8, CellHeightPx: 16, ColorProfile: style.ProfileTrueColor}
	return &c
}

func screenRunes(h *matrixtest.Harness, rect term.Rect) []rune {
	var out []rune
	for y := rect.Y; y < rect.Y+rect.H; y++ {
		for x := rect.X; x < rect.X+rect.W; x++ {
			out = append(out, h.CellAt(x, y).Rune)
		}
	}
	return out
}

func TestViewportDrawsEveryBuiltinInEveryCellMethod(t *testing.T) {
	isGlyph := map[Method]func(rune) bool{
		MethodHalfBlock: func(r rune) bool { return r == '▀' || r == '▄' },
		MethodQuadrant:  func(r rune) bool { return strings.ContainsRune("▘▝▀▖▌▞▛▗▚▐▜▄▙▟", r) },
		MethodSextant:   func(r rune) bool { return (r >= 0x1FB00 && r <= 0x1FB3B) || r == '▌' || r == '▐' },
		MethodBraille:   func(r rune) bool { return r > 0x2800 && r <= 0x28FF },
		MethodASCII:     func(r rune) bool { return strings.ContainsRune(asciiRamp, r) },
	}
	for _, m := range Builtins() {
		for method, ok := range isGlyph {
			for _, sh := range Shadings() {
				h, rec, _ := mountViewport(t, vpOptions{props: ViewportProps{Mesh: m, Method: method, Shading: sh}})
				vp := h.FindByTestID("vp")
				n := 0
				for _, r := range screenRunes(h, vp.Rect) {
					if ok(r) {
						n++
					}
				}
				if n < 20 {
					t.Fatalf("%s %v %v: only %d method glyphs\n%s", m.Name, method, sh, n, h.ScreenText())
				}
				if _, s, _, _ := rec.last(); s.Method != method || s.Width == 0 {
					t.Fatalf("%s %v: stats %+v", m.Name, method, s)
				}
				h.Close()
			}
		}
	}
}

func TestViewportKittyPlacementCoversRect(t *testing.T) {
	for _, m := range Builtins() {
		h, rec, mem := mountViewport(t, vpOptions{props: ViewportProps{Mesh: m}, caps: kittyCaps()})
		sim := matrixtest.NewKittySim(matrixtest.KittyDialectKitty)
		sim.Feed("\x1b[?1049h")
		sim.Consume(t, "mount", mem.Output())
		vp := h.FindByTestID("vp")
		pls := sim.Placements()
		if len(pls) != 1 || pls[0].Rect != vp.Rect {
			t.Fatalf("%s: placements %+v, want one covering %+v", m.Name, pls, vp.Rect)
		}
		if pls[0].ImageWidth != vp.Rect.W*8 || pls[0].ImageHeight != vp.Rect.H*16 {
			t.Fatalf("%s: rest frame is %dx%d, want full resolution", m.Name, pls[0].ImageWidth, pls[0].ImageHeight)
		}
		if err := sim.CheckPlacements(h.Engine().ScreenBuffer().Images); err != nil {
			t.Fatal(err)
		}
		if _, s, _, _ := rec.last(); s.Method != MethodKitty || s.Moving || s.Samples < 2 {
			t.Fatalf("%s: stats %+v", m.Name, s)
		}
	}
}

// While the camera moves a Kitty frame is rendered within the pixel budget and the terminal
// scales it over the viewport (the put names the full cell rectangle with c= and r=); at rest
// one full-resolution frame replaces it. Over 100 frames the terminal keeps one placement
// (two only inside a frame, where the new image is put before the old one is deleted) and the
// image store stays within the renderer's budget.
func TestViewportKittyPacingAndBoundedStore(t *testing.T) {
	h, rec, mem := mountViewport(t, vpOptions{props: ViewportProps{Spin: 1.2}, caps: kittyCaps()})
	sim := matrixtest.NewKittySim(matrixtest.KittyDialectKitty)
	sim.Feed("\x1b[?1049h")
	vp := h.FindByTestID("vp")
	frame := 0
	for i := range 100 {
		h.AdvanceClock(16 * time.Millisecond)
		out := mem.Output()
		if i == 0 && !strings.Contains(out, fmt.Sprintf(",c=%d,r=%d", vp.Rect.W, vp.Rect.H)) {
			t.Fatal("the put does not stretch the image over the viewport's cells")
		}
		sim.Consume(t, "spin", out)
		mem.ResetOutput()
		if sim.PlacementCount() != 1 {
			t.Fatalf("frame %d: %d placements", i, sim.PlacementCount())
		}
		p := sim.Placements()[0]
		frame = p.ImageWidth * p.ImageHeight * 4
		if p.Rect != vp.Rect || p.ImageWidth*p.ImageHeight > DefaultBudget || p.ImageWidth >= vp.Rect.W*8 {
			t.Fatalf("frame %d: %dx%d image in %+v", i, p.ImageWidth, p.ImageHeight, p.Rect)
		}
	}
	sim.Require(t, "spin")
	if sim.Stats.PeakPlacements > 2 || sim.Stats.PeakStoredBytes > term.DefaultKittyStoreBudget+2*frame {
		t.Fatalf("stats %+v", sim.Stats)
	}
	if sim.StoredImages() >= 100 || sim.Stats.Uploads < 90 {
		t.Fatalf("%d images stored after %d uploads", sim.StoredImages(), sim.Stats.Uploads)
	}
	if _, s, _, _ := rec.last(); !s.Moving {
		t.Fatalf("spinning frame not marked moving: %+v", s)
	}
}

func TestViewportComesToRestAtFullResolution(t *testing.T) {
	h, rec, mem := mountViewport(t, vpOptions{props: ViewportProps{Budget: 30_000}, caps: kittyCaps()})
	sim := matrixtest.NewKittySim(matrixtest.KittyDialectKitty)
	sim.Feed("\x1b[?1049h")
	vp := h.FindByTestID("vp")
	h.WheelUp(vp.Rect.X+5, vp.Rect.Y+5)
	h.AdvanceClock(48 * time.Millisecond)
	if _, s, _, _ := rec.last(); !s.Moving || s.Width*s.Height > 30_000 {
		t.Fatalf("zooming frame %+v", s)
	}
	h.AdvanceClock(2 * time.Second)
	sim.Consume(t, "settle", mem.Output())
	_, s, _, nStats := rec.last()
	if s.Moving || s.Width != vp.Rect.W*8 {
		t.Fatalf("rest frame %+v", s)
	}
	p := sim.Placements()[0]
	if p.ImageWidth != vp.Rect.W*8 {
		t.Fatalf("terminal shows a %dx%d image at rest", p.ImageWidth, p.ImageHeight)
	}
	mem.ResetOutput()
	h.AdvanceClock(3 * time.Second)
	if out := mem.Output(); out != "" {
		t.Fatalf("idle viewport wrote %d bytes", len(out))
	}
	if _, _, _, n := rec.last(); n != nStats {
		t.Fatalf("idle viewport rendered %d more frames", n-nStats)
	}
}

func TestViewportSixelUsesSmallerBudget(t *testing.T) {
	caps := term.Capabilities{Sixel: true, CellWidthPx: 8, CellHeightPx: 16}
	h, rec, mem := mountViewport(t, vpOptions{props: ViewportProps{Spin: 1, SixelBudget: 10_000}, caps: &caps})
	h.AdvanceClock(32 * time.Millisecond)
	if _, s, _, _ := rec.last(); s.Method != MethodSixel || s.Width*s.Height > 10_000 {
		t.Fatalf("sixel frame %+v", s)
	}
	if !strings.Contains(mem.Output(), "\x1bP") {
		t.Fatal("no Sixel output")
	}
}

func TestViewportAutoSpinUsesTheClock(t *testing.T) {
	h, rec, _ := mountViewport(t, vpOptions{props: ViewportProps{Spin: 2, Method: MethodBraille}, controlled: true})
	before := h.ScreenText()
	start, _, _, _ := rec.last()
	h.AdvanceClock(500 * time.Millisecond)
	after, _, n, _ := rec.last()
	if n == 0 || h.ScreenText() == before {
		t.Fatal("spin did not advance with the clock")
	}
	if turned := math.Remainder(after.Yaw-start.Yaw, 2*math.Pi); math.Abs(turned-1) > 0.1 {
		t.Fatalf("spun %.3f rad in 0.5 s at 2 rad/s", turned)
	}
}

func TestViewportDragOrbitsWithMomentum(t *testing.T) {
	h, rec, _ := mountViewport(t, vpOptions{props: ViewportProps{Method: MethodHalfBlock}, controlled: true})
	vp := h.FindByTestID("vp")
	x, y := vp.Rect.X+20, vp.Rect.Y+10
	before := h.ScreenText()
	h.Drag(x, y, x+12, y+4)
	cam, _, _, _ := rec.last()
	if cam.Yaw >= DefaultCamera().Yaw || cam.Pitch <= DefaultCamera().Pitch {
		t.Fatalf("drag right and down gave yaw %.3f pitch %.3f", cam.Yaw, cam.Pitch)
	}
	if h.ScreenText() == before {
		t.Fatal("drag did not change the view")
	}
	eng := h.Engine()
	eng.InjectEvent(term.MouseEvent{X: x, Y: y, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	for i := 1; i <= 5; i++ {
		h.AdvanceClock(16 * time.Millisecond)
		eng.InjectEvent(term.MouseEvent{X: x + 3*i, Y: y, Button: term.MouseLeft, Action: term.MouseDrag})
		h.Flush()
	}
	eng.InjectEvent(term.MouseEvent{X: x + 15, Y: y, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	released, _, _, _ := rec.last()
	h.AdvanceClock(200 * time.Millisecond)
	gliding, _, _, _ := rec.last()
	if gliding.Yaw >= released.Yaw {
		t.Fatalf("no momentum after a fast drag: %.3f then %.3f", released.Yaw, gliding.Yaw)
	}
	h.AdvanceClock(5 * time.Second)
	_, _, settled, _ := rec.last()
	h.AdvanceClock(time.Second)
	if _, _, n, _ := rec.last(); n != settled {
		t.Fatal("momentum never stopped")
	}
}

func TestViewportKeyboardAndWheel(t *testing.T) {
	h, rec, _ := mountViewport(t, vpOptions{props: ViewportProps{Method: MethodQuadrant}, controlled: true})
	vp := h.FindByTestID("vp")
	h.Click(vp.Rect.X+3, vp.Rect.Y+3)
	start, _, _, _ := rec.last()
	h.Press(term.KeyLeft)
	if c, _, _, _ := rec.last(); math.Abs(c.Yaw-start.Yaw-keyStep) > 1e-9 {
		t.Fatalf("left arrow: yaw %.3f", c.Yaw)
	}
	h.Press(term.KeyDown)
	h.Press(term.KeyRight)
	h.Press(term.KeyUp)
	if c, _, _, _ := rec.last(); math.Abs(c.Yaw-start.Yaw) > 1e-9 || math.Abs(c.Pitch-start.Pitch) > 1e-9 {
		t.Fatalf("arrows did not cancel out: %+v", c)
	}
	h.Type("+")
	if c, _, _, _ := rec.last(); math.Abs(c.Distance-DefaultDistance/zoomStep) > 1e-9 {
		t.Fatalf("+ zoomed to %.3f", c.Distance)
	}
	h.Type("--")
	h.WheelDown(vp.Rect.X+3, vp.Rect.Y+3)
	if c, _, _, _ := rec.last(); math.Abs(c.Distance-DefaultDistance*zoomStep*zoomStep) > 1e-9 {
		t.Fatalf("zoomed out to %.3f", c.Distance)
	}
	for range 40 {
		h.WheelUp(vp.Rect.X+3, vp.Rect.Y+3)
	}
	if c, _, _, _ := rec.last(); c.Distance != MinDistance {
		t.Fatalf("zoom not clamped: %.3f", c.Distance)
	}
	h.AdvanceClock(2 * time.Second)
	h.Type("r")
	if c, _, _, _ := rec.last(); c != DefaultCamera() {
		t.Fatalf("r reset to %+v", c)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyLeft, Mod: term.ModCtrl})
	if c, _, _, _ := rec.last(); c != DefaultCamera() {
		t.Fatal("ctrl+left orbited")
	}
	h.AdvanceClock(2 * time.Second)
	if _, s, _, _ := rec.last(); s.Moving {
		t.Fatal("still moving after the spring settled")
	}
}

func TestViewportUncontrolledAndStatic(t *testing.T) {
	h, rec, _ := mountViewport(t, vpOptions{props: ViewportProps{Method: MethodBraille, Shading: Wireframe}})
	vp := h.FindByTestID("vp")
	before := h.ScreenText()
	h.Drag(vp.Rect.X+10, vp.Rect.Y+5, vp.Rect.X+30, vp.Rect.Y+5)
	if h.ScreenText() == before {
		t.Fatal("uncontrolled viewport did not orbit")
	}
	if _, _, n, _ := rec.last(); n == 0 {
		t.Fatal("uncontrolled viewport did not report its camera")
	}
	h2, rec2, _ := mountViewport(t, vpOptions{props: ViewportProps{Method: MethodBraille, Static: true}})
	vp2 := h2.FindByTestID("vp")
	before = h2.ScreenText()
	h2.Drag(vp2.Rect.X+10, vp2.Rect.Y+5, vp2.Rect.X+30, vp2.Rect.Y+5)
	h2.WheelUp(vp2.Rect.X+10, vp2.Rect.Y+5)
	if h2.ScreenText() != before {
		t.Fatal("static viewport reacted to the mouse")
	}
	if _, _, n, _ := rec2.last(); n != 0 {
		t.Fatal("static viewport reported a camera")
	}
}

func TestViewportControlledCameraFollowsParent(t *testing.T) {
	h, rec, _ := mountViewport(t, vpOptions{props: ViewportProps{Method: MethodHalfBlock}, controlled: true})
	before := h.ScreenText()
	rec.mu.Lock()
	set := rec.setCam
	rec.mu.Unlock()
	set(Camera{Yaw: 2, Pitch: -0.4, Distance: 3})
	h.Flush()
	h.AdvanceClock(time.Second)
	if h.ScreenText() == before {
		t.Fatal("viewport ignored the parent's camera")
	}
	vp := h.FindByTestID("vp")
	h.Drag(vp.Rect.X+10, vp.Rect.Y+5, vp.Rect.X+11, vp.Rect.Y+5)
	if c, _, _, _ := rec.last(); math.Abs(c.Yaw-(2-orbitPerView/float64(vp.Rect.W))) > 1e-9 {
		t.Fatalf("drag did not start from the parent's camera: yaw %.4f", c.Yaw)
	}
}

func TestViewportPaintCacheAvoidsRerender(t *testing.T) {
	var renders int
	var mu sync.Mutex
	count := func(ViewportStats) {
		mu.Lock()
		renders++
		mu.Unlock()
	}
	tick, setTick := 0, func(int) {}
	bunny := Bunny()
	app := func(c *matrix.Ctx) matrix.Node {
		tick, setTick = matrix.UseState(c, 0)
		return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text("tick "+string(rune('a'+tick%26))),
			Viewport(ViewportProps{Mesh: bunny, Method: MethodSextant, OnStats: count, Camera: &Camera{Yaw: 1}}))
	}
	h, err := matrixtest.New(app, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	mu.Lock()
	first := renders
	mu.Unlock()
	for i := range 5 {
		setTick(i + 1)
		h.Flush()
	}
	mu.Lock()
	defer mu.Unlock()
	if renders != first {
		t.Fatalf("parent re-renders rendered %d more frames", renders-first)
	}
}

func TestViewportWithoutMeshOrSpace(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			Viewport(ViewportProps{Style: style.Style{Width: style.Cells(10), Height: style.Cells(3)}}),
			Viewport(ViewportProps{Mesh: Cube(), Style: style.Style{Width: style.Cells(0), Height: style.Cells(0)}}),
			Viewport(ViewportProps{Mesh: Cube(), Method: MethodASCII, Style: style.Style{Width: style.Cells(4), Height: style.Cells(2), BG: style.RGB(250, 250, 250)}}))
	}
	h, err := matrixtest.New(app, 40, 10)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
}

// The old example's Braille wireframe torus, and its other built-ins, as styled snapshots.
func TestViewportSnapshots(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("snapshots are recorded on amd64, where Go never fuses multiply-adds")
	}
	for _, c := range []struct {
		name    string
		mesh    *Mesh
		method  Method
		shading Shading
	}{
		{"torus-braille-wireframe", Torus(), MethodBraille, Wireframe},
		{"cube-braille-points", Cube(), MethodBraille, Points},
		{"bunny-ascii-solid", Bunny(), MethodASCII, Solid},
		{"octahedron-sextant-solidwire", Octahedron(), MethodSextant, SolidWire},
	} {
		h, _, _ := mountViewport(t, vpOptions{props: ViewportProps{Mesh: c.mesh, Method: c.method, Shading: c.shading}, w: 100, h: 28})
		h.AssertSnapshot(t, c.name)
		h.Close()
	}
}

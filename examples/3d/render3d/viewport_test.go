package render3d

import (
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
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

func mountViewport(t *testing.T, o vpOptions) (*harness.Harness, *recorder, *term.MemoryTerminal) {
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
	hn, err := harness.NewWithOptions(app, w, h, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hn.Close)
	return hn, rec, mem
}

func screenRunes(h *harness.Harness, rect term.Rect) []rune {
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

func TestViewportWithoutMeshOrSpace(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			Viewport(ViewportProps{Style: style.Style{Width: style.Cells(10), Height: style.Cells(3)}}),
			Viewport(ViewportProps{Mesh: Cube(), Style: style.Style{Width: style.Cells(0), Height: style.Cells(0)}}),
			Viewport(ViewportProps{Mesh: Cube(), Method: MethodASCII, Style: style.Style{Width: style.Cells(4), Height: style.Cells(2), BG: style.RGB(250, 250, 250)}}))
	}
	h, err := harness.New(app, 40, 10)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
}

package render3d

import (
	"hash/fnv"
	"math"
	"sync"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

const (
	// DefaultBudget is the pixel count a Kitty frame is rendered at while the camera moves.
	DefaultBudget = 200_000
	// DefaultSixelBudget is the pixel count a Sixel frame is rendered at while the camera moves.
	DefaultSixelBudget = 120_000
	// MinDistance is the closest the viewport zooms, inside most models' bounds.
	MinDistance = 0.3
	// MaxDistance is the farthest the viewport zooms out.
	MaxDistance = 12.0

	frameInterval = 16 * time.Millisecond
	glideDecay    = 0.35
	glideMin      = 0.05
	maxPitch      = math.Pi/2 - 0.02
	zoomStep      = 1.15
	keyStep       = 0.15
	echoHistory   = 8
)

// ViewportProps configures [Viewport].
type ViewportProps struct {
	Mesh    *Mesh
	Method  Method
	Shading Shading
	Up      UpAxis
	// Camera makes the viewport controlled: it shows this camera and reports every change
	// through OnCamera. When nil the viewport keeps its own camera, starting at DefaultCamera.
	Camera *Camera
	Spin   float64 // Automatic orbit in radians per second, paused while dragging; 0 is off
	Static bool    // No mouse or keyboard interaction and no focus stop
	Cull   bool    // Skip back faces
	// Colors left unset come from the theme: Base from Accent, Near and Far from the gradient.
	Base, Background, Near, Far style.Color
	Samples                     int // Supersampling of native frames at rest; 0 chooses by size
	Budget                      int // Kitty pixels per frame while moving; 0 means DefaultBudget
	SixelBudget                 int // Sixel pixels per frame while moving; 0 means DefaultSixelBudget
	OnCamera                    func(Camera)
	OnStats                     func(ViewportStats)
	Style                       style.Style
	FocusID                     string
	AutoFocus                   bool // Take keyboard focus on mount
	TestID                      string
}

// ViewportStats describes the frame a [Viewport] last rendered.
type ViewportStats struct {
	Method Method // The method in use after resolving against the terminal
	Moving bool   // Rendered within the motion budget
	RenderStats
}

// Viewport renders a mesh with an output method and shading, orbiting on mouse drag (with
// momentum), zooming on the wheel and + / -, and orbiting with the arrow keys and resetting
// with r while focused. Motion runs on the runtime clock and stops completely at rest.
func Viewport(props ViewportProps) matrix.Node {
	return matrix.FC(viewportComponent, props)
}

func viewportComponent(c *matrix.Ctx, p ViewportProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus && !p.Static})
	onLayout, box := matrix.UseMeasure(c)
	own, setOwn := matrix.UseState(c, DefaultCamera())
	dragging, setDragging := matrix.UseState(c, false)
	gliding, setGliding := matrix.UseState(c, false)
	motionRef := matrix.UseRef(c, (*viewMotion)(nil))
	paintRef := matrix.UseRef(c, (*paintCache)(nil))
	if motionRef.Current == nil {
		motionRef.Current, paintRef.Current = &viewMotion{}, &paintCache{}
	}
	m, pc := motionRef.Current, paintRef.Current
	idStr := matrix.UseId(c)
	imgID := matrix.UseMemo(c, func() uint32 { return imageID(idStr) }, idStr)

	cam := own
	if p.Camera != nil {
		cam = *p.Camera
	}
	cam = cam.normalized()
	shown := cam
	shown.Distance = matrix.UseSpring(c, cam.Distance, matrix.SpringSmooth)

	emit := func(next Camera) {
		if p.Camera == nil {
			setOwn(next)
		}
		if p.OnCamera != nil {
			p.OnCamera(next)
		}
	}
	spin := p.Spin
	if !finite(spin) || dragging {
		spin = 0
	}
	ticking := spin != 0 || gliding
	m.sync(cam, ticking)
	clk := clockOf(c)
	interval := time.Duration(0)
	if ticking {
		interval = frameInterval
	}
	matrix.UseInterval(c, interval, func() {
		next, stop := m.tick(clk.Now(), spin, gliding)
		emit(next)
		if stop {
			setGliding(false)
		}
	})

	spec := newFrameSpec(p, th, shown, imgID)
	spec.moving = dragging || ticking || shown.Distance != cam.Distance
	st := p.Style
	if st.Width.IsAuto() && st.Height.IsAuto() && st.FlexGrow == 0 {
		st.FlexGrow = 1
	}
	hp := matrix.HostProps{Style: st, TestID: p.TestID, OnLayout: onLayout}
	if !p.Static {
		in := viewInput{m: m, clk: clk, emit: emit, width: box.W, setDragging: setDragging, setGliding: setGliding}
		hp.FocusID, hp.Focusable = focus.ID, true
		switch {
		case p.Style.MouseShape != style.MouseShapeAuto:
		case dragging:
			hp.Style.MouseShape = style.MouseShapeGrabbing
		default:
			hp.Style.MouseShape = style.MouseShapeGrab
		}
		hp.Handlers = in.handlers(dragging)
	}
	return matrix.Canvas(func(buf *term.Buffer, rect term.Rect) {
		pc.draw(buf, rect, spec)
	}, hp)
}

// viewMotion is the camera state shared by event handlers and the clock goroutine. The last
// cameras it reported are remembered so that their echo from a controlling parent is not
// mistaken for a new camera.
type viewMotion struct {
	mu         sync.Mutex
	cam        Camera
	echoes     [echoHistory]Camera
	nEcho      int
	lastX      int
	lastY      int
	lastMove   time.Time
	lastTick   time.Time
	vYaw       float64
	vPitch     float64
	everSynced bool
}

func (m *viewMotion) sync(cam Camera, ticking bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !ticking {
		m.lastTick = time.Time{}
	}
	if m.everSynced && m.isEcho(cam) {
		return
	}
	m.cam, m.everSynced, m.nEcho = cam, true, 0
}

func (m *viewMotion) isEcho(cam Camera) bool {
	for i := range min(m.nEcho, echoHistory) {
		if m.echoes[i] == cam {
			return true
		}
	}
	return false
}

// set records a camera the viewport reports, returning it.
func (m *viewMotion) set(cam Camera) Camera {
	cam.Yaw = math.Remainder(cam.Yaw, 2*math.Pi)
	cam.Pitch = min(max(cam.Pitch, -maxPitch), maxPitch)
	cam.Distance = min(max(cam.Distance, MinDistance), MaxDistance)
	m.cam = cam
	m.echoes[m.nEcho%echoHistory] = cam
	m.nEcho++
	return cam
}

func (m *viewMotion) tick(now time.Time, spin float64, glide bool) (Camera, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	dt := frameInterval.Seconds()
	if !m.lastTick.IsZero() {
		dt = min(max(now.Sub(m.lastTick).Seconds(), 0), 0.1)
	}
	m.lastTick = now
	c := m.cam
	c.Yaw += spin * dt
	stop := false
	if glide {
		c.Yaw += m.vYaw * dt
		c.Pitch += m.vPitch * dt
		decay := math.Exp(-dt / glideDecay)
		m.vYaw, m.vPitch = m.vYaw*decay, m.vPitch*decay
		stop = math.Hypot(m.vYaw, m.vPitch) < glideMin
	}
	return m.set(c), stop
}

func newFrameSpec(p ViewportProps, th *style.Theme, cam Camera, id uint32) frameSpec {
	spec := frameSpec{
		mesh:    p.Mesh,
		cam:     cam,
		method:  p.Method,
		samples: p.Samples,
		budget:  orDefault(p.Budget, DefaultBudget),
		sixel:   orDefault(p.SixelBudget, DefaultSixelBudget),
		dark:    isDark(p.Style.BG, th),
		id:      id,
		onStats: p.OnStats,
		opts: Options{
			Shading:    p.Shading,
			Up:         p.Up,
			Cull:       p.Cull,
			Base:       colorOr(p.Base, th.Accent),
			Background: p.Background,
			Near:       p.Near,
			Far:        p.Far,
		},
	}
	if p.Shading != SolidWire {
		spec.opts.Near = colorOr(p.Near, th.GradientEnd)
		spec.opts.Far = colorOr(p.Far, th.GradientStart.Lerp(th.Canvas, 0.45))
	}
	return spec
}

func (c Camera) normalized() Camera {
	c.Distance = c.distance()
	c.FOV = c.fov()
	return c
}

func clockOf(c *matrix.Ctx) matrix.Clock {
	if s := c.Services(); s != nil {
		if clk := s.Clock(); clk != nil {
			return clk
		}
	}
	return matrix.RealClock()
}

func imageID(s string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(s))
	return max(h.Sum32()&0x7FFFFFFF, 1)
}

func isDark(bg style.Color, th *style.Theme) bool {
	if bg.IsSet() {
		return bg.Luminance() < 0.5
	}
	return th.IsDark
}

func orDefault(v, d int) int {
	if v > 0 {
		return v
	}
	return d
}

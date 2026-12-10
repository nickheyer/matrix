package render3d

import (
	"math"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
)

const (
	glideStart   = 0.4
	glideWindow  = 120 * time.Millisecond
	maxGlide     = 12.0
	orbitPerView = 1.5 * math.Pi
)

// viewInput turns pointer and key events into camera changes.
type viewInput struct {
	m           *viewMotion
	clk         matrix.Clock
	emit        func(Camera)
	width       int
	setDragging func(bool)
	setGliding  func(bool)
}

func (in viewInput) handlers(dragging bool) matrix.EventHandlers {
	return matrix.EventHandlers{
		OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
			if ev.Button != term.MouseLeft {
				return
			}
			ev.StopPropagation()
			in.press(ev.X, ev.Y)
		},
		OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
			if !dragging || ev.Action != term.MouseDrag {
				return
			}
			ev.StopPropagation()
			in.emit(in.drag(ev.X, ev.Y))
		},
		OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
			if !dragging {
				return
			}
			ev.StopPropagation()
			in.release()
		},
		OnWheel: func(ev *matrix.SyntheticMouseEvent) {
			switch ev.Action {
			case term.MouseWheelUp:
				ev.StopPropagation()
				in.zoom(1 / zoomStep)
			case term.MouseWheelDown:
				ev.StopPropagation()
				in.zoom(zoomStep)
			}
		},
		OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
			if in.key(ev.KeyEvent) {
				ev.StopPropagation()
			}
		},
	}
}

func (in viewInput) press(x, y int) {
	m := in.m
	m.mu.Lock()
	m.lastX, m.lastY = x, y
	m.lastMove = in.clk.Now()
	m.vYaw, m.vPitch = 0, 0
	m.mu.Unlock()
	in.setGliding(false)
	in.setDragging(true)
}

// drag orbits by the pointer's movement since the last event: a drag across the whole
// viewport turns the model three quarters of the way around.
func (in viewInput) drag(x, y int) Camera {
	m := in.m
	m.mu.Lock()
	defer m.mu.Unlock()
	perCell := orbitPerView / float64(max(in.width, 20))
	dYaw := -float64(x-m.lastX) * perCell
	dPitch := float64(y-m.lastY) * perCell * 2
	m.lastX, m.lastY = x, y
	now := in.clk.Now()
	if dt := now.Sub(m.lastMove).Seconds(); dt > 0 {
		m.vYaw = clampAbs(0.5*m.vYaw+0.5*dYaw/dt, maxGlide)
		m.vPitch = clampAbs(0.5*m.vPitch+0.5*dPitch/dt, maxGlide)
	}
	m.lastMove = now
	c := m.cam
	c.Yaw += dYaw
	c.Pitch += dPitch
	return m.set(c)
}

func (in viewInput) release() {
	m := in.m
	m.mu.Lock()
	recent := in.clk.Now().Sub(m.lastMove) <= glideWindow
	fast := math.Hypot(m.vYaw, m.vPitch) >= glideStart
	m.mu.Unlock()
	in.setDragging(false)
	if recent && fast {
		in.setGliding(true)
	}
}

func (in viewInput) zoom(factor float64) {
	m := in.m
	m.mu.Lock()
	c := m.cam
	c.Distance *= factor
	c = m.set(c)
	m.mu.Unlock()
	in.emit(c)
}

func (in viewInput) key(ev term.KeyEvent) bool {
	if ev.Mod&(term.ModCtrl|term.ModAlt|term.ModSuper) != 0 {
		return false
	}
	var dYaw, dPitch float64
	switch {
	case ev.Key == term.KeyLeft:
		dYaw = keyStep
	case ev.Key == term.KeyRight:
		dYaw = -keyStep
	case ev.Key == term.KeyUp:
		dPitch = -keyStep
	case ev.Key == term.KeyDown:
		dPitch = keyStep
	case ev.Key == term.KeyRune && (ev.Rune == '+' || ev.Rune == '='):
		in.zoom(1 / zoomStep)
		return true
	case ev.Key == term.KeyRune && ev.Rune == '-':
		in.zoom(zoomStep)
		return true
	case ev.Key == term.KeyRune && ev.Rune == 'r':
		in.m.mu.Lock()
		c := in.m.set(DefaultCamera())
		in.m.mu.Unlock()
		in.emit(c)
		return true
	default:
		return false
	}
	in.m.mu.Lock()
	c := in.m.cam
	c.Yaw += dYaw
	c.Pitch += dPitch
	c = in.m.set(c)
	in.m.mu.Unlock()
	in.emit(c)
	return true
}

func clampAbs(v, limit float64) float64 {
	return min(max(v, -limit), limit)
}

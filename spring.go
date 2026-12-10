package matrix

import (
	"math"

	ianim "github.com/nickheyer/matrix/internal/anim"
)

// SpringConfig configures a damped harmonic spring animation for [UseSpring] and [Spring].
type SpringConfig struct {
	Stiffness float64
	Damping   float64
	Mass      float64
	Precision float64
}

func (c SpringConfig) toInternal() ianim.SpringConfig {
	return ianim.SpringConfig{
		Stiffness: c.Stiffness,
		Damping:   c.Damping,
		Mass:      c.Mass,
		Precision: c.Precision,
	}
}

var (
	// SpringSnappy is fast and crisp, ideal for focus rings and tab indicators.
	SpringSnappy = SpringConfig{Stiffness: 320, Damping: 28, Mass: 1, Precision: 0.005}
	// SpringSmooth is fluid with zero overshoot, ideal for drawers and progress bars.
	SpringSmooth = SpringConfig{Stiffness: 180, Damping: 26, Mass: 1, Precision: 0.005}
	// SpringBouncy gives slight playful overshoot.
	SpringBouncy = SpringConfig{Stiffness: 240, Damping: 16, Mass: 1, Precision: 0.005}
	// SpringGentle is calm and subtle.
	SpringGentle = SpringConfig{Stiffness: 120, Damping: 20, Mass: 1, Precision: 0.005}
)

// Spring simulates a 1D damped harmonic spring-damper system.
type Spring struct {
	Value    float64
	Velocity float64
	Target   float64
	Config   SpringConfig
}

// NewSpring creates a spring initialized at initial with the given config.
// Unset config fields take sensible defaults (Mass 1, Stiffness 180, Damping 24, Precision 0.005).
func NewSpring(initial float64, cfg SpringConfig) Spring {
	s := ianim.NewSpring(initial, cfg.toInternal())
	return Spring{
		Value:  s.Value,
		Target: s.Target,
		Config: SpringConfig{
			Stiffness: s.Config.Stiffness,
			Damping:   s.Config.Damping,
			Mass:      s.Config.Mass,
			Precision: s.Config.Precision,
		},
	}
}

// Step advances the spring simulation by dt seconds using sub-stepping for stability.
func (s *Spring) Step(dt float64) float64 {
	is := ianim.Spring{
		Value:    s.Value,
		Velocity: s.Velocity,
		Target:   s.Target,
		Config:   s.Config.toInternal(),
	}
	v := is.Step(dt)
	s.Value = is.Value
	s.Velocity = is.Velocity
	s.Target = is.Target
	return v
}

// IsSettled reports whether the spring has reached its target within Precision.
func (s *Spring) IsSettled() bool {
	is := ianim.Spring{
		Value:    s.Value,
		Velocity: s.Velocity,
		Target:   s.Target,
		Config:   s.Config.toInternal(),
	}
	return is.IsSettled()
}

// Clamp restricts v to the inclusive range [lo, hi].
func Clamp(v, lo, hi float64) float64 {
	return ianim.Clamp(v, lo, hi)
}

// Lerp linearly interpolates between a and b by factor t.
func Lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

// Linear clamps t to [0, 1] and returns a linear easing progress value.
func Linear(t float64) float64 { return Clamp(t, 0, 1) }

// EaseInQuad applies a quadratic ease-in curve to normalized progress t in [0, 1].
func EaseInQuad(t float64) float64 {
	t = Clamp(t, 0, 1)
	return t * t
}

// EaseOutQuad applies a quadratic ease-out curve to normalized progress t in [0, 1].
func EaseOutQuad(t float64) float64 {
	t = Clamp(t, 0, 1)
	return 1 - (1-t)*(1-t)
}

// EaseInOutQuad applies a symmetric quadratic ease-in-out curve to t in [0, 1].
func EaseInOutQuad(t float64) float64 {
	t = Clamp(t, 0, 1)
	if t < 0.5 {
		return 2 * t * t
	}
	return 1 - math.Pow(-2*t+2, 2)/2
}

// EaseOutCubic applies a cubic ease-out curve to normalized progress t in [0, 1].
func EaseOutCubic(t float64) float64 {
	t = Clamp(t, 0, 1)
	return 1 - math.Pow(1-t, 3)
}

// EaseInOutCubic applies a symmetric cubic ease-in-out curve to t in [0, 1].
func EaseInOutCubic(t float64) float64 {
	t = Clamp(t, 0, 1)
	if t < 0.5 {
		return 4 * t * t * t
	}
	return 1 - math.Pow(-2*t+2, 3)/2
}

// EaseOutExpo applies an exponential ease-out curve to normalized progress t in [0, 1].
func EaseOutExpo(t float64) float64 {
	t = Clamp(t, 0, 1)
	if t == 1 {
		return 1
	}
	return 1 - math.Pow(2, -10*t)
}

// EaseOutBack applies an overshooting back ease-out curve to normalized progress t in [0, 1].
func EaseOutBack(t float64) float64 {
	t = Clamp(t, 0, 1)
	const c1 = 1.70158
	const c3 = c1 + 1
	return 1 + c3*math.Pow(t-1, 3) + c1*math.Pow(t-1, 2)
}

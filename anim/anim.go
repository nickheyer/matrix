package anim

import "math"

// SpringConfig configures a damped harmonic spring animation.
type SpringConfig struct {
	Stiffness float64
	Damping   float64
	Mass      float64
	Precision float64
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

// Spring simulates a 1D spring-damper system.
type Spring struct {
	Value    float64
	Velocity float64
	Target   float64
	Config   SpringConfig
}

// withDefaults fills every unset (zero or negative) or unusable (NaN, infinite) field with its
// default, so a partially specified or zero-value SpringConfig describes a usable spring.
func (c SpringConfig) withDefaults() SpringConfig {
	// !(x > 0) rather than x <= 0: it is also true for NaN, which must not survive as a
	// parameter of the simulation. Infinite values are as unusable.
	if !(c.Mass > 0) || math.IsInf(c.Mass, 0) {
		c.Mass = 1
	}
	if !(c.Stiffness > 0) || math.IsInf(c.Stiffness, 0) {
		c.Stiffness = 180
	}
	if !(c.Damping > 0) || math.IsInf(c.Damping, 0) {
		c.Damping = 24
	}
	if !(c.Precision > 0) || math.IsInf(c.Precision, 0) {
		c.Precision = 0.005
	}
	return c
}

// NewSpring creates a spring initialized at initial with the given config.
// Unset config fields take their defaults (Mass 1, Stiffness 180, Damping 24, Precision 0.005).
func NewSpring(initial float64, cfg SpringConfig) Spring {
	return Spring{
		Value:  initial,
		Target: initial,
		Config: cfg.withDefaults(),
	}
}

// Step advances the spring simulation by dt seconds using sub-stepping for stability.
// Unset Config fields take the same defaults as in NewSpring, so a Spring whose Config was
// assigned directly can never divide by a zero mass or run without a settling threshold.
func (s *Spring) Step(dt float64) float64 {
	if dt <= 0 {
		return s.Value
	}
	if s.nonFinite() {
		return s.snap()
	}
	// Clamp large frame spikes to keep physics stable.
	if dt > 0.064 {
		dt = 0.064
	}
	cfg := s.Config.withDefaults()
	// Semi-implicit Euler in small substeps (~4ms max) for unconditional stability.
	const maxStep = 0.004
	rem := dt
	for rem > 0 {
		h := rem
		if h > maxStep {
			h = maxStep
		}
		force := -cfg.Stiffness * (s.Value - s.Target)
		damping := -cfg.Damping * s.Velocity
		accel := (force + damping) / cfg.Mass
		s.Velocity += accel * h
		s.Value += s.Velocity * h
		rem -= h
	}
	if s.nonFinite() || s.IsSettled() {
		// Settled - or the integration left the numbers (a NaN or infinite Config field, a
		// stiffness no step size can hold): either way the spring is at its target now.
		return s.snap()
	}
	return s.Value
}

// nonFinite reports whether the spring's state cannot be simulated: a NaN or infinite Value,
// Velocity or Target. Every comparison with NaN is false, so such a spring would never be
// found settled and whatever steps it until it is (UseSpring's 60fps animation) would spin
// forever.
func (s *Spring) nonFinite() bool {
	return !isFinite(s.Value) || !isFinite(s.Velocity) || !isFinite(s.Target)
}

// snap puts the spring at rest on its target, whatever that is, and returns it.
func (s *Spring) snap() float64 {
	s.Value = s.Target
	s.Velocity = 0
	return s.Value
}

func isFinite(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

// IsSettled reports whether the spring has reached its target within Precision. A spring
// whose Value, Velocity or Target is NaN or infinite has nowhere left to go and counts as
// settled; the next Step puts it on its target.
func (s *Spring) IsSettled() bool {
	if s.nonFinite() {
		return true
	}
	precision := s.Config.Precision
	if !(precision > 0) || math.IsInf(precision, 0) {
		precision = 0.005
	}
	return math.Abs(s.Value-s.Target) <= precision && math.Abs(s.Velocity) <= precision
}

// Clamp restricts v to the inclusive range [lo, hi].
func Clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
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

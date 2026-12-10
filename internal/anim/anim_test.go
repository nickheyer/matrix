package anim

import (
	"math"
	"testing"
)

func TestEasingBoundaries(t *testing.T) {
	fns := []func(float64) float64{
		Linear, EaseInQuad, EaseOutQuad, EaseInOutQuad,
		EaseOutCubic, EaseInOutCubic, EaseOutExpo, EaseOutBack,
	}
	for i, fn := range fns {
		if math.Abs(fn(0)) > 1e-6 {
			t.Fatalf("easing %d at t=0 got %f, want 0", i, fn(0))
		}
		if math.Abs(fn(1)-1) > 1e-6 {
			t.Fatalf("easing %d at t=1 got %f, want 1", i, fn(1))
		}
		// Clamping outside [0, 1]
		if math.Abs(fn(-5)) > 1e-6 || math.Abs(fn(5)-1) > 1e-6 {
			t.Fatalf("easing %d failed clamping", i)
		}
	}
}

func TestNewSpringDefaultsAndStepEdgeCases(t *testing.T) {
	s := NewSpring(10, SpringConfig{})
	if s.Config.Mass != 1 || s.Config.Stiffness != 180 || s.Config.Damping != 24 || s.Config.Precision != 0.005 {
		t.Fatalf("unexpected default SpringConfig: %+v", s.Config)
	}
	if s.Value != 10 || s.Target != 10 || !s.IsSettled() {
		t.Fatalf("unexpected initial spring state: %+v", s)
	}

	s.Target = 50
	if got := s.Step(0); got != 10 {
		t.Fatalf("expected Step(0) to return unchanged value 10, got %f", got)
	}
	if got := s.Step(-0.1); got != 10 {
		t.Fatalf("expected Step(-0.1) to return unchanged value 10, got %f", got)
	}

	// Large dt should be clamped to 0.064 and still step smoothly without NaN/Inf.
	v := s.Step(10.0)
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 10 {
		t.Fatalf("unexpected value after large dt Step: %f", v)
	}

	// Compare dt=10.0 against dt=0.064 on an identical spring to confirm clamping.
	sClamped := NewSpring(10, SpringConfig{})
	sClamped.Target = 50
	vClamped := sClamped.Step(0.064)
	if math.Abs(v-vClamped) > 1e-12 {
		t.Fatalf("expected dt=10.0 to clamp to 0.064: got %f vs %f", v, vClamped)
	}
}

// A spring fed NaN or an infinity must come to rest instead of reporting "not settled" for
// ever (every comparison with NaN is false), which would keep its animation loop spinning.
func TestSpringNonFiniteStateSettles(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	cases := []struct {
		name string
		s    Spring
	}{
		{"NaN value", Spring{Value: nan, Target: 10, Config: SpringSmooth}},
		{"Inf value", Spring{Value: inf, Target: 10, Config: SpringSmooth}},
		{"NaN velocity", Spring{Value: 1, Velocity: nan, Target: 10, Config: SpringSmooth}},
		{"-Inf velocity", Spring{Value: 1, Velocity: -inf, Target: 10, Config: SpringSmooth}},
		{"NaN target", Spring{Value: 1, Target: nan, Config: SpringSmooth}},
		{"Inf target", Spring{Value: 1, Target: inf, Config: SpringSmooth}},
		{"NaN stiffness", Spring{Value: 1, Target: 10, Config: SpringConfig{Stiffness: nan}}},
		{"Inf stiffness", Spring{Value: 1, Target: 10, Config: SpringConfig{Stiffness: inf}}},
		{"NaN damping and mass", Spring{Value: 1, Target: 10, Config: SpringConfig{Damping: nan, Mass: nan}}},
		{"NaN precision", Spring{Value: 1, Target: 10, Config: SpringConfig{Precision: nan}}},
		{"huge stiffness", Spring{Value: 1, Target: 10, Config: SpringConfig{Stiffness: 1e300, Mass: 1e-300}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.s
			steps := 0
			for ; steps < 2000 && !s.IsSettled(); steps++ {
				s.Step(1.0 / 60)
			}
			if !s.IsSettled() {
				t.Fatalf("still not settled after %d frames: %+v", steps, s)
			}
			got := s.Step(1.0 / 60)
			sameTarget := got == s.Target || (math.IsNaN(got) && math.IsNaN(s.Target))
			if !sameTarget || s.Velocity != 0 {
				t.Fatalf("at rest the spring is at %v with velocity %v, target %v", got, s.Velocity, s.Target)
			}
			if isFinite(tc.s.Target) && got != tc.s.Target {
				t.Fatalf("a spring with the finite target %v came to rest at %v", tc.s.Target, got)
			}
		})
	}
}

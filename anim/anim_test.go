package anim

import (
	"math"
	"testing"
)

func TestSpringsSettleAcrossPresets(t *testing.T) {
	presets := []SpringConfig{SpringSnappy, SpringSmooth, SpringBouncy, SpringGentle}
	for i, cfg := range presets {
		s := NewSpring(0, cfg)
		s.Target = 100
		for step := 0; step < 300; step++ {
			s.Step(1.0 / 60.0)
			if math.IsNaN(s.Value) || math.IsInf(s.Value, 0) {
				t.Fatalf("preset %d produced NaN/Inf at step %d", i, step)
			}
		}
		if !s.IsSettled() || math.Abs(s.Value-100) > 0.05 {
			t.Fatalf("preset %d failed to settle: val=%f vel=%f", i, s.Value, s.Velocity)
		}
	}
}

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

func TestLerpClampAndEasingMidpoints(t *testing.T) {
	if got := Lerp(10, 20, 0.25); math.Abs(got-12.5) > 1e-9 {
		t.Fatalf("Lerp(10,20,0.25)=%f, want 12.5", got)
	}
	if got := Clamp(5, 0, 10); got != 5 {
		t.Fatalf("Clamp(5,0,10)=%f, want 5", got)
	}

	// Cover all branches of EaseInOutQuad, EaseInOutCubic, EaseOutExpo, EaseOutBack, etc.
	if got := EaseInOutQuad(0.25); math.Abs(got-0.125) > 1e-9 {
		t.Fatalf("EaseInOutQuad(0.25)=%f, want 0.125", got)
	}
	if got := EaseInOutQuad(0.75); math.Abs(got-0.875) > 1e-9 {
		t.Fatalf("EaseInOutQuad(0.75)=%f, want 0.875", got)
	}
	if got := EaseInOutCubic(0.25); math.Abs(got-0.0625) > 1e-9 {
		t.Fatalf("EaseInOutCubic(0.25)=%f, want 0.0625", got)
	}
	if got := EaseInOutCubic(0.75); math.Abs(got-0.9375) > 1e-9 {
		t.Fatalf("EaseInOutCubic(0.75)=%f, want 0.9375", got)
	}
	if got := EaseOutExpo(0.5); got <= 0.9 || got >= 1.0 {
		t.Fatalf("EaseOutExpo(0.5)=%f out of expected range", got)
	}
	if got := EaseOutBack(0.7); got <= 1.0 {
		t.Fatalf("EaseOutBack(0.7)=%f expected overshoot > 1.0", got)
	}
}

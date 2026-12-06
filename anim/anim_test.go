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

package anim

import (
	"math"
	"testing"
)

// A Spring whose Config was left at (or reset to) its zero value must behave like one built
// with the documented defaults: it must never produce NaN/Inf and it must settle.
func TestZeroConfigSpringSettlesWithoutNaN(t *testing.T) {
	for name, s := range map[string]Spring{
		"zero config":       {Target: 1},
		"config reassigned": func() Spring { s := NewSpring(0, SpringSmooth); s.Target = 1; s.Config = SpringConfig{}; return s }(),
		"partial config":    {Target: 1, Config: SpringConfig{Stiffness: 200}},
	} {
		settled := false
		for i := 0; i < 2000; i++ {
			v := s.Step(1.0 / 60)
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("%s: step %d produced %v", name, i, v)
			}
			if s.IsSettled() {
				settled = true
				break
			}
		}
		if !settled {
			t.Fatalf("%s: spring never settled (value %v, velocity %v)", name, s.Value, s.Velocity)
		}
		if s.Value != 1 {
			t.Fatalf("%s: settled at %v, want 1", name, s.Value)
		}
	}
}

package anim_test

import (
	"fmt"

	"github.com/nickheyer/matrix/internal/anim"
)

func ExampleSpring() {
	sp := anim.NewSpring(0, anim.SpringSmooth)
	sp.Target = 100

	for i := 0; i < 120 && !sp.IsSettled(); i++ {
		sp.Step(1.0 / 60.0)
	}

	fmt.Printf("value=%.0f settled=%v\n", sp.Value, sp.IsSettled())
	// Output:
	// value=100 settled=true
}

func ExampleEaseOutQuad() {
	for _, t := range []float64{0, 0.5, 1} {
		eased := anim.EaseOutQuad(t)
		val := anim.Lerp(10, 110, eased)
		fmt.Printf("t=%.1f eased=%.2f val=%.0f\n", t, eased, val)
	}
	// Output:
	// t=0.0 eased=0.00 val=10
	// t=0.5 eased=0.75 val=85
	// t=1.0 eased=1.00 val=110
}

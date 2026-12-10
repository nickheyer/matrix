package matrixtest_test

import (
	"fmt"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
)

func ExampleNew() {
	app := func(c *matrix.Ctx) matrix.Node {
		name, setName := matrix.UseState(c, "World")
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Rune == '!' {
				setName(name + "!")
			}
		})
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text("Hello, "+name),
		)
	}

	h, err := matrixtest.New(app, 20, 1)
	if err != nil {
		panic(err)
	}
	defer h.Close()

	h.Type("!")
	fmt.Println(h.ScreenText())
	// Output:
	// Hello, World!
}

func ExampleHarness_AdvanceClock() {
	app := func(c *matrix.Ctx) matrix.Node {
		ticks, setTicks := matrix.UseStateFunc(c, 0)
		matrix.UseInterval(c, 100*time.Millisecond, func() {
			setTicks(func(prev int) int { return prev + 1 })
		})
		return matrix.Text(fmt.Sprintf("ticks=%d", ticks))
	}

	h, err := matrixtest.New(app, 20, 1)
	if err != nil {
		panic(err)
	}
	defer h.Close()

	h.AdvanceClock(350 * time.Millisecond)
	fmt.Println(h.ScreenText())
	// Output:
	// ticks=3
}

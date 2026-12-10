package input_test

import (
	"fmt"
	"time"

	"github.com/nickheyer/matrix/input"
	"github.com/nickheyer/matrix/term"
)

func ExampleNewStrict() {
	reg := input.MustNewStrict(
		input.Binding{ID: "top", Keys: []string{"g g"}, Title: "Go to Top", Mode: input.ModeNormal},
		input.Binding{ID: "palette", Keys: input.KeysCommandPalette(), Title: "Command Palette"},
	)

	warnings := reg.EnvironmentWarnings(input.HostEnv{InVSCode: true})
	fmt.Println("bindings:", len(reg.Bindings()))
	for _, w := range warnings {
		fmt.Println(w.String())
	}
	// Output:
	// bindings: 2
	// keymap warning (palette): Ctrl+K is intercepted (VS Code integrated terminal intercepts Ctrl+K as a chord prefix); using fallback :
}

func ExampleMatcher_HandleKey() {
	reg := input.MustNewStrict(
		input.Binding{ID: "go-top", Keys: []string{"g g"}, Title: "Go to Top"},
	)

	clk := newFakeClock(time.Time{})
	m := input.NewMatcher(reg, clk, 500*time.Millisecond)
	ctx := input.EvalContext{}

	r1 := m.HandleKey(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	r2 := m.HandleKey(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	fmt.Println("first pending:", r1.Pending, "second matched:", r2.Binding.ID)
	// Output:
	// first pending: g … second matched: go-top
}

package keymap_test

import (
	"fmt"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/term"
)

func ExampleNewStrict() {
	reg := keymap.MustNewStrict(
		keymap.Binding{ID: "top", Keys: []string{"g g"}, Title: "Go to Top", Mode: keymap.ModeNormal},
		keymap.Binding{ID: "palette", Keys: keymap.KeysCommandPalette(), Title: "Command Palette"},
	)

	warnings := reg.EnvironmentWarnings(keymap.HostEnv{InVSCode: true})
	fmt.Println("bindings:", len(reg.Bindings()))
	for _, w := range warnings {
		fmt.Println(w.String())
	}
	// Output:
	// bindings: 2
	// keymap warning (palette): Ctrl+K is intercepted (VS Code integrated terminal intercepts Ctrl+K as a chord prefix); using fallback :
}

func ExampleMatcher_HandleKey() {
	reg := keymap.MustNewStrict(
		keymap.Binding{ID: "go-top", Keys: []string{"g g"}, Title: "Go to Top"},
	)

	clk := matrix.NewFakeClock(time.Time{})
	m := keymap.NewMatcher(reg, clk, 500*time.Millisecond)
	ctx := keymap.EvalContext{}

	r1 := m.HandleKey(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	r2 := m.HandleKey(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	fmt.Println("first pending:", r1.Pending, "second matched:", r2.Binding.ID)
	// Output:
	// first pending: g … second matched: go-top
}

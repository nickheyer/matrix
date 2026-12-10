package neo_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/term"
)

// Decimal steps land on the decimal values the stepper shows, and reach Max exactly.
func TestNumberStepDecimalStepsLandOnDecimals(t *testing.T) {
	var got []float64
	limit := 1.0
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, 0.0)
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.NumberStep(neo.NumberStepProps{Value: v, Step: 0.1, Max: &limit, Precision: 1, FocusID: "ns",
				OnChange: func(f float64) { got = append(got, f); setV(f) }}))
	}, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()
	h.Engine().SetFocus("ns")
	h.Flush()
	for range 10 {
		h.Press(term.KeyUp)
	}
	want := []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("ten 0.1 steps produced %v, want %v", got, want)
	}
}

// The -, + and = keys of a NumberStep are those keys on their own. With Ctrl, Alt or Super
// held they are other keys (Ctrl+- and Ctrl+= zoom in most terminals and editors) and are left
// for whoever binds them.
func TestNumberStepLeavesModifiedSignKeysAlone(t *testing.T) {
	value := 5.0
	passed := 0 // keys that reached a global subscriber
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, 5.0)
		value = v
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyRune {
				passed++
			}
		})
		lo, hi := 0.0, 10.0
		return neo.ThemeProvider(neo.ThemeProviderProps{},
			neo.NumberStep(neo.NumberStepProps{Value: v, Min: &lo, Max: &hi, Step: 1, FocusID: "num", OnChange: setV}))
	}, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Engine().SetFocus("num")
	h.Flush()

	for _, mod := range []term.ModMask{term.ModCtrl, term.ModAlt, term.ModSuper, term.ModCtrl | term.ModShift} {
		for _, r := range []rune{'-', '+', '='} {
			passed = 0
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: r, Mod: mod})
			if value != 5 {
				t.Fatalf("mod %d + %c changed the value to %v", mod, r, value)
			}
			if passed != 1 {
				t.Fatalf("mod %d + %c did not reach the application's key subscriber", mod, r)
			}
		}
	}

	// On their own they step as before; + may arrive with Shift reported.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '-'})
	if value != 4 {
		t.Fatalf("-: value %v, want 4", value)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '='})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '+', Mod: term.ModShift})
	if value != 6 {
		t.Fatalf("= and Shift++: value %v, want 6", value)
	}
}

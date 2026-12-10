package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// Only the left mouse button sets a Range: a right or middle press on the track neither
// moves the value nor starts a drag that a following pointer move would continue.
func TestRangeIgnoresNonLeftMouseButtons(t *testing.T) {
	var changes []float64
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, 50.0)
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.Range(neo.RangeProps{Value: v, Width: style.Cells(21), TestID: "rng",
				OnChange: func(x float64) { changes = append(changes, x); setV(x) }}))
	}, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()
	rng := h.FindByTestID("rng")
	if rng == nil {
		t.Fatal("range track missing")
	}
	right := rng.Rect.X + rng.Rect.W - 1
	for _, b := range []term.MouseButton{term.MouseRight, term.MouseMiddle} {
		h.Engine().InjectEvent(term.MouseEvent{X: right, Y: rng.Rect.Y, Button: b, Action: term.MousePress})
		h.Flush()
		h.Engine().InjectEvent(term.MouseEvent{X: rng.Rect.X, Y: rng.Rect.Y, Button: b, Action: term.MouseDrag})
		h.Flush()
		h.Engine().InjectEvent(term.MouseEvent{X: rng.Rect.X, Y: rng.Rect.Y, Button: b, Action: term.MouseRelease})
		h.Flush()
		if len(changes) != 0 {
			t.Fatalf("button %v press, drag and release changed the value: %v", b, changes)
		}
	}
	h.Click(right, rng.Rect.Y)
	if len(changes) == 0 || changes[0] != 100 || changes[len(changes)-1] != 100 {
		t.Fatalf("a left click on the right end gave %v, want 100", changes)
	}
}

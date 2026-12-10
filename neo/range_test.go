package neo_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Only the left mouse button sets a Range: a right or middle press on the track neither
// moves the value nor starts a drag that a following pointer move would continue.
func TestRangeIgnoresNonLeftMouseButtons(t *testing.T) {
	var changes []float64
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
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

// Ticks marks every step along a Range track and Elevation sets how deep the track is
// carved, in text and pixel mode alike. Elevation 0 is the default depth (2), a negative
// elevation carves as deep as its positive, and depths beyond the shallow range are clamped.
func TestRangeTicksAndElevationAreDrawn(t *testing.T) {
	for _, rm := range widgetRenderModes {
		for _, mode := range []neo.Mode{neo.ModeLight, neo.ModeDark} {
			look := func(p neo.RangeProps) string {
				if p.Step == 0 {
					p.Step = 10
				}
				if p.Value == 0 {
					p.Value = 40
				}
				p.Max, p.Width = 100, style.Cells(21)
				return widgetLook(t, rm, mode, neo.Range(p))
			}
			base := look(neo.RangeProps{})
			ticked := look(neo.RangeProps{Ticks: true})
			if ticked == base {
				t.Errorf("%s/%s: Ticks does not change the range", rm, mode)
			}
			// Marks up to the value are filled: moving the value past a mark redraws it.
			if look(neo.RangeProps{Ticks: true, Value: 60}) == look(neo.RangeProps{Value: 60}) {
				t.Errorf("%s/%s: Ticks does not change the range at another value", rm, mode)
			}
			shallow, deep := look(neo.RangeProps{Elevation: 1}), look(neo.RangeProps{Elevation: 3})
			if shallow == base || deep == base || shallow == deep {
				t.Errorf("%s/%s: Elevation 1, 2 (default) and 3 do not draw three depths", rm, mode)
			}
			if look(neo.RangeProps{Elevation: 2}) != base || look(neo.RangeProps{Elevation: -2}) != base {
				t.Errorf("%s/%s: Elevation 2 and -2 must draw the default range", rm, mode)
			}
			if look(neo.RangeProps{Elevation: -9}) != deep {
				t.Errorf("%s/%s: Elevation -9 is not clamped to depth 3", rm, mode)
			}
			if rm == neo.RenderText {
				// Eleven marks at every other cell of the 21-cell track; the knob covers the 40 mark.
				marks := strings.Count(ticked, "┝") + strings.Count(ticked, "┿") + strings.Count(ticked, "┥")
				if marks != 10 {
					t.Errorf("%s: %d tick marks on the text track, want 10 (11 steps, one under the knob):\n%s", mode, marks, ticked)
				}
				// One mark per cell would be no mark at all: 100 steps in 21 cells draw none.
				if look(neo.RangeProps{Ticks: true, Step: 1}) != look(neo.RangeProps{Step: 1}) {
					t.Errorf("%s: 100 steps in 21 cells still drew text tick marks", mode)
				}
			}
		}
	}
}

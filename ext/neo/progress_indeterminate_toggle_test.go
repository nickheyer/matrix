package neo_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
)

// A mounted Progress can switch between indeterminate and determinate: it runs the same hooks
// either way, and the determinate value shows again (and settles) after the switch back.
func TestProgressTogglesIndeterminateOnTheSameInstance(t *testing.T) {
	for _, startIndet := range []bool{false, true} {
		var setIndet func(bool)
		var renderErr error
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			indet, set := matrix.UseState(c, startIndet)
			setIndet = set
			return matrix.ErrorBoundary(matrix.ErrorBoundaryProps{
				Fallback: func(err error, _ string, _ func()) matrix.Node {
					renderErr = err
					return matrix.Text("render failed")
				},
			}, neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
				neo.Progress(neo.ProgressProps{Value: 40, Indeterminate: indet, ShowPercent: true, Width: style.Cells(20)})))
		}, 40, 4)
		if err != nil {
			t.Fatal(err)
		}
		for i, indet := range []bool{!startIndet, startIndet, !startIndet, startIndet} {
			setIndet(indet)
			h.Flush()
			h.AdvanceClock(1500 * time.Millisecond)
			if renderErr != nil {
				t.Fatalf("start indeterminate=%v, step %d (indeterminate=%v): %v", startIndet, i, indet, renderErr)
			}
			want := " 40%"
			if indet {
				want = "..."
			}
			if !h.Contains(want) {
				t.Fatalf("start indeterminate=%v, step %d (indeterminate=%v): want %q on screen:\n%s", startIndet, i, indet, want, h.ScreenText())
			}
		}
		h.Close()
	}
}

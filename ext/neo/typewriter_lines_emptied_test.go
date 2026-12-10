package neo_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/matrixtest"
)

// A Typewriter whose Lines go from some to none and back keeps rendering (it runs the same
// hooks with and without lines), and lines given after none play from their start.
func TestTypewriterLinesEmptiedAndRefilled(t *testing.T) {
	for _, mode := range []neo.TypewriterMode{neo.TypewriterWrite, neo.TypewriterDelete} {
		var setLines func([]string)
		var renderErr error
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			lines, set := matrix.UseState(c, []string(nil))
			setLines = set
			return matrix.ErrorBoundary(matrix.ErrorBoundaryProps{
				Fallback: func(err error, _ string, _ func()) matrix.Node {
					renderErr = err
					return matrix.Text("render failed")
				},
			}, neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
				neo.Typewriter(neo.TypewriterProps{Lines: lines, Mode: mode, Infinite: true,
					Speed: 10 * time.Millisecond, DeleteSpeed: 10 * time.Millisecond,
					PauseDuration: time.Second, CaretChar: "|"})))
		}, 40, 4)
		if err != nil {
			t.Fatal(err)
		}

		for i, lines := range [][]string{{"abc"}, nil, {"xyz"}, {}, {"xyz"}} {
			setLines(lines)
			h.Flush()
			if renderErr != nil {
				t.Fatalf("mode %d, step %d (lines %q): %v", mode, i, lines, renderErr)
			}
			if len(lines) == 0 {
				if h.Contains("abc") || h.Contains("xyz") || h.Contains("|") {
					t.Fatalf("mode %d, step %d: a typewriter without lines shows text:\n%s", mode, i, h.ScreenText())
				}
				h.AdvanceClock(50 * time.Millisecond)
				continue
			}
			want := lines[0] + "|"
			if mode == neo.TypewriterWrite {
				// Writing starts from nothing and has typed the whole line after three ticks.
				if h.Contains(lines[0]) {
					t.Fatalf("mode %d, step %d: the line did not start from its beginning:\n%s", mode, i, h.ScreenText())
				}
				h.AdvanceClock(35 * time.Millisecond)
			}
			// Deleting starts from the whole line.
			if !h.Contains(want) {
				t.Fatalf("mode %d, step %d: want %q on screen:\n%s", mode, i, want, h.ScreenText())
			}
		}
		h.Close()
	}
}

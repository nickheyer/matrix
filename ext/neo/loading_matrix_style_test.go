package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
)

// A LoadingMatrix's Style applies to its outer column - size, margin, alignment and the
// like - and the column still centres the grid over the label.
func TestLoadingMatrixStyleIsApplied(t *testing.T) {
	mount := func(st style.Style) *matrixtest.Harness {
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
				matrix.Col(matrix.HostProps{TestID: "box", Style: style.Style{Width: style.Cells(40)}},
					neo.LoadingMatrix(neo.LoadingMatrixProps{Label: "Wait", TestID: "lm", Style: st})))
		}, 60, 12)
		if err != nil {
			t.Fatal(err)
		}
		h.Flush()
		return h
	}

	h := mount(style.Style{Width: style.Cells(20), Margin: style.Edges{Left: 3, Top: 1}})
	box, lm, grid := h.FindByTestID("box"), h.FindByTestID("lm"), h.FindByTestID("lm-grid")
	if box == nil || lm == nil || grid == nil {
		t.Fatalf("missing nodes:\n%s", h.ScreenText())
	}
	if lm.Rect.W != 20 || lm.Rect.X != box.Rect.X+3 || lm.Rect.Y != box.Rect.Y+1 {
		t.Fatalf("Style width 20, margin left 3 / top 1: loader at %+v in %+v", lm.Rect, box.Rect)
	}
	if want := lm.Rect.X + (lm.Rect.W-grid.Rect.W)/2; grid.Rect.X != want {
		t.Fatalf("the grid is not centred in the styled column: grid x %d, want %d", grid.Rect.X, want)
	}
	h.Close()

	h = mount(style.Style{AlignSelf: style.AlignEnd, HasAlignSelf: true})
	box, lm = h.FindByTestID("box"), h.FindByTestID("lm")
	if lm.Rect.X+lm.Rect.W != box.Rect.X+box.Rect.W {
		t.Fatalf("Style AlignSelf end: loader at %+v, want its right edge at %d", lm.Rect, box.Rect.X+box.Rect.W)
	}
	h.Close()
}

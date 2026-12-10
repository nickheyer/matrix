package ui_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

func tooltipRect(t *testing.T, placement ui.Placement) (tip, target term.Rect) {
	t.Helper()
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(8)}},
			ui.Tooltip(ui.TooltipProps{Text: "hint", TestID: "tip", Placement: placement},
				ui.Button(ui.ButtonProps{Label: "A wide enough target", TestID: "target"})),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	n := h.FindByTestID("target")
	h.Hover(n.Rect.X+1, n.Rect.Y)
	h.AdvanceClock(2 * time.Second)
	h.Flush()
	tn := h.FindByTestID("tip")
	if tn == nil {
		t.Fatalf("tooltip did not show:\n%s", h.ScreenText())
	}
	return tn.Rect, n.Rect
}

// The zero Placement is "the widget's default" (above and centered, for a Tooltip), so that
// PlacementBottomStart can be asked for and is not mistaken for nothing having been asked.
func TestTooltipPlacementBottomStartIsHonored(t *testing.T) {
	if ui.PlacementAuto != 0 {
		t.Fatalf("PlacementAuto must be the zero value, is %d", ui.PlacementAuto)
	}
	tip, target := tooltipRect(t, ui.PlacementAuto)
	if tip.Y+tip.H > target.Y {
		t.Fatalf("default tooltip at %+v is not above its target %+v", tip, target)
	}
	if tip.X == target.X {
		t.Fatalf("default tooltip at %+v should be centered on its target %+v, not start-aligned", tip, target)
	}

	tip, target = tooltipRect(t, ui.PlacementBottomStart)
	if tip.Y != target.Y+target.H || tip.X != target.X {
		t.Fatalf("PlacementBottomStart tooltip at %+v, want it below the target %+v, aligned with its start", tip, target)
	}

	tip, target = tooltipRect(t, ui.PlacementTopCenter)
	if tip.Y+tip.H > target.Y {
		t.Fatalf("PlacementTopCenter tooltip at %+v is not above its target %+v", tip, target)
	}
	tip, target = tooltipRect(t, ui.PlacementBottomEnd)
	if tip.Y != target.Y+target.H || tip.X+tip.W != target.X+target.W {
		t.Fatalf("PlacementBottomEnd tooltip at %+v, want it below the target %+v, aligned with its end", tip, target)
	}
}

// A Popover's default placement is below its trigger, aligned with its start - the same as
// PlacementBottomStart asked for by name.
func TestPopoverPlacementAutoIsBottomStart(t *testing.T) {
	rects := map[ui.Placement]term.Rect{}
	var trig term.Rect
	for _, pl := range []ui.Placement{ui.PlacementAuto, ui.PlacementBottomStart, ui.PlacementRight} {
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			return matrix.Box(
				matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(5)}},
				ui.Popover(ui.PopoverProps{
					Open: true, Placement: pl, TestID: "pop", Width: style.Cells(14), Height: style.Cells(4),
					Trigger: matrix.TextProps("trigger", matrix.HostProps{TestID: "trig"}),
				}, matrix.Text("content")),
			)
		}, 60, 20)
		if err != nil {
			t.Fatal(err)
		}
		h.Flush()
		rects[pl] = h.FindByTestID("pop").Rect
		trig = h.FindByTestID("trig").Rect
		h.Close()
	}
	if rects[ui.PlacementAuto] != rects[ui.PlacementBottomStart] {
		t.Fatalf("PlacementAuto popover at %+v, PlacementBottomStart at %+v", rects[ui.PlacementAuto], rects[ui.PlacementBottomStart])
	}
	if r := rects[ui.PlacementAuto]; r.X != trig.X || r.Y != trig.Y+trig.H {
		t.Fatalf("default popover at %+v, want it below the trigger %+v at its start", r, trig)
	}
	if r := rects[ui.PlacementRight]; r.X != trig.X+trig.W || r.Y != trig.Y {
		t.Fatalf("PlacementRight popover at %+v, want it right of the trigger %+v", r, trig)
	}
}

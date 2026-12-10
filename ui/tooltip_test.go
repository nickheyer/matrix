package ui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

// A Tooltip with rich Content taller than the hard-coded 4-row guess must still be placed above
// its anchor (PlacementTopCenter default) without covering it.
func TestTooltipRichContentDoesNotCoverAnchor(t *testing.T) {
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Box(matrix.HostProps{Style: style.Style{Padding: style.PadTRBL(14, 0, 0, 20)}},
			ui.Tooltip(ui.TooltipProps{
				Delay:  -1,
				TestID: "tip",
				Content: matrix.Col(matrix.HostProps{},
					matrix.Text("line one"), matrix.Text("line two"), matrix.Text("line three"),
					matrix.Text("line four"), matrix.Text("line five"), matrix.Text("line six")),
			}, matrix.Text("ANCHOR")),
		)
	}, 60, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	anchor := h.FindByText("ANCHOR")
	h.Hover(anchor.Rect.X+1, anchor.Rect.Y)
	tip := h.FindByTestID("tip")
	if tip == nil {
		t.Fatalf("tooltip not shown:\n%s", h.ScreenText())
	}
	if tip.Rect.Y+tip.Rect.H > anchor.Rect.Y {
		t.Fatalf("tooltip rows [%d,%d) overlap the anchor row %d:\n%s",
			tip.Rect.Y, tip.Rect.Y+tip.Rect.H, anchor.Rect.Y, h.ScreenText())
	}
	if !h.Contains("ANCHOR") || !h.Contains("line six") {
		t.Fatalf("anchor or tooltip content hidden:\n%s", h.ScreenText())
	}
}

func TestTooltipShowsAfterHoverDelayAndHidesOnLeave(t *testing.T) {
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(4)}},
			ui.Tooltip(ui.TooltipProps{
				Text:   "Helpful hover hint",
				Delay:  200 * time.Millisecond,
				TestID: "demo-tip",
			}, ui.Button(ui.ButtonProps{
				Label:  "HoverMe",
				TestID: "tip-target",
			})),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	n := h.FindByTestID("tip-target")
	if n == nil {
		t.Fatalf("tip-target not found")
	}

	// Move mouse onto button; before delay elapses, tooltip must stay hidden.
	h.Hover(n.Rect.X+1, n.Rect.Y)
	h.AdvanceClock(100 * time.Millisecond)
	if strings.Contains(h.ScreenText(), "Helpful hover hint") {
		t.Fatalf("tooltip appeared too early before 200ms delay")
	}

	// Advance past delay -> tooltip renders!
	h.AdvanceClock(150 * time.Millisecond)
	if !strings.Contains(h.ScreenText(), "Helpful hover hint") {
		t.Fatalf("expected tooltip after delay:\n%s", h.ScreenText())
	}

	// Move mouse away -> tooltip disappears immediately.
	h.Hover(0, 0)
	if strings.Contains(h.ScreenText(), "Helpful hover hint") {
		t.Fatalf("expected tooltip dismissed on mouse leave:\n%s", h.ScreenText())
	}
}

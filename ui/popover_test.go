package ui_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func TestPopoverAnchoredAndDismissesOnEscapeOrOutsideClick(t *testing.T) {
	closedCount := 0
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		open, setOpen := matrix.UseState(c, false)
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(2)}},
			ui.Popover(ui.PopoverProps{
				Open:      open,
				Title:     "Details",
				Width:     style.Cells(24),
				Height:    style.Cells(5),
				Placement: ui.PlacementBottomStart,
				TestID:    "demo-popover",
				OnClose: func() {
					closedCount++
					setOpen(false)
				},
				Trigger: ui.Button(ui.ButtonProps{
					Label:   "OpenPop",
					TestID:  "pop-btn",
					OnClick: func() { setOpen(!open) },
				}),
			}, matrix.Text("Popover Body Content")),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if strings.Contains(h.ScreenText(), "Popover Body Content") {
		t.Fatalf("popover should start closed")
	}

	// Click trigger button to open.
	if !h.ClickTestID("pop-btn") {
		t.Fatalf("failed to click pop-btn")
	}
	if !strings.Contains(h.ScreenText(), "Popover Body Content") {
		t.Fatalf("expected popover content after click:\n%s", h.ScreenText())
	}

	// Escape dismisses it cleanly.
	h.SendKey(term.KeyEvent{Key: term.KeyEscape})
	if strings.Contains(h.ScreenText(), "Popover Body Content") || closedCount != 1 {
		t.Fatalf("expected Escape to close popover (closedCount=%d):\n%s", closedCount, h.ScreenText())
	}

	// Re-open and click outside (top-left corner 0,0) to dismiss.
	h.ClickTestID("pop-btn")
	if !strings.Contains(h.ScreenText(), "Popover Body Content") {
		t.Fatalf("expected popover reopened")
	}
	h.Click(0, 0)
	if strings.Contains(h.ScreenText(), "Popover Body Content") || closedCount != 2 {
		t.Fatalf("expected outside click to close popover (closedCount=%d):\n%s", closedCount, h.ScreenText())
	}
}

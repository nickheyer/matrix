package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/ui"
)

func TestChipClickAndDisabled(t *testing.T) {
	clicks := 0
	disabledClicks := 0
	app := func(*matrix.Ctx) matrix.Node {
		return matrix.Row(
			matrix.HostProps{},
			ui.Chip(ui.ChipProps{
				Label:   "Open",
				Keys:    "o",
				Active:  true,
				TestID:  "chip-open",
				OnClick: func() { clicks++ },
			}),
			ui.Chip(ui.ChipProps{
				Label:    "Locked",
				Disabled: "busy",
				TestID:   "chip-locked",
				OnClick:  func() { disabledClicks++ },
			}),
		)
	}

	h, err := harness.New(app, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Open") || !h.Contains("Locked") {
		t.Fatalf("expected chip labels rendered:\n%s", h.ScreenText())
	}
	h.ClickTestID("chip-open")
	h.ClickTestID("chip-locked")
	if clicks != 1 {
		t.Fatalf("enabled chip clicks = %d, want 1", clicks)
	}
	if disabledClicks != 0 {
		t.Fatalf("disabled chip clicks = %d, want 0", disabledClicks)
	}
}

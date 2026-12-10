package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/ui"
)

func TestDragGhostAndDropIndicator(t *testing.T) {
	app := func(*matrix.Ctx) matrix.Node {
		return matrix.Fragment(
			ui.DropIndicator(""),
			ui.DragGhost(ui.DragGhostProps{
				Active: true,
				X:      10,
				Y:      4,
				GrabX:  2,
				GrabY:  1,
				Width:  24,
				Height: 3,
				TestID: "ghost",
			}, matrix.Text("Moving Card")),
		)
	}

	h, err := harness.New(app, 60, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("━━ Drop here ━━") || !h.Contains("Moving Card") {
		t.Fatalf("expected drop indicator and drag ghost:\n%s", h.ScreenText())
	}
}

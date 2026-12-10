package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func TestSegmentedClickAndKeyboard(t *testing.T) {
	selected := 0
	app := func(c *matrix.Ctx) matrix.Node {
		sel, setSel := matrix.UseState(c, selected)
		selected = sel
		return ui.Segmented(ui.SegmentedProps{
			Label:    "Mode",
			ShowDots: true,
			Selected: sel,
			FocusID:  "seg",
			TestID:   "seg",
			Options: []ui.SegmentedOption{
				{ID: "a", Label: "Alpha", TestID: "seg-a"},
				{ID: "b", Label: "Beta", TestID: "seg-b"},
				{ID: "c", Label: "Gamma", TestID: "seg-c"},
			},
			OnChange: setSel,
		})
	}

	h, err := harness.New(app, 60, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.ClickTestID("seg-b")
	if selected != 1 {
		t.Fatalf("expected click on Beta to select index 1, got %d", selected)
	}

	h.ClickTestID("seg")
	h.Press(term.KeyRight)
	if selected != 2 {
		t.Fatalf("expected Right to select index 2, got %d", selected)
	}
	h.Press(term.KeySpace)
	if selected != 0 {
		t.Fatalf("expected Space to wrap to index 0, got %d", selected)
	}
}

package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

func TestFitKeyHintsAndStatusBarAutoFit(t *testing.T) {
	hints := []ui.KeyHint{
		{Key: "o", Label: "Open"},
		{Key: "c", Label: "Compare"},
		{Key: "?", Label: "Help"},
		{Key: "q", Label: "Quit"},
	}

	if got := ui.FitKeyHints(hints, 0); len(got) != 0 {
		t.Fatalf("FitKeyHints(0) = %d, want 0", len(got))
	}
	// First hint: 1 + 4 + 3 = 8; second: 1 + 7 + 3 + 2 = 13 -> total 21.
	if got := ui.FitKeyHints(hints, 22); len(got) != 2 {
		t.Fatalf("FitKeyHints(22) = %d hints, want 2", len(got))
	}

	app := func(*matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Spacer(),
			ui.StatusBar(ui.StatusBarProps{
				Left:   []matrix.Node{matrix.Text("LEFT")},
				Hints:  hints,
				Right:  []matrix.Node{matrix.Text("RIGHT")},
				TestID: "sb",
			}),
		)
	}

	// Narrow bar: 36 cells total -> center is ~20 cells, so trailing "Quit" drops cleanly.
	h, err := harness.New(app, 36, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Open") {
		t.Fatalf("expected leading hint to stay visible:\n%s", h.ScreenText())
	}
	if h.Contains("Quit") {
		t.Fatalf("expected overflowing trailing hint to be trimmed:\n%s", h.ScreenText())
	}
}

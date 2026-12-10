package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/ui"
)

func TestAppShellAndToolbar(t *testing.T) {
	app := func(*matrix.Ctx) matrix.Node {
		return ui.AppShell(ui.AppShellProps{
			TestID: "shell",
			Header: ui.Toolbar(ui.ToolbarProps{
				Active: true,
				Left:   []matrix.Node{matrix.Text("APP TITLE")},
				Right:  []matrix.Node{matrix.Text("v1")},
			}),
			Body:   matrix.Text("MAIN BODY"),
			Footer: ui.StatusBar(ui.StatusBarProps{Left: []matrix.Node{matrix.Text("READY")}}),
			Toasts: []ui.Toast{{ID: "t1", Title: "Notice", Variant: ui.VariantInfo}},
		})
	}

	h, err := harness.New(app, 60, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	for _, want := range []string{"APP TITLE", "v1", "MAIN BODY", "READY", "Notice"} {
		if !h.Contains(want) {
			t.Fatalf("missing %q in AppShell:\n%s", want, h.ScreenText())
		}
	}
}

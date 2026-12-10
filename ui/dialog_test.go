package ui_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func TestConfirmPromptAndFileDialogs(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "demo.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	confirmed := false
	submitted := ""
	pickedFile := ""

	app := func(c *matrix.Ctx) matrix.Node {
		mode, setMode := matrix.UseState(c, "confirm")
		return matrix.Fragment(
			ui.ConfirmDialog(ui.ConfirmDialogProps{
				Open:         mode == "confirm",
				Title:        "Delete item?",
				Message:      "This cannot be undone.",
				ConfirmLabel: "Delete",
				Variant:      ui.VariantDanger,
				TestID:       "dlg-confirm",
				OnConfirm:    func() { confirmed = true; setMode("prompt") },
				OnClose:      func() { setMode("none") },
			}),
			ui.PromptDialog(ui.PromptDialogProps{
				Open:         mode == "prompt",
				Title:        "Rename",
				InitialValue: "old",
				TestID:       "dlg-prompt",
				OnSubmit:     func(v string) { submitted = v; setMode("file") },
				OnClose:      func() { setMode("none") },
			}),
			ui.FileDialog(ui.FileDialogProps{
				Open:         mode == "file",
				Title:        "Pick file",
				RootDir:      tmp,
				ConfirmLabel: "Choose",
				TestID:       "dlg-file",
				OnSelect:     func(p string) { pickedFile = p; setMode("none") },
				OnClose:      func() { setMode("none") },
			}),
		)
	}

	h, err := harness.New(app, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Delete item?") {
		t.Fatalf("expected ConfirmDialog open:\n%s", h.ScreenText())
	}
	h.ClickTestID("dlg-confirm-ok")
	if !confirmed {
		t.Fatalf("expected ConfirmDialog callback")
	}

	if !h.Contains("Rename") {
		t.Fatalf("expected PromptDialog open:\n%s", h.ScreenText())
	}
	h.Type("-new")
	h.Press(term.KeyEnter)
	if submitted != "old-new" {
		t.Fatalf("PromptDialog submitted %q, want %q", submitted, "old-new")
	}

	if !h.Contains("Pick file") || !h.Contains("demo.txt") {
		t.Fatalf("expected FileDialog open with demo.txt:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter)
	if filepath.Base(pickedFile) != "demo.txt" {
		t.Fatalf("FileDialog selected %q, want demo.txt", pickedFile)
	}
}

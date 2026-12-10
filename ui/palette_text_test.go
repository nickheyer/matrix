package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// A palette that lists something other than commands (files, a quick open) says so: in its
// query hint and when nothing matches. Without the props it reads as before.
func TestCommandPalettePlaceholderAndEmptyText(t *testing.T) {
	mount := func(p ui.CommandPaletteProps) *matrixtest.Harness {
		t.Helper()
		p.Open = true
		p.Commands = []ui.Command{{ID: "a", Category: "cmd", Title: "main.go"}}
		h, err := matrixtest.New(func(*matrix.Ctx) matrix.Node { return ui.CommandPalette(p) }, 80, 24)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}

	h := mount(ui.CommandPaletteProps{Placeholder: "Find a file…", Empty: "No such file"})
	defer h.Close()
	if !h.Contains("Find a file…") || h.Contains("Type a command") {
		t.Fatalf("the query hint is not the Placeholder:\n%s", h.ScreenText())
	}
	h.Type("zzz")
	if !h.Contains("No such file") || h.Contains("No matching commands") {
		t.Fatalf("the no-match line is not Empty:\n%s", h.ScreenText())
	}

	d := mount(ui.CommandPaletteProps{})
	defer d.Close()
	if !d.Contains("Type a command...") {
		t.Fatalf("the default query hint changed:\n%s", d.ScreenText())
	}
	d.Type("zzz")
	if !d.Contains("No matching commands") {
		t.Fatalf("the default no-match line changed:\n%s", d.ScreenText())
	}
}

package ui_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/input"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func TestHelpModalRenderingAndDismiss(t *testing.T) {
	reg, err := input.New(
		input.Binding{ID: "nav", Title: "Next Pane", Category: "Navigation", Keys: []string{"tab"}},
		input.Binding{ID: "save", Title: "Save Document", Category: "File", Keys: []string{"ctrl+s"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		open, setOpen := matrix.UseState(c, true)
		km := matrix.UseKeyMap(c, reg)
		return matrix.Box(
			matrix.HostProps{},
			ui.HelpModal(ui.HelpModalProps{
				Open:          open,
				Handle:        km,
				CategoryOrder: []string{"File", "Navigation"},
				ExtraGroups: []ui.HelpGroup{{
					Category: "Mouse",
					Entries:  []ui.HelpEntry{{Keys: "Drag", Title: "Resize split"}},
				}},
				TestID: "help-modal",
				OnClose: func() {
					closed = true
					setOpen(false)
				},
			}),
		)
	}, 120, 32)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	txt := h.ScreenText()
	for _, want := range []string{"Save Document", "Next Pane", "Resize split", "FILE", "NAVIGATION", "MOUSE"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("expected %q in HelpModal:\n%s", want, txt)
		}
	}
	if strings.Index(txt, "FILE") > strings.Index(txt, "NAVIGATION") {
		t.Fatalf("expected CategoryOrder File before Navigation:\n%s", txt)
	}

	h.Press(term.KeyEscape)
	if !closed {
		t.Fatal("expected HelpModal OnClose on Escape")
	}
	if strings.Contains(h.ScreenText(), "Save Document") {
		t.Fatal("expected HelpModal content hidden after close")
	}
}

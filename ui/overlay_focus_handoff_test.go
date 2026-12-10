package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// A dialog action that closes the Modal and deliberately moves focus elsewhere ("open the
// editor") must keep that focus: closing must not hand focus back to the pre-dialog widget.
func TestModalActionFocusIsNotOverridden(t *testing.T) {
	pr := &listProbe{}
	var setOpen func(bool)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, false)
		setOpen = so
		svc := c.Services()
		return matrix.Col(matrix.HostProps{},
			probeList(pr, "list", true),
			ui.TextInput(ui.TextInputProps{FocusID: "editor"}),
			ui.Modal(ui.ModalProps{Open: open, Title: "Jump", OnClose: func() { so(false) }},
				ui.Button(ui.ButtonProps{Label: "Open editor", TestID: "go", OnClick: func() {
					so(false)
					svc.SetFocus("editor")
				}})),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	setOpen(true)
	h.Flush()

	// Mouse: the press focuses the button and the same event closes the dialog.
	if !h.ClickTestID("go") {
		t.Fatalf("button not found:\n%s", h.ScreenText())
	}
	if h.Contains("Open editor") {
		t.Fatalf("modal did not close")
	}
	if got := h.Engine().ActiveFocusID(); got != "editor" {
		t.Fatalf("focus after the dialog action = %q, want %q (the action's own focus move was undone)", got, "editor")
	}

	// Keyboard: Tab to the button, Enter.
	h.Engine().SetFocus("list")
	h.Flush()
	setOpen(true)
	h.Flush()
	h.Press(term.KeyTab)
	h.Press(term.KeyEnter)
	if h.Contains("Open editor") {
		t.Fatalf("modal did not close via keyboard (focus=%q)", h.Engine().ActiveFocusID())
	}
	if got := h.Engine().ActiveFocusID(); got != "editor" {
		t.Fatalf("focus after keyboard dialog action = %q, want %q", got, "editor")
	}
}

// Closing a Modal with the mouse (its Cancel button) still hands focus back to the widget
// that had it before the dialog opened.
func TestModalMouseCloseRestoresFocus(t *testing.T) {
	pr := &listProbe{}
	var setOpen func(bool)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, false)
		setOpen = so
		return matrix.Col(matrix.HostProps{},
			probeList(pr, "first", false),
			probeList(pr, "second", false),
			ui.Modal(ui.ModalProps{Open: open, Title: "Confirm", OnClose: func() { so(false) }},
				ui.TextInput(ui.TextInputProps{FocusID: "name", AutoFocus: true}),
				ui.Button(ui.ButtonProps{Label: "Cancel", TestID: "cancel", OnClick: func() { so(false) }})),
		)
	}, 60, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Engine().SetFocus("second")
	h.Flush()
	setOpen(true)
	h.Flush()
	if !h.ClickTestID("cancel") {
		t.Fatalf("cancel not found")
	}
	if got := h.Engine().ActiveFocusID(); got != "second" {
		t.Fatalf("focus after clicking Cancel = %q, want %q", got, "second")
	}
}

// A command that moves focus (e.g. "Focus search") must keep it after the palette closes.
func TestCommandPaletteCommandFocusIsKept(t *testing.T) {
	pr := &listProbe{}
	var setOpen func(bool)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, false)
		setOpen = so
		svc := c.Services()
		return matrix.Col(matrix.HostProps{},
			probeList(pr, "list", true),
			ui.TextInput(ui.TextInputProps{FocusID: "search"}),
			ui.CommandPalette(ui.CommandPaletteProps{Open: open, OnClose: func() { so(false) },
				Commands: []ui.Command{{ID: "s", Title: "Focus search", Run: func() { svc.SetFocus("search") }}}}),
		)
	}, 80, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	setOpen(true)
	h.Flush()
	h.Press(term.KeyEnter)
	if h.Contains("Focus search") {
		t.Fatalf("palette did not close")
	}
	if got := h.Engine().ActiveFocusID(); got != "search" {
		t.Fatalf("focus after running the command = %q, want %q", got, "search")
	}
}

// A context-menu action that moves focus (programmatically, or by mounting an auto-focused
// inline editor such as "Rename") must keep that focus once the menu closes.
func TestContextMenuItemFocusIsKept(t *testing.T) {
	pr := &listProbe{}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		renaming, setRenaming := matrix.UseState(c, false)
		svc := c.Services()
		var rename matrix.Node
		if renaming {
			rename = ui.TextInput(ui.TextInputProps{FocusID: "rename", AutoFocus: true})
		}
		return matrix.Col(matrix.HostProps{},
			ui.ContextMenu(ui.ContextMenuProps{
				Items: []ui.MenuItem{
					{ID: "edit", Label: "Edit", OnSelect: func() { svc.SetFocus("editor") }},
					{ID: "rename", Label: "Rename", OnSelect: func() { setRenaming(true) }},
				},
			}, probeList(pr, "list", true), rename),
			ui.TextInput(ui.TextInputProps{FocusID: "editor"}),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	open := func() {
		h.Engine().InjectEvent(term.MouseEvent{X: 3, Y: 1, Button: term.MouseRight, Action: term.MousePress})
		h.Flush()
		h.Engine().InjectEvent(term.MouseEvent{X: 3, Y: 1, Button: term.MouseRight, Action: term.MouseRelease})
		h.Flush()
		if !h.Contains("Rename") {
			t.Fatalf("context menu did not open:\n%s", h.ScreenText())
		}
	}

	open()
	h.Press(term.KeyEnter) // Edit
	if got := h.Engine().ActiveFocusID(); got != "editor" {
		t.Fatalf("focus after 'Edit' = %q, want %q", got, "editor")
	}

	h.Engine().SetFocus("list")
	h.Flush()
	open()
	h.Press(term.KeyDown)
	h.Press(term.KeyEnter) // Rename: mounts an auto-focused input inside the menu's children
	if got := h.Engine().ActiveFocusID(); got != "rename" {
		t.Fatalf("focus after 'Rename' = %q, want the auto-focused rename input", got)
	}
}

// The Modal's own container must not become an extra, invisible Tab stop between the dialog's
// controls, and clicking non-interactive dialog content must not blur the focused control.
func TestModalContainerIsNotAnExtraTabStop(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.Modal(ui.ModalProps{Open: true, Title: "Rename"},
			matrix.Text("Choose a new name for the file"),
			ui.TextInput(ui.TextInputProps{FocusID: "name", AutoFocus: true}),
			ui.Button(ui.ButtonProps{Label: "OK", FocusID: "ok"}),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if got := h.Engine().ActiveFocusID(); got != "name" {
		t.Fatalf("initial focus %q, want the auto-focused input", got)
	}
	want := []string{"ok", "name", "ok", "name"}
	for i, w := range want {
		h.Press(term.KeyTab)
		if got := h.Engine().ActiveFocusID(); got != w {
			t.Fatalf("Tab #%d focused %q, want %q", i+1, got, w)
		}
	}
	// Focus is on "name"; clicking the dialog's descriptive text keeps it there.
	n := h.FindByText("Choose a new name")
	if n == nil {
		t.Fatalf("dialog text not found")
	}
	h.Click(n.Rect.X+2, n.Rect.Y)
	if got := h.Engine().ActiveFocusID(); got != "name" {
		t.Fatalf("clicking dialog text moved focus from the input to %q", got)
	}
}

// A Modal that is already open when the app mounts must keep keys away from the auto-focused
// widget behind its backdrop, exactly like one opened later.
func TestModalOpenAtMountTrapsKeys(t *testing.T) {
	pr := &listProbe{}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, true)
		return matrix.Col(matrix.HostProps{},
			probeList(pr, "list", true),
			ui.Modal(ui.ModalProps{Open: open, Title: "Welcome", OnClose: func() { so(false) }},
				matrix.Text("Press Escape to start")),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Press(term.KeyDown)
	h.Press(term.KeyDown)
	if pr.selected != 0 {
		t.Fatalf("keys reached the list behind the open modal (selected=%d, focus=%q)", pr.selected, h.Engine().ActiveFocusID())
	}
	h.Press(term.KeyEscape)
	if h.Contains("Press Escape") {
		t.Fatalf("modal did not close")
	}
	h.Press(term.KeyDown)
	if pr.selected != 1 {
		t.Fatalf("focus not handed to the list after closing (focus=%q)", h.Engine().ActiveFocusID())
	}
}

package matrix_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
)

// A paste with nothing focused (a file dropped on an application that has no input focused)
// goes to the application's root element, like a paste on a page with nothing focused goes
// to its body. With something focused it still starts there and bubbles up.
func TestPasteWithoutFocusReachesTheRoot(t *testing.T) {
	var root, field []string
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{
				Style:    style.Style{Width: style.Pct(100), Height: style.Pct(100)},
				Handlers: matrix.EventHandlers{OnPaste: func(ev matrix.PasteEvent) { root = append(root, ev.Text) }},
			},
			matrix.Text("drop a file anywhere"),
			matrix.Box(matrix.HostProps{
				FocusID: "field", Focusable: true, TestID: "field",
				Style:    style.Style{Width: style.Cells(10), Height: style.Cells(1)},
				Handlers: matrix.EventHandlers{OnPaste: func(ev matrix.PasteEvent) { field = append(field, ev.Text) }},
			}, matrix.Text("field")),
		)
	}
	h, err := matrixtest.New(app, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if id := h.Engine().ActiveFocusID(); id != "" {
		t.Fatalf("test setup: %q is focused", id)
	}
	h.Paste("/tmp/spoon.obj")
	if len(root) != 1 || root[0] != "/tmp/spoon.obj" || len(field) != 0 {
		t.Fatalf("paste with nothing focused: root got %q, field got %q; want the root alone", root, field)
	}

	// focused: the field takes it, and the root does not get a second copy
	h.ClickTestID("field")
	if id := h.Engine().ActiveFocusID(); id != "field" {
		t.Fatalf("test setup: focus is %q, want field", id)
	}
	h.Paste("typed")
	if len(field) != 1 || field[0] != "typed" || len(root) != 1 {
		t.Fatalf("paste with the field focused: root got %q, field got %q", root, field)
	}
}

// While a modal traps focus, a paste with nothing focused goes to the modal, not to the page
// behind it.
func TestPasteWithoutFocusStaysInsideAFocusTrap(t *testing.T) {
	var page, dialog []string
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{
				Style:    style.Style{Width: style.Pct(100), Height: style.Pct(100)},
				Handlers: matrix.EventHandlers{OnPaste: func(ev matrix.PasteEvent) { page = append(page, ev.Text) }},
			},
			matrix.Text("page"),
			matrix.Portal(matrix.PortalProps{ZIndex: 100, FocusTrap: true},
				matrix.Box(matrix.HostProps{
					Style:    style.Style{Width: style.Cells(20), Height: style.Cells(3)},
					Handlers: matrix.EventHandlers{OnPaste: func(ev matrix.PasteEvent) { dialog = append(dialog, ev.Text) }},
				}, matrix.Text("a dialog with no controls")),
			),
		)
	}
	h, err := matrixtest.New(app, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Paste("x")
	if len(dialog) != 1 || len(page) != 0 {
		t.Fatalf("paste under a focus trap: dialog got %q, page got %q; want the dialog alone", dialog, page)
	}
}

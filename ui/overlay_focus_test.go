package ui_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

type listProbe struct {
	selected  int
	activated int
}

// focusedList renders a focusable VirtualList whose selection/activation is recorded in pr.
func focusedList(c *matrix.Ctx, pr *listProbe, focusID string, autoFocus bool) matrix.Node {
	sel, setSel := matrix.UseState(c, 0)
	pr.selected = sel
	return ui.VirtualList(ui.VirtualListProps{
		ItemCount: 10,
		Selected:  sel,
		FocusID:   focusID,
		AutoFocus: autoFocus,
		Style:     style.Style{Height: style.Cells(8)},
		OnSelect:  setSel,
		OnActivate: func(int) {
			pr.activated++
		},
		RenderRow: func(i int, _ bool) matrix.Node { return matrix.Text(fmt.Sprintf("row %d", i)) },
	})
}

func listProbeComponent(c *matrix.Ctx, p struct {
	pr        *listProbe
	id        string
	autoFocus bool
}) matrix.Node {
	return focusedList(c, p.pr, p.id, p.autoFocus)
}

func probeList(pr *listProbe, id string, autoFocus bool) matrix.Node {
	return matrix.FC(listProbeComponent, struct {
		pr        *listProbe
		id        string
		autoFocus bool
	}{pr, id, autoFocus})
}

// After a right-click ContextMenu is dismissed, keyboard focus returns to the widget that had
// it, so the list keeps receiving keys.
func TestContextMenuRestoresFocusOnClose(t *testing.T) {
	pr := &listProbe{}
	invoked := 0
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.ContextMenu(ui.ContextMenuProps{
			Items: []ui.MenuItem{{ID: "a", Label: "Alpha", OnSelect: func() { invoked++ }}},
		}, probeList(pr, "list", true))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	rightClick := func() {
		h.Engine().InjectEvent(term.MouseEvent{X: 4, Y: 2, Button: term.MouseRight, Action: term.MousePress})
		h.Flush()
		h.Engine().InjectEvent(term.MouseEvent{X: 4, Y: 2, Button: term.MouseRight, Action: term.MouseRelease})
		h.Flush()
		if !h.Contains("Alpha") {
			t.Fatalf("context menu did not open:\n%s", h.ScreenText())
		}
	}

	rightClick()
	h.Press(term.KeyEscape)
	if h.Contains("Alpha") {
		t.Fatalf("menu still open after Escape")
	}
	h.Press(term.KeyDown)
	if pr.selected != 1 {
		t.Fatalf("after closing the menu with Escape, Down did not reach the list (selected=%d, focus=%q)", pr.selected, h.Engine().ActiveFocusID())
	}

	rightClick()
	h.Press(term.KeyEnter) // invoke Alpha
	if invoked != 1 {
		t.Fatalf("menu item not invoked")
	}
	h.Press(term.KeyDown)
	if pr.selected != 2 {
		t.Fatalf("after invoking a menu item, Down did not reach the list (selected=%d, focus=%q)", pr.selected, h.Engine().ActiveFocusID())
	}
}

// While a Modal is open, keys must not reach the widget focused behind the backdrop (Enter
// re-activated the background list), Tab must stay inside the dialog, and closing the dialog
// must return focus to the widget that had it.
func TestModalTrapsAndRestoresFocus(t *testing.T) {
	pr := &listProbe{}
	var setOpen func(bool)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, false)
		setOpen = so
		return matrix.Col(matrix.HostProps{},
			probeList(pr, "list", true),
			ui.Modal(ui.ModalProps{Open: open, Title: "Confirm", OnClose: func() { so(false) }},
				matrix.Text("Are you sure?")),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	setOpen(true)
	h.Flush()
	if !h.Contains("Are you sure?") {
		t.Fatalf("modal not open")
	}
	h.Press(term.KeyEnter)
	h.Press(term.KeyDown)
	h.Press(term.KeyTab)
	h.Press(term.KeyEnter)
	if pr.activated != 0 || pr.selected != 0 {
		t.Fatalf("keys leaked to the background list while the modal was open (activated=%d selected=%d focus=%q)",
			pr.activated, pr.selected, h.Engine().ActiveFocusID())
	}
	h.Press(term.KeyEscape)
	if h.Contains("Are you sure?") {
		t.Fatalf("modal did not close")
	}
	h.Press(term.KeyDown)
	if pr.selected != 1 {
		t.Fatalf("focus not restored to the list after closing the modal (focus=%q)", h.Engine().ActiveFocusID())
	}
}

// A Modal whose content auto-focuses an input still restores focus to the previously focused
// widget (not to whichever widget happens to be first in registration order).
func TestModalWithAutoFocusInputRestoresFocus(t *testing.T) {
	first, second := &listProbe{}, &listProbe{}
	var setOpen func(bool)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, false)
		setOpen = so
		return matrix.Col(matrix.HostProps{},
			probeList(first, "first", false),
			probeList(second, "second", false),
			ui.Modal(ui.ModalProps{Open: open, Title: "Name", OnClose: func() { so(false) }},
				ui.TextInput(ui.TextInputProps{FocusID: "modal-name", AutoFocus: true})),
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
	if got := h.Engine().ActiveFocusID(); got != "modal-name" {
		t.Fatalf("modal input not auto-focused: %q", got)
	}
	h.Press(term.KeyEscape)
	if got := h.Engine().ActiveFocusID(); got != "second" {
		t.Fatalf("focus after closing modal = %q, want %q", got, "second")
	}
}

// Closing the CommandPalette restores focus to the widget focused before it opened.
func TestCommandPaletteRestoresFocus(t *testing.T) {
	first, second := &listProbe{}, &listProbe{}
	var setOpen func(bool)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, false)
		setOpen = so
		return matrix.Col(matrix.HostProps{},
			probeList(first, "first", false),
			probeList(second, "second", false),
			ui.CommandPalette(ui.CommandPaletteProps{Open: open, OnClose: func() { so(false) },
				Commands: []ui.Command{{ID: "x", Title: "Do X"}}}),
		)
	}, 80, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Engine().SetFocus("second")
	h.Flush()
	setOpen(true)
	h.Flush()
	h.Press(term.KeyEscape)
	if got := h.Engine().ActiveFocusID(); got != "second" {
		t.Fatalf("focus after closing palette = %q, want %q", got, "second")
	}
}

// Escape inside a Select's open dropdown that lives in a Modal closes only the dropdown.
func TestEscapeClosesInnermostOverlayFirst(t *testing.T) {
	closed := 0
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, true)
		val, setVal := matrix.UseState(c, "a")
		return ui.Modal(ui.ModalProps{Open: open, Title: "Settings", OnClose: func() { closed++; so(false) }},
			ui.Select(ui.SelectProps{
				Options:  []ui.SelectOption{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Bravo"}},
				Value:    val,
				FocusID:  "sel",
				TestID:   "sel",
				OnChange: setVal,
			}),
		)
	}, 80, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !h.ClickTestID("sel") {
		t.Fatal("select not found")
	}
	if h.FindByTestID("sel-select-popup") == nil {
		t.Fatalf("select popup did not open:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)
	if h.FindByTestID("sel-select-popup") != nil {
		t.Fatalf("select popup still open after Escape")
	}
	if closed != 0 || !h.Contains("Settings") {
		t.Fatalf("Escape closed the enclosing modal instead of only the dropdown (closed=%d)", closed)
	}
}

// Under StrictMode (effects mount, unmount and mount again) the overlay focus handling must
// keep focus on the Modal's auto-focused control instead of re-grabbing it for the dialog.
func TestModalFocusUnderStrictMode(t *testing.T) {
	pr := &listProbe{}
	h, err := matrixtest.NewWithOptions(func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, false)
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Matches("ctrl+p") {
				so(true)
			}
		})
		var m matrix.Node
		if open {
			m = ui.Modal(ui.ModalProps{Open: true, Title: "Quick open", OnClose: func() { so(false) }},
				ui.Combobox(ui.ComboboxProps{
					Options:   []ui.ComboboxOption{{Value: "a", Label: "a_tall.go"}},
					FocusID:   "qo",
					AutoFocus: true,
				}))
		}
		return matrix.StrictMode(matrix.Col(matrix.HostProps{}, probeList(pr, "list", true), m))
	}, 80, 24, matrix.WithStrictMode())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'p', Mod: term.ModCtrl})
	if got := h.Engine().ActiveFocusID(); got != "qo" {
		t.Fatalf("focus after opening modal under StrictMode = %q, want the auto-focused combobox", got)
	}
	h.Press(term.KeyEscape) // closes the combobox dropdown if open, else the modal
	if h.Contains("Quick open") {
		h.Press(term.KeyEscape)
	}
	if got := h.Engine().ActiveFocusID(); got != "list" {
		t.Fatalf("focus after closing modal under StrictMode = %q, want %q", got, "list")
	}
}

// A Tooltip with rich Content taller than the hard-coded 4-row guess must still be placed above
// its anchor (PlacementTopCenter default) without covering it.
func TestTooltipRichContentDoesNotCoverAnchor(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Box(matrix.HostProps{Style: style.Style{Padding: style.PadTRBL(14, 0, 0, 20)}},
			ui.Tooltip(ui.TooltipProps{
				Delay:  -1,
				TestID: "tip",
				Content: matrix.Col(matrix.HostProps{},
					matrix.Text("line one"), matrix.Text("line two"), matrix.Text("line three"),
					matrix.Text("line four"), matrix.Text("line five"), matrix.Text("line six")),
			}, matrix.Text("ANCHOR")),
		)
	}, 60, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	anchor := h.FindByText("ANCHOR")
	h.Hover(anchor.Rect.X+1, anchor.Rect.Y)
	tip := h.FindByTestID("tip")
	if tip == nil {
		t.Fatalf("tooltip not shown:\n%s", h.ScreenText())
	}
	if tip.Rect.Y+tip.Rect.H > anchor.Rect.Y {
		t.Fatalf("tooltip rows [%d,%d) overlap the anchor row %d:\n%s",
			tip.Rect.Y, tip.Rect.Y+tip.Rect.H, anchor.Rect.Y, h.ScreenText())
	}
	if !h.Contains("ANCHOR") || !h.Contains("line six") {
		t.Fatalf("anchor or tooltip content hidden:\n%s", h.ScreenText())
	}
}

// Scrolling a Modal body to the end reveals its last line (the scroll range ignored the body's
// vertical padding, leaving the final lines unreachable).
func TestModalBodyScrollsToLastLine(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		body := make([]matrix.Node, 40)
		for i := range body {
			body[i] = matrix.Text(fmt.Sprintf("line-%02d", i)).WithKey(fmt.Sprint(i))
		}
		return ui.Modal(ui.ModalProps{Open: true, Title: "Long", Height: style.Cells(14)}, body...)
	}, 60, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for i := 0; i < 40; i++ {
		h.WheelDown(30, 12)
	}
	if !h.Contains("line-39") {
		t.Fatalf("last line unreachable after scrolling to the end:\n%s", h.ScreenText())
	}
}

// Overlays that open in the same commit (a dialog shown with a nested dialog and a popover
// already open) still close innermost-first on Escape.
func TestEscapeClosesInnermostOfOverlaysOpenedTogether(t *testing.T) {
	var outerClosed, innerClosed int
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		outer, so := matrix.UseState(c, true)
		inner, si := matrix.UseState(c, true)
		pop, sp := matrix.UseState(c, true)
		return ui.Modal(ui.ModalProps{Open: outer, Title: "Outer", OnClose: func() { outerClosed++; so(false) }},
			ui.Modal(ui.ModalProps{Open: inner, Title: "Inner", OnClose: func() { innerClosed++; si(false) }},
				ui.Popover(ui.PopoverProps{Open: pop, Anchor: term.Rect{X: 2, Y: 2, W: 2, H: 1}, OnClose: func() { sp(false) }},
					matrix.Text("Popover body")),
			),
		)
	}, 80, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Press(term.KeyEscape)
	if h.Contains("Popover body") || innerClosed != 0 || outerClosed != 0 {
		t.Fatalf("first Escape: popover shown=%v, inner closed %d, outer closed %d; want only the popover closed",
			h.Contains("Popover body"), innerClosed, outerClosed)
	}
	h.Press(term.KeyEscape)
	if innerClosed != 1 || outerClosed != 0 {
		t.Fatalf("second Escape: inner closed %d, outer closed %d; want only the inner dialog closed", innerClosed, outerClosed)
	}
	h.Press(term.KeyEscape)
	if outerClosed != 1 {
		t.Fatalf("third Escape: outer closed %d", outerClosed)
	}
}

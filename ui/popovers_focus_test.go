package ui_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// mountPopoverOverLists mounts two focusable lists ("first", "second") and a Popover with the
// given content, focuses "second" and returns the harness and the popover's open setter.
func mountPopoverOverLists(t *testing.T, opts matrix.Option, props ui.PopoverProps, content ...matrix.Node) (*matrixtest.Harness, func(bool), *listProbe) {
	t.Helper()
	first, second := &listProbe{}, &listProbe{}
	var setOpen func(bool)
	root := func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, false)
		setOpen = so
		pp := props
		pp.Open = open
		pp.OnClose = func() { so(false) }
		pp.Anchor = term.Rect{X: 30, Y: 2, W: 4, H: 1}
		return matrix.Col(matrix.HostProps{},
			probeList(first, "first", false),
			probeList(second, "second", false),
			ui.Popover(pp, content...),
		)
	}
	var h *matrixtest.Harness
	var err error
	if opts != nil {
		h, err = matrixtest.NewWithOptions(root, 60, 24, opts)
	} else {
		h, err = matrixtest.New(root, 60, 24)
	}
	if err != nil {
		t.Fatal(err)
	}
	h.Engine().SetFocus("second")
	h.Flush()
	return h, setOpen, second
}

// Closing a Popover whose control held focus hands focus back to the widget focused before it
// opened, not to whichever widget registered first.
func TestPopoverReturnsFocusFromInsideOnClose(t *testing.T) {
	for _, strict := range []bool{false, true} {
		var opts matrix.Option
		if strict {
			opts = matrix.WithStrictMode()
		}
		h, setOpen, _ := mountPopoverOverLists(t, opts, ui.PopoverProps{},
			ui.TextInput(ui.TextInputProps{FocusID: "pop-input", AutoFocus: true}))
		setOpen(true)
		h.Flush()
		if got := h.Engine().ActiveFocusID(); got != "pop-input" {
			t.Fatalf("strict=%v: focus while open = %q, want the auto-focused input", strict, got)
		}
		h.Press(term.KeyEscape)
		if got := h.Engine().ActiveFocusID(); got != "second" {
			t.Fatalf("strict=%v: focus after closing the popover = %q, want %q", strict, got, "second")
		}
		h.Close()
	}
}

// A Popover removed together with its owner while a control inside it holds focus also hands
// focus back.
func TestPopoverUnmountedWhileOpenReturnsFocus(t *testing.T) {
	first, second := &listProbe{}, &listProbe{}
	var setShown, setOpen func(bool)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		shown, ss := matrix.UseState(c, true)
		open, so := matrix.UseState(c, false)
		setShown, setOpen = ss, so
		var pop matrix.Node
		if shown {
			pop = ui.Popover(ui.PopoverProps{Open: open, Anchor: term.Rect{X: 30, Y: 2, W: 4, H: 1}},
				ui.TextInput(ui.TextInputProps{FocusID: "pop-input", AutoFocus: true}))
		}
		return matrix.Col(matrix.HostProps{}, probeList(first, "first", false), probeList(second, "second", false), pop)
	}, 60, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Engine().SetFocus("second")
	h.Flush()
	setOpen(true)
	h.Flush()
	setShown(false)
	h.Flush()
	if got := h.Engine().ActiveFocusID(); got != "second" {
		t.Fatalf("focus after the open popover was removed = %q, want %q", got, "second")
	}
}

// A FocusTrap Popover holds focus while open: keys do not reach the widget behind it, Tab stays
// inside, and closing it returns focus.
func TestTrappingPopoverKeepsKeysFromTheBackground(t *testing.T) {
	h, setOpen, behind := mountPopoverOverLists(t, nil, ui.PopoverProps{FocusTrap: true},
		ui.Button(ui.ButtonProps{Label: "OK", FocusID: "ok"}))
	defer h.Close()
	setOpen(true)
	h.Flush()
	h.Press(term.KeyDown)
	h.Press(term.KeyDown)
	if behind.selected != 0 {
		t.Fatalf("keys reached the list behind a trapping popover (selected=%d, focus=%q)", behind.selected, h.Engine().ActiveFocusID())
	}
	for range 3 {
		h.Press(term.KeyTab)
		if got := h.Engine().ActiveFocusID(); got == "first" || got == "second" {
			t.Fatalf("Tab left the trapping popover for %q", got)
		}
	}
	h.Press(term.KeyEscape)
	h.Press(term.KeyDown)
	if got := h.Engine().ActiveFocusID(); got != "second" || behind.selected != 1 {
		t.Fatalf("after closing, focus=%q selected=%d; want focus back on %q", got, behind.selected, "second")
	}
}

// A non-modal Popover (KeepOpenOnOutsideClick) that closes while the user works in another
// widget leaves focus on that widget.
func TestPopoverKeepsFocusTheUserMovedOutside(t *testing.T) {
	h, setOpen, _ := mountPopoverOverLists(t, nil, ui.PopoverProps{KeepOpenOnOutsideClick: true},
		ui.TextInput(ui.TextInputProps{FocusID: "pop-input", AutoFocus: true}))
	defer h.Close()
	setOpen(true)
	h.Flush()
	h.Engine().SetFocus("first")
	h.Flush()
	h.Press(term.KeyEscape)
	if h.Engine().ActiveFocusID() != "first" {
		t.Fatalf("closing the popover moved focus from %q to %q", "first", h.Engine().ActiveFocusID())
	}
}

// The tooltip's show timer can fire in the same frame as the pointer leaves: the tooltip must
// not be left on screen over a pointer that is elsewhere.
func TestTooltipHidesWhenPointerLeavesBeforeTheShowIsRendered(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{Style: style.Style{Padding: style.PadTRBL(10, 0, 0, 10)}},
			ui.Tooltip(ui.TooltipProps{Text: "TIPTEXT", TestID: "tip", Delay: 100 * time.Millisecond}, matrix.Text("ANCHOR")),
		)
	}, 60, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	a := h.FindByText("ANCHOR")
	h.Hover(a.Rect.X+1, a.Rect.Y)
	h.Clock().Advance(100 * time.Millisecond) // the timer shows the tooltip; no frame yet
	h.Hover(0, 0)
	if h.FindByTestID("tip") != nil {
		t.Fatalf("tooltip still shown after the pointer left:\n%s", h.ScreenText())
	}
}

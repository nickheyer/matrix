package ui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

func mountSelectForm(t *testing.T, w, hgt, nOpts int, chosen *string) *matrixtest.Harness {
	t.Helper()
	opts := make([]ui.SelectOption, nOpts)
	for i := range opts {
		opts[i] = ui.SelectOption{Value: fmt.Sprintf("v%02d", i), Label: fmt.Sprintf("Option %02d", i)}
	}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		val, setVal := matrix.UseState(c, "v00")
		return matrix.Col(matrix.HostProps{},
			ui.TextInput(ui.TextInputProps{FocusID: "before", AutoFocus: true}),
			ui.Select(ui.SelectProps{
				Options: opts, Value: val, FocusID: "sel", TestID: "sel",
				OnChange: func(v string) { *chosen = v; setVal(v) },
			}),
			ui.TextInput(ui.TextInputProps{FocusID: "after"}),
		)
	}, w, hgt)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// The open popup holds keyboard focus (it is the dialog the keys go to), and every way of
// closing it puts focus back on the Select - also when the Select was opened by a click while
// another field had focus.
func TestSelectPopupTakesFocusAndReturnsItToTheSelect(t *testing.T) {
	var chosen string
	h := mountSelectForm(t, 60, 24, 4, &chosen)
	defer h.Close()
	if got := h.Engine().ActiveFocusID(); got != "before" {
		t.Fatalf("test setup: focus starts on %q", got)
	}
	popupFocused := func(when string) {
		t.Helper()
		popup := h.FindByTestID("sel-select-popup")
		if popup == nil {
			t.Fatalf("%s: popup is not open:\n%s", when, h.ScreenText())
		}
		if got := h.Engine().ActiveFocusID(); popup.FocusID == "" || got != popup.FocusID {
			t.Fatalf("%s: focus is on %q, want it on the popup (%q)", when, got, popup.FocusID)
		}
	}
	closedOnSelect := func(when string) {
		t.Helper()
		if h.FindByTestID("sel-select-popup") != nil {
			t.Fatalf("%s: popup still open:\n%s", when, h.ScreenText())
		}
		if got := h.Engine().ActiveFocusID(); got != "sel" {
			t.Fatalf("%s: focus is on %q, want it back on the Select", when, got)
		}
	}

	h.ClickTestID("sel") // focus was on "before"
	popupFocused("opened by click")
	h.Press(term.KeyEscape)
	closedOnSelect("Escape")

	h.Press(term.KeyEnter) // opened from the keyboard
	popupFocused("opened by Enter")
	h.Press(term.KeyDown)
	h.Press(term.KeyEnter)
	if chosen != "v01" {
		t.Fatalf("Enter chose %q, want v01", chosen)
	}
	closedOnSelect("choosing with Enter")

	h.Press(term.KeySpace)
	popupFocused("opened by Space")
	h.Click(1, 20) // the backdrop
	closedOnSelect("backdrop click")

	h.ClickTestID("sel")
	popupFocused("opened by click again")
	if !h.ClickText("Option 03") {
		t.Fatalf("option not found:\n%s", h.ScreenText())
	}
	if chosen != "v03" {
		t.Fatalf("click chose %q, want v03", chosen)
	}
	closedOnSelect("choosing with a click")

	// Tab and Shift+Tab leave the open popup for the field after and before the Select.
	h.Press(term.KeyEnter)
	popupFocused("before Tab")
	h.Press(term.KeyTab)
	if got := h.Engine().ActiveFocusID(); got != "after" || h.FindByTestID("sel-select-popup") != nil {
		t.Fatalf("Tab from the open popup: focus on %q (want \"after\"), popup open: %v", got, h.FindByTestID("sel-select-popup") != nil)
	}
	h.Engine().SetFocus("sel")
	h.Flush()
	h.Press(term.KeyEnter)
	popupFocused("before Shift+Tab")
	h.Press(term.KeyBackTab)
	if got := h.Engine().ActiveFocusID(); got != "before" || h.FindByTestID("sel-select-popup") != nil {
		t.Fatalf("Shift+Tab from the open popup: focus on %q (want \"before\"), popup open: %v", got, h.FindByTestID("sel-select-popup") != nil)
	}

	// Focus taken elsewhere by the application closes the popup and stays where it was put.
	h.Engine().SetFocus("sel")
	h.Flush()
	h.Press(term.KeyEnter)
	popupFocused("before programmatic focus move")
	h.Engine().SetFocus("after")
	h.Flush()
	if got := h.Engine().ActiveFocusID(); got != "after" || h.FindByTestID("sel-select-popup") != nil {
		t.Fatalf("after the application moved focus: focus on %q, popup open: %v", got, h.FindByTestID("sel-select-popup") != nil)
	}
}

// The popup fits a small terminal: inside it in both directions, with the highlighted option
// among the rows shown.
func TestSelectPopupFitsASmallTerminal(t *testing.T) {
	var chosen string
	const w, hgt = 26, 10
	h := mountSelectForm(t, w, hgt, 30, &chosen)
	defer h.Close()
	h.ClickTestID("sel")
	popup := h.FindByTestID("sel-select-popup")
	if popup == nil {
		t.Fatalf("popup did not open:\n%s", h.ScreenText())
	}
	r := popup.Rect
	if r.X < 0 || r.Y < 0 || r.X+r.W > w || r.Y+r.H > hgt {
		t.Fatalf("popup %+v does not fit the %dx%d terminal:\n%s", r, w, hgt, h.ScreenText())
	}
	if rows := strings.Count(h.ScreenText(), "Option "); rows > r.H-4+1 { // +1: the Select's own label
		t.Fatalf("%d option rows on screen for a popup of height %d:\n%s", rows, r.H, h.ScreenText())
	}
	for i := 0; i < 17; i++ {
		h.Press(term.KeyDown)
	}
	if !h.Contains("Option 17") {
		t.Fatalf("the highlighted option (17) is not visible:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter)
	if chosen != "v17" {
		t.Fatalf("Enter chose %q, want v17", chosen)
	}
}

// Inside a Modal, Tab from the open popup moves on within the dialog.
func TestSelectPopupTabStaysInsideEnclosingModal(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			ui.TextInput(ui.TextInputProps{FocusID: "page"}),
			ui.Modal(ui.ModalProps{Open: true, Title: "Settings"},
				ui.Select(ui.SelectProps{
					Options: []ui.SelectOption{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Bravo"}},
					Value:   "a", FocusID: "sel", TestID: "sel",
				}),
				ui.TextInput(ui.TextInputProps{FocusID: "in-dialog"}),
			),
		)
	}, 80, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.ClickTestID("sel")
	if h.FindByTestID("sel-select-popup") == nil {
		t.Fatalf("popup did not open:\n%s", h.ScreenText())
	}
	h.Press(term.KeyTab)
	if got := h.Engine().ActiveFocusID(); got != "in-dialog" {
		t.Fatalf("Tab from a Select popup inside a Modal moved focus to %q, want the dialog's next field", got)
	}
	if h.FindByTestID("sel-select-popup") != nil || !h.Contains("Settings") {
		t.Fatalf("expected the popup closed and the dialog still open:\n%s", h.ScreenText())
	}
}

// A TreeView is one stop in the Tab order, with or without a FocusID of its own, and takes
// the keyboard when focused.
func TestTreeViewIsASingleFocusStop(t *testing.T) {
	for _, id := range []string{"tree", ""} {
		var selected []string
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			sel, setSel := matrix.UseState(c, "a")
			return matrix.Col(matrix.HostProps{},
				ui.TextInput(ui.TextInputProps{FocusID: "first", AutoFocus: true}),
				ui.TreeView(ui.TreeViewProps{
					Items:      []ui.TreeItem{{ID: "a", Label: "Alpha"}, {ID: "b", Label: "Bravo"}, {ID: "c", Label: "Charlie"}},
					SelectedID: sel,
					FocusID:    id,
					Style:      style.Style{Height: style.Cells(5)},
					OnSelect:   func(it ui.TreeItem) { selected = append(selected, it.ID); setSel(it.ID) },
				}),
				ui.TextInput(ui.TextInputProps{FocusID: "last"}),
			)
		}, 40, 14)
		if err != nil {
			t.Fatal(err)
		}
		h.Press(term.KeyTab)
		tree := h.Engine().ActiveFocusID()
		if tree == "first" || tree == "last" || (id != "" && tree != id) {
			t.Fatalf("FocusID %q: Tab from the first field moved focus to %q, want the tree", id, tree)
		}
		h.Press(term.KeyDown)
		if len(selected) != 1 || selected[0] != "b" {
			t.Fatalf("FocusID %q: Down in the focused tree selected %v, want [b]", id, selected)
		}
		h.Press(term.KeyTab)
		if got := h.Engine().ActiveFocusID(); got != "last" {
			t.Fatalf("FocusID %q: Tab from the tree moved focus to %q, want \"last\" (the tree must be a single stop)", id, got)
		}
		h.Press(term.KeyTab)
		if got := h.Engine().ActiveFocusID(); got != "first" {
			t.Fatalf("FocusID %q: the Tab cycle has a stray stop: %q", id, got)
		}
		h.Close()
	}
}

// Only the left button drags a SplitPane's divider.
func TestSplitPaneDividerIgnoresNonLeftButtons(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.SplitPane(ui.SplitPaneProps{
			Direction: style.Row,
			Style:     style.Style{Width: style.Cells(80), Height: style.Cells(20)},
			First:     matrix.Text("first"), Second: matrix.Text("second"),
		})
	}, 80, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	divX := func() int { return h.FindByTestID("split-divider").Rect.X }
	start := divX()
	if start < 10 || start > 60 {
		t.Fatalf("test setup: divider at x=%d", start)
	}
	eng := h.Engine()
	for _, btn := range []term.MouseButton{term.MouseRight, term.MouseMiddle} {
		eng.InjectEvent(term.MouseEvent{X: start, Y: 5, Button: btn, Action: term.MousePress})
		h.Flush()
		eng.InjectEvent(term.MouseEvent{X: start + 15, Y: 5, Button: btn, Action: term.MouseDrag})
		h.Flush()
		eng.InjectEvent(term.MouseEvent{X: start + 15, Y: 5, Button: btn, Action: term.MouseRelease})
		h.Flush()
		if got := divX(); got != start {
			t.Fatalf("dragging with button %v moved the divider from x=%d to x=%d", btn, start, got)
		}
	}
	h.Drag(start, 5, start+15, 5)
	h.Flush()
	if got := divX(); got != start+15 {
		t.Fatalf("dragging with the left button moved the divider to x=%d, want %d", got, start+15)
	}
}

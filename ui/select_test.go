package ui_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func mountSelectForm(t *testing.T, w, hgt, nOpts int, chosen *string) *harness.Harness {
	t.Helper()
	opts := make([]ui.SelectOption, nOpts)
	for i := range opts {
		opts[i] = ui.SelectOption{Value: fmt.Sprintf("v%02d", i), Label: fmt.Sprintf("Option %02d", i)}
	}
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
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

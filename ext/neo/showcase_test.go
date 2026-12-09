package neo_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
)

// The showcase page end to end: theme controls, notifications, dialog and drawer, the tabs,
// the form with its buttons, and the stepper.
func TestShowcaseWalkthrough(t *testing.T) {
	h, err := testutil.New(showcaseRoot, 110, 42)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("matrix-neo") || !h.Contains("Raised +3") {
		t.Fatalf("expected the showcase on the initial screen:\n%s", h.ScreenText())
	}

	// Exercise theme toggle, source rotation, presets, notifications, dialogs, drawers, tabs, and forms.
	h.AdvanceClock(250 * time.Millisecond)
	h.ClickText("Light") // switches to Dark mode
	if !h.Contains("Dark") {
		t.Fatalf("expected Dark mode after toggling Light:\n%s", h.ScreenText())
	}
	h.ClickText("top-left") // cycles light source to top-right
	if !h.Contains("top-right") {
		t.Fatalf("expected top-right source after cycling:\n%s", h.ScreenText())
	}
	h.ClickText("Slate")
	h.ClickText("Notify")
	h.AdvanceClock(650 * time.Millisecond) // toasts fly in over the reference 600ms
	if !h.Contains("OKLCH toast emitted!") {
		t.Fatalf("expected notification toast:\n%s", h.ScreenText())
	}

	// Open DialogConfirm, Tab from Close -> Cancel -> Confirm and activate with Enter.
	h.ClickText("Dialog")
	if !h.Contains("Confirm Morphonic Action") {
		t.Fatalf("expected DialogConfirm open:\n%s", h.ScreenText())
	}
	h.Press(term.KeyTab)
	h.Press(term.KeyTab)
	h.Press(term.KeyEnter)
	h.AdvanceClock(650 * time.Millisecond)
	if !h.Contains("Settings saved.") {
		t.Fatalf("expected DialogConfirm confirmation toast:\n%s", h.ScreenText())
	}

	// Open DialogConfirm again and cancel via Escape.
	h.ClickText("Dialog")
	h.Press(term.KeyEscape)

	// Let notifications expire so TopEnd is clear, then open Drawer and inspect live theme text.
	h.AdvanceClock(5 * time.Second)
	h.ClickText("Drawer")
	h.AdvanceClock(450 * time.Millisecond) // the drawer slides in over the reference 400ms
	if !h.Contains("Neo Inspector") || !h.Contains("ShadowIntensity:") {
		t.Fatalf("expected Drawer open:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)
	h.AdvanceClock(250 * time.Millisecond) // the drawer slides out over the reference 200ms
	if h.Contains("Neo Inspector") {
		t.Fatalf("expected Drawer gone after its exit:\n%s", h.ScreenText())
	}

	h.ClickText("Inputs & Form")
	if !h.Contains("Morphonic Controls") {
		t.Fatalf("expected Forms tab content:\n%s", h.ScreenText())
	}
	h.ClickText("Morphonic Relief")
	h.ClickText("Accept Tokens")
	h.ClickText("Glass")

	// The form's own buttons, which reach it through UseForm: a required field left empty is
	// reported to OnInvalid, the filled-in form goes to OnSubmit, and Reset puts every field
	// back where it started.
	h.ClickText("Submit")
	h.AdvanceClock(650 * time.Millisecond)
	if !h.Contains("Form Invalid") {
		t.Fatalf("expected Submit with an empty required field to report the form invalid:\n%s", h.ScreenText())
	}
	h.AdvanceClock(5 * time.Second) // let the toast expire
	h.ClickText("Ada Lovelace")
	h.Type("Ada")
	h.ClickText("Submit")
	h.AdvanceClock(650 * time.Millisecond)
	if !h.Contains("Form Valid") || h.Contains("Form Invalid") {
		t.Fatalf("expected Submit of the filled-in form to reach OnSubmit:\n%s", h.ScreenText())
	}
	h.ClickText("Reset")
	h.AdvanceClock(650 * time.Millisecond)
	if !h.Contains("Form Reset") || !h.Contains("Ada Lovelace") {
		t.Fatalf("expected Reset to notify and to empty the name field again (placeholder back):\n%s", h.ScreenText())
	}
	h.AdvanceClock(5 * time.Second)

	h.ClickText("Stepper & Collapse")
	if !h.Contains("Palette") {
		t.Fatalf("expected Stepper tab content:\n%s", h.ScreenText())
	}
	h.ClickText("Next")
	if !h.Contains("Directional Bevels") {
		t.Fatalf("expected Lighting step content:\n%s", h.ScreenText())
	}
	h.ClickText("Directional Bevels")
	h.ClickText("Next")
	if !h.Contains("All systems nominal") {
		t.Fatalf("expected Deploy step content:\n%s", h.ScreenText())
	}

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'q', Mod: term.ModCtrl})
}

// TestShowcaseCompactWindowAndRemainingActions drives the showcase in a short (under 40 rows)
// window, where it drops its outer padding to keep the first tab on screen, and exercises the
// actions the main walkthrough leaves out.
func TestShowcaseCompactWindowAndRemainingActions(t *testing.T) {
	h, err := testutil.New(showcaseRoot, 120, 35)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.AdvanceClock(250 * time.Millisecond)

	// Compact layout: the header starts on the first row and the whole first tab still fits.
	if !h.Contains("matrix-neo") || !h.Contains("Raised +3") || !h.Contains("Matrix") || !h.Contains("58%") {
		t.Fatalf("expected the whole first tab on a 120x35 screen:\n%s", h.ScreenText())
	}
	if title := h.FindByText("matrix-neo"); title == nil || title.Rect.Y > 2 {
		t.Fatalf("compact layout should drop the outer top padding, title at %+v", title)
	}

	// The card titles "Raised +3" / "Glass +2" also contain these words: click the exact labels.
	clickExact := func(label string) {
		t.Helper()
		var nodes []*layout.Node
		for _, n := range h.FindAllByText(label) {
			if n.Text == label {
				nodes = append(nodes, n)
			}
		}
		if len(nodes) == 0 || nodes[0].Rect.Empty() {
			t.Fatalf("no text node %q:\n%s", label, h.ScreenText())
		}
		h.Click(nodes[0].Rect.X+nodes[0].Rect.W/2, nodes[0].Rect.Y)
	}

	clickExact("Raised")
	h.AdvanceClock(650 * time.Millisecond)
	if !h.Contains("Floating dual-Gaussian") { // the toast body wraps after this
		t.Fatalf("expected the Raised toast:\n%s", h.ScreenText())
	}
	clickExact("Glass")
	h.AdvanceClock(650 * time.Millisecond)
	if !h.Contains("Translucent OKLCH") {
		t.Fatalf("expected the Glass toast:\n%s", h.ScreenText())
	}
	// Toggle the Pressed demo button off and on again.
	h.ClickText("Pressed")
	h.ClickText("Pressed")
	h.AdvanceClock(5 * time.Second) // let the toasts expire

	// The forms tab still fits and takes input in the compact layout.
	h.ClickText("Inputs & Form")
	if !h.Contains("Morphonic Controls") {
		t.Fatalf("expected Forms tab content:\n%s", h.ScreenText())
	}
	h.ClickText("Ada Lovelace")
	h.Type("Ada")
	if !h.Contains("Ada") || h.Contains("Ada Lovelace") {
		t.Fatalf("expected the typed name to replace the placeholder:\n%s", h.ScreenText())
	}
}

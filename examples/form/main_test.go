package main

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
)

func TestFormDebouncedValidationAndSubmission(t *testing.T) {
	h, err := testutil.New(App, 90, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("INCOMPLETE") || !h.Contains("Name is required") {
		t.Fatalf("expected initial incomplete validation state:\n%s", h.ScreenText())
	}

	// Reject purely numeric name like "1".
	h.Type("1")
	if !h.Contains("Use letters") || !h.Contains("INCOMPLETE") {
		t.Fatalf("expected numeric name '1' to fail validation:\n%s", h.ScreenText())
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'u', Mod: term.ModCtrl})
	h.Type("Ada Lovelace")

	// Tab to email field and verify malformed emails like "@." are rejected after debounce.
	h.Press(term.KeyTab)
	h.Type("@.")
	if !h.Contains("Validating…") {
		t.Fatalf("expected Validating… badge while debounce pending:\n%s", h.ScreenText())
	}
	h.AdvanceClock(260 * time.Millisecond)
	if !h.Contains("INCOMPLETE") || h.Contains("READY") {
		t.Fatalf("expected '@.' email to fail validation after 250ms:\n%s", h.ScreenText())
	}

	// Replace with a valid email.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'u', Mod: term.ModCtrl})
	h.Type("ada@matrix.dev")
	h.AdvanceClock(260 * time.Millisecond)

	if !h.Contains("READY") {
		t.Fatalf("expected form READY after valid debounced email:\n%s", h.ScreenText())
	}
	h.AssertSnapshot(t, "ready")

	// Open Role Select, scroll down to SRE via wheel + Enter, and submit -> modal shows full untruncated text!
	if !h.ClickTestID("field-role") {
		t.Fatal("field-role not found")
	}
	popup := h.FindByTestID("select-popup")
	if popup == nil {
		t.Fatalf("expected select-popup open:\n%s", h.ScreenText())
	}
	h.WheelDown(popup.Rect.X+4, popup.Rect.Y+2)
	h.WheelDown(popup.Rect.X+4, popup.Rect.Y+2)
	h.Press(term.KeyEnter)

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 's', Mod: term.ModCtrl})
	if !h.Contains("Workspace Provisioned") || !h.Contains("Ada Lovelace <ada@matrix.dev>") ||
		!h.Contains("Site Reliability Engineer") || !h.Contains("Alerts: false") {
		t.Fatalf("expected complete untruncated confirmation modal summary:\n%s", h.ScreenText())
	}
}

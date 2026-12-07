package main

import (
	"testing"

	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
)

func TestCounterExample(t *testing.T) {
	h, err := testutil.New(App, 80, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Counter") || !h.Contains("Count: 0") || !h.Contains("Increment") {
		t.Fatalf("unexpected initial counter view:\n%s", h.ScreenText())
	}
	h.AssertSnapshot(t, "initial")

	// Click Increment button twice -> Count: 2.
	if !h.ClickText("Increment") || !h.ClickText("Increment") {
		t.Fatal("Increment button not found")
	}
	if !h.Contains("Count: 2") {
		t.Fatalf("expected Count: 2:\n%s", h.ScreenText())
	}

	// Press Enter on focused button -> Count: 3.
	h.Press(term.KeyEnter)
	if !h.Contains("Count: 3") {
		t.Fatalf("expected Count: 3:\n%s", h.ScreenText())
	}
}

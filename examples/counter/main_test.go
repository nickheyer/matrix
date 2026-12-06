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

	if !h.Contains("Count: 0") || !h.Contains("ZERO") {
		t.Fatalf("unexpected initial counter view:\n%s", h.ScreenText())
	}
	h.AssertSnapshot(t, "initial")

	// Click +1 button twice, then press '+' key once -> Count: 3.
	if !h.ClickTestID("inc-btn") || !h.ClickTestID("inc-btn") {
		t.Fatal("inc-btn not found")
	}
	h.Type("+")
	if !h.Contains("Count: 3") || !h.Contains("POSITIVE") {
		t.Fatalf("expected Count: 3 POSITIVE:\n%s", h.ScreenText())
	}

	// Decrement below zero -> NEGATIVE badge.
	for i := 0; i < 4; i++ {
		h.Press(term.KeyDown)
	}
	if !h.Contains("Count: -1") || !h.Contains("NEGATIVE") {
		t.Fatalf("expected Count: -1 NEGATIVE:\n%s", h.ScreenText())
	}

	// Reset via 'r' shortcut and cycle theme via 't'.
	h.Type("r")
	if !h.Contains("Count: 0") {
		t.Fatalf("expected reset to 0:\n%s", h.ScreenText())
	}
	h.Type("t")
	if h.Engine().Theme().Name == "Tokyo Night" {
		t.Fatalf("expected theme to cycle away from Tokyo Night")
	}
}

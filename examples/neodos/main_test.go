package main

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/testutil"
)

func TestNeodosMatrixRainControlsAndPrompt(t *testing.T) {
	h, err := testutil.NewWithOptions(App, 100, 28, matrix.WithTheme(&style.MatrixNeon))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("NEO-DOS") || !h.Contains("30Hz") || !h.Contains("NEO-DOS // tty0") {
		t.Fatalf("unexpected initial neodos view:\n%s", h.ScreenText())
	}
	h.AssertSnapshot(t, "initial")

	// Advance clock -> rain falls and nested DOS typewriter progresses.
	before := h.ScreenText()
	h.AdvanceClock(1500 * time.Millisecond)
	if h.ScreenText() == before {
		t.Fatal("expected rain simulation to animate over 1500ms")
	}
	if !h.Contains("Wake up, Neo...") {
		t.Fatalf("expected nested DOS prompt to type out message:\n%s", h.ScreenText())
	}

	// Toggle pause with Space.
	h.Type(" ")
	if !h.Contains("PAUSED") {
		t.Fatalf("expected PAUSED badge after Space:\n%s", h.ScreenText())
	}

	// Speed up ('+'), cycle charset ('c') -> ASCII, cycle density ('d') -> DENSE.
	h.Type("+")
	h.Type("c")
	h.Type("d")

	// Glitch pulse ('r') and mouse click on rain viewport both work cleanly.
	h.Type("r")
	vp := h.FindByTestID("viewport-neodos")
	if vp == nil {
		t.Fatal("viewport-neodos not found")
	}
	h.Click(vp.Rect.X+10, vp.Rect.Y+6)

	// Toggle nested DOS prompt off with 'm' and trigger figure-8 pointer sweep with 'x'.
	h.Type("m")
	if h.Contains("NEO-DOS // tty0") {
		t.Fatalf("expected nested DOS prompt hidden after 'm':\n%s", h.ScreenText())
	}
	h.Type(" ") // resume rain for sweep
	h.Type("x")
	h.AdvanceClock(250 * time.Millisecond)
	if !h.Contains("◈") {
		t.Fatalf("expected figure-8 sweep pointer glyph '◈' visible:\n%s", h.ScreenText())
	}
	h.AdvanceClock(1200 * time.Millisecond)
}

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

// These tests pin widget-visible behaviour whose root cause was in runtime/: how the engine
// sequences discrete input events and how it reports the pointer entering and leaving nodes.

// Every event of one input read (a CJK IME commit, a paste without bracketed paste, key
// auto-repeat) must be handled against the state its predecessor left behind, as React does by
// flushing discrete events synchronously. Without a commit between them every key handler sees
// the props/state of the same render: a controlled TextInput computes every insertion from the
// same Value and only the last character survives.
func TestRuntimeKeyBurstLosesControlledInput(t *testing.T) {
	h, val := mountTextInput(t, "", 40, false)
	defer h.Close()
	for _, r := range "日本語" { // one IME commit = one read() = one burst
		h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyRune, Rune: r})
	}
	h.Flush()
	if *val != "日本語" {
		t.Fatalf("burst of 3 key events produced %q, want %q", *val, "日本語")
	}
}

// Same root cause, list navigation: two Down presses in one burst move the selection once.
func TestRuntimeKeyBurstLosesListNavigation(t *testing.T) {
	pr := &listProbe{}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node { return probeList(pr, "list", true) }, 40, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyDown})
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyDown})
	h.Flush()
	if pr.selected != 2 {
		t.Fatalf("two Down events in one burst selected %d, want 2", pr.selected)
	}
}

// OnMouseLeave / OnMouseEnter follow DOM mouseleave / mouseenter: they do not bubble, and an
// ancestor containing both the old and the new target gets neither, because the pointer never
// left it. Bubbling them through every ancestor made a Tooltip whose trigger has padding hide
// and restart its delay when the pointer moved from the trigger's text onto its padding.
func TestRuntimeMouseLeaveBubblesThroughCommonAncestors(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Box(matrix.HostProps{Style: style.Style{Padding: style.Pad(6)}},
			ui.Tooltip(ui.TooltipProps{Text: "Helpful tip", TestID: "tip", Delay: 100 * time.Millisecond},
				matrix.Box(matrix.HostProps{Style: style.Style{Padding: style.PadXY(3, 1)}}, matrix.Text("TRIGGER"))))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	trig := h.FindByText("TRIGGER")
	h.Hover(trig.Rect.X+1, trig.Rect.Y)
	h.AdvanceClock(200 * time.Millisecond)
	if h.FindByTestID("tip") == nil {
		t.Fatalf("tooltip not shown after delay")
	}
	h.Hover(trig.Rect.X-2, trig.Rect.Y) // the trigger's own padding, still inside the Tooltip
	if h.FindByTestID("tip") == nil {
		t.Fatalf("tooltip hid while the pointer stayed inside its trigger:\n%s", h.ScreenText())
	}
}

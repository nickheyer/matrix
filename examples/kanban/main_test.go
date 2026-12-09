package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
)

func TestKanbanChordsDragDropScrollModalResponsiveAndHelp(t *testing.T) {
	h, err := testutil.New(App, 120, 28)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Backlog (3)") || !h.Contains("In Progress (2)") || !h.Contains("Done (2)") {
		t.Fatalf("expected 3-column Kanban board:\n%s", h.ScreenText())
	}
	if h.Contains("WIDE") || h.Contains("Drag cards across columns") {
		t.Fatalf("expected redundant header/status chrome removed:\n%s", h.ScreenText())
	}
	h.AssertSnapshot(t, "wide")

	// Press near the right edge of card #1 and drag mid-flight to verify the floating ghost
	// matches the exact card size and stays anchored 1:1 under the grabbed pointer location!
	card1 := h.FindByTestID("card-1")
	doneCol := h.FindByTestID("col-done")
	if card1 == nil || doneCol == nil {
		t.Fatalf("expected card-1 and col-done nodes")
	}
	grabOffX := card1.Rect.W - 4
	dragToX := doneCol.Rect.X + doneCol.Rect.W - 4
	dragToY := doneCol.Rect.Y + 15
	h.Engine().InjectEvent(term.MouseEvent{X: card1.Rect.X + grabOffX, Y: card1.Rect.Y + 1, Button: term.MouseLeft, Action: term.MousePress})
	h.Flush()
	h.Engine().InjectEvent(term.MouseEvent{X: dragToX, Y: dragToY, Button: term.MouseLeft, Action: term.MouseDrag})
	h.Flush()
	if !h.Contains("DRAGGING") || !h.Contains("Drop here") || !h.Contains("⠿ CSS Grid track solver") || !h.Contains("→ Done") {
		t.Fatalf("expected live drag ghost and drop indicator mid-drag:\n%s", h.ScreenText())
	}
	ghost := h.FindByTestID("drag-ghost")
	if ghost == nil || ghost.Rect.W != card1.Rect.W || ghost.Rect.H != card1.Rect.H {
		t.Fatalf("expected drag-ghost dimensions (%dx%d) to match picked-up card (%dx%d), got %+v",
			card1.Rect.W, card1.Rect.H, card1.Rect.W, card1.Rect.H, ghost)
	}
	if !ghost.Rect.Contains(dragToX, dragToY) {
		t.Fatalf("expected drag-ghost %+v to stay locked under pointer (%d,%d)", ghost.Rect, dragToX, dragToY)
	}
	// Release pointer to snap card into Done!
	h.Engine().InjectEvent(term.MouseEvent{X: dragToX, Y: dragToY, Button: term.MouseLeft, Action: term.MouseRelease})
	h.Flush()
	if !h.Contains("Backlog (2)") || !h.Contains("Card Moved") {
		t.Fatalf("expected drag-and-drop to move card-1 from Backlog into Done:\n%s", h.ScreenText())
	}
	// Advance deterministic clock so toast auto-dismisses cleanly, revealing Done (3)!
	h.AdvanceClock(2600 * time.Millisecond)
	if !h.Contains("Done (3)") {
		t.Fatalf("expected Done (3) after toast auto-dismiss:\n%s", h.ScreenText())
	}

	// Move selected card left from Done -> In Progress via Shift+H ("H").
	h.Type("H")
	h.AdvanceClock(2600 * time.Millisecond)
	if !h.Contains("In Progress (3)") || !h.Contains("Done (2)") {
		t.Fatalf("expected Shift+H to move card to In Progress:\n%s", h.ScreenText())
	}

	// Open Command Palette via portable ':' alias (works even inside VS Code where Ctrl+K is intercepted!).
	h.Type(":")
	if !h.Contains("Command Palette") {
		t.Fatalf("expected ':' fallback to open Command Palette:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)

	// Add enough cards to In Progress to overflow a short viewport and verify per-column scrolling!
	for i := 1; i <= 4; i++ {
		h.Type("n")
		h.Type(fmt.Sprintf("Overflow Card %d", i))
		h.Press(term.KeyEnter)
		h.AdvanceClock(2600 * time.Millisecond)
	}
	if !h.Contains("In Progress (7)") || !h.Contains("Overflow Card 4") {
		t.Fatalf("expected newly added card scrolled into view:\n%s", h.ScreenText())
	}
	sb := h.FindByTestID("col-progress-scrollbar")
	if sb == nil || sb.Rect.Empty() {
		t.Fatalf("expected vertical scrollbar on overflowing In Progress column:\n%s", h.ScreenText())
	}

	// "gg" jumps and scrolls back to top card ("Declarative keymap chords"); "G" scrolls back to bottom ("Overflow Card 4").
	h.Type("gg")
	if !h.Contains("Declarative keymap chords") {
		t.Fatalf("expected 'gg' to scroll back to top card:\n%s", h.ScreenText())
	}
	progCol := h.FindByTestID("col-progress")
	for i := 0; i < 10; i++ {
		h.WheelDown(progCol.Rect.X+6, progCol.Rect.Y+4)
	}
	if !h.Contains("Overflow Card 4") {
		t.Fatalf("expected mouse wheel down on column to reveal bottom card:\n%s", h.ScreenText())
	}

	// Open '?' HelpModal generated directly from keymap.
	h.Type("?")
	if !h.Contains("Keyboard Shortcuts") || !h.Contains("Move Card Right") {
		t.Fatalf("expected HelpModal:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)

	// Resize below 96 columns -> UseMediaQuery switches to compact tabbed single-column layout.
	h.Resize(76, 24)
	if h.FindByTestID("col-done") != nil || !h.Contains("In Progress (7)") {
		t.Fatalf("expected compact single-column layout at 76 cols:\n%s", h.ScreenText())
	}
}

func TestKanbanContextMenuVirtualTableProAndActivityPreservation(t *testing.T) {
	// Run under StrictMode to verify double-render & effect remount safety end-to-end.
	h, err := testutil.NewWithOptions(App, 120, 28, matrix.WithStrictMode())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// 1. Right-click card-1 -> ContextMenu -> "Move Right" moves card-1 from Backlog to In Progress!
	card1 := h.FindByTestID("card-1")
	if card1 == nil {
		t.Fatal("expected card-1")
	}
	h.Engine().InjectEvent(term.MouseEvent{X: card1.Rect.X + 2, Y: card1.Rect.Y + 1, Button: term.MouseRight, Action: term.MousePress})
	h.Flush()
	if !h.Contains("Move Right") || !h.Contains("Archive Card") {
		t.Fatalf("expected card ContextMenu:\n%s", h.ScreenText())
	}
	// First selectable item is "Move Right" because "Move Left" is disabled in Backlog!
	h.Press(term.KeyEnter)
	h.AdvanceClock(2600 * time.Millisecond)
	if !h.Contains("Backlog (2)") || !h.Contains("In Progress (3)") {
		t.Fatalf("expected ContextMenu Move Right to shift card-1 to In Progress:\n%s", h.ScreenText())
	}

	// 2. Press 'v' to switch to VirtualTable Pro view (preserved via matrix.Activity).
	h.Type("v")
	if !h.Contains("Kanban DataGrid Pro") || !h.Contains("CSS Grid track solver") {
		t.Fatalf("expected Kanban DataGrid Pro view:\n%s", h.ScreenText())
	}

	// Resize the Title column wider via mouse drag on its grip.
	grip := h.FindByTestID("kanban-table-col-resize-title")
	if grip == nil {
		t.Fatal("expected kanban-table-col-resize-title grip in Kanban DataGrid Pro")
	}
	origX := grip.Rect.X
	h.Drag(origX, grip.Rect.Y, origX+6, grip.Rect.Y)
	gripAfter := h.FindByTestID("kanban-table-col-resize-title")
	if gripAfter == nil || gripAfter.Rect.X != origX+6 {
		t.Fatalf("expected title column resized +6 cells from %d, got %+v", origX, gripAfter)
	}

	// Focus table, navigate to Title column (Right once from pinned ID), press F2, edit inline, Enter!
	h.ClickTestID("kanban-table")
	h.Press(term.KeyRight)
	h.Press(term.KeyF2)
	h.Type(" [v0.5]")
	h.Press(term.KeyEnter)
	h.AdvanceClock(2600 * time.Millisecond)

	// Switch back to Board ('v') -> edited title must be reflected live on the Kanban card!
	h.Type("v")
	if !h.Contains("[v0.5]") {
		t.Fatalf("expected inline table edit synced to Kanban board:\n%s", h.ScreenText())
	}

	// Switch back to Table ('v') -> matrix.Activity must have preserved the +6 resized Title column width!
	h.Type("v")
	gripPreserved := h.FindByTestID("kanban-table-col-resize-title")
	if gripPreserved == nil || gripPreserved.Rect.X != origX+6 {
		t.Fatalf("expected Activity to preserve resized column width (%d), got %+v", origX+6, gripPreserved)
	}
}

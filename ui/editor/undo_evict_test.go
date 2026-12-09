package editor

import (
	"fmt"
	"testing"
	"time"
)

// Once the undo history is full, each new group pushes the oldest out - out of the backing
// array too, not just out of the slice's window onto it, where its strings (the text a large
// deletion removed, say) would stay reachable until the array is next reallocated.
func TestUndoHistoryEvictionReleasesOldGroups(t *testing.T) {
	doc := NewDocument("")
	now := time.Unix(0, 0)
	doc.nowFn = func() time.Time { now = now.Add(time.Minute); return now } // never coalesce
	edit := func(i int) {
		doc.SetCursor(doc.Len())
		doc.Insert(fmt.Sprintf("<%d>", i))
	}
	for i := 0; i < maxUndoGroups; i++ {
		edit(i)
	}
	if len(doc.undoStack) != maxUndoGroups {
		t.Fatalf("history holds %d groups, want %d", len(doc.undoStack), maxUndoGroups)
	}

	for i := maxUndoGroups; i < 3*maxUndoGroups+7; i++ {
		edit(i)
		if len(doc.undoStack) != maxUndoGroups {
			t.Fatalf("after edit %d the history holds %d groups", i, len(doc.undoStack))
		}
	}
	// The oldest group still held is the one of edit N-maxUndoGroups, and nothing lies beyond
	// the live groups in the backing array.
	total := 3*maxUndoGroups + 7
	if got, want := doc.undoStack[0].ops[0].inserted, fmt.Sprintf("<%d>", total-maxUndoGroups); got != want {
		t.Fatalf("oldest retained group inserted %q, want %q", got, want)
	}
	for i, g := range doc.undoStack[len(doc.undoStack):cap(doc.undoStack)] {
		if g.ops != nil || g.beforeCursors != nil || g.afterCursors != nil {
			t.Fatalf("slot %d past the end of the history still holds a group", i)
		}
	}
	// The window sits at the start of its array: evicted groups were moved out, not skipped.
	if c := cap(doc.undoStack); c > 2*maxUndoGroups+1 {
		t.Fatalf("history array has grown to %d slots for %d groups", c, maxUndoGroups)
	}
	before := &doc.undoStack[0]
	for i := 0; i < 10; i++ {
		edit(total + i)
	}
	if cap(doc.undoStack) > maxUndoGroups && &doc.undoStack[0] != before {
		t.Fatalf("the history's window keeps sliding forward over its backing array: evicted groups stay pinned in front of it")
	}

	// Undo and redo still walk the whole retained history.
	undone := 0
	for doc.Undo() {
		undone++
	}
	if undone != maxUndoGroups {
		t.Fatalf("undid %d groups, want %d", undone, maxUndoGroups)
	}
	for _, g := range doc.undoStack[:cap(doc.undoStack)] {
		if g.ops != nil {
			t.Fatalf("a group popped by Undo is still held by the undo stack's array")
		}
	}
	redone := 0
	for doc.Redo() {
		redone++
	}
	if redone != maxUndoGroups {
		t.Fatalf("redid %d groups, want %d", redone, maxUndoGroups)
	}
}

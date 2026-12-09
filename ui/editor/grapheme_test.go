package editor_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/ui/editor"
	"github.com/rivo/uniseg"
)

// Regional indicators pair up from the start of their run, so the cluster boundaries near the end of
// a long run depend on its total length. Left/Backspace from the end of a run with an odd number of
// indicators must step over (or delete) only the final, unpaired indicator, never split a flag.
func TestLeftAndBackspaceAtEndOfLongRegionalIndicatorRun(t *testing.T) {
	for _, n := range []int{3, 257, 301} {
		text := "x" + strings.Repeat("\U0001F1FA", n)
		want := 0 // start of the final cluster according to UAX #29
		g := uniseg.NewGraphemes(text)
		for g.Next() {
			if s, e := g.Positions(); e == len(text) {
				want = s
			}
		}

		doc := editor.NewDocument(text)
		doc.SetCursor(len(text))
		doc.Move(editor.MoveLeft, false, false, 1)
		if got := doc.PrimaryCursor().Active; got != want {
			t.Errorf("n=%d: Left from the end -> byte %d, want %d (start of the last cluster)", n, got, want)
		}

		doc = editor.NewDocument(text)
		doc.SetCursor(len(text))
		doc.Backspace(false)
		if got := doc.Text(); got != text[:want] {
			t.Errorf("n=%d: Backspace at the end removed %d bytes, want %d", n, len(text)-len(got), len(text)-want)
		}
	}
}

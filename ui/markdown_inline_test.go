package ui

import (
	"math"
	"testing"

	"github.com/nickheyer/matrix/term"
)

// The natural width worked out from the words is the width of the paragraph laid out on one
// line - what wrapping it at an unlimited width gives.
func TestMarkdownNaturalWidthMatchesUnwrappedLine(t *testing.T) {
	for _, line := range []string{
		"plain **bold** plain",
		"**all bold**",
		"  leading and   multiple    spaces **  inside bold  ** end  ",
		"wo**rd**s split in**side** a word",
		"日本語 **太字** テキスト and ascii",
		"tab\tseparated\t**bold\tpart**",
		"**a**",
		"** **",
		"",
		"one",
	} {
		runs := parseInlineBold(line)
		words := splitStyledWords(runs)
		want := 0
		unwrapped := wrapStyledRuns(runs, math.MaxInt32)
		if len(unwrapped) > 1 {
			t.Fatalf("%q: wrapped into %d lines at unlimited width", line, len(unwrapped))
		}
		for _, ln := range unwrapped {
			for _, pc := range ln {
				want += term.StringWidth(pc.text)
			}
		}
		if got := naturalWidth(words); got != want {
			t.Errorf("%q: natural width %d, the unwrapped line is %d wide", line, got, want)
		}
		// Wrapping the words is wrapping the runs.
		for _, w := range []int{1, 3, 7, 20} {
			a, b := wrapStyledWords(words, w), wrapStyledRuns(runs, w)
			if len(a) != len(b) {
				t.Errorf("%q at %d: %d lines from words, %d from runs", line, w, len(a), len(b))
			}
		}
	}
	if wrapStyledWords(splitStyledWords(parseInlineBold("a **b**")), 0) != nil {
		t.Errorf("lines without a known width")
	}
}

package ui

import (
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/term"
)

// allocatedBytes reports how many bytes fn allocates.
func allocatedBytes(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// Word-wrapping a paragraph that contains **bold** (done at every render to measure its natural
// width, with an unbounded line) must cost time and memory linear in the paragraph, not
// quadratic: a long single-line paragraph is ordinary input (a pasted log line, a generated
// README), and a quadratic wrap freezes the UI goroutine for seconds.
func TestMarkdownInlineWrapIsLinearInParagraphLength(t *testing.T) {
	for name, src := range map[string]string{
		"many words":           "**bold** " + strings.Repeat("word ", 20000),
		"one long merged word": "a" + strings.Repeat("****b", 20000),
	} {
		t.Run(name, func(t *testing.T) {
			runs := parseInlineBold(src)
			var lines [][]mdRun
			got := allocatedBytes(func() { lines = wrapStyledRuns(runs, 1<<31-1) })
			if limit := uint64(64 * len(src)); got > limit {
				t.Fatalf("wrapping a %d-byte paragraph allocated %d bytes (limit %d): quadratic string building", len(src), got, limit)
			}
			var sb strings.Builder
			for _, ln := range lines {
				sb.WriteString(runsText(ln))
			}
			if want := strings.Join(strings.Fields(strings.ReplaceAll(src, "**", "")), " "); sb.String() != want {
				t.Fatalf("wrapped text differs from the source (len %d vs %d)", sb.Len(), len(want))
			}
		})
	}
}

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

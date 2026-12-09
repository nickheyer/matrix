package ui

import (
	"runtime"
	"strings"
	"testing"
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

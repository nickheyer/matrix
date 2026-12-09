package editor

import (
	"strings"
	"testing"
)

func outdentManyCursorsDoc(lines int) *Document {
	d := NewDocument(strings.Repeat("        indented line of text\n", lines))
	d.Cursors = d.Cursors[:0]
	off := 0
	for i := 0; i < lines; i++ {
		d.Cursors = append(d.Cursors, Selection{Anchor: off + 10, Active: off + 10})
		off += len("        indented line of text\n")
	}
	return d
}

// Outdent with a caret on each of many lines (column selection, select-all-occurrences).
func BenchmarkOutdentManyCursors(b *testing.B) {
	const lines = 20000
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		d := outdentManyCursorsDoc(lines)
		b.StartTimer()
		d.Outdent()
	}
}

// The fast path must place every caret and selection edge exactly where the straightforward
// per-removal adjustment does.
func TestOutdentCursorAdjustmentMatchesReference(t *testing.T) {
	texts := []string{
		"    a\n\tb\n  c\nd\n        e\n\n   \n\t\tf",
		"x\n    y\n    z",
		"\t\n\t\n  \n",
	}
	for _, text := range texts {
		for start := 0; start <= len(text); start++ {
			for end := start; end <= len(text); end += 3 {
				d := NewDocument(text)
				d.Cursors = []Selection{{Anchor: start, Active: end}}
				if start%2 == 1 {
					d.Cursors = []Selection{{Anchor: end, Active: start}}
				}
				// Reference: recompute from the line structure.
				ref := NewDocument(text)
				ref.Cursors = cloneSelections(d.Cursors)
				lines := ref.selectedLines()
				type rm struct{ off, n int }
				var rms []rm
				for i := len(lines) - 1; i >= 0; i-- {
					ls, le := ref.pt.LineBounds(lines[i])
					txt := ref.pt.Slice(ls, le)
					n := 0
					if strings.HasPrefix(txt, "\t") {
						n = 1
					} else {
						for n < max(1, ref.TabSize) && n < len(txt) && txt[n] == ' ' {
							n++
						}
					}
					if n > 0 {
						rms = append(rms, rm{ls, n})
					}
				}
				want := cloneSelections(d.Cursors)
				for i := range want {
					for _, r := range rms {
						want[i].Anchor = adjustOffsetAfterDelete(want[i].Anchor, r.off, r.n)
						want[i].Active = adjustOffsetAfterDelete(want[i].Active, r.off, r.n)
					}
				}
				d.Outdent()
				if len(d.Cursors) != 1 || d.Cursors[0] != want[0] {
					t.Fatalf("text %q selection %d..%d: cursors %+v, want %+v", text, start, end, d.Cursors, want)
				}
			}
		}
	}
}

// adjustOffsetAfterDelete is the reference: where off ends up after delLen bytes at delStart
// were deleted.
func adjustOffsetAfterDelete(off, delStart, delLen int) int {
	if off <= delStart {
		return off
	}
	if off <= delStart+delLen {
		return delStart
	}
	return off - delLen
}

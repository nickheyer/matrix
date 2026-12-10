package editor

import (
	"fmt"
	"math/rand"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rivo/uniseg"
)

// Regex replacements must be expanded against the match in its original context. Re-running the
// regex on the isolated matched substring changes the meaning of \b / \B / alternations.
func TestRegexReplaceUsesMatchContext(t *testing.T) {
	doc := NewDocument("foo")
	q := SearchQuery{Pattern: `\Bo`, Regex: true, CaseSensitive: true}
	if n, err := ReplaceAll(doc, q, "X"); err != nil || n != 2 {
		t.Fatalf("ReplaceAll = %d, %v", n, err)
	}
	if got := doc.Text(); got != "fXX" {
		t.Fatalf(`ReplaceAll(\Bo -> X) on "foo" = %q, want "fXX"`, got)
	}

	doc2 := NewDocument("foox")
	q2 := SearchQuery{Pattern: `(foo)\B|(f)`, Regex: true, CaseSensitive: true}
	ms, _ := FindAll(doc2, q2)
	if len(ms) != 1 || ms[0].End != 3 {
		t.Fatalf("FindAll = %+v", ms)
	}
	if err := ReplaceMatch(doc2, q2, ms[0], "[$1]"); err != nil {
		t.Fatal(err)
	}
	if got := doc2.Text(); got != "[foo]x" {
		t.Fatalf("ReplaceMatch = %q, want %q", got, "[foo]x")
	}

	// Cross-line (full-document) regex path.
	doc3 := NewDocument("ab\ncd")
	q3 := SearchQuery{Pattern: `b\n(c)\B`, Regex: true, CaseSensitive: true}
	if n, err := ReplaceAll(doc3, q3, "<$1>"); err != nil || n != 1 {
		t.Fatalf("ReplaceAll multi-line = %d, %v", n, err)
	}
	if got := doc3.Text(); got != "a<c>d" {
		t.Fatalf("multi-line ReplaceAll = %q, want %q", got, "a<c>d")
	}
}

// ReplaceMatch must refuse a match that no longer describes the document (stale offsets after an
// edit) instead of overwriting unrelated text.
func TestReplaceMatchRejectsStaleMatch(t *testing.T) {
	doc := NewDocument("foo foo foo")
	q := SearchQuery{Pattern: "foo", CaseSensitive: true}
	ms, _ := FindAll(doc, q)
	if err := ReplaceMatch(doc, q, ms[0], "barbaz"); err != nil {
		t.Fatal(err)
	}
	// ms[2] still says [8,11), which now covers "o f" of "barbaz foo foo".
	if err := ReplaceMatch(doc, q, ms[2], "barbaz"); err == nil {
		t.Fatalf("stale match accepted; document now %q", doc.Text())
	}
	if got := doc.Text(); got != "barbaz foo foo" {
		t.Fatalf("stale ReplaceMatch corrupted the document: %q", got)
	}
}

// Ctrl+D after wrapping around must keep adding the remaining unselected occurrences.
func TestSelectNextOccurrenceFindsAllAfterWrap(t *testing.T) {
	doc := NewDocument("foo foo foo foo")
	doc.SetCursor(9) // inside the third "foo"
	for i := 0; i < 4; i++ {
		doc.SelectNextOccurrence()
	}
	if len(doc.Cursors) != 4 {
		t.Fatalf("expected all 4 occurrences selected after wrap-around, got %d: %+v", len(doc.Cursors), doc.Cursors)
	}
	if doc.SelectNextOccurrence() {
		t.Fatal("SelectNextOccurrence reported progress with every occurrence already selected")
	}
	// Overlapping candidates ("aa" inside "aaa") must not be merged into a bigger selection.
	d2 := NewDocument("aaa aa")
	d2.SetSelection(4, 6)
	d2.SelectNextOccurrence()
	for _, c := range d2.Cursors {
		if c.Len() != 2 {
			t.Fatalf("selection grew beyond the needle: %+v", d2.Cursors)
		}
	}
}

func buildLines(n int, line string) string {
	var sb strings.Builder
	sb.Grow(n * (len(line) + 1))
	for i := 0; i < n; i++ {
		sb.WriteString(line)
		sb.WriteByte('\n')
	}
	return sb.String()
}

// Indenting a large selection must be ~linear in the number of selected lines.
func BenchmarkIndentSelectAll(b *testing.B) {
	for _, n := range []int{2_000, 8_000, 32_000} {
		b.Run("lines="+strconv.Itoa(n), func(b *testing.B) {
			src := buildLines(n, "line of code")
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				doc := NewDocument(src)
				doc.SelectAll()
				b.StartTimer()
				doc.Indent()
			}
		})
	}
}

// Match positions must be computed incrementally: many matches on one long line must not re-count
// the line prefix for every match (O(matches x line length)).
func BenchmarkFindAllManyMatchesOnLongLine(b *testing.B) {
	for _, n := range []int{10_000, 40_000} {
		doc := NewDocument(strings.Repeat("ab ", n)) // one line, n matches
		for _, q := range []SearchQuery{
			{Pattern: "ab", CaseSensitive: true},                // literal fast path
			{Pattern: "AB", CaseSensitive: false},               // regex line-by-line path
			{Pattern: `ab\s`, Regex: true, CaseSensitive: true}, // full-document path
		} {
			b.Run("n="+strconv.Itoa(n)+"/"+q.Pattern, func(b *testing.B) {
				for b.Loop() {
					if ms, _ := FindAll(doc, q); len(ms) < n-1 {
						b.Fatalf("found %d matches", len(ms))
					}
				}
			})
		}
	}
}

func TestSelectNextOccurrenceSingleAndMultiLineAndLowAllocs(t *testing.T) {
	// 1. Forward across lines + cross-line wrap + same-line wrap before lastEnd.
	doc := NewDocument("foo bar foo\nmid foo\ntail")
	startSameLine := len("foo bar ")
	doc.SetSelection(startSameLine, startSameLine+3) // second "foo" on line 0
	if !doc.SelectNextOccurrence() {
		t.Fatal("expected match on line 1")
	}
	if len(doc.Cursors) != 2 || doc.Cursors[1].Start() != len("foo bar foo\nmid ") {
		t.Fatalf("unexpected second cursor: %+v", doc.Cursors)
	}
	// Wrap around to line 0 index 0 (same line as Cursors[0], before startSameLine).
	if !doc.SelectNextOccurrence() {
		t.Fatal("expected wrap-around match at offset 0 on line 0")
	}
	if len(doc.Cursors) != 3 || doc.Cursors[0].Start() != 0 {
		t.Fatalf("expected wrapped occurrence at offset 0, got %+v", doc.Cursors)
	}
	// No non-overlapping fourth match left.
	if doc.SelectNextOccurrence() {
		t.Fatalf("unexpected 4th occurrence: %+v", doc.Cursors)
	}

	// 2. Overlapping needle ("aa" in "aaaa").
	ov := NewDocument("aaaa")
	ov.SetSelection(1, 3) // middle "aa"
	if ov.SelectNextOccurrence() {
		t.Fatalf("expected no non-overlapping match for \"aa\" around [1,3), got %+v", ov.Cursors)
	}
	ov2 := NewDocument("aaaa")
	ov2.SetSelection(0, 2)
	if !ov2.SelectNextOccurrence() || len(ov2.Cursors) != 2 || ov2.Cursors[1] != (Selection{Anchor: 2, Active: 4}) {
		t.Fatalf("expected non-overlapping second \"aa\" at [2,4), got %+v", ov2.Cursors)
	}

	// 3. Multi-line needle still wraps properly.
	ml := NewDocument("a\nb\n---\na\nb\nend")
	ml.SetSelection(len("a\nb\n---\n"), len("a\nb\n---\na\nb"))
	if !ml.SelectNextOccurrence() || len(ml.Cursors) != 2 || ml.Cursors[0] != (Selection{Anchor: 0, Active: 3}) {
		t.Fatalf("multi-line SelectNextOccurrence failed: %+v", ml.Cursors)
	}

	// 4. Large document check: single-line Ctrl+D stops at the first match without materializing the 1MB tail.
	nearText := "needle one\nfiller a\nfiller b\nneedle two\n" + strings.Repeat("padding tail line\n", 60_000)
	nearDoc := NewDocument(nearText)
	if nearDoc.Len() < 1<<20 {
		t.Fatalf("expected >1MB doc, got %d", nearDoc.Len())
	}
	mAllocs := testing.AllocsPerRun(10, func() {
		nearDoc.SetSelection(0, len("needle"))
		if !nearDoc.SelectNextOccurrence() {
			t.Fatal("expected nearby needle match")
		}
	})
	if mAllocs > 25 {
		t.Fatalf("near SelectNextOccurrence did %.0f allocs (should stop without scanning/copying 1MB tail)", mAllocs)
	}
}

// clusterBoundaries returns every grapheme cluster boundary of s (UAX #29), including 0 and len(s).
func clusterBoundaries(s string) []int {
	out := []int{0}
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		_, e := g.Positions()
		out = append(out, e)
	}
	return out
}

type byteRange struct{ start, end int }

// applyRanges replaces the sorted, non-overlapping ranges rs of s with repl[i].
func applyRanges(s string, rs []byteRange, repl func(i int) string) string {
	var sb strings.Builder
	prev := 0
	for i, r := range rs {
		sb.WriteString(s[prev:r.start])
		sb.WriteString(repl(i))
		prev = r.end
	}
	sb.WriteString(s[prev:])
	return sb.String()
}

// deletionModel is what Backspace / Delete (by cluster) must do: remove every selection, or the
// cluster before / after each caret, merging ranges that touch.
func deletionModel(text string, cursors []Selection, forward bool) string {
	b := clusterBoundaries(text)
	var rs []byteRange
	for _, c := range cursors {
		switch {
		case !c.Empty():
			rs = append(rs, byteRange{c.Start(), c.End()})
		case !forward && c.Active > 0:
			rs = append(rs, byteRange{b[sort.SearchInts(b, c.Active)-1], c.Active})
		case forward && c.Active < len(text):
			rs = append(rs, byteRange{c.Active, b[sort.SearchInts(b, c.Active+1)]})
		}
	}
	slices.SortFunc(rs, func(x, y byteRange) int { return x.start - y.start })
	var merged []byteRange
	for _, r := range rs {
		if n := len(merged); n > 0 && r.start <= merged[n-1].end {
			merged[n-1].end = max(merged[n-1].end, r.end)
			continue
		}
		merged = append(merged, r)
	}
	return applyRanges(text, merged, func(int) string { return "" })
}

// Random multi-cursor edit sequences over text with CRLF, combining marks, ZWJ emoji, flags, CJK and
// tabs: typing and cluster deletion match a plain string model, carets moved by Move stay on
// cluster boundaries, and every Undo / Redo restores exactly the text and cursors of its step
// (including typing coalesced into one step).
func TestDocumentRandomEditsMatchModelAndUndoExactly(t *testing.T) {
	pieces := []string{"ab", "\r\n", "é", "👨‍👩‍👧", "世界", "\t", " ", "\n", "x", "foo", "🇺🇸", "\r"}
	typed := []string{"q", "Z", "\r\n", "é", "👍🏽", "日", "\t", "a\nb", "foo", "é", "́"}
	type state struct {
		text    string
		cursors []Selection
	}
	type step struct{ before, after state }
	for seed := int64(1); seed <= 150; seed++ {
		rng := rand.New(rand.NewSource(seed))
		var sb strings.Builder
		for i := rng.Intn(12); i > 0; i-- {
			sb.WriteString(pieces[rng.Intn(len(pieces))])
		}
		now := time.Unix(0, 0)
		d := NewDocument(sb.String())
		d.nowFn = func() time.Time { return now }
		var undo, redo []step
		var ops []string
		fail := func(format string, a ...any) {
			t.Helper()
			t.Fatalf("seed %d, last ops %v: %s", seed, ops[max(0, len(ops)-10):], fmt.Sprintf(format, a...))
		}
		for range 150 {
			now = now.Add(time.Duration(rng.Intn(700)) * time.Millisecond) // some typing coalesces
			before := state{d.Text(), cloneSelections(d.Cursors)}
			bounds := clusterBoundaries(before.text)
			undoLen := len(d.undoStack)
			topOps := 0
			if undoLen > 0 {
				topOps = len(d.undoStack[undoLen-1].ops)
			}
			want, moved := "", false
			checkText := false
			switch op := rng.Intn(19); op {
			case 0, 1, 2:
				s := typed[rng.Intn(len(typed))]
				ops = append(ops, fmt.Sprintf("Insert(%q)", s))
				rs := make([]byteRange, len(d.Cursors))
				for i, c := range d.Cursors {
					rs[i] = byteRange{c.Start(), c.End()}
				}
				want, checkText = applyRanges(before.text, rs, func(int) string { return normalizeLineEndings(s) }), true
				d.Insert(s)
			case 3, 4:
				ops = append(ops, fmt.Sprintf("Delete(forward=%v)", op == 4))
				want, checkText = deletionModel(before.text, d.Cursors, op == 4), true
				if op == 4 {
					d.DeleteForward(false)
				} else {
					d.Backspace(false)
				}
			case 5:
				ops = append(ops, "DeleteWord")
				if rng.Intn(2) == 0 {
					d.Backspace(true)
				} else {
					d.DeleteForward(true)
				}
			case 6:
				off := bounds[rng.Intn(len(bounds))]
				ops = append(ops, fmt.Sprintf("AddCursor(%d)", off))
				d.AddCursor(off)
			case 7:
				a, e := bounds[rng.Intn(len(bounds))], bounds[rng.Intn(len(bounds))]
				ops = append(ops, fmt.Sprintf("SetSelection(%d,%d)", a, e))
				d.SetSelection(a, e)
			case 8:
				ops = append(ops, "Undo")
				if !d.Undo() {
					if len(undo) != 0 {
						fail("Undo refused with %d steps recorded", len(undo))
					}
					continue
				}
				s := undo[len(undo)-1]
				undo, redo = undo[:len(undo)-1], append(redo, s)
				if got := (state{d.Text(), d.Cursors}); fmt.Sprint(got) != fmt.Sprint(s.before) {
					fail("Undo restored %+v, want %+v", got, s.before)
				}
				continue
			case 9:
				ops = append(ops, "Redo")
				if !d.Redo() {
					if len(redo) != 0 {
						fail("Redo refused with %d steps recorded", len(redo))
					}
					continue
				}
				s := redo[len(redo)-1]
				redo, undo = redo[:len(redo)-1], append(undo, s)
				if got := (state{d.Text(), d.Cursors}); fmt.Sprint(got) != fmt.Sprint(s.after) {
					fail("Redo restored %+v, want %+v", got, s.after)
				}
				continue
			case 10:
				ops = append(ops, "Indent")
				d.Indent()
			case 11:
				ops = append(ops, "Outdent")
				d.Outdent()
			case 12:
				ops = append(ops, "InsertNewline")
				d.InsertNewline()
			case 13:
				p := []string{"P\r\nQ", "one", "a\nb\nc"}[rng.Intn(3)]
				ops = append(ops, fmt.Sprintf("Paste(%q)", p))
				d.Paste(p)
			case 14:
				ops = append(ops, "Cut")
				d.Cut()
			case 15:
				ops = append(ops, "SelectNextOccurrence")
				d.SelectNextOccurrence()
			case 16:
				dir, extend, byWord := MoveDir(rng.Intn(10)), rng.Intn(2) == 0, rng.Intn(2) == 0
				ops = append(ops, fmt.Sprintf("Move(%d,%v,%v)", dir, extend, byWord))
				d.Move(dir, extend, byWord, 3)
				moved = true
			case 17:
				q := SearchQuery{
					Pattern:       []string{"a", "(b)", `\s`, "^", "é", "x|q", `.$`}[rng.Intn(7)],
					Regex:         rng.Intn(2) == 0,
					CaseSensitive: rng.Intn(2) == 0,
					WholeWord:     rng.Intn(3) == 0,
				}
				ops = append(ops, fmt.Sprintf("ReplaceAll(%+v)", q))
				if _, err := ReplaceAll(d, q, "<$1>"); err != nil {
					fail("ReplaceAll: %v", err)
				}
			case 18:
				q := SearchQuery{Pattern: []string{"a", "(b)", `\s`, "é", "x|q", "o"}[rng.Intn(6)], Regex: rng.Intn(2) == 0}
				ms, _ := FindAll(d, q)
				if len(ms) == 0 {
					continue
				}
				m := ms[rng.Intn(len(ms))]
				ops = append(ops, fmt.Sprintf("ReplaceMatch(%+v,%+v)", q, m))
				before.cursors = []Selection{{Anchor: m.Start, Active: m.End}} // Undo reselects the match
				if err := ReplaceMatch(d, q, m, "[$0]"); err != nil {
					fail("ReplaceMatch on a fresh match: %v", err)
				}
			}
			verifyRBInvariants(t, d.pt)
			after := state{d.Text(), cloneSelections(d.Cursors)}
			if checkText && after.text != want {
				fail("text %q, want %q (from %+v)", after.text, want, before)
			}
			afterBounds := clusterBoundaries(after.text)
			for i, c := range after.cursors {
				if c.Start() < 0 || c.End() > len(after.text) || (i > 0 && c.Start() < after.cursors[i-1].End()) {
					fail("cursors out of range or overlapping: %+v", after.cursors)
				}
				if _, ok := slices.BinarySearch(afterBounds, c.Active); moved && !ok {
					fail("Move left caret %d inside a grapheme cluster of %q: %+v", i, after.text, c)
				}
			}
			switch n := len(d.undoStack); {
			case n == undoLen+1: // 150 steps stay below maxUndoGroups
				undo, redo = append(undo, step{before, after}), nil
			case n == undoLen && after.text != before.text:
				if n == 0 || len(d.undoStack[n-1].ops) <= topOps {
					fail("text changed without an undo record")
				}
				undo[len(undo)-1].after, redo = after, nil // coalesced into the previous step
			case n != undoLen:
				fail("undo stack went from %d to %d entries", undoLen, n)
			}
		}
		// Undo everything step by step, then redo everything.
		final := d.Text()
		if len(redo) > 0 {
			final = redo[0].after.text
		}
		for d.Undo() {
			s := undo[len(undo)-1]
			undo = undo[:len(undo)-1]
			if d.Text() != s.before.text {
				fail("undo-all: %q, want %q", d.Text(), s.before.text)
			}
		}
		for d.Redo() {
		}
		if d.Text() != final {
			fail("redo-all: %q, want %q", d.Text(), final)
		}
	}
}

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

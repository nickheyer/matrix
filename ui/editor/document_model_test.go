package editor

import (
	"fmt"
	"math/rand"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rivo/uniseg"
)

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

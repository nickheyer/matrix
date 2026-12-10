package editor

import (
	"math/rand"
	"strings"
	"testing"
)

// The row index, kept up to date from the piece table's journal of edits, always equals the
// index built from scratch - through inserts, deletes, undo, redo, replace-all and bursts of
// edits longer than the journal.
func TestRowIndexStaysExactThroughEdits(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	words := []string{"a", "bb", "ccc", "dddd dddd", "\n", "\n\n", "\t", "long-word-without-spaces-in-it", " ", "世界", "x\ny"}
	var sb strings.Builder
	for i := 0; i < 400; i++ {
		sb.WriteString(words[rng.Intn(len(words))])
	}
	doc := NewDocument(sb.String())
	const textW, tabSize = 17, 4
	var vs editorViewState

	check := func(step string) {
		t.Helper()
		got := vs.rowIndex(doc, textW, tabSize)
		fresh := &rowIndex{pt: doc.pt, textW: textW, tabSize: tabSize}
		fresh.rebuild()
		if len(got.rows) != doc.LineCount() || got.total != fresh.total {
			t.Fatalf("%s: index has %d lines / %d rows, document has %d lines / %d rows",
				step, len(got.rows), got.total, doc.LineCount(), fresh.total)
		}
		for i := range fresh.rows {
			if got.rows[i] != fresh.rows[i] {
				t.Fatalf("%s: line %d has %d rows in the index, %d wrapped afresh", step, i, got.rows[i], fresh.rows[i])
			}
			if want := len(wrapRows(i, doc.Line(i), textW, tabSize)); int(fresh.rows[i]) != want {
				t.Fatalf("%s: line %d counted as %d rows, wraps into %d", step, i, fresh.rows[i], want)
			}
		}
		// Prefix sums and their inverse.
		before := 0
		for i := 0; i <= len(got.rows); i += max(1, len(got.rows)/7) {
			if i < len(got.rows) {
				before = 0
				for _, r := range got.rows[:i] {
					before += int(r)
				}
				if got.rowsBefore(i) != before {
					t.Fatalf("%s: rowsBefore(%d) = %d, want %d", step, i, got.rowsBefore(i), before)
				}
				if l, s := got.locate(before); l != i || s != 0 {
					t.Fatalf("%s: locate(%d) = (%d,%d), want (%d,0)", step, before, l, s, i)
				}
				if last := int(got.rows[i]) - 1; last > 0 {
					if l, s := got.locate(before + last); l != i || s != last {
						t.Fatalf("%s: locate(%d) = (%d,%d), want (%d,%d)", step, before+last, l, s, i, last)
					}
				}
			}
		}
		if l, s := got.locate(got.total + 100); l != len(got.rows)-1 || s != int(got.rows[l])-1 {
			t.Fatalf("%s: locate past the end = (%d,%d)", step, l, s)
		}
	}
	check("initial")

	for step := 0; step < 300; step++ {
		switch op := rng.Intn(10); {
		case op < 5:
			doc.SetCursor(rng.Intn(doc.Len() + 1))
			doc.Insert(words[rng.Intn(len(words))])
		case op < 8:
			a, b := rng.Intn(doc.Len()+1), rng.Intn(doc.Len()+1)
			doc.SetSelection(min(a, b), max(a, b))
			doc.Insert("")
			if rng.Intn(3) == 0 {
				doc.Insert(strings.Repeat("z", rng.Intn(40)))
			}
		case op == 8:
			if !doc.Undo() {
				doc.Redo()
			}
		default:
			doc.Redo()
		}
		if step%3 == 0 { // some edits are only seen in batches
			check("random edit")
		}
	}
	check("after random edits")

	// More edits than the journal holds between two looks: the index starts over.
	for i := 0; i < spliceLogSize+50; i++ {
		doc.SetCursor(rng.Intn(doc.Len() + 1))
		doc.Insert("q\n")
	}
	check("journal overrun")

	if n, err := ReplaceAll(doc, SearchQuery{Pattern: "q\n", CaseSensitive: true}, " "); err != nil || n == 0 {
		t.Fatalf("ReplaceAll: %d, %v", n, err)
	}
	check("replace all")

	doc.SetText("fresh\ntext " + strings.Repeat("w ", 40))
	check("SetText")

	// Another width is another index.
	if a, b := vs.rowIndex(doc, 9, tabSize).total, vs.rowIndex(doc, 60, tabSize).total; a <= b {
		t.Fatalf("narrower text did not wrap into more rows: %d at 9 columns, %d at 60", a, b)
	}
}

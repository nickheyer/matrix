package editor

import (
	"bytes"
	"testing"
	"unicode/utf8"
)

func FuzzPieceTableOperations(f *testing.F) {
	f.Add("hello\nworld\nfoo bar", []byte{0, 5, 1, 2, 0, 0, 3, 2, 1, 4})
	f.Add("", []byte{0, 0, 1, 0, 0, 10, 2, 1, 3, 5})
	f.Add("αβγ\r\n日本語\nend", []byte{0, 2, 1, 3, 0, 6, 2, 4, 1, 1})

	f.Fuzz(func(t *testing.T, initial string, ops []byte) {
		normInit := normalizeLineEndings(initial)
		oracle := []byte(normInit)
		pt := NewPieceTable(initial)
		verifyRBInvariants(t, pt)

		snippets := []string{"x", "\n", "abc\ndef", "世界", "\r\n", "\t  "}
		for i := 0; i+1 < len(ops) && i < 120; i += 2 {
			op := ops[i] % 4
			arg := int(ops[i+1])
			switch op {
			case 0: // Insert
				off := 0
				if len(oracle) > 0 {
					off = arg % (len(oracle) + 1)
				}
				snip := snippets[int(ops[i]/4)%len(snippets)]
				pt.Insert(off, snip)
				normSnip := normalizeLineEndings(snip)
				oracle = append(oracle[:off], append([]byte(normSnip), oracle[off:]...)...)
			case 1: // Delete
				if len(oracle) > 0 {
					off := arg % len(oracle)
					delLen := 1 + (int(ops[i]/4) % (len(oracle) - off))
					pt.Delete(off, delLen)
					oracle = append(oracle[:off], oracle[off+delLen:]...)
				}
			case 2: // Slice & Line queries
				if len(oracle) > 0 {
					s := arg % len(oracle)
					e := s + (int(ops[i]/4) % (len(oracle) - s + 1))
					if got := pt.Slice(s, e); got != string(oracle[s:e]) {
						t.Fatalf("Slice(%d,%d) = %q, want %q", s, e, got, string(oracle[s:e]))
					}
				}
				if pt.LineCount() > 0 {
					ln := arg % pt.LineCount()
					ls, le := pt.LineBounds(ln)
					if pt.Line(ln) != string(oracle[ls:le]) {
						t.Fatalf("Line(%d) mismatch vs Slice(%d,%d)", ln, ls, le)
					}
				}
			case 3: // Position/Offset/UTF-8 boundary queries
				off := 0
				if len(oracle) > 0 {
					off = arg % (len(oracle) + 1)
				}
				clamped := pt.ClampUTF8Boundary(off)
				if clamped < 0 || clamped > len(oracle) {
					t.Fatalf("ClampUTF8Boundary(%d) out of range [0,%d]: %d", off, len(oracle), clamped)
				}
				if clamped < len(oracle) && utf8.Valid(oracle) && !utf8.RuneStart(oracle[clamped]) {
					t.Fatalf("ClampUTF8Boundary(%d)=%d not on UTF-8 rune start", off, clamped)
				}
				line, col := pt.PositionAt(off)
				if off2 := pt.OffsetAt(line, col); line < pt.LineCount() && off2 < 0 {
					t.Fatalf("OffsetAt(%d,%d) negative: %d", line, col, off2)
				}
				_ = pt.PrevRuneOffset(off)
				_ = pt.NextRuneOffset(off)
			}

			verifyRBInvariants(t, pt)
			if pt.Len() != len(oracle) {
				t.Fatalf("Len mismatch: pt=%d oracle=%d", pt.Len(), len(oracle))
			}
			wantLF := bytes.Count(oracle, []byte{'\n'})
			if pt.LineCount() != wantLF+1 {
				t.Fatalf("LineCount mismatch: pt=%d want=%d", pt.LineCount(), wantLF+1)
			}
			if got := pt.String(); got != string(oracle) {
				t.Fatalf("String mismatch:\ngot:  %q\nwant: %q", got, string(oracle))
			}
		}
	})
}

func verifySortedNonOverlappingCursors(t *testing.T, doc *Document) {
	t.Helper()
	if len(doc.Cursors) == 0 {
		t.Fatal("Document has zero cursors")
	}
	n := doc.Len()
	for i, c := range doc.Cursors {
		if c.Start() < 0 || c.End() > n {
			t.Fatalf("cursor[%d] %+v out of bounds [0,%d]", i, c, n)
		}
		if i > 0 {
			prev := doc.Cursors[i-1]
			if c.Start() < prev.End() {
				t.Fatalf("cursors overlap/unsorted: prev=%+v cur=%+v", prev, c)
			}
			if c.Start() == prev.End() && (c.Empty() || prev.Empty()) {
				t.Fatalf("adjacent empty cursor not merged: prev=%+v cur=%+v", prev, c)
			}
		}
	}
}

func FuzzDocumentEditsUndoAndSearch(f *testing.F) {
	f.Add("func main() {\n\treturn\n}\n", "return", []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9})
	f.Add("alpha beta alpha\ngamma\n", "a*", []byte{0, 3, 5, 2, 6, 1, 8, 4})
	f.Add("hello 世界\n  indented", "(?s).*", []byte{4, 7, 1, 2, 0, 8, 5, 3})

	f.Fuzz(func(t *testing.T, initial, pattern string, ops []byte) {
		doc := NewDocument(initial)
		startText := doc.Text()
		verifySortedNonOverlappingCursors(t, doc)

		dirs := []MoveDir{
			MoveLeft, MoveRight, MoveUp, MoveDown, MoveHome,
			MoveEnd, MoveDocStart, MoveDocEnd, MovePageUp, MovePageDown,
		}
		// Keep op count well below maxUndoGroups (256) so Undo-all restores exact startText.
		limit := len(ops)
		if limit > 80 {
			limit = 80
		}
		for i := 0; i < limit; i++ {
			b := ops[i]
			switch b % 12 {
			case 0:
				doc.Insert("x")
			case 1:
				doc.InsertNewline()
			case 2:
				doc.Backspace(b&16 != 0)
			case 3:
				doc.DeleteForward(b&16 != 0)
			case 4:
				doc.Indent()
			case 5:
				doc.Outdent()
			case 6:
				doc.Paste("p1\np2")
			case 7:
				doc.Move(dirs[int(b/12)%len(dirs)], b&16 != 0, b&32 != 0, 5)
			case 8:
				if doc.Len() > 0 {
					doc.AddCursor(int(b) % (doc.Len() + 1))
				}
			case 9:
				doc.SelectNextOccurrence()
			case 10:
				doc.CollapseCursors()
			case 11:
				doc.BreakUndoGroup()
			}
			verifySortedNonOverlappingCursors(t, doc)
		}

		finalText := doc.Text()
		undoSteps := 0
		for doc.Undo() {
			undoSteps++
			verifySortedNonOverlappingCursors(t, doc)
			if undoSteps > 200 {
				t.Fatal("Undo loop exceeded expected bound")
			}
		}
		if doc.Text() != startText {
			t.Fatalf("Undo-all failed to restore startText:\ngot:  %q\nwant: %q", doc.Text(), startText)
		}
		for doc.Redo() {
			verifySortedNonOverlappingCursors(t, doc)
		}
		if doc.Text() != finalText {
			t.Fatalf("Redo-all failed to restore finalText:\ngot:  %q\nwant: %q", doc.Text(), finalText)
		}

		// Search invariants (must never hang on zero-width regexes and must produce valid bounds).
		for _, regex := range []bool{false, true} {
			matches, err := FindAll(doc, SearchQuery{
				Pattern:       pattern,
				Regex:         regex,
				CaseSensitive: len(ops)%2 == 0,
				WholeWord:     len(ops)%3 == 0,
			})
			if err == nil {
				for _, m := range matches {
					if m.Start < 0 || m.Start >= m.End || m.End > doc.Len() {
						t.Fatalf("invalid match bounds %+v for doc len %d", m, doc.Len())
					}
				}
				_, _, _ = FindNext(matches, 0)
				_, _, _ = FindPrev(matches, doc.Len())
			}
		}

		// WrapLine contiguous byte & rune segment invariant.
		maxW := 4
		if len(ops) > 0 {
			maxW = 1 + int(ops[0]%40)
		}
		line := doc.Line(0)
		segs := WrapLine(0, line, maxW, 4)
		if len(segs) == 0 {
			t.Fatal("WrapLine returned 0 segments")
		}
		if segs[0].StartByte != 0 || segs[0].StartRune != 0 || segs[len(segs)-1].EndByte != len(line) {
			t.Fatalf("WrapLine boundary mismatch for line len=%d: %+v", len(line), segs)
		}
		for i := 1; i < len(segs); i++ {
			if segs[i].StartByte != segs[i-1].EndByte || segs[i].StartRune != segs[i-1].EndRune {
				t.Fatalf("non-contiguous WrapLine segments %+v -> %+v", segs[i-1], segs[i])
			}
		}
		idx, _ := SegmentForRuneCol(line, segs, segs[len(segs)-1].EndRune, 4)
		if idx < 0 || idx >= len(segs) {
			t.Fatalf("SegmentForRuneCol returned out-of-range index %d", idx)
		}
	})
}

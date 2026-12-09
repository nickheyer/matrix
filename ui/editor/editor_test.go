package editor

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// verifyRBInvariants checks all 5 Red-Black Tree axioms plus exact subtree byte & LF aggregates.
func verifyRBInvariants(t *testing.T, pt *PieceTable) {
	t.Helper()
	if pt.sentinel.color != rbBlack {
		t.Fatalf("sentinel must be black")
	}
	if pt.root == pt.sentinel {
		if pt.totalBytes != 0 || pt.totalLF != 0 {
			t.Fatalf("empty tree has non-zero totals: bytes=%d lf=%d", pt.totalBytes, pt.totalLF)
		}
		return
	}
	if pt.root.color != rbBlack {
		t.Fatalf("root must be black")
	}
	if pt.root.parent != pt.sentinel {
		t.Fatalf("root.parent must be sentinel")
	}

	var check func(n *rbNode) (bytes, lf, blackHeight int)
	check = func(n *rbNode) (int, int, int) {
		if n == pt.sentinel {
			return 0, 0, 1
		}
		if n.piece.length <= 0 {
			t.Fatalf("zero/negative piece length: %+v", n.piece)
		}
		if n.left != pt.sentinel && n.left.parent != n {
			t.Fatalf("broken left parent pointer")
		}
		if n.right != pt.sentinel && n.right.parent != n {
			t.Fatalf("broken right parent pointer")
		}
		if n.color == rbRed && (n.left.color == rbRed || n.right.color == rbRed) {
			t.Fatalf("red-red violation in RB tree")
		}
		lb, llf, lbh := check(n.left)
		rb, rlf, rbh := check(n.right)
		if lbh != rbh {
			t.Fatalf("black-height mismatch: left=%d right=%d", lbh, rbh)
		}
		if n.leftBytes != lb || n.leftLF != llf {
			t.Fatalf("subtree aggregate mismatch: got (%d,%d), want (%d,%d)", n.leftBytes, n.leftLF, lb, llf)
		}
		wantLF := pt.buffers[n.piece.bufIdx].countLF(n.piece.start, n.piece.start+n.piece.length)
		if n.piece.lfCount != wantLF {
			t.Fatalf("piece lfCount mismatch: got %d, want %d", n.piece.lfCount, wantLF)
		}
		bh := lbh
		if n.color == rbBlack {
			bh++
		}
		return lb + n.piece.length + rb, llf + n.piece.lfCount + rlf, bh
	}

	totB, totLF, _ := check(pt.root)
	if totB != pt.totalBytes || totLF != pt.totalLF {
		t.Fatalf("root totals mismatch: tree=(%d,%d) cached=(%d,%d)", totB, totLF, pt.totalBytes, pt.totalLF)
	}
}

func TestPieceTableRBInvariantsRandomized(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	ref := "alpha\nbeta\ngamma\n"
	pt := NewPieceTable(ref)
	verifyRBInvariants(t, pt)

	snippets := []string{
		"x", "hello", "\n", "a\nb\nc", "世界", "🚀", "  indent\nline2", "\r\n",
	}

	for step := 0; step < 1500; step++ {
		if len(ref) == 0 || rng.Intn(10) < 6 {
			// Insert at valid UTF-8 boundary.
			off := randomUTF8Offset(rng, ref)
			ins := snippets[rng.Intn(len(snippets))]
			pt.Insert(off, ins)
			norm := normalizeLineEndings(ins)
			ref = ref[:off] + norm + ref[off:]
		} else {
			// Delete valid UTF-8 range.
			a := randomUTF8Offset(rng, ref)
			b := randomUTF8Offset(rng, ref)
			if a > b {
				a, b = b, a
			}
			if b == a {
				b = len(ref)
			}
			pt.Delete(a, b-a)
			ref = ref[:a] + ref[b:]
		}

		if step%15 == 0 || step == 1499 {
			verifyRBInvariants(t, pt)
			if got := pt.String(); got != ref {
				t.Fatalf("step %d content mismatch:\ngot:  %q\nwant: %q", step, got, ref)
			}
			refLines := strings.Split(ref, "\n")
			if pt.LineCount() != len(refLines) {
				t.Fatalf("step %d LineCount=%d, want %d", step, pt.LineCount(), len(refLines))
			}
			for li := 0; li < len(refLines); li += max(1, len(refLines)/5) {
				if gotLine := pt.Line(li); gotLine != refLines[li] {
					t.Fatalf("step %d Line(%d)=%q, want %q", step, li, gotLine, refLines[li])
				}
			}
			// Verify PositionAt <-> LineOffset consistency.
			if len(ref) > 0 {
				off := randomUTF8Offset(rng, ref)
				ln, col := pt.PositionAt(off)
				if pt.LineOffset(ln)+col != off {
					t.Fatalf("step %d PositionAt(%d)=(%d,%d) but LineOffset=%d", step, off, ln, col, pt.LineOffset(ln))
				}
			}
		}
	}
}

func randomUTF8Offset(rng *rand.Rand, s string) int {
	if len(s) == 0 {
		return 0
	}
	var offs []int
	for i := range s {
		offs = append(offs, i)
	}
	offs = append(offs, len(s))
	return offs[rng.Intn(len(offs))]
}

// Edits and line reads cost the same on a 10MB document as on a 160KB one: each operation works
// on O(log pieces) of the tree, never on the document. The cost is measured with
// testing.AllocsPerRun (so background runtime allocations cannot pollute the check), and the tree
// stays balanced with a piece count bounded by the number of edits.
func TestPieceTableEditCostDoesNotGrowWithDocumentSize(t *testing.T) {
	line := "func processEvent(id int, payload string) error { return nil }\n"
	const edits = 500
	run := func(lines int) float64 {
		src := strings.Repeat(line, lines)
		pt := NewPieceTable(src)
		if pt.Len() != len(line)*lines || pt.LineCount() != lines+1 {
			t.Fatalf("setup: bytes=%d lines=%d", pt.Len(), pt.LineCount())
		}
		for i := 0; i < edits; i++ {
			ln := (i * 317) % lines
			off := pt.LineOffset(ln)
			pt.Insert(off, "// edit\n")
			_ = pt.Line(ln)
			pt.Delete(off, 3)
		}
		verifyRBInvariants(t, pt)
		if n := countPieces(pt); n > 1+3*edits {
			t.Fatalf("%d pieces after %d edits: the tree fragments beyond the edits made", n, edits)
		}

		ptBench := NewPieceTable(src)
		step := 0
		allocs := testing.AllocsPerRun(100, func() {
			ln := (step * 317) % lines
			step++
			off := ptBench.LineOffset(ln)
			ptBench.Insert(off, "// edit\n")
			_ = ptBench.Line(ln)
			ptBench.Delete(off, 3)
		})
		verifyRBInvariants(t, ptBench)
		return allocs
	}
	small, big := run(2_500), run(160_000) // about 160KB and 10MB
	if big > 2*small+2 {
		t.Fatalf("edit+read allocated %.1f times/op on a 10MB document vs %.1f on a 160KB one: edits scale with the document", big, small)
	}
}

// countPieces returns the number of pieces (tree nodes) of pt.
func countPieces(pt *PieceTable) int {
	var count func(n *rbNode) int
	count = func(n *rbNode) int {
		if n == pt.sentinel {
			return 0
		}
		return 1 + count(n.left) + count(n.right)
	}
	return count(pt.root)
}

func TestDocumentMultiCursorSelectionAndUndoRedo(t *testing.T) {
	now := time.Unix(1000, 0)
	doc := NewDocument("foo = 1\nfoo = 2\nfoo = 3")
	doc.nowFn = func() time.Time { return now }

	// 1. Ctrl+D SelectNextOccurrence selects all 3 "foo" occurrences and edits simultaneously!
	doc.SetCursor(1) // inside first "foo"
	if !doc.SelectNextOccurrence() {
		t.Fatal("first SelectNextOccurrence should select word 'foo'")
	}
	if !doc.SelectNextOccurrence() || !doc.SelectNextOccurrence() {
		t.Fatal("expected 2 additional 'foo' occurrences")
	}
	if len(doc.Cursors) != 3 {
		t.Fatalf("expected 3 cursors, got %d", len(doc.Cursors))
	}
	doc.Insert("bar")
	if got := doc.Text(); got != "bar = 1\nbar = 2\nbar = 3" {
		t.Fatalf("multi-cursor replace failed: %q", got)
	}

	// Undo restores all 3 "foo" atomically and restores all 3 selections!
	if !doc.Undo() || doc.Text() != "foo = 1\nfoo = 2\nfoo = 3" || len(doc.Cursors) != 3 {
		t.Fatalf("multi-cursor Undo failed: text=%q cursors=%d", doc.Text(), len(doc.Cursors))
	}
	if !doc.Redo() || doc.Text() != "bar = 1\nbar = 2\nbar = 3" {
		t.Fatalf("multi-cursor Redo failed: text=%q", doc.Text())
	}

	// 2. Multi-cursor line-distributed paste.
	doc.SetCursorLineCol(0, 0)
	doc.AddCursorBelow()
	doc.AddCursorBelow()
	doc.Paste("A:\nB:\nC:")
	if got := doc.Text(); got != "A:bar = 1\nB:bar = 2\nC:bar = 3" {
		t.Fatalf("multi-cursor distributed paste failed: %q", got)
	}

	// 3. Grouped typing coalescing: rapid chars coalesce into 1 undo step; space/break splits groups.
	d2 := NewDocument("")
	d2.nowFn = func() time.Time { return now }
	for _, ch := range []string{"h", "e", "l", "l", "o"} {
		now = now.Add(50 * time.Millisecond)
		d2.Insert(ch)
	}
	now = now.Add(50 * time.Millisecond)
	d2.Insert(" ")
	for _, ch := range []string{"w", "o", "r", "l", "d"} {
		now = now.Add(50 * time.Millisecond)
		d2.Insert(ch)
	}
	if d2.Text() != "hello world" {
		t.Fatalf("expected 'hello world', got %q", d2.Text())
	}
	d2.Undo()
	if d2.Text() != "hello " {
		t.Fatalf("expected coalesced word undo to 'hello ', got %q", d2.Text())
	}
	d2.Undo()
	if d2.Text() != "hello" {
		t.Fatalf("expected space undo to 'hello', got %q", d2.Text())
	}
	d2.Undo()
	if d2.Text() != "" {
		t.Fatalf("expected first word undo to '', got %q", d2.Text())
	}

	// 4. Multi-line Indent & Outdent + UTF-8 Backspace safety.
	d3 := NewDocument("one\ntwo\n世界🚀")
	d3.SelectAll()
	d3.Indent()
	if d3.Text() != "    one\n    two\n    世界🚀" {
		t.Fatalf("Indent failed: %q", d3.Text())
	}
	d3.Outdent()
	if d3.Text() != "one\ntwo\n世界🚀" {
		t.Fatalf("Outdent failed: %q", d3.Text())
	}
	d3.SetCursor(d3.Len())
	d3.Backspace(false) // removes 🚀 cleanly (4 bytes)
	d3.Backspace(false) // removes 界 cleanly (3 bytes)
	if d3.Text() != "one\ntwo\n世" {
		t.Fatalf("UTF-8 Backspace corrupted runes: %q", d3.Text())
	}
}

func TestSearchAndRegexReplaceAll(t *testing.T) {
	doc := NewDocument("alpha=10 beta=20\nALPHA=30 gamma=40")

	// Case-insensitive literal search.
	m, err := FindAll(doc, SearchQuery{Pattern: "alpha", CaseSensitive: false})
	if err != nil || len(m) != 2 {
		t.Fatalf("expected 2 case-insensitive matches, got %d (err=%v)", len(m), err)
	}
	nxt, idx, ok := FindNext(m, 1)
	if !ok || idx != 1 || nxt.Line != 1 {
		t.Fatalf("FindNext wrapped/missed: %+v idx=%d ok=%v", nxt, idx, ok)
	}
	prv, idx, ok := FindPrev(m, 0)
	if !ok || idx != 1 {
		t.Fatalf("FindPrev wrap failed: %+v idx=%d ok=%v", prv, idx, ok)
	}

	// Regex capture-group ReplaceAll in one atomic undo group!
	q := SearchQuery{Pattern: `([a-z]+)=(\d+)`, Regex: true, CaseSensitive: false}
	cnt, err := ReplaceAll(doc, q, `$1:$2`)
	if err != nil || cnt != 4 {
		t.Fatalf("ReplaceAll expected 4 replacements, got %d (err=%v)", cnt, err)
	}
	if doc.Text() != "alpha:10 beta:20\nALPHA:30 gamma:40" {
		t.Fatalf("unexpected ReplaceAll result: %q", doc.Text())
	}
	if !doc.Undo() || doc.Text() != "alpha=10 beta=20\nALPHA=30 gamma=40" {
		t.Fatalf("atomic ReplaceAll Undo failed: %q", doc.Text())
	}

	// Invalid regex returns error cleanly; zero-width regex never hangs.
	if _, err := FindAll(doc, SearchQuery{Pattern: "[unclosed", Regex: true}); err == nil {
		t.Fatal("expected error for invalid regex")
	}
	if zw, err := FindAll(doc, SearchQuery{Pattern: "z*", Regex: true}); err != nil || len(zw) != 0 {
		t.Fatalf("expected 0 non-empty matches for z*, got %d err=%v", len(zw), err)
	}
}

func TestSoftWrapAndTabStops(t *testing.T) {
	segs := WrapLine(0, "alpha beta gamma delta", 10, 4)
	if len(segs) < 3 {
		t.Fatalf("expected >=3 wrapped segments at width 10, got %+v", segs)
	}
	for _, s := range segs {
		if s.VisualWidth > 10 {
			t.Fatalf("segment exceeded maxWidth 10: %+v", s)
		}
	}

	// Tab stops: "\tab" -> col 0 '\t' expands to 4, 'a' at 4, 'b' at 5.
	if vc := VisualColOfRune("\tab", 1, 4); vc != 4 {
		t.Fatalf("expected visual col 4 after tab, got %d", vc)
	}
	if rc := RuneColAtVisualCol("\tab", 4, 4); rc != 1 {
		t.Fatalf("expected rune col 1 at visual col 4, got %d", rc)
	}
	// Wide CJK: "世界x" -> 世(0..1), 界(2..3), x(4).
	if vc := VisualColOfRune("世界x", 2, 4); vc != 4 {
		t.Fatalf("expected visual col 4 after two wide CJK runes, got %d", vc)
	}
}

func BenchmarkPieceTableInsert10MB(b *testing.B) {
	line := "func benchmarkLine(x int) int { return x * 2 }\n"
	var sb strings.Builder
	const nLines = 220_000 // ~10.3MB
	sb.Grow(len(line) * nLines)
	for i := 0; i < nLines; i++ {
		sb.WriteString(line)
	}
	pt := NewPieceTable(sb.String())
	mid := pt.LineOffset(nLines / 2)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		pt.Insert(mid+(i%32), "a")
	}
}

func BenchmarkPieceTableViewportRead10MB(b *testing.B) {
	line := "func benchmarkLine(x int) int { return x * 2 }\n"
	var sb strings.Builder
	const nLines = 220_000 // ~10.3MB
	sb.Grow(len(line) * nLines)
	for i := 0; i < nLines; i++ {
		sb.WriteString(line)
	}
	pt := NewPieceTable(sb.String())
	// Fragment with 1,000 scattered edits first.
	for i := 0; i < 1000; i++ {
		pt.Insert(pt.LineOffset(i*200), fmt.Sprintf("// %d\n", i))
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		start := 100_000
		for row := 0; row < 40; row++ {
			_ = pt.Line(start + row)
		}
	}
}

// Smart Home goes to the first non-blank grapheme cluster. A combining mark right after the indent
// belongs to the last indent space, so the caret must stop before that space, never between the
// space and its mark (typing there would split the cluster).
func TestSmartHomeStopsOnClusterBoundary(t *testing.T) {
	doc := NewDocument("x\n    ́y")
	doc.SetCursor(doc.Len())
	doc.Move(MoveHome, false, false, 10)
	if got, want := doc.PrimaryCursor().Active, len("x\n   "); got != want {
		t.Fatalf("Smart Home -> byte %d, want %d (start of the space carrying U+0301)", got, want)
	}
	doc.Move(MoveHome, false, false, 10)
	if got, want := doc.PrimaryCursor().Active, len("x\n"); got != want {
		t.Fatalf("second Smart Home -> byte %d, want line start %d", got, want)
	}
}

func TestFirstMatchAtAndFirstCursorAt(t *testing.T) {
	matches := []Match{
		{Start: 2, End: 5},
		{Start: 10, End: 14},
		{Start: 20, End: 25},
		{Start: 30, End: 32},
	}
	lineMatches := []int{0, 2, 3}
	matchCases := []struct {
		off  int
		want int
	}{
		{0, 0},
		{2, 0},
		{4, 0},
		{5, 1},  // End is exclusive: match 0 ended at 5, so skip to lineMatches[1] (match 2)
		{19, 1},
		{24, 1},
		{25, 2}, // skip match 2, go to lineMatches[2] (match 3)
		{31, 2},
		{32, 3}, // past all matches
		{99, 3},
	}
	for _, tc := range matchCases {
		if got := firstMatchAt(matches, lineMatches, tc.off); got != tc.want {
			t.Errorf("firstMatchAt(off=%d) = %d, want %d", tc.off, got, tc.want)
		}
	}
	if got := firstMatchAt(matches, nil, 0); got != 0 {
		t.Errorf("firstMatchAt(empty) = %d, want 0", got)
	}

	cursors := []Selection{
		{Anchor: 3, Active: 3},   // caret at 3
		{Anchor: 12, Active: 8},  // reversed selection [8, 12)
		{Anchor: 15, Active: 15}, // caret at 15
		{Anchor: 20, Active: 24}, // selection [20, 24)
	}
	cursorCases := []struct {
		off  int
		want int
	}{
		{0, 0},
		{3, 0},  // End() >= 3 matches caret at 3
		{4, 1},  // past caret at 3 -> reversed selection
		{8, 1},
		{12, 1}, // End() == 12 >= 12
		{13, 2},
		{15, 2},
		{16, 3},
		{24, 3},
		{25, 4},
	}
	for _, tc := range cursorCases {
		if got := firstCursorAt(cursors, tc.off); got != tc.want {
			t.Errorf("firstCursorAt(off=%d) = %d, want %d", tc.off, got, tc.want)
		}
	}
	if got := firstCursorAt(nil, 10); got != 0 {
		t.Errorf("firstCursorAt(empty) = %d, want 0", got)
	}
}

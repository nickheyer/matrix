package editor

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"
)

// modelCheckPieceTable compares every observable PieceTable query against a plain string model.
func modelCheckPieceTable(t *testing.T, pt *PieceTable, ref string, step int) {
	t.Helper()
	verifyRBInvariants(t, pt)
	if got := pt.String(); got != ref {
		t.Fatalf("step %d: content mismatch\n got: %q\nwant: %q", step, got, ref)
	}
	if pt.Len() != len(ref) {
		t.Fatalf("step %d: Len=%d want %d", step, pt.Len(), len(ref))
	}
	lines := strings.Split(ref, "\n")
	if pt.LineCount() != len(lines) {
		t.Fatalf("step %d: LineCount=%d want %d", step, pt.LineCount(), len(lines))
	}
	off := 0
	for i, ln := range lines {
		if got := pt.LineOffset(i); got != off {
			t.Fatalf("step %d: LineOffset(%d)=%d want %d", step, i, got, off)
		}
		s, e := pt.LineBounds(i)
		if s != off || e != off+len(ln) {
			t.Fatalf("step %d: LineBounds(%d)=(%d,%d) want (%d,%d)", step, i, s, e, off, off+len(ln))
		}
		if got := pt.Line(i); got != ln {
			t.Fatalf("step %d: Line(%d)=%q want %q", step, i, got, ln)
		}
		off += len(ln) + 1
	}
	// Decoder boundaries: the offsets `for i := range s` visits (valid rune starts plus every byte of
	// an invalid stretch), i.e. the only offsets a caret may occupy.
	isBoundary := make([]bool, len(ref)+1)
	for i := range ref {
		isBoundary[i] = true
	}
	isBoundary[len(ref)] = true
	// Every byte offset (including mid-rune offsets) maps consistently.
	for o := 0; o <= len(ref); o++ {
		line := strings.Count(ref[:o], "\n")
		col := o - (strings.LastIndexByte(ref[:o], '\n') + 1)
		gl, gc := pt.PositionAt(o)
		if gl != line || gc != col {
			t.Fatalf("step %d: PositionAt(%d)=(%d,%d) want (%d,%d)", step, o, gl, gc, line, col)
		}
		ls := o - col
		rl, rc := pt.RunePositionAt(o)
		if rl != line || rc != utf8.RuneCountInString(ref[ls:o]) {
			t.Fatalf("step %d: RunePositionAt(%d)=(%d,%d) want (%d,%d)", step, o, rl, rc, line, utf8.RuneCountInString(ref[ls:o]))
		}
		if a, b := o, min(len(ref), o+7); pt.Slice(a, b) != ref[a:b] {
			t.Fatalf("step %d: Slice(%d,%d)=%q want %q", step, a, b, pt.Slice(a, b), ref[a:b])
		}
		want := o
		for !isBoundary[want] {
			want--
		}
		if cl := pt.ClampUTF8Boundary(o); cl != want {
			t.Fatalf("step %d: ClampUTF8Boundary(%d)=%d, want start of the rune containing it (%d) in %q", step, o, cl, want, ref)
		}
	}
}

func TestPieceTableRandomizedModelCheck(t *testing.T) {
	snippets := []string{
		"x", "\n", "\r\n", "\r", "ab\r\ncd", "a\rb", "世界", "🚀", "é", "👨‍👩‍👧",
		"\n\n", "tail\n", "\t", "\xe4", "\xb8\x96", // lone lead/continuation bytes split UTF-8 on purpose
	}
	for seed := int64(1); seed <= 40; seed++ {
		rng := rand.New(rand.NewSource(seed))
		initial := ""
		if seed%3 != 0 {
			initial = strings.Repeat("ab\r\nc世\rd\n", int(seed%5))
		}
		pt := NewPieceTable(initial)
		ref := normalizeLineEndings(initial)
		modelCheckPieceTable(t, pt, ref, -1)
		for step := 0; step < 300; step++ {
			switch op := rng.Intn(10); {
			case op < 6:
				// Insert at an arbitrary byte offset (including inside multi-byte runes and at piece edges).
				off := rng.Intn(len(ref) + 1)
				if rng.Intn(4) == 0 {
					off = len(ref)
				}
				ins := snippets[rng.Intn(len(snippets))]
				pt.Insert(off, ins)
				ref = ref[:off] + normalizeLineEndings(ins) + ref[off:]
			case op < 9:
				if len(ref) == 0 {
					pt.Delete(0, 3)
					continue
				}
				a := rng.Intn(len(ref))
				n := 1 + rng.Intn(min(len(ref)-a, 12))
				if rng.Intn(10) == 0 {
					n = len(ref) - a
				}
				pt.Delete(a, n)
				ref = ref[:a] + ref[a+n:]
			default:
				// Out-of-range and degenerate edits must be clamped no-ops or clamped edits.
				pt.Delete(-3, 2)
				pt.Delete(len(ref)+5, 4)
				pt.Insert(-10, "")
			}
			if step%7 == 0 || step == 299 {
				modelCheckPieceTable(t, pt, ref, step)
			}
		}
	}
}

func TestPieceTableSliceSingleAndMultiPieceAndAllocs(t *testing.T) {
	chunk := strings.Repeat("abcdefgh", 512) // 4096 bytes in a single piece
	pt := NewPieceTable(chunk)
	var sink string
	allocs := testing.AllocsPerRun(20, func() {
		sink = pt.Slice(0, len(chunk))
	})
	if sink != chunk {
		t.Fatalf("single-piece Slice mismatch")
	}
	if allocs > 1 {
		t.Fatalf("single-piece Slice(4KB) did %.1f allocs, want <= 1", allocs)
	}

	// Split across three pieces and verify boundaries + multi-piece Slice.
	pt.Insert(1024, "<MID>")
	pt.Insert(2048, "<END>")
	ref := chunk[:1024] + "<MID>" + chunk[1024:2043] + "<END>" + chunk[2043:]
	if got := pt.Slice(1020, 2060); got != ref[1020:2060] {
		t.Fatalf("multi-piece Slice = %q, want %q", got, ref[1020:2060])
	}
	if got := pt.Slice(1024, 1029); got != "<MID>" {
		t.Fatalf("exact inserted piece Slice = %q, want %q", got, "<MID>")
	}
}

func TestRowLayoutCacheReuseInvalidationAndBound(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < maxRowLayoutCacheEntries+50; i++ {
		sb.WriteString("line ")
		sb.WriteByte(byte('a' + i%26))
		sb.WriteByte('\n')
	}
	doc := NewDocument(sb.String())
	vs := &editorViewState{find: findState{active: -1}}

	rl1 := vs.rowLayout(doc, 40, 4)
	_ = rl1.rows(0)
	if len(rl1.cache) != 1 {
		t.Fatalf("cache len = %d, want 1", len(rl1.cache))
	}
	rl2 := vs.rowLayout(doc, 40, 4)
	if rl2 != rl1 {
		t.Fatalf("expected cache hit returning same *rowLayout")
	}

	// Width or tabSize change invalidates the layout cache.
	if rl3 := vs.rowLayout(doc, 20, 4); rl3 == rl1 {
		t.Fatalf("expected width change to allocate a fresh *rowLayout")
	}
	rl4 := vs.rowLayout(doc, 20, 8)
	if rl4.tabSize != 8 {
		t.Fatalf("tabSize = %d, want 8", rl4.tabSize)
	}

	// Document edit bumps version and invalidates the layout cache.
	doc.Insert("!")
	if rl5 := vs.rowLayout(doc, 20, 8); rl5 == rl4 {
		t.Fatalf("expected document edit to invalidate cached *rowLayout")
	}

	// Visiting more lines than maxRowLayoutCacheEntries bounds map growth.
	bounded := vs.rowLayout(doc, 40, 4)
	for i := 0; i < doc.LineCount(); i++ {
		_ = bounded.rows(i)
		if len(bounded.cache) > maxRowLayoutCacheEntries {
			t.Fatalf("rowLayout.cache grew to %d > %d", len(bounded.cache), maxRowLayoutCacheEntries)
		}
	}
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

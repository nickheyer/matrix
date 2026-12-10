package syntax

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix/ui/editor"
)

func TestConcurrentPrepareDocumentAndNilInvalidationRace(t *testing.T) {
	goHL, err := NewTreeSitterHighlighter(goLanguage)
	if err != nil {
		t.Fatal(err)
	}
	chromaHL, err := NewChromaHighlighter("go")
	if err != nil {
		t.Fatal(err)
	}

	doc := editor.NewDocument("package main\nfunc main() { println(\"ok\") }\n")
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if (id+i)%5 == 0 {
					goHL.PrepareDocument(nil)
					chromaHL.PrepareDocument(nil)
				} else {
					goHL.PrepareDocument(doc)
					chromaHL.PrepareDocument(doc)
				}
				_ = goHL.HighlightLine(1, doc.Line(1))
				_ = chromaHL.HighlightLine(1, doc.Line(1))
				_ = goHL.Tree()
			}
		}(g)
	}
	wg.Wait()
}

// testRuneStarts marks every byte offset that begins a rune when src is
// decoded left to right (invalid bytes decode as one-byte runes).
func testRuneStarts(src []byte) []bool {
	starts := make([]bool, len(src)+1)
	for i := 0; i < len(src); {
		starts[i] = true
		_, sz := utf8.DecodeRune(src[i:])
		i += max(1, sz)
	}
	starts[len(src)] = true
	return starts
}

// testValidateCST checks the structural invariants every built-in CST must
// uphold: node ranges in bounds and on rune boundaries, points consistent with
// byte offsets, children ordered, non-overlapping and nested inside their
// parent, correct parent links, and token leaves covering every
// non-whitespace byte of the input.
func testValidateCST(src []byte, root SyntaxNode, skipBOM bool) error {
	n := uint32(len(src))
	pt := newPointTable(src)
	starts := testRuneStarts(src)
	covered := make([]bool, n)

	type frame struct {
		node SyntaxNode
	}
	stack := []frame{{root}}
	if root.StartByte() != 0 || root.EndByte() != n {
		return fmt.Errorf("root %s covers [%d,%d), want [0,%d)", root.Type(), root.StartByte(), root.EndByte(), n)
	}
	for len(stack) > 0 {
		nd := stack[len(stack)-1].node
		stack = stack[:len(stack)-1]
		s, e := nd.StartByte(), nd.EndByte()
		if s > e || e > n {
			return fmt.Errorf("node %s [%d,%d) out of bounds (len %d)", nd.Type(), s, e, n)
		}
		if !starts[s] || !starts[e] {
			return fmt.Errorf("node %s [%d,%d) splits a multi-byte rune", nd.Type(), s, e)
		}
		if nd.StartPoint() != pt.at(s) || nd.EndPoint() != pt.at(e) {
			return fmt.Errorf("node %s [%d,%d) points %v-%v, want %v-%v", nd.Type(), s, e, nd.StartPoint(), nd.EndPoint(), pt.at(s), pt.at(e))
		}
		cc := nd.ChildCount()
		tokenLeaf := true
		prevEnd := s
		for i := 0; i < cc; i++ {
			ch := nd.Child(i)
			if ch == nil {
				return fmt.Errorf("node %s child %d is nil", nd.Type(), i)
			}
			if ch.Type() != "escape_sequence" {
				tokenLeaf = false
			}
			if ch.StartByte() < prevEnd {
				return fmt.Errorf("child %d %s [%d,%d) of %s [%d,%d) overlaps or precedes its previous sibling (ends %d)",
					i, ch.Type(), ch.StartByte(), ch.EndByte(), nd.Type(), s, e, prevEnd)
			}
			if ch.EndByte() > e {
				return fmt.Errorf("child %s [%d,%d) escapes parent %s [%d,%d)", ch.Type(), ch.StartByte(), ch.EndByte(), nd.Type(), s, e)
			}
			if p := ch.Parent(); p == nil || p.(*cstNode) != nd.(*cstNode) {
				return fmt.Errorf("child %s has wrong parent link", ch.Type())
			}
			prevEnd = ch.EndByte()
			stack = append(stack, frame{ch})
		}
		if tokenLeaf {
			for i := s; i < e; i++ {
				covered[i] = true
			}
		}
	}
	for i := uint32(0); i < n; i++ {
		switch src[i] {
		case ' ', '\t', '\n', '\r':
			continue
		}
		if skipBOM && i < 3 && strings.HasPrefix(string(src), "\uFEFF") {
			continue
		}
		if !covered[i] {
			lo, hi := max(0, int(i)-12), min(int(n), int(i)+12)
			return fmt.Errorf("byte %d (%q) is not covered by any token leaf; context %q", i, src[i], src[lo:hi])
		}
	}
	return nil
}

// testErrorNodes returns the text of every ERROR node in the tree.
func testErrorNodes(root SyntaxNode, src []byte) []string {
	var out []string
	stack := []SyntaxNode{root}
	for len(stack) > 0 {
		nd := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if nd.Type() == "ERROR" {
			out = append(out, fmt.Sprintf("%q@%d", src[nd.StartByte():nd.EndByte()], nd.StartByte()))
		}
		for i := 0; i < nd.ChildCount(); i++ {
			stack = append(stack, nd.Child(i))
		}
	}
	return out
}

// testLargeGoSource returns a realistic Go file with funcs*13 lines.
func testLargeGoSource(funcs int) string {
	var sb strings.Builder
	sb.WriteString("package big\n\nimport (\n\t\"fmt\"\n\t\"strings\"\n)\n\n")
	for i := 0; i < funcs; i++ {
		fmt.Fprintf(&sb, "// Handler%d formats a greeting for the given name.\n", i)
		fmt.Fprintf(&sb, "func Handler%d(name string, n int) (string, error) {\n", i)
		sb.WriteString("\t/* multi-line\n\t   block comment */\n")
		fmt.Fprintf(&sb, "\tparts := []string{\"hello\", name, `raw %d`}\n", i)
		sb.WriteString("\tfor i := 0; i < n; i++ {\n")
		sb.WriteString("\t\tparts = append(parts, fmt.Sprintf(\"%d\\n\", i*0x1F))\n")
		sb.WriteString("\t}\n")
		sb.WriteString("\tif len(parts) > 3 && name != \"\" {\n")
		sb.WriteString("\t\treturn strings.Join(parts, \", \"), nil\n")
		sb.WriteString("\t}\n")
		sb.WriteString("\treturn \"\", fmt.Errorf(\"empty: %q\", name)\n")
		sb.WriteString("}\n")
	}
	return sb.String()
}

// countingNode wraps a SyntaxNode and counts how many nodes the query engine
// inspects (Type is called once per node visit).
type countingNode struct {
	SyntaxNode
	visits *atomic.Int64
}

func (n countingNode) Type() string {
	n.visits.Add(1)
	return n.SyntaxNode.Type()
}

func (n countingNode) Child(i int) SyntaxNode {
	ch := n.SyntaxNode.Child(i)
	if ch == nil {
		return nil
	}
	return countingNode{ch, n.visits}
}

func (n countingNode) Parent() SyntaxNode {
	p := n.SyntaxNode.Parent()
	if p == nil {
		return nil
	}
	return countingNode{p, n.visits}
}

func (n countingNode) ChildByFieldName(name string) SyntaxNode {
	ch := n.SyntaxNode.ChildByFieldName(name)
	if ch == nil {
		return nil
	}
	return countingNode{ch, n.visits}
}

func testCountTreeNodes(n SyntaxNode) int {
	total := 0
	stack := []SyntaxNode{n}
	for len(stack) > 0 {
		nd := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		total++
		for i := 0; i < nd.ChildCount(); i++ {
			stack = append(stack, nd.Child(i))
		}
	}
	return total
}

// testEditAndRender simulates one keystroke in the editor followed by one
// render of a 50-line viewport starting at line top.
func testEditAndRender(hl editor.DocumentHighlighter, doc *editor.Document, editLine, top int) {
	doc.SetCursorLineCol(editLine, 1)
	doc.Insert("x")
	hl.PrepareDocument(doc)
	for l := top; l < top+50 && l < doc.LineCount(); l++ {
		_ = hl.HighlightLine(l, doc.Line(l))
	}
}

func benchmarkEditAndRender(b *testing.B, hl editor.DocumentHighlighter, funcs int, at float64) {
	src := testLargeGoSource(funcs)
	doc := editor.NewDocument(src)
	hl.PrepareDocument(doc)
	line := int(float64(doc.LineCount()) * at)
	b.ResetTimer()
	start := time.Now()
	for i := 0; i < b.N; i++ {
		testEditAndRender(hl, doc, line+1, line)
	}
	b.ReportMetric(float64(time.Since(start).Microseconds())/float64(b.N)/1000, "ms/keystroke")
}

// BenchmarkEditAndRender measures one keystroke plus one 50-line render
// on a ~10k-line (~300KB) Go file at the top, middle and end of the file.
func BenchmarkEditAndRender(b *testing.B) {
	for _, pos := range []struct {
		name string
		at   float64
	}{{"top", 0.01}, {"middle", 0.5}, {"end", 0.99}} {
		b.Run("treesitter/"+pos.name, func(b *testing.B) {
			hl, _ := NewTreeSitterHighlighter(goLanguage)
			benchmarkEditAndRender(b, hl, 800, pos.at)
		})
		b.Run("chroma/"+pos.name, func(b *testing.B) {
			hl, _ := NewChromaHighlighter("go")
			benchmarkEditAndRender(b, hl, 800, pos.at)
		})
	}
}

// TestLazyHighlightersAreRaceFree exercises the lazily filled caches
// from several goroutines (documents are never mutated while shared).
func TestLazyHighlightersAreRaceFree(t *testing.T) {
	docs := []*editor.Document{
		editor.NewDocument(testLargeGoSource(12)),
		editor.NewDocument(testLargeGoSource(13)),
	}
	ts, _ := NewTreeSitterHighlighter(goLanguage)
	ch, _ := NewChromaHighlighter("go")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				doc := docs[(g+i/7)%2]
				for _, hl := range []editor.DocumentHighlighter{ts, ch} {
					if i%11 == 0 {
						hl.PrepareDocument(nil)
					}
					hl.PrepareDocument(doc)
					l := (g*37 + i*53) % doc.LineCount()
					text := doc.Line(l)
					spans := hl.HighlightLine(l, text)
					for k, sp := range spans {
						if sp.Start < 0 || sp.End > len(text) || sp.Start >= sp.End || (k > 0 && spans[k-1].End > sp.Start) {
							t.Errorf("invalid spans for line %d: %+v", l, spans)
							return
						}
					}
				}
			}
		}(g)
	}
	wg.Wait()
}

// testQueryCaptures runs query over src parsed with lang and renders each
// match as "name=text,name=text".
func testQueryCaptures(t *testing.T, lang *Language, query, src string) []string {
	t.Helper()
	q, err := ParseQuery(query)
	if err != nil {
		t.Fatalf("ParseQuery(%q): %v", query, err)
	}
	tree, err := lang.NewParser().Parse([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range q.Matches(tree.RootNode(), []byte(src)) {
		parts := make([]string, 0, len(m.Captures))
		for _, c := range m.Captures {
			parts = append(parts, c.Name+"="+src[c.Node.StartByte():c.Node.EndByte()])
		}
		out = append(out, strings.Join(parts, ","))
	}
	return out
}

func testEqualStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestQueryTopLevelQuantifierAccepted: `(comment)+` is the Tree-sitter
// documentation's own example of a top-level quantified pattern, but it was
// rejected with "quantifier cannot appear at top level".
func TestQueryTopLevelQuantifierAccepted(t *testing.T) {
	src := "package p\n\n// a\n// b\nvar x int\n"
	got := testQueryCaptures(t, goLanguage, `(comment)+ @doc`, src)
	if len(got) == 0 || got[0] != "doc=// a,doc=// b" {
		t.Fatalf("(comment)+ @doc matches = %q, want first match \"doc=// a,doc=// b\"", got)
	}
	want := testQueryCaptures(t, goLanguage, `((comment)+ @doc)`, src)
	if !testEqualStrings(got, want) {
		t.Fatalf("top-level (comment)+ = %q differs from grouped form %q", got, want)
	}
}

// TestQueryQuantifierBacktrackingIsNotExponential: when the pattern
// fails after a quantified or repeated child, the matcher re-explored every
// subset of the children (2^n): `(array (number)* (object))` against a
// 22-element JSON array took ~0.7s and doubled per element, so a 40-element
// array or a 40-argument call froze highlighting for hours.
func TestQueryQuantifierBacktrackingIsNotExponential(t *testing.T) {
	elems, args := 2000, 300
	if raceBuild {
		elems, args = 300, 80 // 2^80 steps would still never finish
	}
	arr := "[" + strings.Repeat("1, ", elems) + "1]"
	call := "package p\nvar _ = f(" + strings.Repeat("a, ", args) + "a)\n"
	cases := []struct {
		lang  *Language
		query string
		src   string
		want  int
	}{
		{jsonLanguage, `(array (number)* @n (object))`, arr, 0},
		{jsonLanguage, `(array (number)+ @n (string))`, arr, 0},
		{jsonLanguage, `(array (_)? (_)? (_)? (_)? (_)? (object))`, arr, 0},
		{jsonLanguage, `(array (number) (number) (number) (number) (object))`, arr, 0},
		{goLanguage, `(argument_list (identifier)* @args (comment))`, call, 0},
		{goLanguage, `(argument_list (_) (_) (_) (_) (_) (int_literal))`, call, 0},
		{jsonLanguage, `(array (number)* @n)`, arr, 1},
	}
	for _, c := range cases {
		done := make(chan int, 1)
		go func() {
			done <- len(testQueryCaptures(t, c.lang, c.query, c.src))
		}()
		select {
		case n := <-done:
			if n != c.want {
				t.Errorf("%s: %d matches, want %d", c.query, n, c.want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: still matching after 10s (exponential backtracking)", c.query)
		}
	}

	// The successful greedy match still captures every repetition.
	got := testQueryCaptures(t, jsonLanguage, `(array (number)* @n (string) @s)`, `[1, 2, 3, "x"]`)
	if want := []string{"n=1,n=2,n=3,s=\"x\""}; !testEqualStrings(got, want) {
		t.Fatalf("greedy quantifier captures = %q, want %q", got, want)
	}
	got = testQueryCaptures(t, jsonLanguage, `(array (number)* @n (number) @last)`, `[1, 2, 3]`)
	if want := []string{"n=1,n=2,last=3"}; !testEqualStrings(got, want) {
		t.Fatalf("quantifier giving back its last repetition = %q, want %q", got, want)
	}
}

// TestQueryPredicateBacktrackingIsBounded: when predicates keep rejecting
// candidates the matcher tries every combination of children, O(n^k) for k
// sibling patterns; three captured siblings with an unsatisfiable predicate
// over a 900-argument call took ~20s. The search per pattern and
// node is now bounded like Tree-sitter's match limit.
func TestQueryPredicateBacktrackingIsBounded(t *testing.T) {
	call := "package p\nvar _ = f(" + strings.Repeat("a, ", 900) + "a)\n"
	query := `(argument_list (identifier) @a (identifier) @b (identifier) @c (#eq? @a @b) (#not-eq? @b @c))`
	done := make(chan int, 1)
	go func() { done <- len(testQueryCaptures(t, goLanguage, query, call)) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("predicate-driven backtracking did not finish within 10s")
	}
}

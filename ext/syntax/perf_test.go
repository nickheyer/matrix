package syntax

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/nickheyer/matrix/ui/editor"
)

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

type countingTree struct {
	inner  SyntaxTree
	visits *atomic.Int64
}

func (t countingTree) RootNode() SyntaxNode {
	return countingNode{t.inner.RootNode(), t.visits}
}

func (t countingTree) Edit(e InputEdit) {}

type countingParser struct {
	inner  Parser
	visits *atomic.Int64
}

func (p countingParser) Parse(src []byte, _ SyntaxTree) (SyntaxTree, error) {
	tr, err := p.inner.Parse(src, nil)
	if err != nil {
		return nil, err
	}
	return countingTree{tr, p.visits}, nil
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

// TestTreeSitterKeystrokeWorkIsBoundedByViewport: after every edit
// PrepareDocument ran the highlight query over every node of the document and
// normalized spans for every line, although the editor only asks for the
// visible lines. The query work per keystroke must be proportional to the
// viewport, not the file.
func TestTreeSitterKeystrokeWorkIsBoundedByViewport(t *testing.T) {
	src := testLargeGoSource(800) // ~10k lines
	var visits atomic.Int64
	lang := &Language{
		Name:         "CountingGo",
		NewParser:    func() Parser { return countingParser{goLanguage.NewParser(), &visits} },
		DefaultQuery: goDefaultQuery,
	}
	hl, err := NewTreeSitterHighlighter(lang)
	if err != nil {
		t.Fatal(err)
	}
	doc := editor.NewDocument(src)
	tree, _ := goLanguage.NewParser().Parse([]byte(src), nil)
	total := testCountTreeNodes(tree.RootNode())

	hl.PrepareDocument(doc)
	visits.Store(0)
	testEditAndRender(hl, doc, 5000, 4980)
	got := visits.Load()
	if got > int64(total/10) {
		t.Fatalf("one keystroke + 50-line render inspected %d nodes; the document has %d (want < %d)", got, total, total/10)
	}

	// Lazily computed lines must equal a single full-document query pass.
	ref, _ := NewTreeSitterHighlighter(goLanguage)
	text := doc.Text()
	refTree, _ := goLanguage.NewParser().Parse([]byte(text), nil)
	full := ref.highlightTree(refTree, text, []byte(text))
	for l := 0; l < doc.LineCount(); l++ {
		a := hl.HighlightLine(l, doc.Line(l))
		if fmt.Sprint(a) != fmt.Sprint(full[l].spans) {
			t.Fatalf("line %d: lazy spans %v != full-pass spans %v", l, a, full[l].spans)
		}
	}
}

// TestTreeSitterLazyChunksMatchFullPassForSiblingPatterns checks the
// range-restricted query against a full pass for patterns that span sibling
// sequences, which may start before the requested block.
func TestTreeSitterLazyChunksMatchFullPassForSiblingPatterns(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("package p\n\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&sb, "// doc %d\n", i)
		if i%7 == 0 {
			fmt.Fprintf(&sb, "func F%d() {\n\tx := %d\n\t_ = x\n}\n", i, i)
		}
	}
	src := sb.String()
	query := goDefaultQuery + `
((comment)+ @keyword . (function_declaration name: (identifier) @function.builtin))
((comment) @string (comment) @number .)
(block . (_) @attribute)
`
	hl, err := NewTreeSitterHighlighter(goLanguage, WithQuery(query))
	if err != nil {
		t.Fatal(err)
	}
	doc := editor.NewDocument(src)
	hl.PrepareDocument(doc)
	tree, _ := goLanguage.NewParser().Parse([]byte(src), nil)
	full := hl.highlightTree(tree, src, []byte(src))
	for l := doc.LineCount() - 1; l >= 0; l-- {
		if a := hl.HighlightLine(l, doc.Line(l)); fmt.Sprint(a) != fmt.Sprint(full[l].spans) {
			t.Fatalf("line %d %q: lazy spans %v != full-pass spans %v", l, doc.Line(l), a, full[l].spans)
		}
	}
}

// countingLexer wraps a Chroma lexer and counts the tokens pulled from it.
type countingLexer struct {
	chroma.Lexer
	pulled *atomic.Int64
}

func (l countingLexer) Tokenise(opts *chroma.TokeniseOptions, text string) (chroma.Iterator, error) {
	it, err := l.Lexer.Tokenise(opts, text)
	if err != nil {
		return nil, err
	}
	return func() chroma.Token {
		tok := it()
		if tok != chroma.EOF {
			l.pulled.Add(1)
		}
		return tok
	}, nil
}

// TestChromaKeystrokeLexesOnlyUpToViewport: PrepareDocument lexed the
// entire document on every keystroke and normalized spans for every line even
// though only the visible lines are requested. Lexing is inherently
// left-to-right, but nothing after the last requested line needs lexing.
func TestChromaKeystrokeLexesOnlyUpToViewport(t *testing.T) {
	withoutChromaDeadlines(t)
	src := testLargeGoSource(300)
	var pulled atomic.Int64
	hl := &ChromaHighlighter{
		lexer:   countingLexer{chroma.Coalesce(lexers.Get("go")), &pulled},
		palette: PaletteFromTheme(nil),
	}
	doc := editor.NewDocument(src)
	_ = testHighlightAll(hl, doc)
	whole := pulled.Load()

	pulled.Store(0)
	testEditAndRender(hl, doc, 120, 100)
	if got := pulled.Load(); got > whole/10 {
		t.Fatalf("keystroke at line 120 + render of lines 100-149 pulled %d tokens; whole document is %d (want < %d)", got, whole, whole/10)
	}

	// Lazily lexed lines must equal a fresh full pass.
	ref, _ := NewChromaHighlighter("go")
	refDoc := editor.NewDocument(doc.Text())
	want := testHighlightAll(ref, refDoc)
	got := testHighlightAll(hl, doc)
	for l := range want {
		if fmt.Sprint(got[l]) != fmt.Sprint(want[l]) {
			t.Fatalf("line %d: lazy spans %v != reference %v", l, got[l], want[l])
		}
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

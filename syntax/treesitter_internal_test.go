package syntax

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/ui/editor"
)

type blockingTSParser struct {
	inner     Parser
	blockOnce atomic.Bool
	entered   chan struct{}
	release   chan struct{}
}

func (p *blockingTSParser) Parse(src []byte, oldTree SyntaxTree) (SyntaxTree, error) {
	if p.blockOnce.CompareAndSwap(true, false) {
		close(p.entered)
		<-p.release
	}
	return p.inner.Parse(src, oldTree)
}

func TestTreeSitterPrepareDocumentStaleWriteDoesNotOverwriteNil(t *testing.T) {
	bp := &blockingTSParser{
		inner:   goLanguage.NewParser(),
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	bp.blockOnce.Store(true)

	lang := &Language{
		Name:         "GoBlocking",
		NewParser:    func() Parser { return bp },
		DefaultQuery: goDefaultQuery,
	}
	hl, err := NewTreeSitterHighlighter(lang)
	if err != nil {
		t.Fatal(err)
	}

	doc := editor.NewDocument("package main\nfunc main() {}\n")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		hl.PrepareDocument(doc)
	}()

	<-bp.entered
	hl.PrepareDocument(nil)
	close(bp.release)
	wg.Wait()

	if hl.Tree() != nil {
		t.Fatalf("stale PrepareDocument overwrote PrepareDocument(nil): Tree()=%v, want nil", hl.Tree())
	}
	hl.mu.Lock()
	stillValid := hl.cachedValid
	hl.mu.Unlock()
	if stillValid {
		t.Fatal("expected cachedValid=false after PrepareDocument(nil)")
	}
}

var testParserSeeds = map[string][]string{
	"Go": {
		"package main\n\nimport (\n\t\"fmt\"\n\t_ \"embed\"\n)\n\n// Doc comment.\nfunc main() {\n\ta, b := 1, 2\n\ta, b = b, a\n\tfmt.Println(a, b) // trailing\n\tx := []int{1, 2}\n\tfor i, v := range x {\n\t\t_ = i + v\n\t}\n\tswitch y := any(a).(type) {\n\tcase int, string:\n\t\t_ = y\n\t}\n}\n",
		"package p\n\ntype Set[K comparable, V any] struct {\n\tA    int `json:\"a,omitempty\"`\n\tB, C string\n\t*Embedded\n}\n\nfunc (s *Set[K, V]) Get(k K) (v V, ok bool) { return v, false }\n\nfunc Map[S ~[]E, E any](s S, f func(E) E) S { return s }\n",
		"//go:build linux && amd64\n\npackage p\n\nvar s = `raw\r\nstring` + \"a\\n\\x41\\101\\u00e9\" + string('x') + string('\\'')\nvar n = 0x1p-2 + 1_000 + 0b1010 + 0o17 + 1e9i\n/* block\n   comment */\nfunc f() {\nOuter:\n\tfor {\n\t\tselect {\n\t\tcase v := <-ch:\n\t\t\t_ = v\n\t\t\tbreak Outer\n\t\tdefault:\n\t\t\tgoto Outer\n\t\t}\n\t}\n}\n",
	},
	"JSON": {
		`{"a": [1, -2.5e+3, 0, true, false, null], "b": {"c": "x\u0041\n\"q\""}, "a": {}, "t": [1, 2,],}`,
		"// lead\n{\n  /* block */ \"k\": 1, // trailing\n  \"é\": \"漢字\"\n}\n",
	},
	"TOML": {
		"# top\n[server]\nhost = \"x\" # inline\n# between pairs\nport = 8080\n\n[[products]]\nname = 'lit'\n[a.\"b.c\".d]\ndt = 1979-05-27T07:32:00-08:00\nld = 1979-05-27\nlt = 07:32:00\narr = [1, 2, # c\n  3]\nit = { x = 1, y = \"s\" }\nml = \"\"\"\nmulti \\\n line\"\"\"\nraw = '''\nraw\\n'''\nhex = 0xDEAD_beef\nf = -6.626e-34\ninf = +inf\n",
	},
}

var testMutationAlphabet = []string{
	"{", "}", "(", ")", "[", "]", "[[", "]]", "\"", "'", "`", "/*", "*/", "//", "#",
	"\n", "\r\n", "\r", "\t", " ", "\\", "=", ",", ":", ".", ";", "x", "1", "0x", "e+",
	"é", "漢", "\xff", "\xe6\xbc", "\x00", "\uFEFF", "\"\"\"", "'''", "func", "case", "a.", "fmt.",
	"a, b := ", "<-", "...", "~", "|", "true", "null", "-",
}

func testMutate(rng *rand.Rand, seed []byte) []byte {
	b := append([]byte(nil), seed...)
	muts := 1 + rng.Intn(8)
	for m := 0; m < muts; m++ {
		pos := rng.Intn(len(b) + 1)
		switch rng.Intn(4) {
		case 0, 1:
			ins := testMutationAlphabet[rng.Intn(len(testMutationAlphabet))]
			b = append(b[:pos:pos], append([]byte(ins), b[pos:]...)...)
		case 2:
			if pos < len(b) {
				end := min(len(b), pos+1+rng.Intn(8))
				b = append(b[:pos:pos], b[end:]...)
			}
		case 3:
			if len(b) > 0 {
				b[rng.Intn(len(b))] = byte(rng.Intn(256))
			}
		}
	}
	return b
}

// TestBuiltinCSTInvariantsRandomized parses the seeds and thousands of
// random mutations of them (unterminated strings/comments/raw strings, CR/CRLF,
// BOM, NUL, invalid UTF-8, stray brackets) and requires every tree to satisfy
// testValidateCST and every parse to finish quickly.
func TestBuiltinCSTInvariantsRandomized(t *testing.T) {
	langs := map[string]*Language{"Go": goLanguage, "JSON": jsonLanguage, "TOML": tomlLanguage}
	iters := 1500
	if testing.Short() {
		iters = 200
	}
	rng := rand.New(rand.NewSource(20261208))
	for name, lang := range langs {
		for si, seed := range testParserSeeds[name] {
			inputs := [][]byte{[]byte(seed), {}, []byte("\uFEFF" + seed), []byte(strings.ReplaceAll(seed, "\n", "\r\n"))}
			for i := 0; i < iters; i++ {
				inputs = append(inputs, testMutate(rng, []byte(seed)))
			}
			for ii, src := range inputs {
				start := time.Now()
				tree, err := lang.NewParser().Parse(src, nil)
				if err != nil || tree == nil {
					t.Fatalf("%s seed %d input %d: Parse error %v", name, si, ii, err)
				}
				if el := time.Since(start); el > 2*time.Second {
					t.Errorf("%s seed %d input %d: parse took %v", name, si, ii, el)
				}
				if err := testValidateCST(src, tree.RootNode(), name == "Go"); err != nil {
					t.Fatalf("%s seed %d input %d: %v\nsrc=%q", name, si, ii, err, src)
				}
			}
		}
	}
}

const testDeepEnv = "SYNTAX_AUDIT_DEEP_CHILD"

// TestDeeplyNestedInputDoesNotOverflowStack: the recursive-descent
// parsers (and the tree walks behind highlighting) recursed once per nesting
// level, so a few-megabyte file of `(`/`[` (1M levels for Go, 3M for
// JSON/TOML) killed the whole process with a fatal, unrecoverable "goroutine
// stack exceeds 1000000000-byte limit". The child process lowers the stack
// limit to 32MB so the same unbounded growth shows up with smaller inputs.
func TestDeeplyNestedInputDoesNotOverflowStack(t *testing.T) {
	depth := 150_000
	if raceBuild {
		depth = 30_000 // still three times the parsers' nesting limit
	}
	cases := []struct {
		lang *Language
		src  string
	}{
		{jsonLanguage, strings.Repeat("[", depth)},
		{jsonLanguage, strings.Repeat(`{"a":`, depth)},
		{tomlLanguage, "a = " + strings.Repeat("[", depth)},
		{tomlLanguage, "a = " + strings.Repeat("{b=", depth)},
		{goLanguage, "package p\nvar x = " + strings.Repeat("(", depth)},
		{goLanguage, "package p\nvar x = " + strings.Repeat("-", depth) + "1"},
		{goLanguage, "package p\nvar x " + strings.Repeat("*", depth) + "T"},
		{goLanguage, "package p\nvar x = T" + strings.Repeat("{", depth)},
		{goLanguage, "package p\nfunc f() " + strings.Repeat("{", depth)},
		{goLanguage, "package p\nfunc f() {" + strings.Repeat("L: ", depth) + "}"},
		{goLanguage, "package p\nfunc f() {if a {}" + strings.Repeat(" else if a {}", depth/4) + "}"},
		{goLanguage, "package p\nvar x " + strings.Repeat("[]", depth) + "T"},
		// Operator, selector and call chains are parsed iteratively but form
		// trees as deep as they are long; a comment inside the innermost
		// node is attached by walking down the whole chain.
		{goLanguage, "package p\nvar x = a /* c */" + strings.Repeat(" + a", depth)},
		{goLanguage, "package p\nvar x = a /* c */" + strings.Repeat(".b", depth)},
		{goLanguage, "package p\nvar x = f /* c */" + strings.Repeat("()", depth)},
		{goLanguage, "package p\ntype C interface{ A /* c */" + strings.Repeat(" | A", depth) + " }"},
		// A type parameter split off an expression: the `|` chain is
		// relabelled as type unions, and an array length stays a chain.
		{goLanguage, "package p\ntype T[P *C /* c */" + strings.Repeat(" | D", depth) + ",] int"},
		{goLanguage, "package p\ntype T[P *C /* c */" + strings.Repeat(" | D", depth) + "] int"},
	}
	if os.Getenv(testDeepEnv) == "1" {
		debug.SetMaxStack(testDeepMaxStack())
		for _, c := range cases {
			hl, err := NewTreeSitterHighlighter(c.lang)
			if err != nil {
				t.Fatal(err)
			}
			doc := editor.NewDocument(c.src)
			hl.PrepareDocument(doc)
			for i := 0; i < doc.LineCount(); i++ {
				_ = hl.HighlightLine(i, doc.Line(i))
			}
			tree := hl.Tree()
			_ = hl.Query().Matches(tree.RootNode(), []byte(c.src))
			tree.Edit(InputEdit{StartByte: 1, OldEndByte: 2, NewEndByte: 3})
		}
		// Editing a tree walks all of it. A tree far deeper than the lowered stack limit allows
		// a recursive walk to go must be edited all the same.
		root := &cstNode{endByte: 10}
		for cur, i := root, 0; i < 600_000; i++ {
			child := &cstNode{endByte: 10}
			cur.children = []*cstNode{child}
			cur = child
		}
		applyEditNode(root, InputEdit{StartByte: 1, OldEndByte: 2, NewEndByte: 3})
		if root.endByte != 11 || root.children[0].endByte != 11 {
			t.Fatalf("the edit did not shift the deep tree: root ends at %d", root.endByte)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestDeeplyNestedInputDoesNotOverflowStack$", "-test.count=1")
	cmd.Env = append(os.Environ(), testDeepEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := string(out)
		if i := strings.Index(msg, "fatal error"); i >= 0 {
			msg = msg[i:min(len(msg), i+200)]
		} else {
			msg = msg[:min(len(msg), 400)]
		}
		t.Fatalf("highlighting deeply nested input crashed the process: %v\n%s", err, msg)
	}
}

func testDeepMaxStack() int {
	if v := os.Getenv("SYNTAX_AUDIT_DEEP_STACK_MB"); v != "" {
		var mb int
		fmt.Sscan(v, &mb)
		return mb << 20
	}
	return 32 << 20
}

// testMinParseTime warms up once and returns the minimum wall time over 5 parses of src.
func testMinParseTime(t *testing.T, lang *Language, src []byte) time.Duration {
	t.Helper()
	p := lang.NewParser()
	if _, err := p.Parse(src, nil); err != nil {
		t.Fatalf("parse %s: %v", lang.Name, err)
	}
	best := time.Duration(1<<63 - 1)
	for i := 0; i < 5; i++ {
		start := time.Now()
		if _, err := p.Parse(src, nil); err != nil {
			t.Fatalf("parse %s: %v", lang.Name, err)
		}
		if d := time.Since(start); d < best {
			best = d
		}
	}
	return best
}

// testParsesLinearly parses the input of every generator at 1,000 and 16,000
// items (16x input) and fails when the min parse time grows by more than 64x.
// Taking the minimum over 5 warmed-up runs resists scheduler jitter, while the
// 64x bound gives 4x headroom above linear (16x) and stays 4x below quadratic
// (256x).
func testParsesLinearly(t *testing.T, lang *Language, gens map[string]func(n int) string) {
	t.Helper()
	const n, growth, limit = 1000, 16, 64.0
	names := make([]string, 0, len(gens))
	for name := range gens {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		small := testMinParseTime(t, lang, []byte(gens[name](n)))
		big := testMinParseTime(t, lang, []byte(gens[name](growth*n)))
		if ratio := float64(big) / float64(max(small, 50*time.Microsecond)); ratio > limit {
			t.Errorf("%s: %d items took %v, %d items %v (x%.1f for %dx the input; want at most x%v)",
				name, n, small, growth*n, big, ratio, growth, limit)
		}
	}
}

// TestGoParserScalesLinearly checks that the Go parser's work grows linearly
// with inputs that stress its lookaheads and its passes over the tree:
// thousands of comments, each spliced into its parent (generated constant
// tables, large APIs); runs of parameter names whose kind is only known at
// the end of the run; composite literals in for/if/switch headers, which need
// the matching closer; and type declarations whose brackets are split into a
// parameter and a constraint after the fact.
func TestGoParserScalesLinearly(t *testing.T) {
	gens := map[string]func(n int) string{
		"trailing comments in a const block": func(n int) string {
			var sb strings.Builder
			sb.WriteString("package p\nconst (\n")
			for i := 0; i < n; i++ {
				fmt.Fprintf(&sb, "\tC%d = %d // comment %d\n", i, i, i)
			}
			sb.WriteString(")\n")
			return sb.String()
		},
		"doc comments on top-level funcs": func(n int) string {
			var sb strings.Builder
			sb.WriteString("package p\n")
			for i := 0; i < n; i++ {
				fmt.Fprintf(&sb, "// F%d does things.\nfunc F%d() {}\n", i, i)
			}
			return sb.String()
		},
		"long unnamed parameter list": func(n int) string {
			return "package p\nfunc f(" + strings.Repeat("a, ", n) + "a) {}\n"
		},
		"unclosed composite literals in for headers": func(n int) string {
			return "package p\nfunc f() {\n" + strings.Repeat("for []int{\n", n)
		},
		"unclosed bracketed parameters": func(n int) string {
			return "package p\nfunc f(" + strings.Repeat("a [b, ", n) + ")\n"
		},
		"long unions deciding a type parameter list or an array length": func(n int) string {
			terms := strings.Repeat(" | D", n/2)
			return "package p\ntype T[P *C" + terms + " | ~E] int\ntype A[P *C" + terms + "] int\n"
		},
		// Each array length holds the next declaration: it must be parsed
		// once, not once per enclosing declaration. Fewer levels than the
		// nesting limit, which would turn the rest into flat ERROR leaves.
		"type declarations nested in array lengths": func(n int) string {
			return "package p\n" + strings.Repeat("type A [P * func() {\n", n/32)
		},
	}
	testParsesLinearly(t, goLanguage, gens)
}

// TestJSONParserScalesLinearly checks that the JSON parser's work grows
// linearly with hostile inputs: wide and deeply nested (unclosed) arrays and
// objects, comments everywhere, unterminated strings and comments, long
// escapes and runs of bytes that are not JSON.
func TestJSONParserScalesLinearly(t *testing.T) {
	testParsesLinearly(t, jsonLanguage, map[string]func(n int) string{
		"wide array":             func(n int) string { return "[" + strings.Repeat("1, ", n) + "1]" },
		"wide object":            func(n int) string { return "{" + strings.Repeat(`"key": -1.5e3, `, n) + `"k": null}` },
		"unclosed nested arrays": func(n int) string { return strings.Repeat("[", n/2) },
		"unclosed nested objects": func(n int) string {
			return strings.Repeat(`{"a": `, n/2)
		},
		"comments between values": func(n int) string {
			return "[" + strings.Repeat("// line\n/* block */ true,", n) + "false]"
		},
		"unterminated strings": func(n int) string { return "[" + strings.Repeat("\"abc\n", n) + "]" },
		"one string of escapes": func(n int) string {
			return `"` + strings.Repeat(`\nA\"`, n) + `"`
		},
		"unterminated block comment": func(n int) string { return "[1, /*" + strings.Repeat("x * / ", n) },
		"bytes that are not JSON":    func(n int) string { return "[" + strings.Repeat("@x#é", n) + "]" },
		"keys without values":        func(n int) string { return "{" + strings.Repeat(`"k" "v" :`, n) + "}" },
	})
}

// TestCSTEditKeepsRangesValid: SyntaxTree.Edit on a built-in tree left a
// node that started inside the replaced range at its old start, so after a
// deletion its range could lie beyond the end of the new text (and after its
// parent's end). Tree-sitter moves such starts to the end of the new text.
// Nodes entirely outside the edit must keep covering the same text and have
// points that match the new source.
func TestCSTEditKeepsRangesValid(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	langs := []struct {
		lang *Language
		src  string
	}{
		{jsonLanguage, testParserSeeds["JSON"][0]},
		{tomlLanguage, testParserSeeds["TOML"][0]},
		{goLanguage, testParserSeeds["Go"][0]},
	}
	for _, c := range langs {
		old := []byte(c.src)
		for iter := 0; iter < 300; iter++ {
			start := rng.Intn(len(old) + 1)
			oldEnd := min(len(old), start+rng.Intn(12))
			ins := []byte(strings.Repeat("é\n", rng.Intn(3)))
			newSrc := append(append(append([]byte(nil), old[:start]...), ins...), old[oldEnd:]...)

			tree, _ := c.lang.NewParser().Parse(old, nil)
			type snap struct {
				node SyntaxNode
				text string
			}
			var outside []snap
			stack := []SyntaxNode{tree.RootNode()}
			for len(stack) > 0 {
				nd := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if int(nd.EndByte()) < start || int(nd.StartByte()) > oldEnd {
					outside = append(outside, snap{nd, string(old[nd.StartByte():nd.EndByte()])})
				}
				for i := 0; i < nd.ChildCount(); i++ {
					stack = append(stack, nd.Child(i))
				}
			}

			edit := InputEdit{
				StartByte: uint32(start), OldEndByte: uint32(oldEnd), NewEndByte: uint32(start + len(ins)),
				StartPoint: pointForOffset(old, start), OldEndPoint: pointForOffset(old, oldEnd),
				NewEndPoint: pointForOffset(newSrc, start+len(ins)),
			}
			tree.Edit(edit)

			pt := newPointTable(newSrc)
			stack = []SyntaxNode{tree.RootNode()}
			for len(stack) > 0 {
				nd := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				s, e := nd.StartByte(), nd.EndByte()
				if s > e || int(e) > len(newSrc) {
					t.Fatalf("%s edit %+v: node %s has range [%d,%d) for new length %d", c.lang.Name, edit, nd.Type(), s, e, len(newSrc))
				}
				for i := 0; i < nd.ChildCount(); i++ {
					ch := nd.Child(i)
					if ch.StartByte() < s || ch.EndByte() > e {
						t.Fatalf("%s edit %+v: child %s [%d,%d) escapes parent %s [%d,%d)", c.lang.Name, edit, ch.Type(), ch.StartByte(), ch.EndByte(), nd.Type(), s, e)
					}
					stack = append(stack, ch)
				}
			}
			for _, o := range outside {
				s, e := o.node.StartByte(), o.node.EndByte()
				if got := string(newSrc[s:e]); got != o.text {
					t.Fatalf("%s edit %+v: node %s outside the edit now covers %q, want %q", c.lang.Name, edit, o.node.Type(), got, o.text)
				}
				if o.node.StartPoint() != pt.at(s) || o.node.EndPoint() != pt.at(e) {
					t.Fatalf("%s edit %+v: node %s points %v-%v, want %v-%v", c.lang.Name, edit, o.node.Type(), o.node.StartPoint(), o.node.EndPoint(), pt.at(s), pt.at(e))
				}
			}
		}
	}
}

// testNamedTree renders the named nodes of the tree under n as an
// S-expression with field names, e.g. `(pointer_type (type_identifier))`.
func testNamedTree(n SyntaxNode) string {
	var sb strings.Builder
	sb.WriteString("(")
	sb.WriteString(n.Type())
	for i := 0; i < n.ChildCount(); i++ {
		ch := n.Child(i)
		if !ch.IsNamed() {
			continue
		}
		sb.WriteString(" ")
		if f := n.FieldNameForChild(i); f != "" {
			sb.WriteString(f)
			sb.WriteString(": ")
		}
		sb.WriteString(testNamedTree(ch))
	}
	sb.WriteString(")")
	return sb.String()
}

// TestGoTypeParameterListOrArrayLength pins the reading of `type T[P ...`,
// which go/parser decides from the whole first expression in the brackets:
// `[P *C]` and `[P (C)]` are array lengths (a product and a call), but a ','
// after the expression, or a constraint that can only be a type (`*struct{}`,
// `([]int)`, a union with `~int`), makes the brackets a type parameter list.
// The parameters must have the same nodes as in a function's type parameter
// list, and `[P (C),]` and the other lists must not leave ERROR nodes.
func TestGoTypeParameterListOrArrayLength(t *testing.T) {
	const (
		ptrC   = "(pointer_type (type_identifier))"
		params = "(type_spec name: (type_identifier) type_parameters: (type_parameter_list (type_parameter_declaration name: (identifier) type: %s)%s) type: %s)"
		array  = "(type_spec name: (type_identifier) type: (array_type length: %s element: %s))"
		anyQ   = " (type_parameter_declaration name: (identifier) type: (type_identifier))"
		ident  = "(type_identifier)"
		strct  = "(struct_type (field_declaration_list))"
	)
	cases := []struct {
		decl, want string
	}{
		// Array lengths.
		{"type T[P *C] int", fmt.Sprintf(array, "(binary_expression left: (identifier) right: (identifier))", ident)},
		{"type T[P * C] int", fmt.Sprintf(array, "(binary_expression left: (identifier) right: (identifier))", ident)},
		{"type T [P (*int)]int", fmt.Sprintf(array, "(call_expression function: (identifier) arguments: (argument_list (unary_expression operand: (identifier))))", ident)},
		{"type T[P (C)] int", fmt.Sprintf(array, "(call_expression function: (identifier) arguments: (argument_list (identifier)))", ident)},
		{"type T[P *C | D] int", fmt.Sprintf(array, "(binary_expression left: (binary_expression left: (identifier) right: (identifier)) right: (identifier))", ident)},
		{"type T[N]int", fmt.Sprintf(array, "(identifier)", ident)},
		{"type T[N * 8]int", fmt.Sprintf(array, "(binary_expression left: (identifier) right: (int_literal))", ident)},
		// Type parameter lists.
		{"type T[P *C,] int", fmt.Sprintf(params, ptrC, "", ident)},
		{"type T[P *C, Q any] int", fmt.Sprintf(params, ptrC, anyQ, ident)},
		{"type T[P (*int),] int", fmt.Sprintf(params, "(parenthesized_type "+ptrC+")", "", ident)},
		{"type T[P (C), Q any] int", fmt.Sprintf(params, "(parenthesized_type (type_identifier))", anyQ, ident)},
		{"type T[P ([]int)] int", fmt.Sprintf(params, "(parenthesized_type (slice_type element: (type_identifier)))", "", ident)},
		{"type T[P *struct{}] struct{}", fmt.Sprintf(params, "(pointer_type "+strct+")", "", strct)},
		{"type T[P *struct{} | int] struct{}", fmt.Sprintf(params, "(type_union (pointer_type "+strct+") (type_identifier))", "", strct)},
		{"type T[P *C | ~int] int", fmt.Sprintf(params, "(type_union "+ptrC+" (negated_type (type_identifier)))", "", ident)},
		{"type T[P *C | D,] int", fmt.Sprintf(params, "(type_union "+ptrC+" (type_identifier))", "", ident)},
		{"type T[P (C) | D | []int] int", fmt.Sprintf(params, "(type_union (type_union (parenthesized_type (type_identifier)) (type_identifier)) (slice_type element: (type_identifier)))", "", ident)},
		{"type T[P *pkg.C | *List[int],] int", fmt.Sprintf(params, "(type_union (pointer_type (qualified_type package: (package_identifier) name: (type_identifier))) (pointer_type (generic_type type: (type_identifier) type_arguments: (type_arguments (type_identifier)))))", "", ident)},
		{"type T[P *<-chan int] int", fmt.Sprintf(params, "(pointer_type (channel_type value: (type_identifier)))", "", ident)},
		{"type T[P *func(int) bool] int", fmt.Sprintf(params, "(pointer_type (function_type parameters: (parameter_list (parameter_declaration type: (type_identifier))) result: (type_identifier)))", "", ident)},
		{"type T[P interface{ *int }] int", fmt.Sprintf(params, "(interface_type "+ptrC+")", "", ident)},
		{"type T[P any] = int", "(type_spec name: (type_identifier) type_parameters: (type_parameter_list (type_parameter_declaration name: (identifier) type: (type_identifier))) type: (type_identifier))"},
	}
	for _, c := range cases {
		src := []byte("package p\n" + c.decl + "\n")
		tree, _ := goLanguage.NewParser().Parse(src, nil)
		root := tree.RootNode()
		if errs := testErrorNodes(root, src); len(errs) > 0 {
			t.Errorf("%s: ERROR nodes %v", c.decl, errs)
		}
		if err := testValidateCST(src, root, true); err != nil {
			t.Errorf("%s: %v", c.decl, err)
		}
		decl := root.Child(1)
		if decl == nil || decl.Type() != "type_declaration" || decl.Child(1) == nil {
			t.Errorf("%s: no type declaration in %s", c.decl, testNamedTree(root))
			continue
		}
		if got := testNamedTree(decl.Child(1)); got != c.want {
			t.Errorf("%s\n got  %s\n want %s", c.decl, got, c.want)
		}
		// The same list in a function declaration is parsed as types from
		// the start; the type declaration must give the same nodes.
		tp := decl.Child(1).ChildByFieldName("type_parameters")
		if tp == nil {
			continue
		}
		fsrc := []byte("package p\nfunc F" + string(src[tp.StartByte():tp.EndByte()]) + "()\n")
		ftree, _ := goLanguage.NewParser().Parse(fsrc, nil)
		ftp := ftree.RootNode().Child(1).ChildByFieldName("type_parameters")
		if ftp == nil || testNamedTree(ftp) != testNamedTree(tp) {
			t.Errorf("%s: type parameters differ from the function form %s", c.decl, fsrc)
		}
	}
}

// TestGoParsesGorootWithoutErrors parses every .go file under GOROOT that
// go/parser accepts (the standard library, the commands, and the test data of
// the type checker and the compiler, which use valid but rarely seen syntax)
// and requires a structurally valid tree without a single ERROR node: every
// ERROR is drawn with the error curly underline. Files go/parser rejects are
// deliberately broken test data and are skipped. Under -race or -short only
// the type checker's test data and every tenth other file are parsed.
func TestGoParsesGorootWithoutErrors(t *testing.T) {
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Skipf("go env GOROOT: %v", err)
	}
	root := strings.TrimSpace(string(out))
	sample := testing.Short() || raceBuild
	seen, files, errNodes := 0, 0, 0
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		seen++
		if sample && seen%10 != 0 && !strings.Contains(filepath.ToSlash(path), "/internal/types/testdata/") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if _, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution|parser.ParseComments); err != nil {
			return nil
		}
		files++
		tree, _ := goLanguage.NewParser().Parse(src, nil)
		if err := testValidateCST(src, tree.RootNode(), true); err != nil {
			t.Errorf("%s: %v", path, err)
		}
		if errs := testErrorNodes(tree.RootNode(), src); len(errs) > 0 {
			if errNodes < 20 {
				t.Errorf("%s: ERROR nodes %v", path, errs)
			}
			errNodes += len(errs)
		}
		return nil
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	if files == 0 {
		t.Skip("no GOROOT sources found")
	}
	t.Logf("%d files accepted by go/parser parsed", files)
	if errNodes > 0 {
		t.Fatalf("%d ERROR nodes in %d files that go/parser accepts", errNodes, files)
	}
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

// docCommentRunVisits counts the nodes the query engine inspects while matching
// query, a doc-comment pattern, over a file whose run of n comments
// (commented-out code) is not followed by a function.
func docCommentRunVisits(t *testing.T, query string, n int) int64 {
	t.Helper()
	var sb strings.Builder
	sb.WriteString("package p\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, "// x := f(%d)\n", i)
	}
	sb.WriteString("var x int\n")
	src := []byte(sb.String())
	q, err := ParseQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	tree, _ := goLanguage.NewParser().Parse(src, nil)
	var visits atomic.Int64
	root := countingNode{tree.RootNode(), &visits}
	if got := len(q.Matches(root, src)); got != 0 {
		t.Fatalf("%d matches, want 0", got)
	}
	return visits.Load()
}

// TestQueryFailingRepetitionRunIsMatchedOnce: a pattern that starts with a
// repeated sibling and fails after the run, like the doc-comment pattern over
// commented-out code, was retried from every element of the run, each retry
// walking the rest of the run and giving it back one repetition at a time
// while rebuilding the list of repetitions. A 2000-line block took 2.5s per
// render and 4000 lines 19s. Every later start sees the same run end and the
// same rest of the pattern, so the work must stay linear in the run.
func TestQueryFailingRepetitionRunIsMatchedOnce(t *testing.T) {
	const n = 2000
	for _, query := range []string{
		`((comment)+ @doc . (function_declaration name: (identifier) @fn))`,
		`((comment)* @doc . (function_declaration name: (identifier) @fn))`,
	} {
		small, big := docCommentRunVisits(t, query, n), docCommentRunVisits(t, query, 4*n)
		if big > 6*small {
			t.Fatalf("%s: a run of %d comments inspected %d nodes, a run of %d inspected %d (x%.1f for 4x the input; want linear)",
				query, n, small, 4*n, big, float64(big)/float64(small))
		}
	}

	// A run that does reach a function still yields one match per run, and
	// with `*` a function after a failed run still matches on its own.
	src := "package p\n// a\n// b\nvar v int\n// c\n// d\n// e\nfunc F() {}\n"
	got := testQueryCaptures(t, goLanguage, `((comment)+ @doc . (function_declaration name: (identifier) @fn))`, src)
	if want := []string{"doc=// c,doc=// d,doc=// e,fn=F"}; !testEqualStrings(got, want) {
		t.Fatalf("doc comment matches = %q, want %q", got, want)
	}
	src = "package p\n// a\n// b\nvar v int\nfunc G() {}\n// c\nfunc H() {}\n"
	got = testQueryCaptures(t, goLanguage, `((comment)* @doc . (function_declaration) @f)`, src)
	if want := []string{"f=func G() {}", "doc=// c,f=func H() {}", "f=func H() {}"}; !testEqualStrings(got, want) {
		t.Fatalf("starred doc comment matches = %q, want %q", got, want)
	}
}

// incrementalGoParser parses with the built-in Go parser but, unlike it, does not carry the
// scratchParser marker, so TreeSitterHighlighter treats it like an incremental external
// parser: it edits the cached tree in place and passes it back as oldTree. wrap, when set,
// converts each fresh tree into the tree type under test.
type incrementalGoParser struct {
	mu   sync.Mutex
	olds []SyntaxTree
	wrap func(*cstTree) SyntaxTree
}

func (p *incrementalGoParser) Parse(src []byte, old SyntaxTree) (SyntaxTree, error) {
	p.mu.Lock()
	p.olds = append(p.olds, old)
	wrap := p.wrap
	p.mu.Unlock()
	t, err := goLanguage.NewParser().Parse(src, nil)
	if err != nil || wrap == nil {
		return t, err
	}
	return wrap(t.(*cstTree)), nil
}

func (p *incrementalGoParser) lastOld() SyntaxTree {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.olds[len(p.olds)-1]
}

func newIncrementalGoHighlighter(t *testing.T, p *incrementalGoParser) *TreeSitterHighlighter {
	t.Helper()
	hl, err := NewTreeSitterHighlighter(&Language{
		Name:         "IncrementalGo",
		NewParser:    func() Parser { return p },
		DefaultQuery: goDefaultQuery,
	})
	if err != nil {
		t.Fatal(err)
	}
	return hl
}

// treePositions renders every node's byte and point range, so two calls compare equal only if
// nothing in the tree moved in between.
func treePositions(n SyntaxNode) string {
	if n == nil {
		return ""
	}
	s := fmt.Sprintf("(%s %d-%d %v-%v", n.Type(), n.StartByte(), n.EndByte(), n.StartPoint(), n.EndPoint())
	for i := 0; i < n.ChildCount(); i++ {
		s += treePositions(n.Child(i))
	}
	return s + ")"
}

// copyableTree is a tree that can copy itself, as Tree-sitter trees can with ts_tree_copy.
type copyableTree struct {
	*cstTree
	copies *atomic.Int32
}

func (t copyableTree) Copy() SyntaxTree {
	t.copies.Add(1)
	return copyableTree{&cstTree{root: cloneCSTNode(t.root, nil)}, t.copies}
}

func cloneCSTNode(n, parent *cstNode) *cstNode {
	if n == nil {
		return nil
	}
	c := *n
	c.parent = parent
	c.children = make([]*cstNode, len(n.children))
	for i, ch := range n.children {
		c.children[i] = cloneCSTNode(ch, &c)
	}
	c.fields = append([]string(nil), n.fields...)
	return &c
}

// TestTreeSitterSharedTreeIsCopiedBeforeEdit: a tree that can copy itself keeps the
// incremental path after Tree has handed it out; the copy, not the caller's tree, is edited
// and passed to the parser.
func TestTreeSitterSharedTreeIsCopiedBeforeEdit(t *testing.T) {
	var copies atomic.Int32
	p := &incrementalGoParser{wrap: func(t *cstTree) SyntaxTree { return copyableTree{t, &copies} }}
	hl := newIncrementalGoHighlighter(t, p)
	doc := editor.NewDocument("package main\n\nfunc main() {}\n")
	hl.PrepareDocument(doc)

	lent := hl.Tree()
	before := treePositions(lent.RootNode())
	doc.SetCursor(0)
	doc.Insert("// header\n")
	hl.PrepareDocument(doc)

	if copies.Load() != 1 {
		t.Fatalf("Copy called %d times, want 1", copies.Load())
	}
	if after := treePositions(lent.RootNode()); after != before {
		t.Fatalf("the tree returned by Tree was edited:\nbefore %s\nafter  %s", before, after)
	}
	old := p.lastOld()
	if old == nil || old == lent {
		t.Fatalf("the parser must receive an edited copy of the shared tree, got %v", old)
	}
	if got, want := old.RootNode().EndByte(), lent.RootNode().EndByte()+uint32(len("// header\n")); got != want {
		t.Fatalf("the copy passed as oldTree was not edited: root ends at %d, want %d", got, want)
	}
}

// blockingEditTree blocks its first Edit until released.
type blockingEditTree struct {
	*cstTree
	entered chan struct{}
	release chan struct{}
}

func (t *blockingEditTree) Edit(e InputEdit) {
	if t.entered != nil {
		close(t.entered)
		<-t.release
	}
	t.cstTree.Edit(e)
}

// TestTreeSitterTreeWaitsForInFlightEdit: Tree read the cached tree under mu only, while
// PrepareDocument edits it under parseMu alone, so Tree could hand out a tree that was being
// edited at that moment.
func TestTreeSitterTreeWaitsForInFlightEdit(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	first.Store(true)
	p := &incrementalGoParser{wrap: func(t *cstTree) SyntaxTree {
		if first.CompareAndSwap(true, false) {
			return &blockingEditTree{cstTree: t, entered: entered, release: release}
		}
		return &blockingEditTree{cstTree: t}
	}}
	hl := newIncrementalGoHighlighter(t, p)
	doc := editor.NewDocument("package main\n\nfunc main() {}\n")
	hl.PrepareDocument(doc)
	editing := hl.cachedTree

	doc.SetCursor(0)
	doc.Insert("// header\n")
	prepared := make(chan struct{})
	go func() {
		defer close(prepared)
		hl.PrepareDocument(doc)
	}()
	<-entered

	got := make(chan SyntaxTree, 1)
	go func() { got <- hl.Tree() }()
	select {
	case tr := <-got:
		close(release)
		<-prepared
		t.Fatalf("Tree returned %p while PrepareDocument was editing %p", tr, editing)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-prepared
	if tr := <-got; tr == editing || tr == nil {
		t.Fatalf("Tree returned %p after the reparse, want the new tree (old %p)", tr, editing)
	}
}

// TestTreeSitterTreeReadersDoNotRaceWithReparse walks the tree returned by Tree on one
// goroutine while another edits the document and reparses it. Run with -race.
func TestTreeSitterTreeReadersDoNotRaceWithReparse(t *testing.T) {
	p := &incrementalGoParser{}
	hl := newIncrementalGoHighlighter(t, p)
	doc := editor.NewDocument("package main\n\nfunc main() {\n\tprintln(1)\n}\n")
	hl.PrepareDocument(doc)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if tr := hl.Tree(); tr != nil {
				_ = treePositions(tr.RootNode())
			}
		}
	}()
	for i := 0; i < 200; i++ {
		doc.SetCursor(0)
		doc.Insert("// c\n")
		hl.PrepareDocument(doc)
	}
	close(stop)
	wg.Wait()
}

// exclusiveParser counts the parsers a Language hands out and records whether any Parse call
// overlapped another on the same instance, which a real Tree-sitter parser does not allow.
type exclusiveParser struct {
	active  atomic.Int32
	overlap atomic.Bool
	parses  atomic.Int32
}

func (p *exclusiveParser) Parse(src []byte, _ SyntaxTree) (SyntaxTree, error) {
	if p.active.Add(1) > 1 {
		p.overlap.Store(true)
	}
	defer p.active.Add(-1)
	p.parses.Add(1)
	runtime.Gosched()
	return goLanguage.NewParser().Parse(src, nil)
}

func (p *exclusiveParser) ignoresOldTree() {}

// TestTreeSitterUncachedHighlightLineReusesParser: HighlightLine on a line PrepareDocument has
// not cached built a new Parser per call (for a Tree-sitter binding, a parser allocation per
// rendered line). It must reuse the highlighter's parser, serialized with every other use.
func TestTreeSitterUncachedHighlightLineReusesParser(t *testing.T) {
	p := &exclusiveParser{}
	var made atomic.Int32
	hl, err := NewTreeSitterHighlighter(&Language{
		Name:         "ExclusiveGo",
		NewParser:    func() Parser { made.Add(1); return p },
		DefaultQuery: goDefaultQuery,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := NewTreeSitterHighlighter(goLanguage)
	if err != nil {
		t.Fatal(err)
	}
	made.Store(0)

	const line = `func main() { println("hi", 42) }`
	want := ref.HighlightLine(0, line)
	if len(want) == 0 {
		t.Fatal("reference highlighter produced no spans")
	}
	for i := 0; i < 20; i++ {
		if got := hl.HighlightLine(i, line); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("uncached spans %v, want %v", got, want)
		}
	}
	if n := made.Load(); n != 0 {
		t.Fatalf("uncached HighlightLine called NewParser %d times, want 0", n)
	}

	// Uncached lines on several goroutines, racing with PrepareDocument on the same
	// highlighter, must never use the shared parser concurrently.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			doc := editor.NewDocument(fmt.Sprintf("package p\n\nvar v%d = %d\n", g, g))
			for i := 0; i < 50; i++ {
				if g%2 == 0 {
					doc.SetCursor(doc.Len())
					doc.Insert("// c\n")
					hl.PrepareDocument(doc)
				}
				_ = hl.HighlightLine(1000+i, fmt.Sprintf("x := %d", i))
			}
		}(g)
	}
	wg.Wait()
	if p.overlap.Load() {
		t.Fatal("the shared parser was used by two goroutines at once")
	}
	if n := made.Load(); n != 0 {
		t.Fatalf("NewParser called %d times after construction, want 0", n)
	}

	// A highlighter built without a parser must not panic on an uncached line.
	if sp := (&TreeSitterHighlighter{}).HighlightLine(0, "x"); sp != nil {
		t.Fatalf("zero TreeSitterHighlighter returned %v, want nil", sp)
	}
}

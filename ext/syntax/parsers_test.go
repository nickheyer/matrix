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
	"runtime/debug"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix/ui/editor"
)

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

func testCSTFind(root SyntaxNode, src []byte, kind, text string) bool {
	stack := []SyntaxNode{root}
	for len(stack) > 0 {
		nd := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if nd.Type() == kind && string(src[nd.StartByte():nd.EndByte()]) == text {
			return true
		}
		for i := nd.ChildCount() - 1; i >= 0; i-- {
			stack = append(stack, nd.Child(i))
		}
	}
	return false
}

// TestGoCSTKeepsListCommasAndSelectorDot pins the concrete Go cases the
// randomized check first found: commas in expression lists and the dot of an
// incomplete selector (the state of every line while typing `fmt.`) were
// consumed by the parser but never added to the tree, so they were left
// unhighlighted while every other comma and dot got @punctuation.
func TestGoCSTKeepsListCommasAndSelectorDot(t *testing.T) {
	src := "package p\nfunc f() {\n\ta, b := 1, 2\n\tfmt.\n}\n"
	hl, err := NewTreeSitterHighlighter(goLanguage)
	if err != nil {
		t.Fatal(err)
	}
	doc := editor.NewDocument(src)
	hl.PrepareDocument(doc)
	punct := hl.palette.Punctuation
	for _, c := range []struct {
		line int
		col  int
	}{{2, 2}, {2, 10}, {3, 4}} {
		text := doc.Line(c.line)
		spans := hl.HighlightLine(c.line, text)
		found := false
		for _, sp := range spans {
			if sp.Start <= c.col && c.col < sp.End && sp.FG == punct.FG {
				found = true
			}
		}
		if !found {
			t.Errorf("line %d %q col %d (%q): not highlighted as punctuation; spans=%+v", c.line, text, c.col, text[c.col], spans)
		}
	}
	tree, _ := goLanguage.NewParser().Parse([]byte(src), nil)
	if err := testValidateCST([]byte(src), tree.RootNode(), true); err != nil {
		t.Fatal(err)
	}
}

// TestTOMLCommentsInsideTableStayInsideTable pins the TOML case: a comment
// line between two pairs of a table was attached to the document root while the
// table node's range was later extended across it, leaving overlapping,
// out-of-order siblings.
func TestTOMLCommentsInsideTableStayInsideTable(t *testing.T) {
	src := []byte("[server]\nhost = \"x\"\n# between pairs\nport = 8080\n")
	tree, _ := tomlLanguage.NewParser().Parse(src, nil)
	if err := testValidateCST(src, tree.RootNode(), false); err != nil {
		t.Fatal(err)
	}
}

// TestGoOctalEscapeIsOneEscapeSequence: Go octal escapes are a backslash
// followed by exactly three octal digits; only `\1` was marked as the escape.
func TestGoOctalEscapeIsOneEscapeSequence(t *testing.T) {
	src := []byte("package p\nvar s = \"A\\101B\\x41\\u00e9\\U0001F600\"\n")
	tree, _ := goLanguage.NewParser().Parse(src, nil)
	for _, esc := range []string{`\101`, `\x41`, `\u00e9`, `\U0001F600`} {
		if !testCSTFind(tree.RootNode(), src, "escape_sequence", esc) {
			t.Errorf("escape %s is not a single escape_sequence node", esc)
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

// TestTOMLParserScalesLinearly checks that the TOML parser's work grows
// linearly with hostile inputs: many pairs and tables with comments, long
// dotted keys, deeply nested (unclosed) arrays and inline tables, unterminated
// strings, an unterminated multi-line string, date-times and runs of bytes
// that are not TOML.
func TestTOMLParserScalesLinearly(t *testing.T) {
	testParsesLinearly(t, tomlLanguage, map[string]func(n int) string{
		"many pairs": func(n int) string { return strings.Repeat("key = 1\n", n) },
		"tables with comments": func(n int) string {
			return strings.Repeat("[table.\"quoted\"] # c\nk = 'v' # c\n[[arr]]\n", n)
		},
		"long dotted key":                func(n int) string { return "a" + strings.Repeat(` . b."c"`, n) + " = 1\n" },
		"unclosed nested arrays":         func(n int) string { return "a = " + strings.Repeat("[", n/2) },
		"unclosed nested inline tables":  func(n int) string { return "a = " + strings.Repeat("{b = ", n/2) },
		"wide array":                     func(n int) string { return "a = [" + strings.Repeat("1, # c\n", n) + "2]\n" },
		"unterminated strings":           func(n int) string { return strings.Repeat("k = \"abc\nq = 'x\n", n) },
		"unterminated multi-line string": func(n int) string { return "k = \"\"\"" + strings.Repeat("line \\\n", n) },
		"date-times": func(n int) string {
			return strings.Repeat("d = 1979-05-27T07:32:00.999-08:00\nt = 07:32:00\n", n)
		},
		"bytes that are not TOML": func(n int) string { return strings.Repeat("@ = !é\n", n) },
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

// TestGoValidCodeParsesCorrectly: the Go parser discarded the scanner's
// automatic semicolons, so a statement beginning with `*`, `(`, `-` or `<-` on
// the next line was parsed as a continuation of the previous one (`x := n` +
// `*b = ...` became `n * b` followed by a stray ERROR `=`; `g()` + `(*p)++`
// became `g()(*p)++`), and a body-less func declaration (assembly or linkname
// stubs) swallowed the following declaration as its result type, so that
// function lost its name highlight. With `[...]T{}` array literals this
// produced ~4300 ERROR nodes over GOROOT/src, each drawn with the error curly
// underline on valid code.
func TestGoValidCodeParsesCorrectly(t *testing.T) {
	cases := []struct {
		src   string
		query string
		want  []string
	}{
		{"package p\nfunc f(b *[]byte, n int) {\n\tx := n\n\t*b = (*b)[x:]\n}\n",
			`(block (short_var_declaration) @s (assignment_statement) @a)`, []string{"s=x := n,a=*b = (*b)[x:]"}},
		{"package p\nfunc f(p *int) {\n\tg()\n\t(*p)++\n}\n",
			`(block (call_expression) @c (inc_statement) @i)`, []string{"c=g(),i=(*p)++"}},
		{"package p\nfunc f(ch chan int) {\n\tg()\n\t<-ch\n}\n",
			`(block (call_expression) @c (unary_expression) @u)`, []string{"c=g(),u=<-ch"}},
		{"package p\nfunc f() {\n\tx := 1\n\t-x\n}\n",
			`(block (short_var_declaration) (unary_expression) @u)`, []string{"u=-x"}},
		{"package p\n\n//go:linkname now runtime.now\nfunc now() (sec int64, nsec int32)\n\nfunc g() {}\n",
			`(function_declaration name: (identifier) @fn)`, []string{"fn=now", "fn=g"}},
		{"package p\nfunc len(v Type) int\n\n// doc\nfunc cap(v Type) int\n",
			`(function_declaration name: (identifier) @fn)`, []string{"fn=len", "fn=cap"}},
		{"package p\n\nfunc stub()\n\nfunc g() {}\n\nfunc (r *T) m()\nfunc h() {}\n",
			`[(function_declaration name: (identifier) @fn) (method_declaration name: (field_identifier) @fn)]`, []string{"fn=stub", "fn=g", "fn=m", "fn=h"}},
		{"package p\nvar a = [...]string{\"x\", \"y\"}\nvar b = [...]struct{ n int }{{1}, {2}}\n",
			`(composite_literal) @lit`, []string{"lit=[...]string{\"x\", \"y\"}", "lit=[...]struct{ n int }{{1}, {2}}"}},
		{"package p\nfunc f() {\n\tfor _, s := range [...]int{2, 4} {\n\t\t_ = s\n\t}\n}\n",
			`(for_statement body: (block) @b)`, []string{"b={\n\t\t_ = s\n\t}"}},
		{"package p\nfunc f() {\n\tif x := g(); x {\n\t}\n\tfor i := 0; i < 3; i++ {\n\t}\n\tswitch y := h(); y {\n\t}\n}\n",
			`(if_statement initializer: (_) @init condition: (_) @cond)`, []string{"init=x := g(),cond=x"}},
		// Unnamed results/parameters with qualified or generic types.
		{"package p\nfunc f() (string, obj.ABI, bool) { return \"\", 0, false }\n",
			`(function_declaration result: (parameter_list (parameter_declaration type: (_) @t)))`, []string{"t=string", "t=obj.ABI", "t=bool"}},
		{"package p\ntype C interface {\n\tPut(ActionID, io.ReadSeeker) (_ OutputID, size int64, _ error)\n\tGet(List[T], int) error\n}\n",
			`(method_spec name: (field_identifier) @m)`, []string{"m=Put", "m=Get"}},
		{"package p\nfunc f(a, b [4]int, c int) {}\n",
			`(parameter_declaration name: (identifier) @n)`, []string{"n=a", "n=b", "n=c"}},
		// Composite literals inside brackets or braces of a statement header.
		{"package p\nfunc f() {\n\tif _, ok := m[key{a, b}]; ok {\n\t\treturn\n\t}\n\tfor _, v := range []T{{A: B{1}}} {\n\t\t_ = v\n\t}\n}\n",
			`(composite_literal type: (_) @t)`, []string{"t=key", "t=[]T", "t=B"}},
		// Compound literal types need no parentheses in a header.
		{"package p\nfunc f() {\n\tif k != [32]byte{} && ok {\n\t}\n\tif m := map[int]int{1: 2}; len(m) > 0 {\n\t}\n}\n",
			`(composite_literal type: (_) @t)`, []string{"t=[32]byte", "t=map[int]int"}},
		// Array type declarations whose length starts with an identifier.
		{"package p\ntype sum [sha256.Size]byte\ntype mask [PageSize / 8]uint64\ntype A [N]int\ntype P[T *C] struct{}\ntype G[K comparable, V any] map[K]V\n",
			`(type_spec name: (type_identifier) @n type: (array_type) @a)`, []string{"n=sum,a=[sha256.Size]byte", "n=mask,a=[PageSize / 8]uint64", "n=A,a=[N]int", "n=P,a=[T *C] struct{}"}},
		{"package p\ntype S[T *net.IPNet | string, V net.IP | string] struct{}\n",
			`(type_spec name: (type_identifier) @n type_parameters: (type_parameter_list) @tp)`, []string{"n=S,tp=[T *net.IPNet | string, V net.IP | string]"}},
		// Type parameters on methods (newer Go syntax).
		{"package p\nfunc (r *Rand) N[Int intType](n Int) Int { return n }\n",
			`(method_declaration name: (field_identifier) @m type_parameters: (type_parameter_list) @tp)`, []string{"m=N,tp=[Int intType]"}},
		// Embedded generic struct field vs a field with an array type.
		{"package p\ntype S struct {\n\tCache[K, errValue[V]]\n\tbuf [4]byte\n}\n",
			`(field_declaration name: (field_identifier) @f)`, []string{"f=buf"}},
	}
	for _, c := range cases {
		tree, _ := goLanguage.NewParser().Parse([]byte(c.src), nil)
		if errs := testErrorNodes(tree.RootNode(), []byte(c.src)); len(errs) > 0 {
			t.Errorf("valid Go produced ERROR nodes %v:\n%s", errs, c.src)
		}
		if got := testQueryCaptures(t, goLanguage, c.query, c.src); !testEqualStrings(got, c.want) {
			t.Errorf("%s\n got  %q\n want %q\nsource:\n%s", c.query, got, c.want, c.src)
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

// TestGoTildeExpressionIsUnaryExpression: go/parser accepts `~x` wherever a
// unary expression may stand (only the type checker restricts it to
// constraints), so it is a unary_expression like `^x`, and the declarations
// and statements around it keep their structure.
func TestGoTildeExpressionIsUnaryExpression(t *testing.T) {
	src := "package p\nvar (\n\ta = ~b\n\t_ = ~byte(0)\n\tc int = ~\"s\"\n)\nfunc f() int {\n\tx = ~0\n\treturn ~x\n}\n"
	tree, _ := goLanguage.NewParser().Parse([]byte(src), nil)
	if errs := testErrorNodes(tree.RootNode(), []byte(src)); len(errs) > 0 {
		t.Errorf("ERROR nodes %v", errs)
	}
	if err := testValidateCST([]byte(src), tree.RootNode(), true); err != nil {
		t.Error(err)
	}
	got := testQueryCaptures(t, goLanguage, `(unary_expression operator: "~" operand: (_) @x) @u`, src)
	want := []string{"x=b,u=~b", "x=byte(0),u=~byte(0)", "x=\"s\",u=~\"s\"", "x=0,u=~0", "x=x,u=~x"}
	if !testEqualStrings(got, want) {
		t.Errorf("unary ~ expressions\n got  %q\n want %q", got, want)
	}
	got = testQueryCaptures(t, goLanguage, `(var_spec name: (identifier) @n)`, src)
	if want := []string{"n=a", "n=_", "n=c"}; !testEqualStrings(got, want) {
		t.Errorf("var specs\n got  %q\n want %q", got, want)
	}
	got = testQueryCaptures(t, goLanguage, `(var_spec type: (type_identifier) @t)`, src)
	if want := []string{"t=int"}; !testEqualStrings(got, want) {
		t.Errorf("var spec types\n got  %q\n want %q", got, want)
	}
}

// TestGoTildeHighlightsAsOperator: like the other operators, and as in
// tree-sitter-go's highlight query, `~` has the operator colour wherever it
// stands: in a constraint (`~int` in an interface or a type parameter list,
// including one split off a type declaration's brackets) and in an expression.
func TestGoTildeHighlightsAsOperator(t *testing.T) {
	src := "package p\n" +
		"type Number interface{ ~int | ~float64 }\n" +
		"func Map[S ~[]E, E any](s S) S { return s }\n" +
		"type T[P *C | ~int] int\n" +
		"var _ = ~x\n"
	hl, err := NewTreeSitterHighlighter(goLanguage)
	if err != nil {
		t.Fatal(err)
	}
	doc := editor.NewDocument(src)
	hl.PrepareDocument(doc)
	opFG := hl.palette.Operator.FG
	tildes := 0
	for line := 0; line < doc.LineCount(); line++ {
		text := doc.Line(line)
		spans := hl.HighlightLine(line, text)
		for col := 0; col < len(text); col++ {
			if text[col] != '~' {
				continue
			}
			tildes++
			ok := false
			for _, sp := range spans {
				if sp.Start <= col && col < sp.End && sp.FG == opFG {
					ok = true
				}
			}
			if !ok {
				t.Errorf("line %q: the ~ at column %d is not highlighted as an operator; spans %v", text, col, spans)
			}
		}
	}
	if tildes != 5 {
		t.Fatalf("checked %d tildes, want 5", tildes)
	}
}

// TestGoCompositeLiteralTypesHighlightAsTypes: the type of a composite
// literal was left as an `identifier` or `selector_expression`, so the default
// query coloured `Point` in `Point{X: 1}` as a variable and `Server` in
// `&http.Server{}` as a property, unlike `[]Point{}` or `map[K]V{}` whose
// types were already type nodes.
func TestGoCompositeLiteralTypesHighlightAsTypes(t *testing.T) {
	src := "package p\nvar a = Point{X: 1}\nvar b = &http.Server{Addr: \":80\"}\nvar c = List[int]{}\nvar d = []Point{{1, 2}}\n"
	hl, err := NewTreeSitterHighlighter(goLanguage)
	if err != nil {
		t.Fatal(err)
	}
	doc := editor.NewDocument(src)
	hl.PrepareDocument(doc)
	typeFG := hl.palette.Type.FG
	for _, c := range []struct {
		line int
		word string
	}{{1, "Point"}, {2, "Server"}, {3, "List"}, {3, "int"}, {4, "Point"}} {
		text := doc.Line(c.line)
		at := strings.Index(text, c.word)
		ok := false
		for _, sp := range hl.HighlightLine(c.line, text) {
			if sp.Start <= at && at+len(c.word) <= sp.End && sp.FG == typeFG {
				ok = true
			}
		}
		if !ok {
			t.Errorf("line %q: %q is not highlighted as a type", text, c.word)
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

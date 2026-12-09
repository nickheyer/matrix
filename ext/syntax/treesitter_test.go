package syntax_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/nickheyer/matrix/ext/syntax"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

func TestParseQueryPatternsPredicatesAndErrors(t *testing.T) {
	scm := `
; Sample comprehensive query
(identifier) @variable
((identifier) @constant (#match? @constant "^[A-Z_]+$"))
((identifier) @special (#not-match? @special "^tmp"))
((identifier) @keyword.custom (#any-of? @keyword.custom "self" "cls"))
((identifier) @eq_cap (#eq? @eq_cap "target"))
((identifier) @neq_cap (#not-eq? @neq_cap "ignored"))
(function_declaration
  name: (identifier) @function
  !type_parameters)
(call_expression
  function: (selector_expression
    field: (field_identifier) @function.method))
["func" "return"] @keyword
(block . (_) @first_stmt _)
(argument_list (identifier)* @arg)
(parameter_list (parameter_declaration)+ @param)
(type_spec (type_parameter_list)? @tparams)
((comment) (function_declaration) @documented_fn)
(pair key: (string) @property value: (_) @_val (#not-eq? @property @_val))
`
	q, err := syntax.ParseQuery(scm)
	if err != nil {
		t.Fatalf("ParseQuery failed: %v", err)
	}
	if q.PatternCount() != 15 {
		t.Fatalf("expected 15 patterns, got %d", q.PatternCount())
	}
	names := q.CaptureNames()
	if len(names) < 10 {
		t.Fatalf("expected capture names populated, got %+v", names)
	}

	// Empty / comment-only query is valid.
	emptyQ, err := syntax.ParseQuery("   ; just a comment\n")
	if err != nil || emptyQ.PatternCount() != 0 {
		t.Fatalf("expected empty query ok, got (%d, %v)", emptyQ.PatternCount(), err)
	}

	// Nil query safe no-ops.
	var nilQ *syntax.Query
	if nilQ.PatternCount() != 0 || nilQ.CaptureNames() != nil || nilQ.Matches(nil, nil) != nil || nilQ.Captures(nil, nil) != nil {
		t.Fatal("nil Query methods must be safe no-ops")
	}

	// Execute rich query with all predicates, anchors, quantifiers, sibling groups,
	// negated fields, wildcards, and alternations against real Go & JSON ASTs.
	goLang, _ := syntax.BuiltinLanguage("go")
	goTree, err := goLang.NewParser().Parse([]byte(`package main

// doc comment
func main() {
	x := 1
	y := 2
	foo(x, y)
}

func genericFn[T any](v T) T { return v }
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	execQ, err := syntax.ParseQuery(`
((comment) (function_declaration name: (identifier) @doc_fn))
(function_declaration name: (identifier) @plain_fn !type_parameters)
((identifier) @eq_lit (#eq? @eq_lit "main"))
((identifier) @neq_lit (#not-eq? @neq_lit "main"))
((identifier) @not_tmp (#not-match? @not_tmp "^tmp"))
(call_expression function: (identifier) @callee arguments: (argument_list "(" . (identifier) @first_arg (identifier)* @rest_args . ")"))
(block (short_var_declaration)+ @decls)
(function_declaration (type_parameter_list)? @tp)
((_) @wild)
(argument_list _ @any_wild)
(call_expression arguments: (argument_list (identifier) @a (identifier) @b (#eq? @a @b)))
(call_expression arguments: (argument_list (identifier) @c (identifier) @d (#not-eq? @c @d)))
`)
	if err != nil {
		t.Fatalf("execQ ParseQuery failed: %v", err)
	}
	execMatches := execQ.Matches(goTree.RootNode(), []byte(`package main

// doc comment
func main() {
	x := 1
	y := 2
	foo(x, y)
}

func genericFn[T any](v T) T { return v }
`))
	var sawDocFn, sawPlainMain, sawFirstArg, sawNeqCaps bool
	for _, m := range execMatches {
		for _, c := range m.Captures {
			switch c.Name {
			case "doc_fn":
				sawDocFn = true
			case "plain_fn":
				sawPlainMain = true
			case "first_arg":
				sawFirstArg = true
			case "c":
				sawNeqCaps = true
			}
		}
	}
	if !sawDocFn || !sawPlainMain || !sawFirstArg || !sawNeqCaps {
		t.Fatalf("expected rich query hits: doc_fn=%v plain_fn=%v first_arg=%v neq_caps=%v", sawDocFn, sawPlainMain, sawFirstArg, sawNeqCaps)
	}

	// Error cases.
	badQueries := []string{
		`(identifier`,
		`["a" "b"`,
		`()`,
		`[]`,
		`((#eq? @a "b"))`,
		`(#eq? @a "b")`,
		`(identifier)*`,
		`(identifier) @`,
		`(#match? @a "[invalid")`,
		`((identifier) @a (#eq? @a))`,
		`((identifier) @a (#eq? "x" "y"))`,
		`((identifier) @a (#match? @a not_a_string))`,
		`((identifier) @a (#any-of? @a))`,
		`((identifier) @a (#any-of? @a @b))`,
		`((identifier) @a (#unknown? @a "1"))`,
		`((identifier) @a (#eq? @a "unterminated`,
		`((identifier) @a (#eq? @a "trailing\`,
		`((identifier) @a (#`,
		`((identifier) @a !)`,
		`)`,
		`!field`,
		`field: (identifier)`,
		`((#unknown) @a)`,
		`((comment) !bad)`,
	}
	for _, bad := range badQueries {
		if _, err := syntax.ParseQuery(bad); err == nil {
			t.Fatalf("expected ParseQuery error for invalid query %q", bad)
		}
	}
}

func TestBuiltinGoCSTAndQueryPriority(t *testing.T) {
	goLang, ok := syntax.BuiltinLanguage("go")
	if !ok || goLang == nil {
		t.Fatal("expected built-in Go language")
	}

	src := `package demo

import (
	"fmt"
	. "math"
	alias "strings"
)

import "os"

const (
	MAX_LIMIT = 100
	PI        = 3.1415
	IMAG      = 2i
)

var (
	globalMap map[string][]int
	arr       [4]byte
	chOut     chan<- int
	chIn      <-chan string
	fnVar     func(int) error
	parenVar  (int)
	extVal    alias.Builder
)

// Runner demonstrates interface & generic CST coverage.
type (
	Runner interface {
		Run(ctx int, args ...string) error
		ioWriter
	}
	Box[T any, U comparable] struct {
		Val T
	}
)

// Config holds server options.
type Config struct {
	Host, Addr string ` + "`json:\"host\"`" + `
	Port       int
}

/* multi-line
   block comment */
func (c *Config) Greet(a, b string) (res string, err error) {
	if err := c.check(); err != nil {
		return "", err
	} else if len(a) == 0 && c.Port > 0 {
		msg := "hi\n" + ` + "`multi\nraw`" + ` + string('Z')
		cfg := Config{Host: msg, Port: 80}
		items := []int{1, 2, 3}
		slice := items[0:2]
		_ = slice
		var anyVal any = cfg.Host
		strVal, _ := anyVal.(string)
		defer fmt.Println(strVal, true, false, nil, iota)
		go func() {
			ch := make(chan int, 1)
			ch <- 1
			select {
			case v := <-ch:
				v += 2
				v++
			default:
			}
		}()
		return a, nil
	} else {
		for range []int{1} {
			continue
		}
	}
	for i := 0; i < MAX_LIMIT; i++ {
		switch x := any(i).(type) {
		case int:
			_ = -x
			fallthrough
		default:
			goto done
		}
	}
done:
	return "ok", nil
}

func Map[T any](in []T) []T { return in }
`
	th := &style.TokyoNight
	pal := syntax.PaletteFromTheme(th)

	hl, err := syntax.NewTreeSitterHighlighter(goLang, syntax.WithTheme(th))
	if err != nil {
		t.Fatalf("NewTreeSitterHighlighter(go): %v", err)
	}
	doc := editor.NewDocument(src)
	hl.PrepareDocument(doc)

	tree := hl.Tree()
	if tree == nil || tree.RootNode() == nil {
		t.Fatal("expected parsed Go CST")
	}
	root := tree.RootNode()
	if root.Type() != "source_file" || !root.IsNamed() {
		t.Fatalf("expected source_file root, got %q (named=%v)", root.Type(), root.IsNamed())
	}
	if root.Parent() != nil {
		t.Fatal("root Parent() must be nil")
	}

	// Verify SyntaxNode navigation, FieldNameForChild, ChildByFieldName, Points.
	var foundMethod syntax.SyntaxNode
	var walk func(n syntax.SyntaxNode)
	walk = func(n syntax.SyntaxNode) {
		if n == nil {
			return
		}
		if n.Type() == "method_declaration" {
			foundMethod = n
		}
		for i := 0; i < n.ChildCount(); i++ {
			ch := n.Child(i)
			if ch.Parent() != n {
				t.Fatalf("child %q Parent() mismatch", ch.Type())
			}
			walk(ch)
		}
	}
	walk(root)
	if foundMethod == nil {
		t.Fatal("expected method_declaration node in Go CST")
	}
	nameNode := foundMethod.ChildByFieldName("name")
	if nameNode == nil || nameNode.Type() != "field_identifier" {
		t.Fatalf("expected field_identifier name on method_declaration, got %+v", nameNode)
	}
	if nameNode.StartPoint().Row == 0 || nameNode.EndPoint().Column <= nameNode.StartPoint().Column {
		t.Fatalf("unexpected Point coords on method name: %+v..%+v", nameNode.StartPoint(), nameNode.EndPoint())
	}

	// Verify Query Captures sorted order.
	caps := hl.Query().Captures(root, []byte(src))
	if len(caps) == 0 {
		t.Fatal("expected captures from Go query")
	}
	for i := 1; i < len(caps); i++ {
		if caps[i].Node.StartByte() < caps[i-1].Node.StartByte() {
			t.Fatalf("Captures not sorted by StartByte at %d", i)
		}
	}

	// Verify per-line highlight contract & specific semantic roles across multi-line constructs.
	perLine := make([][]editor.TokenSpan, doc.LineCount())
	for i := 0; i < doc.LineCount(); i++ {
		line := doc.Line(i)
		sp := hl.HighlightLine(i, line)
		assertValidSpans(t, len(line), sp)
		perLine[i] = sp
	}

	// Line with "   block comment */" must be Comment color.
	var commentLine, escapeLine, rawLine2, ifLine int
	for i := 0; i < doc.LineCount(); i++ {
		ln := doc.Line(i)
		switch {
		case strings.Contains(ln, "block comment */"):
			commentLine = i
		case strings.Contains(ln, `msg := "hi\n"`):
			escapeLine = i
		case ln == "raw` + string('Z')":
			rawLine2 = i
		case strings.Contains(ln, "else if len(a)"):
			ifLine = i
		}
	}
	if !hasColorOnSpan(perLine[commentLine], pal.Comment.FG) {
		t.Fatalf("multi-line Go comment line %d missing Comment FG: %+v", commentLine, perLine[commentLine])
	}
	if !hasColorOnSpan(perLine[rawLine2], pal.String.FG) {
		t.Fatalf("multi-line Go raw string line %d missing String FG: %+v", rawLine2, perLine[rawLine2])
	}
	// Inside `msg := "hi\n"`, `\n` escape_sequence must split outer @string with @constant!
	if !hasColorOnSpan(perLine[escapeLine], pal.String.FG) || !hasColorOnSpan(perLine[escapeLine], pal.Constant.FG) {
		t.Fatalf("expected string + escape constant split on line %d: %+v", escapeLine, perLine[escapeLine])
	}
	// Inside `if len(name) == 0 && c.Port > 0 {`, `len` is builtin and `if` is keyword!
	if !hasColorOnSpan(perLine[ifLine], pal.Keyword.FG) || !hasColorOnSpan(perLine[ifLine], pal.Builtin.FG) {
		t.Fatalf("expected keyword + builtin on if line %d: %+v", ifLine, perLine[ifLine])
	}
}

func TestBuiltinJSONAndTOMLCST(t *testing.T) {
	th := &style.TokyoNight
	pal := syntax.PaletteFromTheme(th)

	// 1. JSON CST + Query
	jsonLang, ok := syntax.BuiltinLanguage("json")
	if !ok {
		t.Fatal("expected built-in JSON language")
	}
	jsonHL, err := syntax.NewTreeSitterHighlighter(jsonLang, syntax.WithTheme(th))
	if err != nil {
		t.Fatal(err)
	}
	jsonSrc := `{
  // JSONC comment
  /* block json comment */
  "service": "matrix\nui",
  "port": 8080,
  "ratio": -0.75e2,
  "enabled": true,
  "tags": ["tui", null, false],
  "bad": @
}`
	jsonSpans := assertDocHighlightsAllLinesValid(t, jsonHL, jsonSrc)
	if !hasColorOnSpan(jsonSpans[1], pal.Comment.FG) || !hasColorOnSpan(jsonSpans[2], pal.Comment.FG) {
		t.Fatalf("expected JSONC comments on lines 1/2, got %+v / %+v", jsonSpans[1], jsonSpans[2])
	}
	if !hasColorOnSpan(jsonSpans[3], pal.Property.FG) || !hasColorOnSpan(jsonSpans[3], pal.String.FG) || !hasColorOnSpan(jsonSpans[3], pal.Constant.FG) {
		t.Fatalf("expected Property + String + Constant(escape) on JSON line 3, got %+v", jsonSpans[3])
	}
	if !hasColorOnSpan(jsonSpans[4], pal.Number.FG) || !hasColorOnSpan(jsonSpans[6], pal.Constant.FG) {
		t.Fatalf("expected Number and Constant on JSON lines 4/6")
	}

	// Out-of-bounds node navigation checks.
	jTree, _ := jsonLang.NewParser().Parse([]byte(`{"a":1}`), nil)
	jRoot := jTree.RootNode()
	if jRoot.Child(-1) != nil || jRoot.FieldNameForChild(-1) != "" || jRoot.ChildByFieldName("") != nil || jRoot.ChildByFieldName("missing") != nil {
		t.Fatal("expected nil/empty for out-of-range node accessors")
	}

	// 2. TOML CST + Query
	tomlLang, ok := syntax.BuiltinLanguage("toml")
	if !ok {
		t.Fatal("expected built-in TOML language")
	}
	tomlHL, err := syntax.NewTreeSitterHighlighter(tomlLang, syntax.WithTheme(th))
	if err != nil {
		t.Fatal(err)
	}
	tomlSrc := `# Package manifest
[package]
name = "matrix-syntax"
version = '0.1.0'
published = 2026-12-07T12:00:00Z
local_dt = 2026-12-07T08:30:00
local_d = 2026-12-07
local_t = 08:30:00
notes = """
multi-line\tstring
second line
"""
raw_notes = '''
literal
multi-line
'''

[[bin]]
"quoted.key" = 0x1a_2b
oct = 0o755
bin = 0b1010
neg_float = -3.14e+2
ratio = inf
flags = [true, false]
server.cfg = { host = "localhost", port = 9000 }
malformed = ???
`
	tomlSpans := assertDocHighlightsAllLinesValid(t, tomlHL, tomlSrc)
	if !hasColorOnSpan(tomlSpans[0], pal.Comment.FG) {
		t.Fatalf("expected TOML comment on line 0, got %+v", tomlSpans[0])
	}
	if !hasColorOnSpan(tomlSpans[1], pal.Type.FG) {
		t.Fatalf("expected TOML [package] table header Type color on line 1, got %+v", tomlSpans[1])
	}
	if !hasColorOnSpan(tomlSpans[2], pal.Property.FG) || !hasColorOnSpan(tomlSpans[2], pal.String.FG) {
		t.Fatalf("expected TOML Property + String on line 2, got %+v", tomlSpans[2])
	}
	if !hasColorOnSpan(tomlSpans[4], pal.Constant.FG) || !hasColorOnSpan(tomlSpans[5], pal.Constant.FG) ||
		!hasColorOnSpan(tomlSpans[6], pal.Constant.FG) || !hasColorOnSpan(tomlSpans[7], pal.Constant.FG) {
		t.Fatalf("expected TOML RFC3339/local date/time Constant on lines 4..7")
	}
	if !hasColorOnSpan(tomlSpans[9], pal.String.FG) || !hasColorOnSpan(tomlSpans[9], pal.Constant.FG) {
		t.Fatalf("expected TOML multiline string + escape on line 9, got %+v", tomlSpans[9])
	}
	if !hasColorOnSpan(tomlSpans[10], pal.String.FG) {
		t.Fatalf("expected TOML multiline string continuation on line 10, got %+v", tomlSpans[10])
	}
	if !hasColorOnSpan(tomlSpans[13], pal.String.FG) || !hasColorOnSpan(tomlSpans[14], pal.String.FG) {
		t.Fatalf("expected TOML multiline literal string on lines 13/14")
	}
	if !hasColorOnSpan(tomlSpans[18], pal.Number.FG) || !hasColorOnSpan(tomlSpans[21], pal.Number.FG) || !hasColorOnSpan(tomlSpans[22], pal.Number.FG) {
		t.Fatalf("expected TOML hex int & floats Number color on lines 18/21/22")
	}

	if _, ok := syntax.BuiltinLanguage("unknown-lang"); ok {
		t.Fatal("expected BuiltinLanguage to return false for unknown language")
	}
}

// --- Custom External Language Adapter & Incremental Edit Verification ---

type mockExtNode struct {
	kind   string
	named  bool
	start  uint32
	end    uint32
	sp, ep syntax.Point
	parent *mockExtNode
	kids   []*mockExtNode
	fields []string
}

func (n *mockExtNode) Type() string             { return n.kind }
func (n *mockExtNode) IsNamed() bool            { return n.named }
func (n *mockExtNode) StartByte() uint32        { return n.start }
func (n *mockExtNode) EndByte() uint32          { return n.end }
func (n *mockExtNode) StartPoint() syntax.Point { return n.sp }
func (n *mockExtNode) EndPoint() syntax.Point   { return n.ep }
func (n *mockExtNode) ChildCount() int          { return len(n.kids) }
func (n *mockExtNode) Child(i int) syntax.SyntaxNode {
	if i < 0 || i >= len(n.kids) {
		return nil
	}
	return n.kids[i]
}
func (n *mockExtNode) FieldNameForChild(i int) string {
	if i < 0 || i >= len(n.fields) {
		return ""
	}
	return n.fields[i]
}
func (n *mockExtNode) ChildByFieldName(name string) syntax.SyntaxNode {
	for i, f := range n.fields {
		if f == name && i < len(n.kids) {
			return n.kids[i]
		}
	}
	return nil
}
func (n *mockExtNode) Parent() syntax.SyntaxNode {
	if n.parent == nil {
		return nil
	}
	return n.parent
}

type mockExtTree struct {
	root  *mockExtNode
	edits *[]syntax.InputEdit
}

func (t *mockExtTree) RootNode() syntax.SyntaxNode { return t.root }
func (t *mockExtTree) Edit(edit syntax.InputEdit) {
	*t.edits = append(*t.edits, edit)
}

type mockExtParser struct {
	edits *[]syntax.InputEdit
	trees *[]syntax.SyntaxTree
}

func (p *mockExtParser) Parse(src []byte, oldTree syntax.SyntaxTree) (syntax.SyntaxTree, error) {
	*p.trees = append(*p.trees, oldTree)
	root := &mockExtNode{kind: "module", named: true, start: 0, end: uint32(len(src))}
	// Tokenize words separated by spaces as identifiers/numbers.
	i := 0
	for i < len(src) {
		if src[i] == ' ' || src[i] == '\n' {
			i++
			continue
		}
		s := i
		for i < len(src) && src[i] != ' ' && src[i] != '\n' {
			i++
		}
		word := string(src[s:i])
		kind := "identifier"
		if word == "let" {
			kind = "let"
			node := &mockExtNode{kind: kind, named: false, start: uint32(s), end: uint32(i), parent: root}
			root.kids = append(root.kids, node)
			root.fields = append(root.fields, "")
			continue
		}
		node := &mockExtNode{kind: kind, named: true, start: uint32(s), end: uint32(i), parent: root}
		root.kids = append(root.kids, node)
		root.fields = append(root.fields, "name")
	}
	return &mockExtTree{root: root, edits: p.edits}, nil
}

func TestTreeSitterExternalAdapterIncrementalEditAndCache(t *testing.T) {
	var edits []syntax.InputEdit
	var oldTrees []syntax.SyntaxTree

	extLang := &syntax.Language{
		Name: "MiniLang",
		NewParser: func() syntax.Parser {
			return &mockExtParser{edits: &edits, trees: &oldTrees}
		},
		DefaultQuery: `"let" @keyword (identifier) @variable`,
	}

	th := &style.RosePine
	pal := syntax.PaletteFromTheme(th)

	hl, err := syntax.NewTreeSitterHighlighter(nil,
		syntax.WithLanguage(extLang),
		syntax.WithQuery(`"let" @keyword (module name: (identifier) @function)`),
		syntax.WithTheme(th),
	)
	if err != nil {
		t.Fatal(err)
	}
	if hl.Language() != extLang {
		t.Fatal("Language() mismatch")
	}

	doc := editor.NewDocument("let alpha")
	hl.PrepareDocument(doc)
	hl.PrepareDocument(doc) // second call same version -> cached, no second Parse
	if len(oldTrees) != 1 || oldTrees[0] != nil {
		t.Fatalf("expected exactly 1 initial parse with oldTree=nil, got %d", len(oldTrees))
	}

	sp := hl.HighlightLine(0, doc.Line(0))
	assertValidSpans(t, len(doc.Line(0)), sp)
	if !hasColorOnSpan(sp, pal.Keyword.FG) || !hasColorOnSpan(sp, pal.Function.FG) {
		t.Fatalf("expected custom query keyword + function colors, got %+v", sp)
	}

	// Edit doc -> bumps version -> InputEdit computed and oldTree passed!
	doc.SetCursor(len("let alpha"))
	doc.Insert(" beta")
	hl.PrepareDocument(doc)
	if len(edits) != 1 {
		t.Fatalf("expected 1 InputEdit recorded on incremental update, got %d", len(edits))
	}
	if edits[0].StartByte != uint32(len("let alpha")) || edits[0].NewEndByte != uint32(len("let alpha beta")) {
		t.Fatalf("unexpected InputEdit: %+v", edits[0])
	}
	if len(oldTrees) != 2 || oldTrees[1] == nil {
		t.Fatalf("expected second parse to receive non-nil edited oldTree")
	}

	// Standalone fallback on uncached line.
	fb := hl.HighlightLine(5, "let gamma")
	assertValidSpans(t, len("let gamma"), fb)
	if !hasColorOnSpan(fb, pal.Keyword.FG) || !hasColorOnSpan(fb, pal.Function.FG) {
		t.Fatalf("expected standalone fallback highlight, got %+v", fb)
	}

	// Built-in CST Edit method coverage.
	goLang, _ := syntax.BuiltinLanguage("go")
	goParser := goLang.NewParser()
	goTree, err := goParser.Parse([]byte("package main\nfunc a() {}\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	goTree.Edit(syntax.InputEdit{
		StartByte:   8,
		OldEndByte:  12,
		NewEndByte:  15,
		StartPoint:  syntax.Point{Row: 0, Column: 8},
		OldEndPoint: syntax.Point{Row: 0, Column: 12},
		NewEndPoint: syntax.Point{Row: 0, Column: 15},
	})

	// Error cases on NewTreeSitterHighlighter & nil safety.
	if _, err := syntax.NewTreeSitterHighlighter(nil); err == nil {
		t.Fatal("expected error when Language is nil")
	}
	if _, err := syntax.NewTreeSitterHighlighter(&syntax.Language{Name: "NoParser"}); err == nil {
		t.Fatal("expected error when NewParser is nil")
	}
	if _, err := syntax.NewTreeSitterHighlighter(&syntax.Language{Name: "NilParser", NewParser: func() syntax.Parser { return nil }}); err == nil {
		t.Fatal("expected error when NewParser returns nil")
	}
	if _, err := syntax.NewTreeSitterHighlighter(goLang, syntax.WithQuery("(unclosed")); err == nil {
		t.Fatal("expected error for invalid WithQuery")
	}

	hl.PrepareDocument(nil)
	var nilTS *syntax.TreeSitterHighlighter
	nilTS.PrepareDocument(doc)
	if nilTS.HighlightLine(0, "x") != nil || nilTS.Language() != nil || nilTS.Query() != nil || nilTS.Tree() != nil {
		t.Fatal("nil TreeSitterHighlighter methods must be safe no-ops")
	}

	// Concurrent PrepareDocument + HighlightLine under -race.
	goHL, err := syntax.NewTreeSitterHighlighter(goLang)
	if err != nil {
		t.Fatal(err)
	}
	goDoc := editor.NewDocument("package main\nfunc main() { println(\"hi\") }\n")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 20; k++ {
				goHL.PrepareDocument(goDoc)
				sp := goHL.HighlightLine(1, goDoc.Line(1))
				assertValidSpans(t, len(goDoc.Line(1)), sp)
			}
		}()
	}
	wg.Wait()
}

func assertNoErrorNodes(t *testing.T, langName string, root syntax.SyntaxNode, src string) {
	t.Helper()
	if root == nil {
		t.Fatalf("%s: nil root node", langName)
	}
	var errs []string
	var walk func(n syntax.SyntaxNode)
	walk = func(n syntax.SyntaxNode) {
		if n == nil {
			return
		}
		if n.Type() == "ERROR" {
			sb := int(n.StartByte())
			eb := int(n.EndByte())
			snippet := ""
			if sb >= 0 && eb <= len(src) && sb <= eb {
				snippet = src[sb:eb]
			}
			errs = append(errs, fmt.Sprintf("[%d:%d] %q", sb, eb, snippet))
		}
		for i := 0; i < n.ChildCount(); i++ {
			walk(n.Child(i))
		}
	}
	walk(root)
	if len(errs) > 0 {
		t.Fatalf("%s: unexpected ERROR nodes in valid fixture: %s", langName, strings.Join(errs, ", "))
	}
}

// testParseGoRoot parses src with the built-in Go parser and returns the root.
func testParseGoRoot(t *testing.T, src string) syntax.SyntaxNode {
	t.Helper()
	goLang, _ := syntax.BuiltinLanguage("go")
	tr, err := goLang.NewParser().Parse([]byte(src), nil)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return tr.RootNode()
}

// TestQuerySiblingPatternMatchesOncePerFirstSibling: a top-level pattern of
// siblings matches once for every node its first element matches, never
// twice for the same start, and an anchor between its elements requires
// them to be immediate siblings.
func TestQuerySiblingPatternMatchesOncePerFirstSibling(t *testing.T) {
	sibSrc := "package main\nvar x = 1\n// doc\nfunc target() {}\n"
	sibQ, err := syntax.ParseQuery(`((_) (function_declaration name: (identifier) @fn))`)
	if err != nil {
		t.Fatal(err)
	}
	// package_clause, var_declaration and comment all precede the
	// function_declaration: one match for each of them.
	if got := len(sibQ.Matches(testParseGoRoot(t, sibSrc), []byte(sibSrc))); got != 3 {
		t.Fatalf("((_) (function_declaration)) matches = %d, want 3 (one per preceding sibling)", got)
	}

	adjSrc := "package main\n// c1\n// c2\nfunc f1() {}\n"
	adjQ, err := syntax.ParseQuery(`((comment) . (function_declaration name: (identifier) @fn))`)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(adjQ.Matches(testParseGoRoot(t, adjSrc), []byte(adjSrc))); got != 1 {
		t.Fatalf("anchored sibling group matches = %d, want 1", got)
	}
}

// TestQueryNestedGroupMatchesAllItsChildren: a group of sibling patterns
// nested in a node pattern matches only where all of its children match, and
// keeps its capture, on its own, as an alternation branch and when quantified.
func TestQueryNestedGroupMatchesAllItsChildren(t *testing.T) {
	src := "package main\nfunc f() {\n\t// note\n\treturn\n}\nfunc g() {\n\t// only comment\n\tx := 1\n}\n"
	root := testParseGoRoot(t, src)

	grpQ, err := syntax.ParseQuery(`(block ((comment) (return_statement)) @grp)`)
	if err != nil {
		t.Fatal(err)
	}
	grpMatches := grpQ.Matches(root, []byte(src))
	if len(grpMatches) != 1 || len(grpMatches[0].Captures) != 1 || grpMatches[0].Captures[0].Name != "grp" {
		t.Fatalf("nested group capture mismatch: %+v", grpMatches)
	}

	// Only f()'s block has both a comment and a return statement; g()'s
	// block has the comment alone.
	altGrpQ, err := syntax.ParseQuery(`(block [((comment) (return_statement)) (break_statement)] @hit)`)
	if err != nil {
		t.Fatal(err)
	}
	altGrpMatches := altGrpQ.Matches(root, []byte(src))
	if len(altGrpMatches) != 1 || len(altGrpMatches[0].Captures) != 1 || altGrpMatches[0].Captures[0].Name != "hit" {
		t.Fatalf("group in an alternation matches = %+v, want 1 hit", altGrpMatches)
	}

	plusGrpQ, err := syntax.ParseQuery(`(block ((comment) (return_statement))+ @plus_grp)`)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(plusGrpQ.Matches(root, []byte(src))); got != 1 {
		t.Fatalf("quantified group matches = %d, want 1", got)
	}
}

// TestQueryAlternationPredicatesApplyToTheirBranch: a predicate inside an
// alternation branch constrains only that branch, and a node the predicate
// rejects is still matched by a later branch.
func TestQueryAlternationPredicatesApplyToTheirBranch(t *testing.T) {
	src := "package main\nfunc demo() { alpha(); beta(); gamma() }\n"
	root := testParseGoRoot(t, src)
	countCaptures := func(query string) map[string]int {
		t.Helper()
		q, err := syntax.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		counts := map[string]int{}
		for _, m := range q.Matches(root, []byte(src)) {
			for _, c := range m.Captures {
				counts[c.Name]++
			}
		}
		return counts
	}

	got := countCaptures(`[
  ((identifier) @first (#eq? @first "alpha"))
  ((identifier) @second (#eq? @second "beta"))
]`)
	if got["first"] != 1 || got["second"] != 1 {
		t.Fatalf("branch-local predicate counts: first=%d second=%d, want 1 and 1", got["first"], got["second"])
	}

	got = countCaptures(`[
  ((identifier) @special (#eq? @special "alpha"))
  (identifier) @normal
]`)
	if got["special"] != 1 || got["normal"] != 3 { // alpha is special; demo, beta and gamma normal
		t.Fatalf("branch fallback counts: special=%d normal=%d, want 1 and 3", got["special"], got["normal"])
	}
}

// TestQueryNotEqPassesForAbsentOptionalCapture: #not-eq? on an optional
// capture that matched nothing does not reject the match, whether it compares
// the capture with a string or with another capture.
func TestQueryNotEqPassesForAbsentOptionalCapture(t *testing.T) {
	src := "package main\nfunc plain() {}\nfunc bad[BAD any]() {}\nfunc good[T any]() {}\n"
	q, err := syntax.ParseQuery(`(function_declaration name: (identifier) @fn . (type_parameter_list)? @tp . (parameter_list) (#not-eq? @tp "[BAD any]") (#not-eq? @fn @tp))`)
	if err != nil {
		t.Fatal(err)
	}
	var fns []string
	for _, m := range q.Matches(testParseGoRoot(t, src), []byte(src)) {
		for _, c := range m.Captures {
			if c.Name == "fn" {
				fns = append(fns, src[c.Node.StartByte():c.Node.EndByte()])
			}
		}
	}
	if strings.Join(fns, ",") != "plain,good" {
		t.Fatalf("optional #not-eq? captured functions %v, want [plain good]", fns)
	}
}

// TestQueryPredicateRejectionTriesOtherChildBindings: when a predicate
// rejects the first children bound to a node's child patterns, the matcher
// tries later children before giving up on the node.
func TestQueryPredicateRejectionTriesOtherChildBindings(t *testing.T) {
	src := "package main\nfunc test() {\n\tfoo(x, y, x)\n\tbar(a, b, b)\n\tbaz(p, q, r)\n}\n"
	q, err := syntax.ParseQuery(`(call_expression function: (identifier) @callee arguments: (argument_list (identifier) @a (identifier) @b (#eq? @a @b)))`)
	if err != nil {
		t.Fatal(err)
	}
	var callees []string
	for _, m := range q.Matches(testParseGoRoot(t, src), []byte(src)) {
		for _, c := range m.Captures {
			if c.Name == "callee" {
				callees = append(callees, src[c.Node.StartByte():c.Node.EndByte()])
			}
		}
	}
	if strings.Join(callees, ",") != "foo,bar" {
		t.Fatalf("callees with two equal arguments = %v, want [foo bar]", callees)
	}
}

// TestQueryCaptureNamesMayBeUnicode: capture names may contain any Unicode
// letters, as in Tree-sitter.
func TestQueryCaptureNamesMayBeUnicode(t *testing.T) {
	q, err := syntax.ParseQuery(`((identifier) @αβ_café (#eq? @αβ_café "ok"))`)
	if err != nil {
		t.Fatalf("ParseQuery with a UTF-8 capture name: %v", err)
	}
	if names := q.CaptureNames(); len(names) != 1 || names[0] != "αβ_café" {
		t.Fatalf("CaptureNames = %v, want [αβ_café]", names)
	}
	src := "package main\nvar ok = 1\n"
	if got := len(q.Matches(testParseGoRoot(t, src), []byte(src))); got != 1 {
		t.Fatalf("UTF-8 capture matches = %d, want 1", got)
	}
}

func TestBuiltinParsersZeroErrorsAndEdgeCases(t *testing.T) {
	goLang, _ := syntax.BuiltinLanguage("go")
	jsonLang, _ := syntax.BuiltinLanguage("json")
	tomlLang, _ := syntax.BuiltinLanguage("toml")

	// 1. Rich valid Go fixture covering for-range k,v, select case v := <-ch, labels, generics, constraints.
	richGo := `package demo

import (
	"fmt"
	alias "strings"
)

type Number interface {
	~int | ~int64
}

type Box[T any, U comparable] struct {
	Val  T
	Next *Box[T, U]
}

func (b *Box[T, U]) Get() T {
	return b.Val
}

func (Box[T, U]) Zero() (res T) {
	return res
}

func Map[T any, U Number](xs []T, b Box[T, U]) Box[T, U] {
	return b
}

func complexFlow(xs []int, ch chan int) int {
	var sum int
	for k, v := range xs {
		sum += k + v
	}
	var k2, v2 int
	for k2, v2 = range []int{1, 2, 3} {
		sum += k2 + v2
	}
	for range xs {
		break
	}
outer:
	for i := 0; i < 2; i++ {
		select {
		case v := <-ch:
			sum += v
		case v, ok := <-ch:
			if ok {
				sum += v
			}
		case ch <- 1:
			continue outer
		default:
			goto done
		}
	}
done:
	b := Box[int, int64]{Val: sum}
	_ = Map[int, int64](xs, b)
	var aliasFn alias.Builder
	_ = fmt.Sprint(b.Get(), aliasFn.String())
	return sum
}
`
	goTree, err := goLang.NewParser().Parse([]byte(richGo), nil)
	if err != nil {
		t.Fatal(err)
	}
	assertNoErrorNodes(t, "Go", goTree.RootNode(), richGo)

	// 2. Rich valid JSON/JSONC fixture has zero ERROR nodes.
	richJSON := `{
  // single-line comment
  /* multi-line comment */
  "name": "matrix\n\t\"ui\"\u0041",
  "nums": [0, -42, 3.1415, -1.5e-3, 1E+10],
  "flags": [true, false, null],
  "nested": {"k": {"inner": []}}
}
`
	jsonTree, err := jsonLang.NewParser().Parse([]byte(richJSON), nil)
	if err != nil {
		t.Fatal(err)
	}
	assertNoErrorNodes(t, "JSON", jsonTree.RootNode(), richJSON)

	// 3. Rich valid TOML fixture + dotted quoted keys + valid hex/oct/bin ints have zero ERROR nodes.
	richTOML := `# config
[server]
"tls.cert" = "/etc/cert.pem"
server."tls.key" = "/etc/key.pem"
"a"."b" = 1_000
hex = 0x1a_2b
oct = 0o755
bin = 0b1010_0101
inline = { host = "localhost", "port" = 9000, "sub"."ok" = true }
dt = 2026-12-07T12:00:00Z
notes = """
hello\tworld
"""
raw = '''
literal
'''
`
	tomlTree, err := tomlLang.NewParser().Parse([]byte(richTOML), nil)
	if err != nil {
		t.Fatal(err)
	}
	assertNoErrorNodes(t, "TOML", tomlTree.RootNode(), richTOML)

	// Verify server."tls.key" highlights "tls.key" as Property!
	th := &style.TokyoNight
	pal := syntax.PaletteFromTheme(th)
	tomlHL, err := syntax.NewTreeSitterHighlighter(tomlLang, syntax.WithTheme(th))
	if err != nil {
		t.Fatal(err)
	}
	tomlDoc := editor.NewDocument(richTOML)
	tomlHL.PrepareDocument(tomlDoc)
	line3Spans := tomlHL.HighlightLine(3, tomlDoc.Line(3))
	assertValidSpans(t, len(tomlDoc.Line(3)), line3Spans)
	if !hasColorOnSpan(line3Spans, pal.Property.FG) {
		t.Fatalf("expected Property color on dotted quoted TOML key line %q, got %+v", tomlDoc.Line(3), line3Spans)
	}

	// Verify invalid TOML integers produce ERROR nodes rather than integer nodes.
	for _, badInt := range []string{"v = 0xNOTHEX\n", "v = 0x_\n", "v = 0o89\n", "v = 0b12\n", "v = 1__2\n"} {
		badTree, _ := tomlLang.NewParser().Parse([]byte(badInt), nil)
		sawErr := false
		var findErr func(n syntax.SyntaxNode)
		findErr = func(n syntax.SyntaxNode) {
			if n == nil {
				return
			}
			if n.Type() == "ERROR" {
				sawErr = true
			}
			if n.Type() == "integer" {
				t.Fatalf("invalid TOML integer %q parsed as integer", badInt)
			}
			for i := 0; i < n.ChildCount(); i++ {
				findErr(n.Child(i))
			}
		}
		findErr(badTree.RootNode())
		if !sawErr {
			t.Fatalf("expected ERROR node for invalid TOML integer %q", badInt)
		}
	}

	// 4. scanQuotedEnd stops at newline when trailing backslash precedes '\n'.
	untermSrc := "var s = \"unterminated\\\nfunc after() {}\n"
	untermTree, _ := goLang.NewParser().Parse([]byte(untermSrc), nil)
	var sawFuncDecl bool
	var checkUnterm func(n syntax.SyntaxNode)
	checkUnterm = func(n syntax.SyntaxNode) {
		if n == nil {
			return
		}
		if n.Type() == "interpreted_string_literal" {
			txt := untermSrc[n.StartByte():n.EndByte()]
			if strings.Contains(txt, "\n") || strings.Contains(txt, "func") {
				t.Fatalf("unterminated string jumped across newline: %q", txt)
			}
		}
		if n.Type() == "function_declaration" {
			sawFuncDecl = true
		}
		for i := 0; i < n.ChildCount(); i++ {
			checkUnterm(n.Child(i))
		}
	}
	checkUnterm(untermTree.RootNode())
	if !sawFuncDecl {
		t.Fatal("expected func after() on next line to parse cleanly when previous line ends with \\")
	}

	// 5. attachStringEscapes clamps incomplete \x / \u / \U to valid UTF-8 rune boundaries.
	escSrc := `{"a": "\x世", "b": "\u12世", "c": "\U0001世", "d": "\u"}`
	escTree, _ := jsonLang.NewParser().Parse([]byte(escSrc), nil)
	var checkEsc func(n syntax.SyntaxNode)
	checkEsc = func(n syntax.SyntaxNode) {
		if n == nil {
			return
		}
		if n.Type() == "escape_sequence" {
			sb, eb := int(n.StartByte()), int(n.EndByte())
			sub := escSrc[sb:eb]
			if !utf8.ValidString(sub) {
				t.Fatalf("escape_sequence sliced mid-UTF-8 rune: [%d:%d] %x", sb, eb, sub)
			}
			if !utf8.RuneStart(escSrc[sb]) || (eb < len(escSrc) && !utf8.RuneStart(escSrc[eb])) {
				t.Fatalf("escape_sequence boundary not on rune start: [%d:%d]", sb, eb)
			}
		}
		for i := 0; i < n.ChildCount(); i++ {
			checkEsc(n.Child(i))
		}
	}
	checkEsc(escTree.RootNode())
}

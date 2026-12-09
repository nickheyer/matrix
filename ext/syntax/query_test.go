package syntax

import (
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/ui/editor"
)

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

// TestQueryAnchorsIgnoreAnonymousNodes: Tree-sitter's anchor operator
// ignores anonymous nodes ("first/last named child", "immediate named
// siblings"). The engine compared raw child indices, so every anchored pattern
// failed whenever punctuation sat in between, i.e. in practically every real
// list (`(`, `,`, `)`).
func TestQueryAnchorsIgnoreAnonymousNodes(t *testing.T) {
	src := "package p\nfunc f(a int, b string, c bool) { g(x, y, z) }\n"
	cases := []struct {
		query string
		want  []string
	}{
		{`(parameter_list . (parameter_declaration) @first)`, []string{"first=a int"}},
		{`(parameter_list (parameter_declaration) @last .)`, []string{"last=c bool"}},
		{`(parameter_list (parameter_declaration) @a . (parameter_declaration) @b)`, []string{"a=a int,b=b string", "a=b string,b=c bool"}},
		{`(argument_list . (identifier) @first)`, []string{"first=x"}},
		{`(argument_list (identifier) @last .)`, []string{"last=z"}},
		// Anonymous patterns may still be anchored to anonymous nodes.
		{`(argument_list . "(" @open)`, []string{"open=("}},
		{`(argument_list ")" @close .)`, []string{"close=)"}},
		// A named node between two anchored siblings still breaks adjacency.
		{`(argument_list (identifier) @a . (identifier) @b (#eq? @a "x") (#eq? @b "z"))`, nil},
	}
	for _, c := range cases {
		got := testQueryCaptures(t, goLanguage, c.query, src)
		if !testEqualStrings(got, c.want) {
			t.Errorf("%s\n got  %q\n want %q", c.query, got, c.want)
		}
	}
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

const testQuantStackEnv = "SYNTAX_AUDIT_QUANT_CHILD"

// TestQueryRepetitionDoesNotRecursePerSibling: every repetition of a `*`
// or `+` child recursed several frames deeper, so `(array (_)* @item)` over a
// JSON array with ~1.5M elements exhausted the 1GB goroutine stack and killed
// the process. The child process runs with a 32MB stack limit.
func TestQueryRepetitionDoesNotRecursePerSibling(t *testing.T) {
	if os.Getenv(testQuantStackEnv) == "1" {
		debug.SetMaxStack(32 << 20)
		src := "[" + strings.Repeat("1,", 300_000) + "1]"
		for _, query := range []string{`(array (_)* @item)`, `(array (number)+ @item (string)? @tail)`, `((number)+ @n)`} {
			if got := testQueryCaptures(t, jsonLanguage, query, src); len(got) == 0 {
				t.Fatalf("%s: no match", query)
			}
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestQueryRepetitionDoesNotRecursePerSibling$", "-test.count=1")
	cmd.Env = append(os.Environ(), testQuantStackEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := string(out)
		if i := strings.Index(msg, "fatal error"); i >= 0 {
			msg = msg[i:min(len(msg), i+200)]
		} else {
			msg = msg[:min(len(msg), 400)]
		}
		t.Fatalf("quantified match over a long sibling list crashed the process: %v\n%s", err, msg)
	}
}

// TestQueryRepeatedRunMatchesOnce: a pattern starting with a repeated
// sibling (`((comment)+ @doc)`) started a fresh match at every element of a
// run, so a run of k comments produced k overlapping matches and k(k+1)/2
// captures (12.5M for a 5000-line commented-out block, on every keystroke).
// Tree-sitter's longest-match rule yields one match for the run.
func TestQueryRepeatedRunMatchesOnce(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("package p\n")
	const run = 3000
	for i := 0; i < run; i++ {
		fmt.Fprintf(&sb, "// line %d\n", i)
	}
	sb.WriteString("var x int\n// tail a\n// tail b\n")
	src := sb.String()
	for _, query := range []string{`((comment)+ @doc)`, `(comment)+ @doc`} {
		start := time.Now()
		got := testQueryCaptures(t, goLanguage, query, src)
		if len(got) != 2 {
			t.Fatalf("%s: %d matches for two comment runs, want 2 (took %v)", query, len(got), time.Since(start))
		}
		if n := strings.Count(got[0], "doc="); n != run {
			t.Fatalf("%s: first match captured %d comments, want %d", query, n, run)
		}
	}
}

// TestQueryRepetitionsAreImmediateSiblings: in Tree-sitter the repetitions
// of a `+`/`*` element are consecutive siblings (only anonymous nodes may sit
// between them). The engine let every repetition skip any number of unrelated
// siblings, so the canonical doc-comment pattern below also captured a file
// header comment far above the function as part of its doc comment.
func TestQueryRepetitionsAreImmediateSiblings(t *testing.T) {
	src := "package p\n\n// file header\nvar x int\n\n// Doc for F.\n// More doc.\nfunc F() {}\n"
	got := testQueryCaptures(t, goLanguage, `((comment)+ @doc . (function_declaration name: (identifier) @fn))`, src)
	want := []string{"doc=// Doc for F.,doc=// More doc.,fn=F"}
	if !testEqualStrings(got, want) {
		t.Fatalf("doc comment matches = %q, want %q", got, want)
	}
	// Anonymous separators do not interrupt a run.
	got = testQueryCaptures(t, jsonLanguage, `(array (number)+ @n)`, `[1, 2, "s", 3]`)
	if want := []string{"n=1,n=2"}; !testEqualStrings(got, want) {
		t.Fatalf("(array (number)+ @n) = %q, want %q", got, want)
	}
}

// TestQueryRejectsPredicateOnUndefinedCapture: Tree-sitter rejects a
// predicate that names a capture the query never defines. The engine accepted
// it and the predicate then never held, so a typo such as @const for @constant
// silently disabled the whole pattern.
func TestQueryRejectsPredicateOnUndefinedCapture(t *testing.T) {
	for _, q := range []string{
		`((identifier) @constant (#match? @const "^[A-Z]"))`,
		`((identifier) @a (#eq? @a @typo))`,
		`((identifier) @a (#any-of? @b "x" "y"))`,
		`((identifier) @a (#not-eq? @missing "x"))`,
	} {
		if _, err := ParseQuery(q); err == nil {
			t.Errorf("ParseQuery(%s) succeeded; want an undefined-capture error", q)
		}
	}
	// Captures defined anywhere in the query, including after the predicate
	// or in the enclosing pattern, remain valid.
	for _, q := range []string{
		`((identifier) @a (#eq? @a "x"))`,
		`(call_expression function: (identifier) @f (#any-of? @f "len" "cap"))`,
		`(pair key: (_) @k value: (_) @v (#not-eq? @k @v))`,
		goDefaultQuery, jsonDefaultQuery, tomlDefaultQuery,
	} {
		if _, err := ParseQuery(q); err != nil {
			t.Errorf("ParseQuery rejected a valid query: %v", err)
		}
	}
}

// TestQueryYieldsEveryMatchOfAPattern: Tree-sitter reports one match for
// every way a pattern matches; the engine stopped at the first, so a child
// pattern that fits several children captured only the first of them. With the
// default TOML query only the first segment of a dotted key (`a` in
// `a.b.c = 1`) got the property colour, and patterns such as
// `(const_spec name: (identifier) @constant)` missed `b` in `const a, b = 1, 2`.
func TestQueryYieldsEveryMatchOfAPattern(t *testing.T) {
	hl, err := NewTreeSitterHighlighter(tomlLanguage)
	if err != nil {
		t.Fatal(err)
	}
	src := "server.host.name = \"x\"\n"
	doc := editor.NewDocument(src)
	hl.PrepareDocument(doc)
	spans := hl.HighlightLine(0, doc.Line(0))
	prop := hl.palette.Property.FG
	for _, key := range []string{"server", "host", "name"} {
		at := strings.Index(src, key)
		ok := false
		for _, sp := range spans {
			if sp.Start <= at && at+len(key) <= sp.End && sp.FG == prop {
				ok = true
			}
		}
		if !ok {
			t.Errorf("dotted key segment %q is not highlighted as a property; spans=%+v", key, spans)
		}
	}

	cases := []struct {
		lang  *Language
		query string
		src   string
		want  []string
	}{
		{goLanguage, `(const_spec name: (identifier) @constant)`, "package p\nconst a, b = 1, 2\n", []string{"constant=a", "constant=b"}},
		{goLanguage, `(parameter_declaration name: (identifier) @p)`, "package p\nfunc f(a, b int) {}\n", []string{"p=a", "p=b"}},
		{goLanguage, `(argument_list (identifier) @a (identifier) @b)`, "package p\nvar _ = f(x, y, z)\n", []string{"a=x,b=y", "a=x,b=z", "a=y,b=z"}},
		// Quantifiers keep Tree-sitter's longest-match rule: one match.
		{jsonLanguage, `(array (number)* @n)`, `[1, 2, 3]`, []string{"n=1,n=2,n=3"}},
		{jsonLanguage, `(array (number)? @n (string) @s)`, `[1, "x"]`, []string{"n=1,s=\"x\""}},
		// Alternations stay an ordered choice (first matching branch).
		{goLanguage, `[((identifier) @special (#eq? @special "x")) (identifier) @normal]`, "package p\nvar x, y int\n", []string{"special=x", "normal=y"}},
	}
	for _, c := range cases {
		if got := testQueryCaptures(t, c.lang, c.query, c.src); !testEqualStrings(got, c.want) {
			t.Errorf("%s\n got  %q\n want %q", c.query, got, c.want)
		}
	}
}

// TestQueryMatchCountIsBounded guards the every-match semantics: like
// Tree-sitter's match limit, the number of matches reported for one pattern at
// one node is capped, so non-adjacent sibling patterns over a wide node cannot
// enumerate a combinatorial number of matches.
func TestQueryMatchCountIsBounded(t *testing.T) {
	arr := "[" + strings.Repeat("1, ", 3000) + "1]"
	q, err := ParseQuery(`(array (number) @a (number) @b (number) @c)`)
	if err != nil {
		t.Fatal(err)
	}
	tree, _ := jsonLanguage.NewParser().Parse([]byte(arr), nil)
	done := make(chan int, 1)
	go func() { done <- len(q.Matches(tree.RootNode(), []byte(arr))) }()
	select {
	case n := <-done:
		if n == 0 || n > maxMatchesPerNode {
			t.Fatalf("%d matches, want 1..%d", n, maxMatchesPerNode)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("combinatorial match enumeration did not finish")
	}
	// A single child pattern still reports every child of a wide node.
	got := testQueryCaptures(t, jsonLanguage, `(array (number) @n)`, arr)
	if len(got) != 3001 {
		t.Fatalf("(array (number) @n) reported %d matches, want 3001", len(got))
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

// TestQueryNestedRepetitionWorkIsBounded: a repeated sibling group whose
// elements can match in several ways backtracks through every way of splitting
// a run of siblings between its repetitions. `(((number) ","?)+ (object))`
// took 2.3s over a 400-element JSON array and `(((number)* (number)+)+
// (object))` two minutes, the degree of the polynomial growing with the
// nesting. Each pattern's matching work is now bounded by a constant per node.
func TestQueryNestedRepetitionWorkIsBounded(t *testing.T) {
	src := []byte("[" + strings.Repeat("1, ", 400) + "1]")
	tree, _ := jsonLanguage.NewParser().Parse(src, nil)
	nodes := testCountTreeNodes(tree.RootNode())
	for _, query := range []string{
		`(((number) ","?)+ @n (object))`,
		`(((number)* (number)+)+ @n (object))`,
	} {
		q, err := ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		var visits atomic.Int64
		done := make(chan int, 1)
		go func() { done <- len(q.Matches(countingNode{tree.RootNode(), &visits}, src)) }()
		select {
		case n := <-done:
			if n != 0 {
				t.Fatalf("%s: %d matches, want 0", query, n)
			}
		case <-time.After(time.Minute):
			t.Fatalf("%s: still matching after a minute", query)
		}
		if limit := int64(matchStepAllowance + (matchStepsPerNode+1)*nodes); visits.Load() > limit {
			t.Fatalf("%s: inspected %d nodes of a %d-node tree, want at most %d", query, visits.Load(), nodes, limit)
		}
		// The pattern still matches where it can.
		if got := testQueryCaptures(t, jsonLanguage, query, `[1, 2, {}]`); len(got) == 0 {
			t.Fatalf("%s: no match on [1, 2, {}]", query)
		}
	}
}

func TestQueryPremergesWildcardsInPatternOrder(t *testing.T) {
	query := `
		(identifier) @id0
		(_) @wild1
		(number) @num2
		((_) @wild3 (#eq? @wild3 "x"))
		(string) @str4
	`
	q, err := ParseQuery(query)
	if err != nil {
		t.Fatalf("ParseQuery: %v", err)
	}
	if len(q.wildcards) != 2 {
		t.Fatalf("len(wildcards) = %d, want 2", len(q.wildcards))
	}
	for _, typ := range []string{"identifier", "number", "string"} {
		cands := q.byType[typ]
		if len(cands) != 3 {
			t.Fatalf("byType[%q] has %d candidates, want 3", typ, len(cands))
		}
		for i := 1; i < len(cands); i++ {
			if cands[i-1].index >= cands[i].index {
				t.Fatalf("byType[%q] not sorted by pattern index: %d >= %d", typ, cands[i-1].index, cands[i].index)
			}
		}
	}

	src := []byte(`[1, "x", 2]`)
	tree, err := jsonLanguage.NewParser().Parse(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range q.Matches(tree.RootNode(), src) {
		for _, c := range m.Captures {
			got = append(got, fmt.Sprintf("%d:%s=%s", m.PatternIndex, c.Name, src[c.Node.StartByte():c.Node.EndByte()]))
		}
	}
	want := []string{
		`1:wild1=[1, "x", 2]`, // document
		`1:wild1=[1, "x", 2]`, // array
		`1:wild1=1`,
		`2:num2=1`,
		`1:wild1="x"`,
		`4:str4="x"`,
		`1:wild1=2`,
		`2:num2=2`,
	}
	if !testEqualStrings(got, want) {
		t.Fatalf("matches = %q, want %q", got, want)
	}
}

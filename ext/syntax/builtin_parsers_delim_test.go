package syntax

import (
	"fmt"
	"strings"
	"testing"
)

// testTopLevelValue parses `v = value` as TOML and returns the type and text of the pair's
// value node, or "" if the pair has none.
func testTopLevelValue(t *testing.T, value string) (string, string) {
	t.Helper()
	src := "v = " + value + "\n"
	tree, _ := tomlLanguage.NewParser().Parse([]byte(src), nil)
	root := tree.RootNode()
	if err := testValidateCST([]byte(src), root, false); err != nil {
		t.Fatalf("%q: %v", src, err)
	}
	pair := root.Child(0)
	if pair == nil || pair.Type() != "pair" {
		t.Fatalf("%q: first node is %v, want a pair", src, pair)
	}
	for i := 0; i < pair.ChildCount(); i++ {
		if ch := pair.Child(i); ch.IsNamed() && ch.Type() != "bare_key" && ch.Type() != "comment" {
			return ch.Type(), src[ch.StartByte():ch.EndByte()]
		}
	}
	return "", ""
}

// TestTOMLPairStopsAtInlineTableDelimiters: a pair whose value is missing (`{a = , b = 2}`,
// the state of every inline table while it is being typed) parsed the ',' or '}' after its
// '=' as the value, an ERROR. The separator was lost, and a lost '}' left the inline table
// unclosed. The pair must end there and leave the delimiter to the table.
func TestTOMLPairStopsAtInlineTableDelimiters(t *testing.T) {
	cases := []struct {
		src   string
		query string
		want  []string
	}{
		{"t = {a = , b = 2}\n", `(inline_table (pair (bare_key) @k) "," (pair (bare_key) @k2 (integer) @v) "}")`, []string{"k=a,k2=b,v=2"}},
		{"t = {a = }\nb = 1\n", `(pair (bare_key) @k (inline_table (pair (bare_key) @ik) "}"))`, []string{"k=t,ik=a"}},
		{"t = {a = 1, b =, c = 'x'}\n", `(inline_table (pair (bare_key) @k))`, []string{"k=a", "k=b", "k=c"}},
		{"t = [{a = }, {b = 2}]\n", `(array (inline_table "}") @it)`, []string{"it={a = }", "it={b = 2}"}},
	}
	for _, c := range cases {
		tree, _ := tomlLanguage.NewParser().Parse([]byte(c.src), nil)
		if err := testValidateCST([]byte(c.src), tree.RootNode(), false); err != nil {
			t.Errorf("%q: %v", c.src, err)
		}
		if errs := testErrorNodes(tree.RootNode(), []byte(c.src)); len(errs) > 0 {
			t.Errorf("%q: a delimiter was parsed as a value: ERROR nodes %v", c.src, errs)
		}
		if got := testQueryCaptures(t, tomlLanguage, c.query, c.src); !testEqualStrings(got, c.want) {
			t.Errorf("%q: %s\n got  %q\n want %q", c.src, c.query, got, c.want)
		}
	}

	// Outside an inline table the stray delimiter is still an error, just not a value.
	for _, delim := range []string{",", "}"} {
		if kind, _ := testTopLevelValue(t, delim); kind != "" {
			t.Errorf("v = %s: delimiter parsed as a %s value", delim, kind)
		}
		src := "v = " + delim + "\n"
		tree, _ := tomlLanguage.NewParser().Parse([]byte(src), nil)
		if errs := testErrorNodes(tree.RootNode(), []byte(src)); len(errs) != 1 {
			t.Errorf("%q: ERROR nodes %v, want the stray delimiter", src, errs)
		}
	}
}

// TestGoValueSpecWithoutValueKeepsClosingDelimiter: after `=` in a var or const spec the
// parser parsed an expression whatever the next token was, so with the value not yet typed
// it took the ')' closing a var block, or the '}' closing a function body, as an ERROR
// expression. The block stayed open and swallowed the declarations after it (`func main`
// became the next spec's type and lost its function highlighting).
func TestGoValueSpecWithoutValueKeepsClosingDelimiter(t *testing.T) {
	cases := []struct {
		src   string
		query string
		want  []string
	}{
		{"package p\nvar (\n\tx =\n)\n\nfunc main() {}\n",
			`(function_declaration name: (identifier) @fn)`, []string{"fn=main"}},
		{"package p\nvar (\n\tx =\n)\n\nfunc main() {}\n",
			`(var_declaration (var_spec name: (identifier) @n) ")" @close)`, []string{"n=x,close=)"}},
		{"package p\nconst (\n\tA = 1\n\tB =\n)\n\nfunc main() {}\n",
			`(function_declaration name: (identifier) @fn)`, []string{"fn=main"}},
		{"package p\nfunc f() {\n\tvar x =\n}\n\nfunc g() {}\n",
			`(function_declaration name: (identifier) @fn)`, []string{"fn=f", "fn=g"}},
		{"package p\nfunc f() {\n\tvar x =\n}\n\nfunc g() {}\n",
			`(function_declaration name: (identifier) @fn body: (block "}" @close))`, []string{"fn=f,close=}", "fn=g,close=}"}},
		{"package p\nvar x = ;\nfunc g() {}\n",
			`(function_declaration name: (identifier) @fn)`, []string{"fn=g"}},
		// A value list that continues past a comma is still parsed in full.
		{"package p\nvar a, b = 1, 2\n",
			`(var_spec value: (_) @v)`, []string{"v=1", "v=2"}},
	}
	for _, c := range cases {
		tree, _ := goLanguage.NewParser().Parse([]byte(c.src), nil)
		if err := testValidateCST([]byte(c.src), tree.RootNode(), true); err != nil {
			t.Errorf("%q: %v", c.src, err)
		}
		for _, e := range testErrorNodes(tree.RootNode(), []byte(c.src)) {
			if strings.HasPrefix(e, `")"`) || strings.HasPrefix(e, `"}"`) || strings.HasPrefix(e, `";"`) {
				t.Errorf("%q: closing delimiter parsed as an ERROR value: %v", c.src, e)
			}
		}
		if got := testQueryCaptures(t, goLanguage, c.query, c.src); !testEqualStrings(got, c.want) {
			t.Errorf("%q: %s\n got  %q\n want %q", c.src, c.query, got, c.want)
		}
	}
}

// TestTOMLDateTimeValidation: a date-time was recognised from its first bytes alone. After
// `YYYY-MM-DDT` and two digits and a ':' any run of digits, ':', '.', 'Z', '+' and '-' was
// taken as the time and offset (`1979-05-27T07:` was a local_date_time, `07:32:00:99` a
// local_time), field ranges were not checked (`25:00:00`, `1979-13-01`), and the value could
// end anywhere, so the rest of an invalid scalar (`1979-05-27abc`, `07:32:00Zjunk`) was
// parsed as a new key. A date or time must have the TOML (RFC 3339) shape and end at a
// scalar delimiter; anything else is one invalid scalar.
func TestTOMLDateTimeValidation(t *testing.T) {
	cases := []struct {
		value, kind, text string
	}{
		{"1979-05-27T07:32:00Z", "offset_date_time", ""},
		{"1979-05-27t07:32:00z", "offset_date_time", ""},
		{"1979-05-27 07:32:00Z", "offset_date_time", ""},
		{"1979-05-27T00:32:00.999999-07:00", "offset_date_time", ""},
		{"1979-05-27T23:59:60+23:59", "offset_date_time", ""},
		{"1979-05-27T07:32:00", "local_date_time", ""},
		{"1979-05-27 07:32:00.5", "local_date_time", ""},
		{"1979-05-27", "local_date", ""},
		{"1979-05-27 # comment", "local_date", "1979-05-27"},
		{"1979-05-27 07:32:00 # comment", "local_date_time", "1979-05-27 07:32:00"},
		{"07:32:00", "local_time", ""},
		{"00:32:00.999999", "local_time", ""},
		{"23:59:60", "local_time", ""},
		// A space may end a date; what follows it is not part of the value.
		{"1979-05-27 07:32", "local_date", "1979-05-27"},
		{"1979-05-27 07:32:00abc", "local_date", "1979-05-27"},

		// Incomplete or malformed times and offsets.
		{"1979-05-27T07:32", "ERROR", ""},
		{"1979-05-27T07:", "ERROR", ""},
		{"1979-05-27T", "ERROR", ""},
		{"1979-05-27T07:32:00.", "ERROR", ""},
		{"1979-05-27T07:32:00+07", "ERROR", ""},
		{"1979-05-27T07:32:00-", "ERROR", ""},
		{"1979-05-27T07:32:00+0700", "ERROR", ""},
		{"1979-05-27T07:32:00ZZ", "ERROR", ""},
		{"07:32:00:99", "ERROR", ""},
		{"07:32:00.", "ERROR", ""},
		{"07:32:00Z", "ERROR", ""},
		{"07:32", "ERROR", ""},
		// Field ranges.
		{"24:00:00", "ERROR", ""},
		{"07:60:00", "ERROR", ""},
		{"07:32:61", "ERROR", ""},
		{"1979-13-27", "ERROR", ""},
		{"1979-00-27", "ERROR", ""},
		{"1979-05-32", "ERROR", ""},
		{"1979-05-00", "ERROR", ""},
		{"1979-05-27T25:00:00Z", "ERROR", ""},
		{"1979-05-27T07:32:00+24:00", "ERROR", ""},
		{"1979-05-27T07:32:00-07:60", "ERROR", ""},
		// Trailing bytes that do not end a scalar.
		{"1979-05-27abc", "ERROR", ""},
		{"1979-05-27T07:32:00Zjunk", "ERROR", ""},
		{"07:32:00abc", "ERROR", ""},
		{"1979-05-27_", "ERROR", ""},
	}
	for _, c := range cases {
		want := c.text
		if want == "" {
			want = c.value
		}
		kind, text := testTopLevelValue(t, c.value)
		if kind != c.kind || text != want {
			t.Errorf("v = %s: value %s %q, want %s %q", c.value, kind, text, c.kind, want)
		}
	}

	// Dates and times end at the delimiters of arrays and inline tables too.
	for _, c := range []struct {
		src  string
		want []string
	}{
		{"a = [1979-05-27,07:32:00,1979-05-27T07:32:00Z]\n", []string{"local_date 1979-05-27", "local_time 07:32:00", "offset_date_time 1979-05-27T07:32:00Z"}},
		{"t = {d = 1979-05-27, t = 07:32:00}\n", []string{"local_date 1979-05-27", "local_time 07:32:00"}},
		{"t = {dt = 1979-05-27T07:32:00-08:00}\n", []string{"offset_date_time 1979-05-27T07:32:00-08:00"}},
	} {
		tree, _ := tomlLanguage.NewParser().Parse([]byte(c.src), nil)
		if errs := testErrorNodes(tree.RootNode(), []byte(c.src)); len(errs) > 0 {
			t.Errorf("%q: ERROR nodes %v", c.src, errs)
		}
		var got []string
		stack := []SyntaxNode{tree.RootNode()}
		for len(stack) > 0 {
			nd := stack[0]
			stack = stack[1:]
			if strings.HasSuffix(nd.Type(), "_date") || strings.HasSuffix(nd.Type(), "_time") {
				got = append(got, fmt.Sprintf("%s %s", nd.Type(), c.src[nd.StartByte():nd.EndByte()]))
			}
			for i := 0; i < nd.ChildCount(); i++ {
				stack = append(stack, nd.Child(i))
			}
		}
		if !testEqualStrings(got, c.want) {
			t.Errorf("%q: date/time nodes %q, want %q", c.src, got, c.want)
		}
	}
}

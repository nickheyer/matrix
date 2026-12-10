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

package syntax

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestParseQueryUnexpectedTokenIsQuotedAsWritten: ParseQuery reported an out-of-place token by
// its value without the sigil plus the lexer's internal kind number (`@x` came out as `"x" (10)`).
// The error must quote the token as it appears in the query, and say so at the end of the query.
func TestParseQueryUnexpectedTokenIsQuotedAsWritten(t *testing.T) {
	for scm, want := range map[string]string{
		`(identifier @x`:     `syntax query offset 12: unexpected capture "@x"`,
		`@x`:                 `syntax query offset 0: unexpected capture "@x"`,
		`#eq? @x "a"`:        `syntax query offset 0: unexpected predicate "#eq?"`,
		`name: (identifier)`: `syntax query offset 0: unexpected field "name:"`,
		`!name (identifier)`: `syntax query offset 0: unexpected negated field "!name"`,
		`identifier`:         `syntax query offset 0: unexpected node name "identifier"`,
		`(identifier) )`:     `syntax query offset 13: unexpected ")"`,
		`(pair key:`:         `syntax query offset 10: unexpected end of query`,
	} {
		_, err := ParseQuery(scm)
		if err == nil {
			t.Errorf("ParseQuery(%q) succeeded, want error %q", scm, want)
			continue
		}
		if got := err.Error(); !strings.HasPrefix(got, want) {
			t.Errorf("ParseQuery(%q) error %q, want %q", scm, got, want)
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

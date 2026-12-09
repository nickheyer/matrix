package syntax

import (
	"strings"
	"testing"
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

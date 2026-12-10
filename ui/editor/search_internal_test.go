package editor

import "testing"

// A regex may end inside a \Q literal (it runs to the end of the pattern). Wrapping the pattern for
// whole-word search or for re-anchoring a match must not let that literal swallow the wrapper.
func TestRegexEndingInQuotedLiteralFindsAndReplaces(t *testing.T) {
	for _, wholeWord := range []bool{false, true} {
		q := SearchQuery{Pattern: `\Qa.b`, Regex: true, CaseSensitive: true, WholeWord: wholeWord}
		doc := NewDocument("a.b axb a.b")
		ms, err := FindAll(doc, q)
		if err != nil || len(ms) != 2 {
			t.Fatalf("WholeWord=%v: FindAll = %+v, %v; want the two literal \"a.b\"", wholeWord, ms, err)
		}
		if err := ReplaceMatch(doc, q, ms[1], "X"); err != nil {
			t.Fatalf("WholeWord=%v: ReplaceMatch: %v", wholeWord, err)
		}
		if got := doc.Text(); got != "a.b axb X" {
			t.Fatalf("WholeWord=%v: ReplaceMatch produced %q", wholeWord, got)
		}
	}
	// A terminated quote, an escaped backslash before Q, and a quote containing `\` are left alone.
	for pat, want := range map[string]bool{`\Qa\E.`: false, `\\Q`: false, `x\Q\\`: true, `\Q\E\Qz`: true} {
		if got := endsInQuote(pat); got != want {
			t.Errorf("endsInQuote(%q) = %v, want %v", pat, got, want)
		}
	}
}

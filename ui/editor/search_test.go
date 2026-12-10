package editor_test

import (
	"testing"

	"github.com/nickheyer/matrix/ui/editor"
)

// An invalid regex must be reported as invalid also with Whole word on. Wrapping the user's pattern
// must never balance its parentheses into a different, valid regex: `foo)|(bar` would otherwise
// search `\b(?:foo)|(bar)\b`, which matches "foo" inside "foobar" and lets Replace All rewrite text
// that is not a whole word.
func TestWholeWordInvalidRegexIsReported(t *testing.T) {
	const text = "foobar foo bar"
	q := editor.SearchQuery{Pattern: `foo)|(bar`, Regex: true, WholeWord: true}
	doc := editor.NewDocument(text)
	if ms, err := editor.FindAll(doc, q); err == nil {
		t.Fatalf("invalid regex %q accepted with WholeWord, matches: %+v", q.Pattern, ms)
	}
	if n, err := editor.ReplaceAll(doc, q, "X"); err == nil || n != 0 || doc.Text() != text {
		t.Fatalf("ReplaceAll with invalid regex: n=%d err=%v text=%q", n, err, doc.Text())
	}
	// ReplaceMatch must reject the invalid query as well (here with a match position that the
	// unbalanced pattern could otherwise "find" when wrapped).
	err := editor.ReplaceMatch(doc, editor.SearchQuery{Pattern: `foo)|(bar`, Regex: true}, editor.Match{Start: 0, End: 3}, "X")
	if err == nil || doc.Text() != text {
		t.Fatalf("ReplaceMatch with invalid regex: err=%v text=%q", err, doc.Text())
	}
}

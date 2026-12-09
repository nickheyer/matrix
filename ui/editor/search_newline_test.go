package editor

import "testing"

// Whether a pattern can match across a line break is read off the parsed expression. Guessing
// from substrings missed every spelling of "a character that may be a newline" but three.
func TestRegexSearchMatchesAcrossLinesForEveryNewlineCapablePattern(t *testing.T) {
	const text = "start\na\nb\nend"
	for _, pat := range []string{
		`a\nb`,
		`a\sb`,
		`a[^x]b`,
		`a\Wb`,
		`a\Db`,
		`a[[:space:]]b`,
		`(?is)A.B`,
		`(?s)a.b`,
		`(?s:a.b)`,
		`a[\x00-\x20]b`,
		`a\x0ab`,
		`a\012b`,
		`a\pCb`,
		`a[^[:alpha:]]b`,
		`a(?:x|\D)b`,
		`a[\n]b`,
		`a\vb|a[\s\S]b`,
	} {
		doc := NewDocument(text)
		got, err := FindAll(doc, SearchQuery{Pattern: pat, Regex: true, CaseSensitive: true})
		if err != nil {
			t.Errorf("%q: %v", pat, err)
			continue
		}
		if len(got) != 1 || got[0].Start != 6 || got[0].End != 9 || got[0].Line != 1 || got[0].EndCol != 1 {
			t.Errorf("%q: matches %+v, want the one match spanning lines 1-2 (bytes 6..9)", pat, got)
			continue
		}
		// The match can be replaced (the replacement re-verifies it in its real context)...
		if err := ReplaceMatch(doc, SearchQuery{Pattern: pat, Regex: true, CaseSensitive: true}, got[0], "X"); err != nil {
			t.Errorf("%q: ReplaceMatch: %v", pat, err)
		} else if doc.Text() != "start\nX\nend" {
			t.Errorf("%q: after ReplaceMatch: %q", pat, doc.Text())
		}
		// ...and so can all of them at once.
		doc = NewDocument(text + "\n" + text)
		if n, err := ReplaceAll(doc, SearchQuery{Pattern: pat, Regex: true, CaseSensitive: true}, "X"); err != nil || n != 2 {
			t.Errorf("%q: ReplaceAll replaced %d (%v), want 2", pat, n, err)
		}
	}

	// Patterns that cannot cross a line still do not: '.' is not a newline, '^' and '$' are
	// line anchors.
	for pat, want := range map[string]int{
		`a.b`:      0,
		`^a$`:      1,
		`a\S*b`:    0,
		`[a-z]+`:   4,
		`a\b`:      1,
		`(?i)A.?B`: 0,
	} {
		got, err := FindAll(NewDocument(text), SearchQuery{Pattern: pat, Regex: true, CaseSensitive: true})
		if err != nil || len(got) != want {
			t.Errorf("%q: %d matches (%v), want %d", pat, len(got), err, want)
		}
	}

	// A literal (non-regex) query is never taken for an expression.
	got, _ := FindAll(NewDocument(`x\sy and x y`), SearchQuery{Pattern: `x\sy`, CaseSensitive: false})
	if len(got) != 1 || got[0].Start != 0 {
		t.Errorf(`literal "x\sy": %+v`, got)
	}
	got, _ = FindAll(NewDocument("A\nB"), SearchQuery{Pattern: "a\nb", CaseSensitive: false})
	if len(got) != 1 || got[0].End != 3 {
		t.Errorf("case-insensitive literal with a newline: %+v", got)
	}
}

// \A and \z mean the start and the end of the document. Scanned line by line, every line would
// be a text of its own and they would match on each.
func TestRegexSearchTextAnchorsMeanTheDocument(t *testing.T) {
	doc := NewDocument("foo\nfoo\nfoo")
	got, err := FindAll(doc, SearchQuery{Pattern: `\Afoo`, Regex: true, CaseSensitive: true})
	if err != nil || len(got) != 1 || got[0].Start != 0 {
		t.Fatalf(`\Afoo: %+v (%v), want only the first line's`, got, err)
	}
	got, err = FindAll(doc, SearchQuery{Pattern: `foo\z`, Regex: true, CaseSensitive: true})
	if err != nil || len(got) != 1 || got[0].Start != 8 {
		t.Fatalf(`foo\z: %+v (%v), want only the last line's`, got, err)
	}
	if err := ReplaceMatch(doc, SearchQuery{Pattern: `foo\z`, Regex: true, CaseSensitive: true}, got[0], "bar"); err != nil || doc.Text() != "foo\nfoo\nbar" {
		t.Fatalf(`replacing foo\z: %v, text %q`, err, doc.Text())
	}
	got, _ = FindAll(doc, SearchQuery{Pattern: `^foo$`, Regex: true, CaseSensitive: true})
	if len(got) != 2 {
		t.Fatalf("^foo$ matched %d lines, want 2", len(got))
	}
}

package editor

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// SearchQuery configures literal or regular-expression document search.
type SearchQuery struct {
	Pattern       string
	Regex         bool
	CaseSensitive bool
	WholeWord     bool
}

// Match represents a single search match in both byte and (line, runeCol) coordinates.
type Match struct {
	Start    int // Inclusive byte offset in Document
	End      int // Exclusive byte offset in Document
	Line     int // 0-based start line
	StartCol int // 0-based rune column on Line
	EndCol   int // 0-based rune column on end line (same line for single-line matches)
}

func compileSearchRegexp(q SearchQuery) (*regexp.Regexp, error) {
	pat := q.Pattern
	if !q.Regex {
		pat = regexp.QuoteMeta(pat)
	}
	if q.WholeWord {
		pat = `\b` + pat + `\b`
	}
	if !q.CaseSensitive {
		pat = `(?i)` + pat
	}
	return regexp.Compile(pat)
}

// FindAll locates all non-overlapping matches of q in doc.
// Returns an empty slice if q.Pattern is empty, or an error if q.Regex is invalid.
func FindAll(doc *Document, q SearchQuery) ([]Match, error) {
	if doc == nil || q.Pattern == "" {
		return nil, nil
	}

	// Fast literal case-sensitive path without regex engine overhead.
	if !q.Regex && q.CaseSensitive && !q.WholeWord {
		return findAllLiteral(doc, q.Pattern), nil
	}

	re, err := compileSearchRegexp(q)
	if err != nil {
		return nil, err
	}

	// Fast line-by-line scan for single-line regexes avoids materializing a 10MB contiguous string
	// unless the pattern can match across '\n' (contains '\n', "(?s)", `\s`, etc.).
	if !canMatchNewline(q.Pattern) {
		return findAllLineByLine(doc, re), nil
	}

	full := doc.pt.String()
	locs := re.FindAllStringIndex(full, -1)
	if len(locs) == 0 {
		return nil, nil
	}
	matches := make([]Match, 0, len(locs))
	for _, loc := range locs {
		if loc[1] <= loc[0] {
			continue // skip zero-width matches to avoid infinite loops on patterns like "a*"
		}
		line, startCol := doc.pt.RunePositionAt(loc[0])
		_, endCol := doc.pt.RunePositionAt(loc[1])
		matches = append(matches, Match{
			Start:    loc[0],
			End:      loc[1],
			Line:     line,
			StartCol: startCol,
			EndCol:   endCol,
		})
	}
	return matches, nil
}

func canMatchNewline(pattern string) bool {
	return strings.Contains(pattern, `\n`) ||
		strings.Contains(pattern, `\s`) ||
		strings.Contains(pattern, `(?s`) ||
		strings.Contains(pattern, "\n")
}

func findAllLiteral(doc *Document, needle string) []Match {
	if strings.ContainsRune(needle, '\n') {
		full := doc.pt.String()
		var matches []Match
		for pos := 0; pos < len(full); {
			idx := strings.Index(full[pos:], needle)
			if idx < 0 {
				break
			}
			s := pos + idx
			e := s + len(needle)
			line, startCol := doc.pt.RunePositionAt(s)
			_, endCol := doc.pt.RunePositionAt(e)
			matches = append(matches, Match{Start: s, End: e, Line: line, StartCol: startCol, EndCol: endCol})
			pos = e
		}
		return matches
	}

	lineCount := doc.LineCount()
	var matches []Match
	for ln := 0; ln < lineCount; ln++ {
		ls, le := doc.pt.LineBounds(ln)
		if le-ls < len(needle) {
			continue
		}
		txt := doc.pt.Slice(ls, le)
		for pos := 0; pos < len(txt); {
			idx := strings.Index(txt[pos:], needle)
			if idx < 0 {
				break
			}
			sRel := pos + idx
			eRel := sRel + len(needle)
			startCol := utf8.RuneCountInString(txt[:sRel])
			endCol := startCol + utf8.RuneCountInString(txt[sRel:eRel])
			matches = append(matches, Match{
				Start:    ls + sRel,
				End:      ls + eRel,
				Line:     ln,
				StartCol: startCol,
				EndCol:   endCol,
			})
			pos = eRel
		}
	}
	return matches
}

func findAllLineByLine(doc *Document, re *regexp.Regexp) []Match {
	lineCount := doc.LineCount()
	var matches []Match
	for ln := 0; ln < lineCount; ln++ {
		ls, le := doc.pt.LineBounds(ln)
		if ls == le {
			continue
		}
		txt := doc.pt.Slice(ls, le)
		locs := re.FindAllStringIndex(txt, -1)
		for _, loc := range locs {
			if loc[1] <= loc[0] {
				continue
			}
			startCol := utf8.RuneCountInString(txt[:loc[0]])
			endCol := startCol + utf8.RuneCountInString(txt[loc[0]:loc[1]])
			matches = append(matches, Match{
				Start:    ls + loc[0],
				End:      ls + loc[1],
				Line:     ln,
				StartCol: startCol,
				EndCol:   endCol,
			})
		}
	}
	return matches
}

// FindNext returns the first match at or after fromOffset (wrapping around to index 0).
func FindNext(matches []Match, fromOffset int) (Match, int, bool) {
	if len(matches) == 0 {
		return Match{}, -1, false
	}
	idx := sort.Search(len(matches), func(i int) bool {
		return matches[i].Start >= fromOffset
	})
	if idx >= len(matches) {
		idx = 0
	}
	return matches[idx], idx, true
}

// FindPrev returns the nearest match strictly before fromOffset (wrapping around to the end).
func FindPrev(matches []Match, fromOffset int) (Match, int, bool) {
	if len(matches) == 0 {
		return Match{}, -1, false
	}
	idx := sort.Search(len(matches), func(i int) bool {
		return matches[i].Start >= fromOffset
	})
	idx--
	if idx < 0 {
		idx = len(matches) - 1
	}
	return matches[idx], idx, true
}

// ReplaceMatch replaces a single match m in doc (expanding regex capture groups when q.Regex is true).
func ReplaceMatch(doc *Document, q SearchQuery, m Match, replacement string) error {
	if doc == nil || doc.ReadOnly || m.End <= m.Start {
		return nil
	}
	repl := replacement
	if q.Regex {
		re, err := compileSearchRegexp(q)
		if err != nil {
			return err
		}
		matched := doc.pt.Slice(m.Start, m.End)
		repl = re.ReplaceAllString(matched, replacement)
	}
	doc.SetSelection(m.Start, m.End)
	doc.replaceSelections([]string{repl}, editKindOther, false)
	return nil
}

// ReplaceAll replaces every match of q in doc within a single atomic undo transaction,
// supporting $1/$2 capture expansion when q.Regex is true. Returns the number of replacements made.
func ReplaceAll(doc *Document, q SearchQuery, replacement string) (int, error) {
	if doc == nil || doc.ReadOnly || q.Pattern == "" {
		return 0, nil
	}
	matches, err := FindAll(doc, q)
	if err != nil || len(matches) == 0 {
		return 0, err
	}

	var re *regexp.Regexp
	if q.Regex {
		re, err = compileSearchRegexp(q)
		if err != nil {
			return 0, err
		}
	}

	before := cloneSelections(doc.Cursors)
	ops := make([]rawOp, 0, len(matches))

	for i := len(matches) - 1; i >= 0; i-- {
		m := matches[i]
		del := doc.pt.Slice(m.Start, m.End)
		ins := replacement
		if re != nil {
			ins = re.ReplaceAllString(del, replacement)
		}
		doc.pt.Delete(m.Start, m.End-m.Start)
		if ins != "" {
			doc.pt.Insert(m.Start, ins)
		}
		ops = append(ops, rawOp{offset: m.Start, deleted: del, inserted: ins})
	}

	// Place caret cleanly at the end of the first replacement.
	firstEnd := matches[0].Start + len(ops[len(ops)-1].inserted)
	doc.Cursors = []Selection{{Anchor: firstEnd, Active: firstEnd}}
	doc.commitUndoGroup(ops, before, cloneSelections(doc.Cursors), editKindOther, false)
	return len(matches), nil
}

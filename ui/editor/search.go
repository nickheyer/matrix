package editor

import (
	"errors"
	"regexp"
	"regexp/syntax"
	"slices"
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

func searchPattern(q SearchQuery) string {
	pat := q.Pattern
	if !q.Regex {
		pat = regexp.QuoteMeta(pat)
	} else if endsInQuote(pat) {
		pat += `\E` // close a trailing \Q literal so it cannot swallow the text wrapped around it
	}
	if q.WholeWord {
		pat = `\b(?:` + pat + `)\b`
	}
	// ^ and $ always mean line start/end, whether the pattern is scanned line by line or across the
	// whole document (multi-line patterns), so both paths agree.
	flags := "(?m)"
	if !q.CaseSensitive {
		flags = "(?mi)"
	}
	return flags + pat
}

// endsInQuote reports whether regex pat ends inside an unterminated \Q literal (which, like in the
// regexp parser, runs up to the next \E or the end of the pattern).
func endsInQuote(pat string) bool {
	for i := 0; i+1 < len(pat); i++ {
		if pat[i] != '\\' {
			continue
		}
		if pat[i+1] != 'Q' {
			i++ // skip the escaped character
			continue
		}
		end := strings.Index(pat[i+2:], `\E`)
		if end < 0 {
			return true
		}
		i += 2 + end + 1
	}
	return false
}

func compileSearchRegexp(q SearchQuery) (*regexp.Regexp, error) {
	if err := checkUserRegexp(q); err != nil {
		return nil, err
	}
	return regexp.Compile(searchPattern(q))
}

// checkUserRegexp reports an invalid user regex on its own: once wrapped in (?:...) an unbalanced
// pattern such as `a)|(b` would otherwise compile as a different, valid expression.
func checkUserRegexp(q SearchQuery) error {
	if !q.Regex {
		return nil
	}
	_, err := syntax.Parse(q.Pattern, syntax.Perl)
	return err
}

// errStaleMatch is returned by ReplaceMatch when the match no longer describes the document.
var errStaleMatch = errors.New("editor: match is stale (document changed since it was found)")

// FindAll locates all non-overlapping matches of q in doc.
// Returns an empty slice if q.Pattern is empty, or an error if q.Regex is invalid.
func FindAll(doc *Document, q SearchQuery) ([]Match, error) {
	if doc == nil || q.Pattern == "" {
		return nil, nil
	}
	var matches []Match
	err := scanMatches(doc, q, false, func(m Match, _ string, _ []int) {
		matches = append(matches, m)
	})
	if err != nil {
		return nil, err
	}
	return matches, nil
}

// spansLines reports whether q has to be matched against the document as a whole rather than
// one line at a time: a match of it can contain a line break, or it uses \A or \z, which mean
// the start and end of the document and would match on every line if each were a text of its
// own.
//
// The answer is read off the parsed expression - the one that is actually compiled, flags and
// whole-word wrapping included - not guessed from its spelling: [^x], \W, \D, [[:space:]], \pC,
// \x0a, a '.' under (?s) in any of its spellings and many more can all match a newline, and a
// literal query containing the two characters \s cannot.
func spansLines(q SearchQuery) bool {
	re, err := syntax.Parse(searchPattern(q), syntax.Perl)
	if err != nil {
		// Not this function's error to report; matching against the whole document is correct
		// for every pattern.
		return true
	}
	return regexpSpansLines(re)
}

func regexpSpansLines(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpLiteral:
		if slices.Contains(re.Rune, '\n') {
			return true
		}
	case syntax.OpCharClass:
		for i := 0; i+1 < len(re.Rune); i += 2 {
			if re.Rune[i] <= '\n' && '\n' <= re.Rune[i+1] {
				return true
			}
		}
	case syntax.OpAnyChar, syntax.OpBeginText, syntax.OpEndText:
		return true
	}
	for _, sub := range re.Sub {
		if regexpSpansLines(sub) {
			return true
		}
	}
	return false
}

// lineCols incrementally converts ascending byte offsets inside text into (line, runeCol) pairs in
// O(len(text)) total, instead of re-counting from the line start for every match.
type lineCols struct {
	text    string
	line    int // line index of text[0]
	off     int // last converted offset
	runeCol int // rune column of off
}

func (lc *lineCols) at(off int) (line, runeCol int) {
	for lc.off < off {
		if lc.text[lc.off] == '\n' {
			lc.line++
			lc.off++
			lc.runeCol = 0
			continue
		}
		nl := strings.IndexByte(lc.text[lc.off:off], '\n')
		if nl < 0 {
			lc.runeCol += utf8.RuneCountInString(lc.text[lc.off:off])
			lc.off = off
			break
		}
		lc.runeCol += utf8.RuneCountInString(lc.text[lc.off : lc.off+nl])
		lc.off += nl
	}
	return lc.line, lc.runeCol
}

// scanMatches reports every non-overlapping, non-empty match of q in document order together with
// the text it was matched against and the submatch indices relative to that text (when withSub).
func scanMatches(doc *Document, q SearchQuery, withSub bool, fn func(m Match, ctx string, sub []int)) error {
	// Fast literal case-sensitive path without regex engine overhead.
	if !q.Regex && q.CaseSensitive && !q.WholeWord {
		scanLiteral(doc, q.Pattern, fn)
		return nil
	}
	re, err := compileSearchRegexp(q)
	if err != nil {
		return err
	}
	// Line-by-line scan for single-line patterns avoids materializing a 10MB contiguous string unless
	// the pattern can match across '\n' or is anchored to the document (see spansLines).
	if !spansLines(q) {
		lineCount := doc.LineCount()
		for ln := 0; ln < lineCount; ln++ {
			ls, le := doc.pt.LineBounds(ln)
			if ls == le {
				continue
			}
			txt := doc.pt.Slice(ls, le)
			emitRegexMatches(re, txt, ls, ln, withSub, fn)
		}
		return nil
	}
	emitRegexMatches(re, doc.pt.String(), 0, 0, withSub, fn)
	return nil
}

func emitRegexMatches(re *regexp.Regexp, txt string, base, firstLine int, withSub bool, fn func(Match, string, []int)) {
	var locs [][]int
	if withSub {
		locs = re.FindAllStringSubmatchIndex(txt, -1)
	} else {
		locs = re.FindAllStringIndex(txt, -1)
	}
	lc := lineCols{text: txt, line: firstLine}
	for _, loc := range locs {
		if loc[1] <= loc[0] {
			continue // skip zero-width matches to avoid infinite loops on patterns like "a*"
		}
		line, startCol := lc.at(loc[0])
		_, endCol := lc.at(loc[1])
		fn(Match{
			Start:    base + loc[0],
			End:      base + loc[1],
			Line:     line,
			StartCol: startCol,
			EndCol:   endCol,
		}, txt, loc)
	}
}

func scanLiteral(doc *Document, needle string, fn func(Match, string, []int)) {
	emit := func(txt string, base, firstLine int) {
		lc := lineCols{text: txt, line: firstLine}
		for pos := 0; pos < len(txt); {
			idx := strings.Index(txt[pos:], needle)
			if idx < 0 {
				break
			}
			s := pos + idx
			e := s + len(needle)
			line, startCol := lc.at(s)
			_, endCol := lc.at(e)
			fn(Match{Start: base + s, End: base + e, Line: line, StartCol: startCol, EndCol: endCol}, txt, []int{s, e})
			pos = e
		}
	}
	if strings.ContainsRune(needle, '\n') {
		emit(doc.pt.String(), 0, 0)
		return
	}
	lineCount := doc.LineCount()
	for ln := 0; ln < lineCount; ln++ {
		ls, le := doc.pt.LineBounds(ln)
		if le-ls < len(needle) {
			continue
		}
		emit(doc.pt.Slice(ls, le), ls, ln)
	}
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

// matchReplacement verifies that q still matches exactly [m.Start, m.End) in doc (with its real
// surrounding context) and returns the replacement text for it: replacement verbatim for literal
// queries, or with $1/${name} expanded from that match for regex queries.
func matchReplacement(doc *Document, q SearchQuery, m Match, replacement string) (string, error) {
	if m.Start < 0 || m.End > doc.pt.Len() {
		return "", errStaleMatch
	}
	if !q.Regex && q.CaseSensitive && !q.WholeWord {
		if doc.pt.Slice(m.Start, m.End) != q.Pattern {
			return "", errStaleMatch
		}
		return replacement, nil
	}
	if err := checkUserRegexp(q); err != nil {
		return "", err
	}
	// Anchor the query at m.Start while keeping one rune of left context so ^, \b and \B evaluate
	// exactly as they did during the scan. Single-line patterns were scanned line by line, so their
	// right context ends at the line end.
	pre := 0
	if m.Start > 0 {
		pre = m.Start - doc.pt.PrevRuneOffset(m.Start)
	}
	ctxEnd := doc.pt.Len()
	if !spansLines(q) {
		line, _ := doc.pt.PositionAt(m.Start)
		_, ctxEnd = doc.pt.LineBounds(line)
		if m.End > ctxEnd {
			return "", errStaleMatch
		}
		if ls, _ := doc.pt.LineBounds(line); ls == m.Start {
			pre = 0 // line-by-line scans saw the line start as the start of text
		}
	}
	anchored := `\A`
	if pre > 0 {
		anchored = `\A(?s:.)`
	}
	re, err := regexp.Compile(anchored + "(?:" + searchPattern(q) + ")")
	if err != nil {
		return "", err
	}
	ctx := doc.pt.Slice(m.Start-pre, ctxEnd)
	sub := re.FindStringSubmatchIndex(ctx)
	if sub == nil || sub[1] != m.End-m.Start+pre {
		return "", errStaleMatch
	}
	if !q.Regex {
		return replacement, nil
	}
	// Drop the anchor's leading context from group 0 so $0 is the match itself.
	sub[0] = pre
	return string(re.ExpandString(nil, replacement, ctx, sub)), nil
}

// ReplaceMatch replaces a single match m in doc (expanding regex capture groups when q.Regex is true).
// It returns an error, leaving doc untouched, if m no longer matches q at its recorded position.
func ReplaceMatch(doc *Document, q SearchQuery, m Match, replacement string) error {
	if doc == nil || doc.ReadOnly || m.End <= m.Start {
		return nil
	}
	repl, err := matchReplacement(doc, q, m, replacement)
	if err != nil {
		return err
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
	type edit struct {
		m   Match
		ins string
	}
	var edits []edit
	var re *regexp.Regexp
	if q.Regex {
		var err error
		if re, err = compileSearchRegexp(q); err != nil {
			return 0, err
		}
	}
	err := scanMatches(doc, q, q.Regex, func(m Match, ctx string, sub []int) {
		ins := replacement
		if re != nil {
			// Expand against the text the match was found in, so \b, ^, $ and alternations see the
			// same context as the search did.
			ins = string(re.ExpandString(nil, replacement, ctx, sub))
		}
		edits = append(edits, edit{m: m, ins: normalizeLineEndings(ins)})
	})
	if err != nil || len(edits) == 0 {
		return 0, err
	}

	before := cloneSelections(doc.Cursors)
	ops := make([]rawOp, 0, len(edits))
	for i := len(edits) - 1; i >= 0; i-- {
		m, ins := edits[i].m, edits[i].ins
		del := doc.pt.Slice(m.Start, m.End)
		doc.pt.Delete(m.Start, m.End-m.Start)
		if ins != "" {
			doc.pt.Insert(m.Start, ins)
		}
		ops = append(ops, rawOp{offset: m.Start, deleted: del, inserted: ins})
	}

	// Place caret cleanly at the end of the first replacement.
	firstEnd := edits[0].m.Start + len(edits[0].ins)
	doc.Cursors = []Selection{{Anchor: firstEnd, Active: firstEnd}}
	doc.commitUndoGroup(ops, before, cloneSelections(doc.Cursors), editKindOther, false)
	return len(edits), nil
}

package editor

import (
	"strconv"
	"strings"
	"testing"
)

// A stray continuation byte after a valid multi-byte rune (binary / mis-encoded files) must not make
// ClampUTF8Boundary move the caret *into* that rune: typing there would split and corrupt it.
func TestClampUTF8BoundaryNeverEntersValidRune(t *testing.T) {
	doc := NewDocument("🚀\x80\x80x")
	doc.SetCursor(5) // between the two stray 0x80 bytes (each decodes as its own 1-byte rune)
	if got := doc.PrimaryCursor().Active; got != 5 {
		t.Fatalf("SetCursor(5) clamped to %d (inside the 4-byte rocket rune)", got)
	}
	doc.Insert("a")
	if got, want := doc.Text(), "🚀\x80a\x80x"; got != want {
		t.Fatalf("typing at a stray-byte boundary corrupted the preceding rune: got %q want %q", got, want)
	}
}

// Replacement text is normalized by the PieceTable ("\r\n" -> "\n"), so the undo log must record the
// normalized text too; otherwise Undo deletes too many bytes and eats the text after the match.
func TestReplaceWithCarriageReturnUndoIsExact(t *testing.T) {
	q := SearchQuery{Pattern: "foo", CaseSensitive: true}

	doc := NewDocument("foo bar\nfoo baz")
	if n, err := ReplaceAll(doc, q, "x\r\ny"); err != nil || n != 2 {
		t.Fatalf("ReplaceAll = %d, %v", n, err)
	}
	if got := doc.Text(); got != "x\ny bar\nx\ny baz" {
		t.Fatalf("ReplaceAll text = %q", got)
	}
	if c := doc.PrimaryCursor(); c.Active != 3 {
		t.Fatalf("ReplaceAll caret = %d, want 3 (end of first normalized replacement)", c.Active)
	}
	doc.Undo()
	if got := doc.Text(); got != "foo bar\nfoo baz" {
		t.Fatalf("Undo after ReplaceAll with CRLF replacement corrupted document: %q", got)
	}

	doc2 := NewDocument("foo bar")
	ms, _ := FindAll(doc2, q)
	if err := ReplaceMatch(doc2, q, ms[0], "a\rb"); err != nil {
		t.Fatal(err)
	}
	if got := doc2.Text(); got != "a\nb bar" {
		t.Fatalf("ReplaceMatch text = %q", got)
	}
	if c := doc2.PrimaryCursor(); c.Active != 3 {
		t.Fatalf("ReplaceMatch caret = %d, want 3", c.Active)
	}
	doc2.Undo()
	if got := doc2.Text(); got != "foo bar" {
		t.Fatalf("Undo after ReplaceMatch with CR replacement corrupted document: %q", got)
	}
}

// Regex replacements must be expanded against the match in its original context. Re-running the
// regex on the isolated matched substring changes the meaning of \b / \B / alternations.
func TestRegexReplaceUsesMatchContext(t *testing.T) {
	doc := NewDocument("foo")
	q := SearchQuery{Pattern: `\Bo`, Regex: true, CaseSensitive: true}
	if n, err := ReplaceAll(doc, q, "X"); err != nil || n != 2 {
		t.Fatalf("ReplaceAll = %d, %v", n, err)
	}
	if got := doc.Text(); got != "fXX" {
		t.Fatalf(`ReplaceAll(\Bo -> X) on "foo" = %q, want "fXX"`, got)
	}

	doc2 := NewDocument("foox")
	q2 := SearchQuery{Pattern: `(foo)\B|(f)`, Regex: true, CaseSensitive: true}
	ms, _ := FindAll(doc2, q2)
	if len(ms) != 1 || ms[0].End != 3 {
		t.Fatalf("FindAll = %+v", ms)
	}
	if err := ReplaceMatch(doc2, q2, ms[0], "[$1]"); err != nil {
		t.Fatal(err)
	}
	if got := doc2.Text(); got != "[foo]x" {
		t.Fatalf("ReplaceMatch = %q, want %q", got, "[foo]x")
	}

	// Cross-line (full-document) regex path.
	doc3 := NewDocument("ab\ncd")
	q3 := SearchQuery{Pattern: `b\n(c)\B`, Regex: true, CaseSensitive: true}
	if n, err := ReplaceAll(doc3, q3, "<$1>"); err != nil || n != 1 {
		t.Fatalf("ReplaceAll multi-line = %d, %v", n, err)
	}
	if got := doc3.Text(); got != "a<c>d" {
		t.Fatalf("multi-line ReplaceAll = %q, want %q", got, "a<c>d")
	}
}

// ReplaceMatch must refuse a match that no longer describes the document (stale offsets after an
// edit) instead of overwriting unrelated text.
func TestReplaceMatchRejectsStaleMatch(t *testing.T) {
	doc := NewDocument("foo foo foo")
	q := SearchQuery{Pattern: "foo", CaseSensitive: true}
	ms, _ := FindAll(doc, q)
	if err := ReplaceMatch(doc, q, ms[0], "barbaz"); err != nil {
		t.Fatal(err)
	}
	// ms[2] still says [8,11), which now covers "o f" of "barbaz foo foo".
	if err := ReplaceMatch(doc, q, ms[2], "barbaz"); err == nil {
		t.Fatalf("stale match accepted; document now %q", doc.Text())
	}
	if got := doc.Text(); got != "barbaz foo foo" {
		t.Fatalf("stale ReplaceMatch corrupted the document: %q", got)
	}
}

// With a pattern that can span lines (here because of \s), ^ and $ must keep their per-line meaning,
// exactly like every single-line pattern does.
func TestRegexLineAnchorsInMultilinePatterns(t *testing.T) {
	doc := NewDocument("func f() {\n  return 1\n}\nfunc g() {\n\treturn 2\n}")
	ms, err := FindAll(doc, SearchQuery{Pattern: `^\s*return`, Regex: true, CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 {
		t.Fatalf(`FindAll(^\s*return) found %d matches, want 2: %+v`, len(ms), ms)
	}
	ms, _ = FindAll(doc, SearchQuery{Pattern: `\{\s*$`, Regex: true, CaseSensitive: true})
	if len(ms) != 2 {
		t.Fatalf(`FindAll(\{\s*$) found %d matches, want 2: %+v`, len(ms), ms)
	}
}

// Ctrl+D after wrapping around must keep adding the remaining unselected occurrences.
func TestSelectNextOccurrenceFindsAllAfterWrap(t *testing.T) {
	doc := NewDocument("foo foo foo foo")
	doc.SetCursor(9) // inside the third "foo"
	for i := 0; i < 4; i++ {
		doc.SelectNextOccurrence()
	}
	if len(doc.Cursors) != 4 {
		t.Fatalf("expected all 4 occurrences selected after wrap-around, got %d: %+v", len(doc.Cursors), doc.Cursors)
	}
	if doc.SelectNextOccurrence() {
		t.Fatal("SelectNextOccurrence reported progress with every occurrence already selected")
	}
	// Overlapping candidates ("aa" inside "aaa") must not be merged into a bigger selection.
	d2 := NewDocument("aaa aa")
	d2.SetSelection(4, 6)
	d2.SelectNextOccurrence()
	for _, c := range d2.Cursors {
		if c.Len() != 2 {
			t.Fatalf("selection grew beyond the needle: %+v", d2.Cursors)
		}
	}
}

// Up/Down keep the *visual* goal column (tabs expand, CJK is 2 cells wide), not the rune index.
func TestVerticalMovePreservesVisualColumn(t *testing.T) {
	doc := NewDocument("\tx\nabcdefgh\n世界y\nabcdefgh")
	doc.TabSize = 4
	doc.SetCursor(1) // after the tab: rune col 1, visual col 4
	doc.Move(MoveDown, false, false, 10)
	if l, c := doc.PrimaryLineCol(); l != 1 || c != 4 {
		t.Fatalf("Down from visual col 4 landed at (%d,%d), want (1,4)", l, c)
	}
	doc.Move(MoveDown, false, false, 10) // line 2: 世(0-1) 界(2-3) y(4)
	if l, c := doc.PrimaryLineCol(); l != 2 || c != 2 {
		t.Fatalf("Down onto CJK line landed at (%d,%d), want (2,2) (visual col 4 = 'y')", l, c)
	}
	doc.Move(MoveDown, false, false, 10)
	if l, c := doc.PrimaryLineCol(); l != 3 || c != 4 {
		t.Fatalf("Down from 'y' landed at (%d,%d), want (3,4)", l, c)
	}
	doc.Move(MoveUp, false, false, 10)
	doc.Move(MoveUp, false, false, 10)
	doc.Move(MoveUp, false, false, 10)
	if l, c := doc.PrimaryLineCol(); l != 0 || c != 1 {
		t.Fatalf("Up x3 returned to (%d,%d), want sticky goal back at (0,1)", l, c)
	}

	// Multi-cursor spawn uses the same visual column.
	d2 := NewDocument("世界y\nabcdefgh")
	d2.SetCursor(len("世界"))
	d2.AddCursorBelow()
	if len(d2.Cursors) != 2 || d2.Cursors[1].Active != len("世界y\n")+4 {
		t.Fatalf("AddCursorBelow placed cursors at %+v, want second caret at visual col 4", d2.Cursors)
	}
}

// Caret movement and deletion operate on whole grapheme clusters (combining marks, ZWJ emoji,
// skin-tone modifiers, flags), never leaving the caret inside one.
func TestGraphemeClusterMovementAndDeletion(t *testing.T) {
	family := "👨‍👩‍👧"
	doc := NewDocument("éx" + family + "🇺🇸")
	doc.Move(MoveRight, false, false, 10)
	if got := doc.PrimaryCursor().Active; got != 3 {
		t.Fatalf("Right over e+U+0301 -> %d, want 3", got)
	}
	doc.Move(MoveRight, false, false, 10)
	doc.Move(MoveRight, false, false, 10)
	if got, want := doc.PrimaryCursor().Active, 4+len(family); got != want {
		t.Fatalf("Right over ZWJ family -> %d, want %d", got, want)
	}
	doc.Move(MoveRight, false, false, 10)
	if got := doc.PrimaryCursor().Active; got != doc.Len() {
		t.Fatalf("Right over flag -> %d, want %d", got, doc.Len())
	}
	doc.Move(MoveLeft, false, false, 10)
	if got, want := doc.PrimaryCursor().Active, 4+len(family); got != want {
		t.Fatalf("Left over flag -> %d, want %d", got, want)
	}
	doc.Move(MoveLeft, true, false, 10)
	if sel := doc.SelectedText(); sel != family {
		t.Fatalf("Shift+Left selected %q, want the whole family cluster", sel)
	}

	d2 := NewDocument("a" + family)
	d2.SetCursor(d2.Len())
	d2.Backspace(false)
	if got := d2.Text(); got != "a" {
		t.Fatalf("Backspace after ZWJ family left %q", got)
	}
	d3 := NewDocument("👍🏽b")
	d3.DeleteForward(false)
	if got := d3.Text(); got != "b" {
		t.Fatalf("Delete before skin-toned emoji left %q", got)
	}

	// Word motion treats a decomposed accented letter as part of the word.
	d4 := NewDocument("café bar")
	d4.Move(MoveRight, false, true, 10)
	if got, want := d4.PrimaryCursor().Active, len("café "); got != want {
		t.Fatalf("Ctrl+Right -> %d, want %d (after the whole word)", got, want)
	}
	d4.Move(MoveLeft, false, true, 10)
	if got := d4.PrimaryCursor().Active; got != 0 {
		t.Fatalf("Ctrl+Left -> %d, want 0", got)
	}
	d4.SelectWordAt(1)
	if sel := d4.SelectedText(); sel != "café" {
		t.Fatalf("SelectWordAt = %q", sel)
	}
}

func buildLines(n int, line string) string {
	var sb strings.Builder
	sb.Grow(n * (len(line) + 1))
	for i := 0; i < n; i++ {
		sb.WriteString(line)
		sb.WriteByte('\n')
	}
	return sb.String()
}

// Indenting a large selection must be ~linear in the number of selected lines.
func BenchmarkIndentSelectAll(b *testing.B) {
	for _, n := range []int{2_000, 8_000, 32_000} {
		b.Run("lines="+strconv.Itoa(n), func(b *testing.B) {
			src := buildLines(n, "line of code")
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				doc := NewDocument(src)
				doc.SelectAll()
				b.StartTimer()
				doc.Indent()
			}
		})
	}
}

// WholeWord must wrap the whole pattern, so alternations are bounded on both sides.
func TestWholeWordAppliesToEveryAlternative(t *testing.T) {
	doc := NewDocument("foox bar xbar foo")
	ms, err := FindAll(doc, SearchQuery{Pattern: "foo|bar", Regex: true, WholeWord: true, CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range ms {
		got = append(got, doc.Slice(m.Start, m.End)+"@"+strconv.Itoa(m.Start))
	}
	if strings.Join(got, ",") != "bar@5,foo@14" {
		t.Fatalf("whole-word alternation matched %v, want [bar@5 foo@14]", got)
	}
}

// Match positions must be computed incrementally: many matches on one long line must not re-count
// the line prefix for every match (O(matches x line length)).
func BenchmarkFindAllManyMatchesOnLongLine(b *testing.B) {
	for _, n := range []int{10_000, 40_000} {
		doc := NewDocument(strings.Repeat("ab ", n)) // one line, n matches
		for _, q := range []SearchQuery{
			{Pattern: "ab", CaseSensitive: true},                // literal fast path
			{Pattern: "AB", CaseSensitive: false},               // regex line-by-line path
			{Pattern: `ab\s`, Regex: true, CaseSensitive: true}, // full-document path
		} {
			b.Run("n="+strconv.Itoa(n)+"/"+q.Pattern, func(b *testing.B) {
				for b.Loop() {
					if ms, _ := FindAll(doc, q); len(ms) < n-1 {
						b.Fatalf("found %d matches", len(ms))
					}
				}
			})
		}
	}
}

func TestSelectNextOccurrenceSingleAndMultiLineAndLowAllocs(t *testing.T) {
	// 1. Forward across lines + cross-line wrap + same-line wrap before lastEnd.
	doc := NewDocument("foo bar foo\nmid foo\ntail")
	startSameLine := len("foo bar ")
	doc.SetSelection(startSameLine, startSameLine+3) // second "foo" on line 0
	if !doc.SelectNextOccurrence() {
		t.Fatal("expected match on line 1")
	}
	if len(doc.Cursors) != 2 || doc.Cursors[1].Start() != len("foo bar foo\nmid ") {
		t.Fatalf("unexpected second cursor: %+v", doc.Cursors)
	}
	// Wrap around to line 0 index 0 (same line as Cursors[0], before startSameLine).
	if !doc.SelectNextOccurrence() {
		t.Fatal("expected wrap-around match at offset 0 on line 0")
	}
	if len(doc.Cursors) != 3 || doc.Cursors[0].Start() != 0 {
		t.Fatalf("expected wrapped occurrence at offset 0, got %+v", doc.Cursors)
	}
	// No non-overlapping fourth match left.
	if doc.SelectNextOccurrence() {
		t.Fatalf("unexpected 4th occurrence: %+v", doc.Cursors)
	}

	// 2. Overlapping needle ("aa" in "aaaa").
	ov := NewDocument("aaaa")
	ov.SetSelection(1, 3) // middle "aa"
	if ov.SelectNextOccurrence() {
		t.Fatalf("expected no non-overlapping match for \"aa\" around [1,3), got %+v", ov.Cursors)
	}
	ov2 := NewDocument("aaaa")
	ov2.SetSelection(0, 2)
	if !ov2.SelectNextOccurrence() || len(ov2.Cursors) != 2 || ov2.Cursors[1] != (Selection{Anchor: 2, Active: 4}) {
		t.Fatalf("expected non-overlapping second \"aa\" at [2,4), got %+v", ov2.Cursors)
	}

	// 3. Multi-line needle still wraps properly.
	ml := NewDocument("a\nb\n---\na\nb\nend")
	ml.SetSelection(len("a\nb\n---\n"), len("a\nb\n---\na\nb"))
	if !ml.SelectNextOccurrence() || len(ml.Cursors) != 2 || ml.Cursors[0] != (Selection{Anchor: 0, Active: 3}) {
		t.Fatalf("multi-line SelectNextOccurrence failed: %+v", ml.Cursors)
	}

	// 4. Large document check: single-line Ctrl+D stops at the first match without materializing the 1MB tail.
	nearText := "needle one\nfiller a\nfiller b\nneedle two\n" + strings.Repeat("padding tail line\n", 60_000)
	nearDoc := NewDocument(nearText)
	if nearDoc.Len() < 1<<20 {
		t.Fatalf("expected >1MB doc, got %d", nearDoc.Len())
	}
	mAllocs := testing.AllocsPerRun(10, func() {
		nearDoc.SetSelection(0, len("needle"))
		if !nearDoc.SelectNextOccurrence() {
			t.Fatal("expected nearby needle match")
		}
	})
	if mAllocs > 25 {
		t.Fatalf("near SelectNextOccurrence did %.0f allocs (should stop without scanning/copying 1MB tail)", mAllocs)
	}
}

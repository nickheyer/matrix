package editor_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

func TestHighlightersSearchAndWrapHelpers(t *testing.T) {
	// GoHighlighter & JSONHighlighter (including nil theme fallback and all token kinds).
	goHL := editor.GoHighlighter(nil)
	goLine := `func main() { s := "hi\""; r := 'a'; raw := ` + "`x`" + `; n := 12_3.4; x := len(s) // cmt`
	if spans := goHL.HighlightLine(0, goLine); len(spans) < 6 {
		t.Fatalf("expected GoHighlighter spans, got %+v", spans)
	}

	jsonHL := editor.JSONHighlighter(nil)
	jsonLine := `{"key\"1": "val\"2", "num": -42.5e1, "ok": true, "no": false, "nil": null}`
	if spans := jsonHL.HighlightLine(0, jsonLine); len(spans) < 8 {
		t.Fatalf("expected JSONHighlighter spans, got %+v", spans)
	}

	var nilHL editor.HighlighterFunc
	if nilHL.HighlightLine(0, "abc") != nil {
		t.Fatal("nil HighlighterFunc should return nil")
	}

	// Search: literal single-line, literal multi-line, regex cross-line, zero-width regex, FindNext/Prev, ReplaceMatch/ReplaceAll.
	doc := editor.NewDocument("foo bar\nfoo baz\nFOO qux\n")
	litMulti, err := editor.FindAll(doc, editor.SearchQuery{Pattern: "bar\nfoo", CaseSensitive: true})
	if err != nil || len(litMulti) != 1 {
		t.Fatalf("expected 1 multi-line literal match, got %d err=%v", len(litMulti), err)
	}
	litSingle, err := editor.FindAll(doc, editor.SearchQuery{Pattern: "foo", CaseSensitive: true})
	if err != nil || len(litSingle) != 2 {
		t.Fatalf("expected 2 case-sensitive literal matches, got %d err=%v", len(litSingle), err)
	}
	zeroWidth, err := editor.FindAll(doc, editor.SearchQuery{Pattern: `(?s)9*`, Regex: true})
	if err != nil || len(zeroWidth) != 0 {
		t.Fatalf("expected zero-width matches skipped, got %d err=%v", len(zeroWidth), err)
	}
	if _, err := editor.FindAll(doc, editor.SearchQuery{Pattern: `[`, Regex: true}); err == nil {
		t.Fatal("expected invalid regex error")
	}
	if _, _, ok := editor.FindNext(nil, 0); ok {
		t.Fatal("expected FindNext(nil) false")
	}
	if _, _, ok := editor.FindPrev(nil, 0); ok {
		t.Fatal("expected FindPrev(nil) false")
	}
	if _, idx, ok := editor.FindPrev(litSingle, 0); !ok || idx != len(litSingle)-1 {
		t.Fatalf("expected FindPrev wrap to last match, got idx=%d ok=%v", idx, ok)
	}
	if err := editor.ReplaceMatch(doc, editor.SearchQuery{Pattern: `(foo)`, Regex: true}, litSingle[0], "$1!"); err != nil {
		t.Fatalf("ReplaceMatch error: %v", err)
	}
	if !strings.HasPrefix(doc.Text(), "foo! bar") {
		t.Fatalf("unexpected text after ReplaceMatch: %q", doc.Text())
	}

	// PieceTable NextRuneOffset / PrevRuneOffset / WrapLine / SegmentForRuneCol edge cases.
	pt := editor.NewPieceTable("a\t世界b")
	if pt.NextRuneOffset(-1) != 0 || pt.NextRuneOffset(999) != pt.Len() {
		t.Fatal("NextRuneOffset clamp failed")
	}
	if next := pt.NextRuneOffset(2); next <= 2 {
		t.Fatalf("expected NextRuneOffset across multi-byte rune > 2, got %d", next)
	}
	if w := editor.RuneVisualWidth('\t', 1, 0); w != 3 {
		t.Fatalf("expected default tabSize=4 width at col 1 to be 3, got %d", w)
	}
	if col := editor.RuneColAtVisualCol("abc", 0, 4); col != 0 {
		t.Fatalf("RuneColAtVisualCol(0) = %d", col)
	}
	if col := editor.RuneColAtVisualCol("abc", 99, 4); col != 3 {
		t.Fatalf("RuneColAtVisualCol(99) = %d", col)
	}
	if idx, vc := editor.SegmentForRuneCol("abc", nil, 1, 4); idx != 0 || vc != 0 {
		t.Fatalf("SegmentForRuneCol(nil) = %d, %d", idx, vc)
	}
	segs := editor.WrapLine(0, "hello world again", 7, 4)
	if len(segs) < 2 {
		t.Fatalf("expected wrapped segments, got %+v", segs)
	}
	if idx, _ := editor.SegmentForRuneCol("hello world again", segs, 7, 4); idx != 1 {
		t.Fatalf("expected runeCol 7 in segment 1, got %d", idx)
	}
	if idx, _ := editor.SegmentForRuneCol("hello world again", segs, 999, 4); idx != len(segs)-1 {
		t.Fatalf("expected clamped last segment %d, got %d", len(segs)-1, idx)
	}
}

func mountEditor(t testing.TB, doc *editor.Document, w, h int, edit func(*editor.Props)) *harness.Harness {
	t.Helper()
	app := func(c *matrix.Ctx) matrix.Node {
		p := editor.Props{
			Document:  doc,
			AutoFocus: true,
			TestID:    "ed",
			Style:     style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		}
		if edit != nil {
			edit(&p)
		}
		return editor.CodeEditor(p)
	}
	hr, err := harness.New(app, w, h)
	if err != nil {
		t.Fatalf("harness.New: %v", err)
	}
	return hr
}

func editorCursor(t testing.TB, h *harness.Harness) matrix.CursorRequest {
	t.Helper()
	n := h.FindByTestID("ed")
	if n == nil {
		t.Fatal("editor node not found")
	}
	return n.Cursor
}

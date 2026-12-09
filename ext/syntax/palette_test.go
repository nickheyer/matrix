package syntax_test

import (
	"testing"

	"github.com/nickheyer/matrix/ext/syntax"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

func assertValidSpans(t *testing.T, lineLen int, spans []editor.TokenSpan) {
	t.Helper()
	prevEnd := 0
	for i, sp := range spans {
		if sp.Start < 0 || sp.End > lineLen || sp.Start >= sp.End {
			t.Fatalf("span %d [%d, %d) invalid for lineLen=%d", i, sp.Start, sp.End, lineLen)
		}
		if sp.Start < prevEnd {
			t.Fatalf("span %d [%d, %d) overlaps or precedes previous end %d", i, sp.Start, sp.End, prevEnd)
		}
		prevEnd = sp.End
	}
}

func TestPaletteFromThemeAndRoles(t *testing.T) {
	// nil defaults to TokyoNight.
	defPal := syntax.PaletteFromTheme(nil)
	tnPal := syntax.PaletteFromTheme(&style.TokyoNight)
	if defPal.Keyword.FG != tnPal.Keyword.FG || defPal.Comment.FG != tnPal.Comment.FG {
		t.Fatalf("nil theme palette mismatch: %+v vs %+v", defPal, tnPal)
	}

	for _, th := range style.AllThemes() {
		p := syntax.PaletteFromTheme(th)
		if p.Name != th.Name {
			t.Fatalf("expected palette name %q, got %q", th.Name, p.Name)
		}
		roles := []string{
			"keyword", "function", "type", "string", "number", "comment",
			"operator", "property", "constant", "builtin", "variable",
			"punctuation", "tag", "attribute", "error", "heading", "link",
		}
		for _, role := range roles {
			ts, ok := p.StyleForCapture(role)
			if !ok || ts.IsZero() {
				t.Fatalf("theme %q role %q produced empty style", th.Name, role)
			}
		}
	}

	// Dotted Tree-sitter capture fallback and ignored @_ captures.
	captures := map[string]style.Color{
		"@keyword.return":        tnPal.Keyword.FG,
		"keyword.operator":       tnPal.Operator.FG,
		"keyword.type":           tnPal.Type.FG,
		"function.method":        tnPal.Function.FG,
		"function.builtin":       tnPal.Builtin.FG,
		"type.builtin":           tnPal.Builtin.FG,
		"string.escape":          tnPal.Constant.FG,
		"string.regex":           tnPal.Builtin.FG,
		"text.title":             tnPal.Heading.FG,
		"markup.heading.1":       tnPal.Heading.FG,
		"markup.link.url":        tnPal.Link.FG,
		"variable.parameter.foo": tnPal.Variable.FG,
		"field":                  tnPal.Property.FG,
		"boolean":                tnPal.Constant.FG,
		"annotation":             tnPal.Attribute.FG,
		"text.danger":            tnPal.Error.FG,
		"default":                tnPal.Default.FG,
	}
	for capName, wantFG := range captures {
		ts, ok := tnPal.StyleForCapture(capName)
		if !ok || ts.FG != wantFG {
			t.Fatalf("capture %q: got (%+v, %v), want FG %+v", capName, ts, ok, wantFG)
		}
	}

	if ts, ok := tnPal.StyleForCapture("@_internal"); ok || !ts.IsZero() {
		t.Fatalf("expected @_internal capture to be ignored, got (%+v, %v)", ts, ok)
	}
	if _, ok := tnPal.StyleForCapture("nonexistent.role"); ok {
		t.Fatal("expected unknown capture to return false")
	}

	// TokenStyle.Span & IsZero checks.
	var zero syntax.TokenStyle
	if !zero.IsZero() {
		t.Fatal("expected zero TokenStyle to report IsZero() == true")
	}
	sp := tnPal.Keyword.Span(2, 6)
	if sp.Start != 2 || sp.End != 6 || sp.FG != tnPal.Keyword.FG || sp.Attrs != tnPal.Keyword.Attrs {
		t.Fatalf("unexpected Span output: %+v", sp)
	}
}

func TestPaletteFromChromaStyle(t *testing.T) {
	for _, name := range []string{"tokyonight-night", "Monokai", "github", "dracula"} {
		pal, ok := syntax.PaletteFromChromaStyle(name)
		if !ok {
			t.Fatalf("expected Chroma style %q to resolve", name)
		}
		if pal.Keyword.IsZero() || pal.String.IsZero() || pal.Comment.IsZero() {
			t.Fatalf("expected non-empty core styles for %q: %+v", name, pal)
		}
	}

	// Monokai error entry has an explicit background distinct from canvas background.
	monokai, ok := syntax.PaletteFromChromaStyle("monokai")
	if !ok {
		t.Fatal("expected monokai style")
	}
	if !monokai.Error.BG.IsSet() {
		t.Fatal("expected monokai error style to preserve its distinct background color")
	}
	if monokai.Keyword.BG.IsSet() {
		t.Fatal("expected monokai keyword not to copy global background color")
	}

	for _, bad := range []string{"", "   ", "definitely-not-a-chroma-style"} {
		if _, ok := syntax.PaletteFromChromaStyle(bad); ok {
			t.Fatalf("expected unknown chroma style %q to return false", bad)
		}
	}
}

func TestNormalizeSpans(t *testing.T) {
	red := style.RGB(255, 0, 0)
	green := style.RGB(0, 255, 0)
	blue := style.RGB(0, 0, 255)
	yellow := style.RGB(255, 255, 0)

	// Empty and zero lineLen edge cases.
	if got := syntax.NormalizeSpans(0, []editor.TokenSpan{{Start: 0, End: 5, FG: red}}); got != nil {
		t.Fatalf("expected nil for lineLen=0, got %+v", got)
	}
	if got := syntax.NormalizeSpans(10, nil); got != nil {
		t.Fatalf("expected nil for empty spans, got %+v", got)
	}
	if got := syntax.NormalizeSpans(10, []editor.TokenSpan{{Start: 5, End: 5, FG: red}, {Start: 8, End: 2, FG: blue}, {Start: 12, End: 15, FG: green}}); got != nil {
		t.Fatalf("expected nil when all spans empty/out-of-range, got %+v", got)
	}

	// Fast-path: already sorted, clamped, and adjacent identical styles coalesce.
	got := syntax.NormalizeSpans(10, []editor.TokenSpan{
		{Start: -3, End: 3, FG: red},
		{Start: 3, End: 6, FG: red},
		{Start: 6, End: 20, FG: blue},
	})
	assertValidSpans(t, 10, got)
	if len(got) != 2 || got[0] != (editor.TokenSpan{Start: 0, End: 6, FG: red}) || got[1] != (editor.TokenSpan{Start: 6, End: 10, FG: blue}) {
		t.Fatalf("unexpected fast-path normalization: %+v", got)
	}

	// Nested inner narrower span splits outer span cleanly.
	got = syntax.NormalizeSpans(20, []editor.TokenSpan{
		{Start: 0, End: 20, FG: green},
		{Start: 5, End: 10, FG: red},
	})
	assertValidSpans(t, 20, got)
	want := []editor.TokenSpan{
		{Start: 0, End: 5, FG: green},
		{Start: 5, End: 10, FG: red},
		{Start: 10, End: 20, FG: green},
	}
	if len(got) != len(want) {
		t.Fatalf("nested split length mismatch: got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("nested split[%d]: got %+v, want %+v", i, got[i], want[i])
		}
	}

	// Multi-level nesting + partial overlap + equal-range override (later wins).
	got = syntax.NormalizeSpans(30, []editor.TokenSpan{
		{Start: 0, End: 30, FG: green},
		{Start: 4, End: 24, FG: blue},
		{Start: 8, End: 12, FG: red},
		{Start: 8, End: 12, FG: yellow}, // equal width -> later wins
		{Start: 20, End: 26, FG: red},   // width 6 < 20 and < 30
	})
	assertValidSpans(t, 30, got)
	wantMulti := []editor.TokenSpan{
		{Start: 0, End: 4, FG: green},
		{Start: 4, End: 8, FG: blue},
		{Start: 8, End: 12, FG: yellow},
		{Start: 12, End: 20, FG: blue},
		{Start: 20, End: 26, FG: red},
		{Start: 26, End: 30, FG: green},
	}
	if len(got) != len(wantMulti) {
		t.Fatalf("multi-level normalization mismatch: got %+v, want %+v", got, wantMulti)
	}
	for i := range wantMulti {
		if got[i] != wantMulti[i] {
			t.Fatalf("multi-level[%d]: got %+v, want %+v", i, got[i], wantMulti[i])
		}
	}
}

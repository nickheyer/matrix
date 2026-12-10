package syntax

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
	"github.com/nickheyer/matrix/ui/editor"
)

// TestMarkdownTreeSitterEngineDoesNotFallBackToChroma: with WithEngine(EngineTreeSitter) the
// Markdown factory highlighted every fence whose language has no Tree-sitter Language (or
// whose WithQuery did not compile) with Chroma anyway, although NewHighlighter treats the
// same request as an error rather than switch engines. Such fences must stay unhighlighted.
func TestMarkdownTreeSitterEngineDoesNotFallBackToChroma(t *testing.T) {
	check := func(name string, mk func(string) editor.Highlighter, cases map[string]string) {
		t.Helper()
		for info, want := range cases {
			if got := testHighlighterLanguage(mk(info)); got != want {
				t.Errorf("%s: info string %q: highlighter %s, want %s", name, info, got, want)
			}
		}
	}

	ts := MarkdownHighlighter(WithEngine(EngineTreeSitter), WithTheme(&style.TokyoNight))
	check("EngineTreeSitter", ts, map[string]string{
		"go":          "ts:Go",
		"json":        "ts:JSON",
		"toml":        "ts:TOML",
		"python":      "nil",
		"rust,ignore": "nil",
		"js":          "nil",
		"":            "nil",
	})

	// The unknown Chroma style is dropped, the engine choice is kept.
	check("EngineTreeSitter+unknown style", MarkdownHighlighter(WithEngine(EngineTreeSitter), WithChromaStyle("no-such-style")), map[string]string{
		"go":     "ts:Go",
		"python": "nil",
	})

	// A query that does not compile leaves Tree-sitter nothing to run.
	check("EngineTreeSitter+bad query", MarkdownHighlighter(WithEngine(EngineTreeSitter), WithQuery("(unclosed")), map[string]string{
		"go":     "nil",
		"python": "nil",
	})

	// An explicit Language serves every fence.
	check("EngineTreeSitter+WithLanguage", MarkdownHighlighter(WithEngine(EngineTreeSitter), WithLanguage(jsonLanguage)), map[string]string{
		"python": "ts:JSON",
		"go":     "ts:JSON",
	})

	// EngineAuto still falls back to Chroma, and EngineChroma always uses it.
	check("EngineAuto", MarkdownHighlighter(), map[string]string{
		"go":     "ts:Go",
		"python": "chroma:Python",
	})
	check("EngineAuto+bad query", MarkdownHighlighter(WithQuery("(unclosed")), map[string]string{
		"go": "chroma:Go",
	})
	check("EngineChroma", MarkdownHighlighter(WithEngine(EngineChroma)), map[string]string{
		"go":     "chroma:Go",
		"python": "chroma:Python",
	})

	// ui.MarkdownWith renders a fence the factory declines as plain code.
	src := strings.Join([]string{"```python", "def f(): return 1", "```", "", "```go", "package main", "```"}, "\n")
	h, err := harness.New(func(_ *matrix.Ctx) matrix.Node {
		return ui.MarkdownWith(ui.MarkdownProps{Source: src, Highlight: ts})
	}, 60, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if txt := h.ScreenText(); !strings.Contains(txt, "def f(): return 1") || !strings.Contains(txt, "package main") {
		t.Fatalf("code blocks missing from rendered Markdown:\n%s", txt)
	}
}

func testHighlighterLanguage(h editor.Highlighter) string {
	switch v := h.(type) {
	case *TreeSitterHighlighter:
		return "ts:" + v.lang.Name
	case *ChromaHighlighter:
		return "chroma:" + v.LexerName()
	case nil:
		return "nil"
	default:
		return fmt.Sprintf("%T", h)
	}
}

// TestMarkdownInfoStringSelectsLanguage: ui.MarkdownWith passes the whole
// fence info string (everything after the backticks). Per CommonMark the
// language is its first word; the factory used the whole string, so common
// attributes broke detection ("python {linenos=table}" and "rust,ignore" fell
// back to plain text) or picked the wrong language ("python title=main.go" was
// highlighted as Go because of the ".go" in the title).
func TestMarkdownInfoStringSelectsLanguage(t *testing.T) {
	mk := MarkdownHighlighter(WithTheme(&style.TokyoNight))
	cases := map[string]string{
		"go":                      "ts:Go",
		"  Go  ":                  "ts:Go",
		"python title=main.go":    "chroma:Python",
		"python {linenos=table}":  "chroma:Python",
		"python title=\"a b.go\"": "chroma:Python",
		"rust,ignore":             "chroma:Rust",
		"{.python .numberLines}":  "chroma:Python",
		"{r, echo=FALSE}":         "chroma:R",
		"json {\"title\": \"x\"}": "ts:JSON",
		"toml\tfile=Cargo.toml":   "ts:TOML",
		"js":                      "chroma:JavaScript",
		"c++":                     "chroma:C++",
		"":                        "nil",
		"   ":                     "nil",
	}
	for info, want := range cases {
		if got := testHighlighterLanguage(mk(info)); got != want {
			t.Errorf("info string %q: highlighter %s, want %s", info, got, want)
		}
	}
}

// TestMarkdownTemplateCacheIsBounded: the factory cached one compiled
// template per distinct info string forever, so a long-running Markdown view
// fed user content grew without limit.
func TestMarkdownTemplateCacheIsBounded(t *testing.T) {
	f := newMarkdownFactory(&config{engine: EngineAuto, palette: PaletteFromTheme(&style.TokyoNight)})
	for i := 0; i < 400; i++ {
		_ = f.highlighter(fmt.Sprintf("lang%d title=x%d.go", i, i))
		_ = f.highlighter(fmt.Sprintf("file%d.py", i))
	}
	if n := f.cacheLen(); n > maxMarkdownTemplates {
		t.Fatalf("markdown template cache holds %d entries after 800 distinct info strings, want <= %d", n, maxMarkdownTemplates)
	}
	if got := testHighlighterLanguage(f.highlighter("file399.py")); got != "chroma:Python" {
		t.Fatalf("uncached language resolution = %s, want chroma:Python", got)
	}
}

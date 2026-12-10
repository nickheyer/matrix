package syntax

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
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
	h, err := matrixtest.New(func(_ *matrix.Ctx) matrix.Node {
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

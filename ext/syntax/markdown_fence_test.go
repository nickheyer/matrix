package syntax

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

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

// TestFallbackKeepsThemeWhenChromaStyleUnknown: ForFile/ForLanguage and
// MarkdownHighlighter fall back "cleanly" when an option cannot be satisfied,
// and the fallback is documented to preserve theme/palette options. With an
// unknown WithChromaStyle name every retry failed the same way and the final
// retry dropped all options, so the code was coloured with the TokyoNight
// default instead of the requested theme.
func TestFallbackKeepsThemeWhenChromaStyleUnknown(t *testing.T) {
	want := PaletteFromTheme(&style.GitHubLight)
	opts := []Option{WithTheme(&style.GitHubLight), WithChromaStyle("no-such-style")}

	checks := map[string]editor.DocumentHighlighter{
		"ForFile(go)":     ForFile("main.go", opts...),
		"ForFile(py)":     ForFile("main.py", opts...),
		"ForLanguage(rs)": ForLanguage("rust", opts...),
	}
	if mh, ok := MarkdownHighlighter(opts...)("go").(editor.DocumentHighlighter); ok {
		checks["MarkdownHighlighter(go)"] = mh
	}
	if mh, ok := MarkdownHighlighter(opts...)("python").(editor.DocumentHighlighter); ok {
		checks["MarkdownHighlighter(python)"] = mh
	}
	for name, hl := range checks {
		var got Palette
		switch v := hl.(type) {
		case *TreeSitterHighlighter:
			got = v.palette
		case *ChromaHighlighter:
			got = v.palette
		default:
			t.Errorf("%s: unexpected highlighter %T", name, hl)
			continue
		}
		if got.Keyword != want.Keyword || got.String != want.String || got.Name != want.Name {
			t.Errorf("%s: palette %q (keyword %v), want the requested theme %q (keyword %v)", name, got.Name, got.Keyword.FG, want.Name, want.Keyword.FG)
		}
	}
}

package syntax_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/syntax"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
	"github.com/nickheyer/matrix/ui/editor"
)

func findRenderedSubstringCell(h *matrixtest.Harness, w, height int, substr string) (int, int, bool) {
	runes := []rune(substr)
	if len(runes) == 0 {
		return 0, 0, false
	}
	for y := 0; y < height; y++ {
		var row []rune
		for x := 0; x < w; x++ {
			row = append(row, h.CellAt(x, y).Rune)
		}
		idx := strings.Index(string(row), substr)
		if idx >= 0 {
			// Compute cell x offset of rune start.
			col := len([]rune(string(row)[:idx]))
			return col, y, true
		}
	}
	return 0, 0, false
}

func TestRegistryDiscoveryAndOptions(t *testing.T) {
	// EngineAuto chooses Tree-sitter for built-in Go/JSON/TOML and Chroma for others.
	goHL, err := syntax.NewHighlighter("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := goHL.(*syntax.TreeSitterHighlighter); !ok {
		t.Fatalf("expected EngineAuto for main.go to return *TreeSitterHighlighter, got %T", goHL)
	}

	pyHL, err := syntax.NewHighlighter("script.py")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pyHL.(*syntax.ChromaHighlighter); !ok {
		t.Fatalf("expected EngineAuto for script.py to return *ChromaHighlighter, got %T", pyHL)
	}

	// EngineChroma forces Chroma even for Go.
	forcedChroma, err := syntax.NewHighlighter("go", syntax.WithEngine(syntax.EngineChroma))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := forcedChroma.(*syntax.ChromaHighlighter); !ok {
		t.Fatalf("expected EngineChroma to return *ChromaHighlighter, got %T", forcedChroma)
	}

	// EngineTreeSitter errors when no Tree-sitter language exists.
	if _, err := syntax.NewHighlighter("unknown-xyz", syntax.WithEngine(syntax.EngineTreeSitter)); err == nil {
		t.Fatal("expected error for EngineTreeSitter on unregistered language")
	}

	// ForFile / ForLanguage gracefully fall back when EngineTreeSitter has no registered parser.
	fb := syntax.ForFile("app.py", syntax.WithEngine(syntax.EngineTreeSitter))
	assertDocHighlightsAllLinesValid(t, fb, "def f():\n    return 1\n")

	fbLang := syntax.ForLanguage("rust", syntax.WithPalette(syntax.PaletteFromTheme(&style.Nord)))
	assertDocHighlightsAllLinesValid(t, fbLang, "fn main() { let x = 1; }\n")

	// ForLanguage also gracefully falls back on unsupported EngineTreeSitter or invalid style options.
	fbTS := syntax.ForLanguage("python", syntax.WithEngine(syntax.EngineTreeSitter))
	assertDocHighlightsAllLinesValid(t, fbTS, "x = 1\n")
	fbBadOpt := syntax.ForLanguage("python", syntax.WithChromaStyle("nonexistent-style"))
	assertDocHighlightsAllLinesValid(t, fbBadOpt, "x = 1\n")

	// RegisterLanguage + LookupLanguage.
	customLang := &syntax.Language{
		Name: "IniDemo",
		NewParser: func() syntax.Parser {
			return mockParser{}
		},
		DefaultQuery: `(comment) @comment`,
	}
	syntax.RegisterLanguage(customLang, ".inidemo", "inidemo-alias")
	if resolved, ok := syntax.LookupLanguage("config.inidemo"); !ok || resolved != customLang {
		t.Fatalf("expected custom language resolved by extension, got (%v, %v)", resolved, ok)
	}
	if resolved, ok := syntax.LookupLanguage("inidemo-alias"); !ok || resolved != customLang {
		t.Fatalf("expected custom language resolved by alias, got (%v, %v)", resolved, ok)
	}

	// DetectLanguage checks.
	if got := syntax.DetectLanguage("server.go", ""); got != "Go" {
		t.Fatalf("DetectLanguage(server.go) = %q, want Go", got)
	}
	if got := syntax.DetectLanguage("Cargo.toml", ""); got != "TOML" {
		t.Fatalf("DetectLanguage(Cargo.toml) = %q, want TOML", got)
	}
	if got := syntax.DetectLanguage("script.py", ""); got != "Python" {
		t.Fatalf("DetectLanguage(script.py) = %q, want Python", got)
	}
	if got := syntax.DetectLanguage("", `{"hello": "world", "n": 1}`); got != "JSON" {
		t.Fatalf("DetectLanguage(json sample) = %q, want JSON", got)
	}
	if got := syntax.DetectLanguage("", "package main\nfunc main() {}\n"); got != "Go" {
		t.Fatalf("DetectLanguage(go sample) = %q, want Go", got)
	}
	if got := syntax.DetectLanguage("", "[server]\nhost = \"127.0.0.1\"\nport = 8080\n"); got != "TOML" {
		t.Fatalf("DetectLanguage(toml sample) = %q, want TOML", got)
	}
	if got := syntax.DetectLanguage("", "   \n  "); got != "" {
		t.Fatalf("DetectLanguage(empty) = %q, want empty", got)
	}

	// Languages() contains built-ins & Chroma lexers sorted without duplicates.
	langs := syntax.Languages()
	if len(langs) < 50 {
		t.Fatalf("expected rich Languages() list, got %d", len(langs))
	}
	var sawGo, sawJSON, sawTOML, sawPython bool
	for _, l := range langs {
		switch l {
		case "Go":
			sawGo = true
		case "JSON":
			sawJSON = true
		case "TOML":
			sawTOML = true
		case "Python":
			sawPython = true
		}
	}
	if !sawGo || !sawJSON || !sawTOML || !sawPython {
		t.Fatalf("missing expected languages in Languages(): Go=%v JSON=%v TOML=%v Python=%v", sawGo, sawJSON, sawTOML, sawPython)
	}
}

type mockParser struct{}

func (mockParser) Parse(src []byte, _ syntax.SyntaxTree) (syntax.SyntaxTree, error) {
	return nil, nil
}

func TestMarkdownWithSyntaxIntegration(t *testing.T) {
	th := &style.TokyoNight
	pal := syntax.PaletteFromTheme(th)
	mdHL := syntax.MarkdownHighlighter(syntax.WithTheme(th))

	// Empty language returns nil cleanly.
	if mdHL("") != nil {
		t.Fatal("expected MarkdownHighlighter(\"\") to return nil")
	}

	mdSource := strings.Join([]string{
		"# Syntax Demo",
		"",
		"```go",
		"package main",
		"/* multi-line",
		"   go comment */",
		"func greet() string { return \"hi\" }",
		"```",
		"",
		"```json",
		"{\"key\": 123}",
		"```",
		"",
		"```toml",
		"[pkg]",
		"name = \"matrix\"",
		"```",
		"",
		"```python",
		"\"\"\"doc line 1",
		"doc line 2\"\"\"",
		"```",
		"",
		"```",
		"plain block",
		"```",
	}, "\n")

	const width, height = 80, 32
	h, err := matrixtest.New(func(_ *matrix.Ctx) matrix.Node {
		return ui.MarkdownWith(ui.MarkdownProps{
			Source:    mdSource,
			Highlight: mdHL,
		})
	}, width, height)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	txt := h.ScreenText()
	for _, want := range []string{"Syntax Demo", "package main", "go comment */", "greet", `"key"`, "[pkg]", "doc line 2", "plain block"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("missing %q in MarkdownWith rendered output:\n%s", want, txt)
		}
	}

	// Verify actual rendered terminal cell FG colors match Palette!
	if x, y, ok := findRenderedSubstringCell(h, width, height, "package"); !ok {
		t.Fatal("expected 'package' on screen")
	} else if c := h.CellAt(x, y); c.FG != pal.Keyword.FG {
		t.Fatalf("expected 'package' cell FG=%+v, got %+v", pal.Keyword.FG, c.FG)
	}

	if x, y, ok := findRenderedSubstringCell(h, width, height, "go comment"); !ok {
		t.Fatal("expected 'go comment' on screen")
	} else if c := h.CellAt(x, y); c.FG != pal.Comment.FG {
		t.Fatalf("expected multi-line Go comment cell FG=%+v, got %+v", pal.Comment.FG, c.FG)
	}

	if x, y, ok := findRenderedSubstringCell(h, width, height, "doc line 2"); !ok {
		t.Fatal("expected 'doc line 2' on screen")
	} else if c := h.CellAt(x, y); c.FG != pal.String.FG {
		t.Fatalf("expected multi-line Python docstring cell FG=%+v, got %+v", pal.String.FG, c.FG)
	}

	if x, y, ok := findRenderedSubstringCell(h, width, height, "123"); !ok {
		t.Fatal("expected '123' on screen")
	} else if c := h.CellAt(x, y); c.FG != pal.Number.FG {
		t.Fatalf("expected JSON number cell FG=%+v, got %+v", pal.Number.FG, c.FG)
	}

	// Verify cached template reuse across second call & invalid option fallback.
	if mdHL("go") == nil {
		t.Fatal("expected cached Go highlighter")
	}
	safeBadStyle := syntax.MarkdownHighlighter(syntax.WithChromaStyle("nonexistent-style"))
	if safeBadStyle("go") == nil {
		t.Fatal("expected MarkdownHighlighter to fall back safely on invalid option")
	}
}

func TestCodeEditorSyntaxIntegrationAndLiveEditing(t *testing.T) {
	th := &style.TokyoNight
	pal := syntax.PaletteFromTheme(th)

	// 1. CodeEditor with Go Tree-sitter highlighter + live keyboard edit.
	goHL := syntax.ForFile("app.go", syntax.WithTheme(th))
	const width, height = 70, 12

	h, err := matrixtest.NewWithOptions(func(c *matrix.Ctx) matrix.Node {
		val, setVal := matrix.UseState(c, "package main\n\nfunc main() {\n\treturn\n}\n")
		return editor.CodeEditor(editor.Props{
			Value:       val,
			OnChange:    setVal,
			LineNumbers: true,
			AutoFocus:   true,
			Highlighter: goHL,
			TestID:      "go-editor",
			Style:       style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}, width, height, matrix.WithTheme(th))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if x, y, ok := findRenderedSubstringCell(h, width, height, "package"); !ok {
		t.Fatal("expected 'package' in CodeEditor screen")
	} else if c := h.CellAt(x, y); c.FG != pal.Keyword.FG {
		t.Fatalf("expected 'package' FG=%+v in CodeEditor, got %+v", pal.Keyword.FG, c.FG)
	}

	// Type a comment at line 0 ("//") to confirm live re-highlighting after Document edit.
	h.Type("// ")
	if !h.Contains("// package main") {
		t.Fatalf("expected live edit '// package main' in CodeEditor:\n%s", h.ScreenText())
	}
	if x, y, ok := findRenderedSubstringCell(h, width, height, "// package"); !ok {
		t.Fatal("expected '// package' in CodeEditor screen")
	} else if c := h.CellAt(x, y); c.FG != pal.Comment.FG {
		t.Fatalf("expected commented line FG=%+v after edit, got %+v", pal.Comment.FG, c.FG)
	}

	// 2. CodeEditor with Python Chroma multi-line highlighter.
	pyHL := syntax.ForFile("script.py", syntax.WithTheme(th))
	h2, err := matrixtest.NewWithOptions(func(_ *matrix.Ctx) matrix.Node {
		return editor.CodeEditor(editor.Props{
			Value:       "\"\"\"multi-line\ndocstring\"\"\"\nx = 99\n",
			LineNumbers: true,
			Highlighter: pyHL,
			Style:       style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}, width, height, matrix.WithTheme(th))
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()

	if x, y, ok := findRenderedSubstringCell(h2, width, height, "docstring"); !ok {
		t.Fatal("expected 'docstring' in Python CodeEditor")
	} else if c := h2.CellAt(x, y); c.FG != pal.String.FG {
		t.Fatalf("expected multi-line Python docstring FG=%+v, got %+v", pal.String.FG, c.FG)
	}
	if x, y, ok := findRenderedSubstringCell(h2, width, height, "99"); !ok {
		t.Fatal("expected '99' in Python CodeEditor")
	} else if c := h2.CellAt(x, y); c.FG != pal.Number.FG {
		t.Fatalf("expected Python number FG=%+v, got %+v", pal.Number.FG, c.FG)
	}
}

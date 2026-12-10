package syntax_test

import (
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/syntax"
)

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

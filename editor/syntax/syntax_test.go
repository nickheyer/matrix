package syntax_test

import (
	"testing"

	"github.com/nickheyer/matrix/editor"
	"github.com/nickheyer/matrix/editor/syntax"
	"github.com/nickheyer/matrix/style"
)

func checkSpansOrdered(t *testing.T, line string, spans []editor.TokenSpan) {
	t.Helper()
	prev := 0
	for i, sp := range spans {
		if sp.Start < prev || sp.End <= sp.Start || sp.End > len(line) {
			t.Fatalf("invalid span %d (%+v) for line %q (len=%d)", i, sp, line, len(line))
		}
		prev = sp.End
	}
}

func TestLanguageDetectionAndRegistry(t *testing.T) {
	langs := syntax.Languages()
	if len(langs) < 10 {
		t.Fatalf("expected >=10 languages, got %v", langs)
	}

	cases := []struct {
		file string
		want string
	}{
		{"main.go", "go"},
		{"config.toml", "toml"},
		{"deploy.yaml", "yaml"},
		{"deploy.yml", "yaml"},
		{"README.md", "markdown"},
		{"data.json", "json"},
		{"lib.rs", "rust"},
		{"app.tsx", "typescript"},
		{"mod.mjs", "javascript"},
		{"script.py", "python"},
		{"kernel.c", "c"},
		{"render.cpp", "cpp"},
		{"Makefile", "shell"},
		{"schema.sql", "sql"},
		{"unknown.xyz", ""},
	}
	for _, tc := range cases {
		if got := syntax.DetectLanguage(tc.file); got != tc.want {
			t.Errorf("DetectLanguage(%q) = %q, want %q", tc.file, got, tc.want)
		}
		hl := syntax.ForFilename(tc.file, nil)
		if (tc.want != "") != (hl != nil) {
			t.Errorf("ForFilename(%q) nil mismatch: want=%q got=%v", tc.file, tc.want, hl != nil)
		}
	}
	if syntax.ForLanguage("nonexistent", &style.TokyoNight) != nil {
		t.Fatal("expected nil highlighter for unknown language")
	}
}

func TestGoMultiLineDocumentHighlighting(t *testing.T) {
	src := "package main\n\n/* block\n   comment */\nfunc greet() string {\n\ts := `raw\nline2`\n\t// héllo 🚀\n\treturn s\n}\n"
	doc := editor.NewDocument(src)
	hl := syntax.ForLanguage("go", &style.TokyoNight)
	dh, ok := hl.(editor.DocumentHighlighter)
	if !ok {
		t.Fatal("expected go highlighter to implement editor.DocumentHighlighter")
	}
	dh.PrepareDocument(doc)

	for i := 0; i < doc.LineCount(); i++ {
		line := doc.Line(i)
		spans := hl.HighlightLine(i, line)
		checkSpansOrdered(t, line, spans)
	}
	// Line 2 & 3 are inside block comment, line 5 & 6 inside multiline raw string.
	if spans := hl.HighlightLine(3, doc.Line(3)); len(spans) == 0 || spans[0].Attrs&style.AttrItalic == 0 {
		t.Fatalf("expected italic comment span on line 3, got %+v", spans)
	}
	if spans := hl.HighlightLine(6, doc.Line(6)); len(spans) == 0 || spans[0].FG != style.TokyoNight.Success {
		t.Fatalf("expected raw string continuation span on line 6, got %+v", spans)
	}
}

func TestAllLanguageHighlightersValidSpans(t *testing.T) {
	samples := map[string]string{
		"json":       `{"name": "matrix", "ok": true, "count": 42, "items": [1, null]}`,
		"toml":       "[package]\nname = \"matrix\" # inline comment\nenabled = true\nport = 8080\n",
		"yaml":       "service:\n  name: \"web\" # yaml comment\n  replicas: 3\n  enabled: false\n  - item\n",
		"markdown":   "# Heading\n> quote\n```go\n- `code` and [link](https://example.com)\n",
		"rust":       "#[derive(Debug)]\npub fn main() -> Option<i32> {\n    /* multi\n       comment */\n    Some(42)\n}\n",
		"typescript": "@Component\nexport async function run(x: number): Promise<string> { return `v=${x}`; }\n",
		"python":     "@dataclass\ndef greet(n: int) -> None:\n    # hi\n    print(\"hello\", n)\n",
		"cpp":        "#include <vector>\nconst int MAX_N = 10; // cap\n",
		"shell":      "# build script\nexport PATH=\"/usr/bin\"\nif true; then echo `date`; fi\n",
		"sql":        "-- query\nSELECT COUNT(*) FROM users WHERE active = TRUE;\n",
	}

	for lang, code := range samples {
		hl := syntax.ForLanguage(lang, &style.CatppuccinMocha)
		if hl == nil {
			t.Fatalf("missing highlighter for %q", lang)
		}
		doc := editor.NewDocument(code)
		if dh, ok := hl.(editor.DocumentHighlighter); ok {
			dh.PrepareDocument(doc)
		}
		var sawSpan bool
		for i := 0; i < doc.LineCount(); i++ {
			line := doc.Line(i)
			spans := hl.HighlightLine(i, line)
			checkSpansOrdered(t, line, spans)
			if len(spans) > 0 {
				sawSpan = true
			}
		}
		if !sawSpan {
			t.Errorf("highlighter %q produced zero spans for %q", lang, code)
		}
	}
}

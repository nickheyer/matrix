package syntax_test

import (
	"sync"
	"testing"

	"github.com/nickheyer/matrix/ext/syntax"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

func hasColorOnSpan(spans []editor.TokenSpan, wantFG style.Color) bool {
	for _, sp := range spans {
		if sp.FG == wantFG {
			return true
		}
	}
	return false
}

func assertDocHighlightsAllLinesValid(t *testing.T, hl editor.DocumentHighlighter, src string) [][]editor.TokenSpan {
	t.Helper()
	doc := editor.NewDocument(src)
	hl.PrepareDocument(doc)
	out := make([][]editor.TokenSpan, doc.LineCount())
	for i := 0; i < doc.LineCount(); i++ {
		line := doc.Line(i)
		sp := hl.HighlightLine(i, line)
		assertValidSpans(t, len(line), sp)
		out[i] = sp
	}
	return out
}

func TestChromaMultilineAcrossLanguages(t *testing.T) {
	th := &style.TokyoNight
	pal := syntax.PaletteFromTheme(th)

	tests := []struct {
		name      string
		lang      string
		code      string
		checkLine int
		wantFG    style.Color
	}{
		{
			name:      "go_block_comment_and_raw_string",
			lang:      "go",
			code:      "/* line 1\n   line 2 still comment */\nvar s = `raw line 1\nraw line 2`\n",
			checkLine: 1,
			wantFG:    pal.Comment.FG,
		},
		{
			name:      "go_raw_string_second_line",
			lang:      "main.go",
			code:      "package main\nvar x = `first\nsecond line`\n",
			checkLine: 2,
			wantFG:    pal.String.FG,
		},
		{
			name:      "python_triple_quoted_docstring",
			lang:      "python",
			code:      "def greet():\n    \"\"\"first doc line\n    second doc line\n    \"\"\"\n    return 42\n",
			checkLine: 2,
			wantFG:    pal.String.FG,
		},
		{
			name:      "rust_block_comment_and_raw_string",
			lang:      "rust",
			code:      "/* rust multi\n   line comment */\nfn main() {\n    let s = r#\"hello\nworld\"#;\n}\n",
			checkLine: 1,
			wantFG:    pal.Comment.FG,
		},
		{
			name:      "javascript_template_literal",
			lang:      "javascript",
			code:      "const msg = `hello\nmulti-line template`;\n/* js block\n   comment */\n",
			checkLine: 1,
			wantFG:    pal.String.FG,
		},
		{
			name:      "json_keys_strings_numbers",
			lang:      "json",
			code:      "{\n  \"name\": \"matrix\",\n  \"count\": 42,\n  \"ok\": true\n}\n",
			checkLine: 2,
			wantFG:    pal.Number.FG,
		},
		{
			name:      "yaml_keys_comments_multiline",
			lang:      "yaml",
			code:      "# yaml comment\nname: matrix\ndescription: |\n  line one\n  line two\n",
			checkLine: 0,
			wantFG:    pal.Comment.FG,
		},
		{
			name:      "sql_multiline_comment_and_string",
			lang:      "sql",
			code:      "/* sql comment line 1\n   sql comment line 2 */\nSELECT 'hello\nworld' FROM users WHERE id = 7;\n",
			checkLine: 1,
			wantFG:    pal.Comment.FG,
		},
		{
			name:      "markdown_heading_and_code",
			lang:      "markdown",
			code:      "# Title Heading\n\nSome **bold** and *italic* [link](https://example.com).\n",
			checkLine: 0,
			wantFG:    pal.Heading.FG,
		},
		{
			name:      "html_tags_and_attributes",
			lang:      "html",
			code:      "<div class=\"card\" data-id=\"1\">\n  <span>ok</span>\n</div>\n",
			checkLine: 0,
			wantFG:    pal.Tag.FG,
		},
		{
			name:      "diff_inserted_deleted",
			lang:      "diff",
			code:      "@@ -1,2 +1,2 @@\n-old line\n+new line\n",
			checkLine: 1,
			wantFG:    pal.Error.FG,
		},
		{
			name:      "c_preprocessor_and_types",
			lang:      "c",
			code:      "#include <stdio.h>\nint main(void) {\n    /* block\n       comment */\n    return 0;\n}\n",
			checkLine: 0,
			wantFG:    pal.Comment.FG,
		},
		{
			name:      "bash_heredoc",
			lang:      "bash",
			code:      "cat <<EOF\ninside heredoc\nsecond heredoc line\nEOF\necho done\n",
			checkLine: 1,
			wantFG:    pal.String.FG,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hl, err := syntax.NewChromaHighlighter(tc.lang, syntax.WithTheme(th))
			if err != nil {
				t.Fatalf("NewChromaHighlighter(%q): %v", tc.lang, err)
			}
			if hl.LexerName() == "" {
				t.Fatal("expected non-empty LexerName")
			}
			perLine := assertDocHighlightsAllLinesValid(t, hl, tc.code)
			if len(perLine[tc.checkLine]) == 0 {
				t.Fatalf("expected non-empty spans on line %d of %s", tc.checkLine, tc.name)
			}
			if !hasColorOnSpan(perLine[tc.checkLine], tc.wantFG) {
				t.Fatalf("line %d spans %+v missing expected color %+v", tc.checkLine, perLine[tc.checkLine], tc.wantFG)
			}
		})
	}
}

func TestChromaVersionCacheAndFallback(t *testing.T) {
	th := &style.CatppuccinMocha
	pal := syntax.PaletteFromTheme(th)

	hl, err := syntax.NewChromaHighlighter("go", syntax.WithTheme(th))
	if err != nil {
		t.Fatal(err)
	}

	// Standalone HighlightLine without PrepareDocument works cleanly.
	single := hl.HighlightLine(0, `func hello() { return }`)
	assertValidSpans(t, len(`func hello() { return }`), single)
	if !hasColorOnSpan(single, pal.Keyword.FG) {
		t.Fatalf("expected keyword color in standalone fallback: %+v", single)
	}
	if got := hl.HighlightLine(0, ""); got != nil {
		t.Fatalf("expected nil spans for empty line, got %+v", got)
	}

	// PrepareDocument caches across unchanged versions and invalidates on edits.
	doc := editor.NewDocument("/* start comment\nstill comment\n*/\nvar a = 1")
	hl.PrepareDocument(doc)
	hl.PrepareDocument(doc) // cache hit

	line1 := hl.HighlightLine(1, doc.Line(1))
	if !hasColorOnSpan(line1, pal.Comment.FG) {
		t.Fatalf("expected line 1 highlighted as block comment, got %+v", line1)
	}

	// Mutate doc (version bumps) -> closes comment on line 0!
	doc.SetText("// single comment\nvar b = 2\nvar a = 1")
	hl.PrepareDocument(doc)
	line1After := hl.HighlightLine(1, doc.Line(1))
	if !hasColorOnSpan(line1After, pal.Keyword.FG) {
		t.Fatalf("expected line 1 highlighted as keyword after edit, got %+v", line1After)
	}

	// Different fresh document (also Version == 0!) must NOT hit stale cache from previous pointer.
	freshDoc := editor.NewDocument("/* doc2\nline1 comment\n*/")
	hl.PrepareDocument(freshDoc)
	freshLine1 := hl.HighlightLine(1, freshDoc.Line(1))
	if !hasColorOnSpan(freshLine1, pal.Comment.FG) {
		t.Fatalf("expected fresh document with version 0 to bypass prior doc cache, got %+v", freshLine1)
	}

	// Line text mismatch falls back safely instead of returning stale spans.
	mismatch := hl.HighlightLine(1, "var override = 99")
	if !hasColorOnSpan(mismatch, pal.Number.FG) {
		t.Fatalf("expected mismatch fallback to tokenize standalone line, got %+v", mismatch)
	}

	// PrepareDocument(nil) clears cache safely.
	hl.PrepareDocument(nil)
	var nilHL *syntax.ChromaHighlighter
	nilHL.PrepareDocument(doc)
	if nilHL.HighlightLine(0, "x") != nil || nilHL.LexerName() != "" {
		t.Fatal("nil ChromaHighlighter methods should be safe no-ops")
	}
}

func TestChromaLexerResolutionStylesCRLFAndConcurrency(t *testing.T) {
	// Unknown language falls back cleanly to fallback lexer.
	fb, err := syntax.NewChromaHighlighter("nonexistent-language-xyz")
	if err != nil {
		t.Fatal(err)
	}
	if fb.LexerName() != "fallback" {
		t.Fatalf("expected fallback lexer, got %q", fb.LexerName())
	}

	empty, err := syntax.NewChromaHighlighter("")
	if err != nil {
		t.Fatal(err)
	}
	if empty.LexerName() != "fallback" {
		t.Fatalf("expected fallback lexer for empty input, got %q", empty.LexerName())
	}

	// Invalid Chroma style returns error.
	if _, err := syntax.NewChromaHighlighter("go", syntax.WithChromaStyle("no-such-style")); err == nil {
		t.Fatal("expected error for unknown chroma style")
	}

	// Valid Chroma style preserves style colors and tokenizes cleanly.
	monoHL, err := syntax.NewChromaHighlighter("py", syntax.WithChromaStyle("monokai"))
	if err != nil {
		t.Fatal(err)
	}
	if monoHL.LexerName() != "Python" {
		t.Fatalf("expected Python lexer for alias 'py', got %q", monoHL.LexerName())
	}
	assertDocHighlightsAllLinesValid(t, monoHL, "def f(x):\n    return \"hi\" + str(x)\n")

	// Filename resolution with directory path & CRLF multi-line document.
	goHL, err := syntax.NewChromaHighlighter("cmd/server/main.go")
	if err != nil {
		t.Fatal(err)
	}
	if goHL.LexerName() != "Go" {
		t.Fatalf("expected Go lexer for path, got %q", goHL.LexerName())
	}
	assertDocHighlightsAllLinesValid(t, goHL, "/* a\r\n b */\r\nvar x = 1\r\n")

	// Concurrent PrepareDocument & HighlightLine under -race.
	doc := editor.NewDocument("package main\nfunc add(a, b int) int { return a + b }\n")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for k := 0; k < 20; k++ {
				goHL.PrepareDocument(doc)
				sp := goHL.HighlightLine(1, doc.Line(1))
				assertValidSpans(t, len(doc.Line(1)), sp)
				_ = goHL.HighlightLine(0, "func fallbackTest() {}")
			}
		}(g)
	}
	wg.Wait()
}

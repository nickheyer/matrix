package syntax_test

import (
	"testing"

	"github.com/nickheyer/matrix/ext/syntax"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

func FuzzParseQueryAndHighlight(f *testing.F) {
	f.Add(`(identifier) @variable`, "package main\nfunc main() { x := 1 }\n")
	f.Add(`(function_declaration name: (identifier) @function (#eq? @function "main"))`, "func main() { return }\n")
	f.Add(`((identifier) @constant (#match? @constant "^[A-Z_]+$"))`, "const MAX = 42\n")
	f.Add(`[(true) (false) (null)] @constant.builtin (pair key: (string) @property)`, `{"ok": true, "bad": [null, false, "\u0041"]}`)
	f.Add(`(table (bare_key) @type) (string) @string`, "[server]\nhost = \"localhost\"\nnotes = \"\"\"\na\nb\"\"\"\n")
	f.Add(`(unclosed`, "package p\nvar _ = \"unterminated")

	th := &style.TokyoNight
	goLang, _ := syntax.BuiltinLanguage("go")
	jsonLang, _ := syntax.BuiltinLanguage("json")
	tomlLang, _ := syntax.BuiltinLanguage("toml")

	chromaGo, _ := syntax.NewChromaHighlighter("go", syntax.WithTheme(th))
	chromaPy, _ := syntax.NewChromaHighlighter("python", syntax.WithTheme(th))

	f.Fuzz(func(t *testing.T, querySrc, codeSrc string) {
		// Cap extreme input size so fuzz iterations stay brisk.
		if len(querySrc) > 4096 {
			querySrc = querySrc[:4096]
		}
		if len(codeSrc) > 8192 {
			codeSrc = codeSrc[:8192]
		}

		// 1. Query compilation & Tree-sitter execution never panic.
		if q, err := syntax.ParseQuery(querySrc); err == nil && q != nil {
			_ = q.PatternCount()
			_ = q.CaptureNames()

			for _, lang := range []*syntax.Language{goLang, jsonLang, tomlLang} {
				if lang == nil {
					continue
				}
				hl, herr := syntax.NewTreeSitterHighlighter(lang, syntax.WithQuery(querySrc), syntax.WithTheme(th))
				if herr != nil {
					continue
				}
				doc := editor.NewDocument(codeSrc)
				hl.PrepareDocument(doc)
				for i := 0; i < doc.LineCount(); i++ {
					ln := doc.Line(i)
					sp := hl.HighlightLine(i, ln)
					assertValidSpans(t, len(ln), sp)
				}
			}
		}

		// 2. Built-in default Go/JSON/TOML Tree-sitter highlighters & Chroma never panic.
		for _, lang := range []*syntax.Language{goLang, jsonLang, tomlLang} {
			hl, err := syntax.NewTreeSitterHighlighter(lang, syntax.WithTheme(th))
			if err != nil {
				t.Fatalf("built-in language %s failed: %v", lang.Name, err)
			}
			doc := editor.NewDocument(codeSrc)
			hl.PrepareDocument(doc)
			for i := 0; i < doc.LineCount(); i++ {
				ln := doc.Line(i)
				sp := hl.HighlightLine(i, ln)
				assertValidSpans(t, len(ln), sp)
			}
		}

		for _, chl := range []*syntax.ChromaHighlighter{chromaGo, chromaPy} {
			if chl == nil {
				continue
			}
			doc := editor.NewDocument(codeSrc)
			chl.PrepareDocument(doc)
			for i := 0; i < doc.LineCount(); i++ {
				ln := doc.Line(i)
				sp := chl.HighlightLine(i, ln)
				assertValidSpans(t, len(ln), sp)
			}
		}

		// 3. NormalizeSpans always preserves the sorted non-overlapping contract.
		raw := make([]editor.TokenSpan, 0, len(querySrc)/4+1)
		for i := 0; i+1 < len(querySrc); i += 2 {
			a := int(querySrc[i]) - 32
			b := int(querySrc[i+1]) - 16
			raw = append(raw, editor.TokenSpan{
				Start: a,
				End:   b,
				FG:    style.RGB(querySrc[i], querySrc[i+1], byte(i)),
			})
		}
		norm := syntax.NormalizeSpans(len(codeSrc), raw)
		assertValidSpans(t, len(codeSrc), norm)
	})
}

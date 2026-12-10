package ui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui/editor"
)

// isSubsequence reports whether the characters (code points, compared as encoded) of needle
// occur in hay in order.
func isSubsequence(hay, needle string) bool {
	for needle != "" {
		_, n := utf8.DecodeRuneInString(needle)
		ch := needle[:n]
		needle = needle[n:]
		found := false
		for hay != "" {
			_, m := utf8.DecodeRuneInString(hay)
			cur := hay[:m]
			hay = hay[m:]
			if cur == ch {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func FuzzMarkdownAndFuzzyScore(f *testing.F) {
	f.Add("# Heading\n## Sub\n### H3\n- **Bold** item\n> quote\n---\n```go\nfunc main() {}\n```\n", "main", "go", uint8(80), uint8(24))
	f.Add("```unclosed\nhello **world**\n**a**b**", "bw", "json", uint8(20), uint8(5))
	f.Add("", "", "", uint8(1), uint8(1))
	f.Add("αβγ 世界 **bold** *italic*\r\n```\n\n```", "世界", "unknown", uint8(15), uint8(8))

	f.Fuzz(func(t *testing.T, source, query, lang string, rawW, rawH uint8) {
		w := 1 + int(rawW%100)
		h := 1 + int(rawH%30)

		// 1. fuzzyScore invariants.
		if _, ok := fuzzyScore(source, ""); !ok {
			t.Fatalf("fuzzyScore(%q, \"\") returned false", source)
		}
		if _, ok := fuzzyScore(source, query); ok {
			if !isSubsequence(source, query) {
				t.Fatalf("fuzzyScore(%q, %q) returned true but is not a subsequence", source, query)
			}
		} else if strings.Contains(source, query) {
			t.Fatalf("fuzzyScore(%q, %q) returned false despite substring match", source, query)
		}

		// 2. Markdown & MarkdownWith never panic across arbitrary UTF-8 & terminal sizes.
		mem := term.NewMemoryTerminal(w, h)
		opts := matrix.DefaultOptions()
		opts.Terminal = mem
		opts.Headless = true
		opts.DisableProbe = true

		fenced := source
		if lang != "" && !strings.Contains(lang, "`") && !strings.ContainsAny(lang, "\r\n") {
			fenced = "```" + lang + "\n" + source + "\n```\n"
		}

		eng, err := matrix.NewEngine(func(c *matrix.Ctx) matrix.Node {
			return matrix.Col(
				matrix.HostProps{},
				Markdown(source),
				MarkdownWith(MarkdownProps{
					Source: fenced,
					Highlight: func(l string) editor.Highlighter {
						if l == "go" {
							return editor.GoHighlighter(nil)
						}
						if l == "json" {
							return editor.JSONHighlighter(nil)
						}
						return &fuzzDocHL{}
					},
				}),
			)
		}, opts)
		if err != nil {
			t.Fatalf("NewEngine(%dx%d) failed: %v", w, h, err)
		}
		eng.FlushSync()
		eng.Quit()
		_ = mem.Close()
	})
}

type fuzzDocHL struct {
	lines []string
}

func (d *fuzzDocHL) PrepareDocument(doc *editor.Document) {
	if doc != nil {
		d.lines = strings.Split(doc.Text(), "\n")
	}
}

func (d *fuzzDocHL) HighlightLine(lineIdx int, lineText string) []editor.TokenSpan {
	if lineIdx < 0 || lineIdx >= len(d.lines) || lineText == "" {
		return nil
	}
	return []editor.TokenSpan{{Start: 0, End: min(len(lineText), 4)}}
}

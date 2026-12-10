package ui_test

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

// An unmatched ** delimiter is literal text (CommonMark), not a silent bold toggle.
func TestMarkdownUnmatchedBoldDelimiterIsLiteral(t *testing.T) {
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return ui.Markdown("**a** b **c")
	}, 30, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if got := screenLines(h)[0]; got != "a b **c" {
		t.Fatalf("got %q, want %q", got, "a b **c")
	}
}

type testKeywordHighlighter struct{}

func (testKeywordHighlighter) HighlightLine(_ int, line string) []editor.TokenSpan {
	if i := strings.Index(line, "func"); i >= 0 {
		return []editor.TokenSpan{{Start: i, End: i + 4, FG: style.RGB(255, 0, 0)}}
	}
	return nil
}

func testMarkdownDoc(blocks int) string {
	var sb strings.Builder
	for i := 0; i < blocks; i++ {
		fmt.Fprintf(&sb, "## Section %d\nSome **bold** prose for section %d.\n- item one\n- item two\n```go\nfunc f%d() int {\n\treturn %d\n}\n```\n", i, i, i, i)
	}
	return sb.String()
}

var testHL = func(string) editor.Highlighter { return testKeywordHighlighter{} }

// BenchmarkMarkdownParentRerender measures a re-render of a parent whose state is unrelated
// to a large highlighted Markdown child (e.g. a status bar clock or a keystroke elsewhere).
// Parsing and highlighting are memoized on the source, so such a render redoes neither.
func BenchmarkMarkdownParentRerender(b *testing.B) {
	src := testMarkdownDoc(60) // ~600 lines
	var bump func(func(int) int)
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		n, set := matrix.UseStateFunc(c, 0)
		bump = set
		return matrix.Col(matrix.HostProps{},
			matrix.Text(fmt.Sprintf("tick %d", n)),
			ui.MarkdownWith(ui.MarkdownProps{Source: src, Highlight: testHL}),
		)
	}, 80, 40)
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bump(func(v int) int { return v + 1 })
		h.Flush()
	}
}

func renderMarkdown(t *testing.T, src string) (*harness.Harness, []string) {
	t.Helper()
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}}, ui.Markdown(src))
	}
	h, err := harness.New(app, 60, 24)
	if err != nil {
		t.Fatal(err)
	}
	h.Flush()
	var lines []string
	for _, ln := range strings.Split(h.ScreenText(), "\n") {
		lines = append(lines, strings.TrimRight(ln, " "))
	}
	return h, lines
}

// codeLineOf reports whether the screen line containing text is drawn as code (it starts with
// the code block's left border).
func codeLineOf(t *testing.T, lines []string, text string) bool {
	t.Helper()
	for _, ln := range lines {
		if strings.Contains(ln, text) {
			return strings.HasPrefix(strings.TrimLeft(ln, " "), "│")
		}
	}
	t.Fatalf("%q is not on screen:\n%s", text, strings.Join(lines, "\n"))
	return false
}

// Fenced code blocks follow CommonMark: a fence is closed only by a fence of the same character
// that is at least as long, carries no info string and is indented less than four columns deeper
// than the opening fence; tildes fence as well; an indented fence (list item content) opens a block.
func TestMarkdownFencesFollowCommonMark(t *testing.T) {
	t.Run("longer fence contains shorter one", func(t *testing.T) {
		h, lines := renderMarkdown(t, "````markdown\n```go\nx := 1\n```\n# NOT A HEADING\n````\nafter the block")
		defer h.Close()
		for _, inside := range []string{"```go", "x := 1", "# NOT A HEADING"} {
			if !codeLineOf(t, lines, inside) {
				t.Fatalf("%q must be inside the code block:\n%s", inside, strings.Join(lines, "\n"))
			}
		}
		if codeLineOf(t, lines, "after the block") {
			t.Fatalf("the text after the closing fence is drawn as code:\n%s", strings.Join(lines, "\n"))
		}
	})
	t.Run("tilde fence", func(t *testing.T) {
		h, lines := renderMarkdown(t, "~~~\ncode with ``` inside\n~~~\nplain")
		defer h.Close()
		if !codeLineOf(t, lines, "code with ``` inside") || codeLineOf(t, lines, "plain") {
			t.Fatalf("a ~~~ fence is not handled as a code block:\n%s", strings.Join(lines, "\n"))
		}
		for _, ln := range lines {
			if strings.Contains(ln, "~~~") {
				t.Fatalf("the fence itself is shown: %q", ln)
			}
		}
	})
	t.Run("closing fence has no info string", func(t *testing.T) {
		h, lines := renderMarkdown(t, "```\nfirst\n```go\nstill code\n```\nplain")
		defer h.Close()
		if !codeLineOf(t, lines, "```go") || !codeLineOf(t, lines, "still code") || codeLineOf(t, lines, "plain") {
			t.Fatalf("a fence line with an info string closed the block:\n%s", strings.Join(lines, "\n"))
		}
	})
	t.Run("deeply indented backticks are not a fence", func(t *testing.T) {
		h, lines := renderMarkdown(t, "```\ncode\n    ```\nmore code\n```\nplain")
		defer h.Close()
		if !codeLineOf(t, lines, "more code") || codeLineOf(t, lines, "plain") {
			t.Fatalf("a line indented four columns closed the block:\n%s", strings.Join(lines, "\n"))
		}
	})
	t.Run("fence inside a list item", func(t *testing.T) {
		h, lines := renderMarkdown(t, "- step one\n    ```sh\n    make test\n    ```\n- step two")
		defer h.Close()
		if !codeLineOf(t, lines, "make test") || codeLineOf(t, lines, "step two") {
			t.Fatalf("an indented fence (list item content) is not handled as a code block:\n%s", strings.Join(lines, "\n"))
		}
	})
	t.Run("ordinary block unchanged", func(t *testing.T) {
		h, lines := renderMarkdown(t, "intro\n```go\nfmt.Println(1)\n```\noutro")
		defer h.Close()
		if !codeLineOf(t, lines, "fmt.Println(1)") || codeLineOf(t, lines, "intro") || codeLineOf(t, lines, "outro") {
			t.Fatalf("ordinary fenced block broken:\n%s", strings.Join(lines, "\n"))
		}
	})
}

type crlfCheckDocHighlighter struct {
	lines []string
}

func (h *crlfCheckDocHighlighter) PrepareDocument(doc *editor.Document) {
	h.lines = strings.Split(doc.Text(), "\n")
}

func (h *crlfCheckDocHighlighter) HighlightLine(lineIdx int, lineText string) []editor.TokenSpan {
	if lineIdx < 0 || lineIdx >= len(h.lines) || h.lines[lineIdx] != lineText {
		return nil
	}
	if strings.HasPrefix(lineText, "\t") {
		return []editor.TokenSpan{{Start: 0, End: len(lineText), FG: style.RGB(10, 200, 30)}}
	}
	return nil
}

func TestMarkdownWithCRLFAndTabs(t *testing.T) {
	hl := &crlfCheckDocHighlighter{}
	src := "```go\r\n\tfunc main() {}\r\n```\r\n"
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return ui.MarkdownWith(ui.MarkdownProps{
			Source: src,
			Highlight: func(lang string) editor.Highlighter {
				if lang == "go" {
					return hl
				}
				return nil
			},
		})
	}, 60, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	txt := h.ScreenText()
	if !strings.Contains(txt, "    func main() {}") {
		t.Fatalf("expected expanded tab indentation in MarkdownWith CRLF block, got:\n%s", txt)
	}
}

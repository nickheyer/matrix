package ui_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

func renderMarkdown(t *testing.T, src string) (*matrixtest.Harness, []string) {
	t.Helper()
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}}, ui.Markdown(src))
	}
	h, err := matrixtest.New(app, 60, 24)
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

package ui_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// Body text has one color: a paragraph with a bold part in it is not dimmer than one without.
func TestMarkdownBoldParagraphKeepsBodyTextColor(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100)}},
			ui.Markdown("plain paragraph\n\nmixed **strong** words"))
	}, 50, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	find := func(word string) term.Cell {
		t.Helper()
		for y, row := range strings.Split(h.ScreenText(), "\n") {
			if i := strings.Index(row, word); i >= 0 {
				return h.CellAt(i, y)
			}
		}
		t.Fatalf("%q not on screen:\n%s", word, h.ScreenText())
		return term.Cell{}
	}
	plain, mixed, strong := find("plain"), find("mixed"), find("strong")
	if mixed.FG != plain.FG {
		t.Errorf("the non-bold text of a paragraph with bold in it is %v, plain paragraphs are %v", mixed.FG, plain.FG)
	}
	if strong.FG != plain.FG || strong.Attrs&style.AttrBold == 0 {
		t.Errorf("bold text: fg %v attrs %v, want the body color %v in bold", strong.FG, strong.Attrs, plain.FG)
	}
	if mixed.Attrs&style.AttrBold != 0 {
		t.Errorf("non-bold text is bold")
	}
}

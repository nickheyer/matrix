package layout

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// A tab in a Text node advances to the next tab stop. It must not silently vanish, which glues
// the columns of anything tab-separated together ("name:\tvalue" shown as "name:value"), and
// the box has to be measured as wide as the expanded text is drawn.
func TestTextTabsExpandToTabStops(t *testing.T) {
	root := NewNode(KindBox, "root")
	root.Style.FlexDirection = style.Column
	root.Style.AlignItems = style.AlignStart
	a := NewNode(KindText, "a")
	a.Text = "a\tb|"
	b := NewNode(KindText, "b")
	b.Text = "name:\tvalue|"
	c := NewNode(KindText, "c")
	c.Text = "x\ty\nlonger\tz|"
	root.AppendChild(a)
	root.AppendChild(b)
	root.AppendChild(c)

	ComputeLayout(root, 30, 6)
	buf := term.NewBuffer(30, 6)
	Paint(root, nil, buf, style.Default, nil)
	lines := strings.Split(buf.PlainText(), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	want := []string{"a   b|", "name:   value|", "x   y", "longer  z|"}
	for i, w := range want {
		if lines[i] != w {
			t.Fatalf("line %d = %q, want %q (all: %q)", i, lines[i], w, lines[:4])
		}
	}
	if a.Rect.W != len("a   b|") || b.Rect.W != len("name:   value|") || c.Rect.W != len("longer  z|") {
		t.Fatalf("measured widths %d/%d/%d do not match the expanded text", a.Rect.W, b.Rect.W, c.Rect.W)
	}
	if a.DisplayText() != "a   b|" || a.Text != "a\tb|" {
		t.Fatalf("DisplayText = %q, Text = %q", a.DisplayText(), a.Text)
	}
}

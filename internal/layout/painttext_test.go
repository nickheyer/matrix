package layout

import (
	"math"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Gradient text is text like any other: it keeps its hyperlink and its underline color.
func TestGradientTextKeepsLinkAndUnderlineColor(t *testing.T) {
	ul := style.RGB(9, 8, 7)
	n := testText("link", style.Style{
		GradientFrom: style.RGB(255, 0, 0), GradientTo: style.RGB(0, 0, 255),
		Attrs: style.AttrUnderline, UnderlineColor: ul, LinkURL: "https://example.com",
	})
	root := testBox(style.Style{Width: style.Cells(10), Height: style.Cells(2)})
	root.AppendChild(n)
	ComputeLayout(root, 10, 2)
	buf := term.NewBuffer(10, 2)
	Paint(root, nil, buf, style.Default, nil)

	for x, want := range "link" {
		c := buf.At(x, 0)
		if c.Rune != want {
			t.Fatalf("cell %d: %q, want %q", x, c.Rune, want)
		}
		if got := buf.LinkURL(c.LinkID); got != "https://example.com" {
			t.Fatalf("cell %d of gradient text links to %q", x, got)
		}
		if c.UnderlineColor != ul {
			t.Fatalf("cell %d of gradient text has underline color %v, want %v", x, c.UnderlineColor, ul)
		}
	}
	if first, last := buf.At(0, 0).FG, buf.At(3, 0).FG; first == last {
		t.Fatalf("the text is not painted as a gradient (%v .. %v)", first, last)
	}
}

// Deciding whether multi-line unwrapped text is truncated needs the widest line, not a slice
// of all of them.
func TestPaintTextMeasuresLinesWithoutSplitting(t *testing.T) {
	if got := widestLine(""); got != 0 {
		t.Fatalf("widestLine of nothing = %d", got)
	}
	for text, want := range map[string]int{
		"abc":            3,
		"a\nbcd\nef":     3,
		"abcd\n":         4,
		"\n\nxy":         2,
		"世界\nabc":        4,
		"one\r\ntwo two": 7,
	} {
		if got := widestLine(text); got != want {
			t.Errorf("widestLine(%q) = %d, want %d", text, got, want)
		}
	}
	text := strings.Repeat("a line of text\n", 50) + "the widest line of them all, by far"
	if allocs := testing.AllocsPerRun(100, func() { widestLine(text) }); allocs != 0 {
		t.Fatalf("widestLine allocates %.0f times", allocs)
	}

	// Truncation is still detected per line.
	n := testText("short\na much longer second line", style.Style{TextWrap: style.WrapNone})
	root := testBox(style.Style{Width: style.Cells(10), Height: style.Cells(3)})
	root.AppendChild(n)
	ComputeLayout(root, 10, 3)
	Paint(root, nil, term.NewBuffer(10, 3), style.Default, nil)
	if !n.Truncated {
		t.Fatalf("a line wider than the node was not reported as truncated")
	}
	n.Text = "short\nfits"
	n.MarkDirty()
	ComputeLayout(root, 10, 3)
	Paint(root, nil, term.NewBuffer(10, 3), style.Default, nil)
	if n.Truncated {
		t.Fatalf("text whose lines all fit was reported as truncated")
	}
}

// Stack order compares z-indexes; it must not subtract them (which overflows for values far
// apart) to do so.
func TestCompareStackOrderDoesNotOverflow(t *testing.T) {
	low := testBox(style.Style{ZIndex: math.MinInt})
	high := testBox(style.Style{ZIndex: math.MaxInt})
	zero := testBox(style.Style{})
	sticky := testBox(style.Style{Position: style.PositionSticky})
	for _, tc := range []struct {
		a, b *Node
		want int
	}{
		{low, high, -1}, {high, low, 1}, {low, zero, -1}, {zero, high, -1},
		{high, high, 0}, {zero, sticky, -1}, {sticky, zero, 1}, {sticky, sticky, 0},
	} {
		got := compareStackOrder(tc.a, tc.b)
		if (got < 0) != (tc.want < 0) || (got > 0) != (tc.want > 0) {
			t.Errorf("compareStackOrder(z=%d, z=%d) = %d, want sign %d", tc.a.Style.ZIndex, tc.b.Style.ZIndex, got, tc.want)
		}
	}
}

// Ordering a handful of children by z-index for painting or hit-testing does not allocate.
func TestStackOrderingSmallChildListsDoesNotAllocate(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(8)})
	var top *Node
	for i := 0; i < 6; i++ {
		ch := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(1), ZIndex: (i * 7) % 4, BG: style.RGB(uint8(i), 0, 0)})
		root.AppendChild(ch)
		top = ch
	}
	_ = top
	ComputeLayout(root, 20, 8)
	buf := term.NewBuffer(20, 8)
	var res PaintResult
	if allocs := testing.AllocsPerRun(100, func() { paintChildren(root, buf, &res) }); allocs != 0 {
		t.Fatalf("paintChildren allocates %.0f times for 6 children with z-indexes", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() { hitTestNode(root, 3, 2) }); allocs != 0 {
		t.Fatalf("hitTestNode allocates %.0f times for 6 children with z-indexes", allocs)
	}

	// The order is the stable order by z-index either way, also for long child lists.
	for _, n := range []int{3, 16, 17, 40, 200} {
		parent := testBox(style.Style{})
		for i := 0; i < n; i++ {
			ch := testBox(style.Style{ZIndex: (i*5)%3 - 1})
			ch.Tag = string(rune('a' + i%26))
			parent.AppendChild(ch)
		}
		var backing [stackOrderInline]*Node
		got := stackOrdered(parent.Children, &backing)
		if len(got) != n {
			t.Fatalf("%d children ordered into %d", n, len(got))
		}
		for i := 1; i < n; i++ {
			if got[i-1].Style.ZIndex > got[i].Style.ZIndex {
				t.Fatalf("%d children: not ordered by z-index at %d", n, i)
			}
			if got[i-1].Style.ZIndex == got[i].Style.ZIndex && indexOf(parent.Children, got[i-1]) > indexOf(parent.Children, got[i]) {
				t.Fatalf("%d children: order of equal z-indexes is not stable at %d", n, i)
			}
		}
		if n > 1 && &got[0] == &parent.Children[0] {
			t.Fatalf("the child list itself was reordered")
		}
	}
}

func indexOf(nodes []*Node, n *Node) int {
	for i, c := range nodes {
		if c == n {
			return i
		}
	}
	return -1
}

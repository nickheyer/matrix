package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
)

// A row item's percentage Width resolves against the row's content box, also when the row's
// auto height is measured. Measurement resolved it against the content box minus the item's
// horizontal margins (the space its content may use), so the 50% item was measured 18 wide
// instead of the 20 it is laid out at: its text wrapped onto a second line there and the row
// reserved a blank extra row.
func TestRowMeasuresPercentWidthAgainstContentBox(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(40), Height: style.Cells(10)})
	row := testBox(style.Style{FlexDirection: style.Row})
	item := testText("aaaa bbbb cccc dddd", style.Style{Width: style.Pct(50), Margin: style.Edges{Left: 2, Right: 2}})
	row.AppendChild(item)
	next := testText("NEXT", style.Style{})
	root.AppendChild(row)
	root.AppendChild(next)
	ComputeLayout(root, 40, 10)
	if item.Rect.W != 20 || item.Rect.H != 1 || row.Rect.H != 1 || next.Rect.Y != 1 {
		t.Fatalf("row %+v item %+v next %+v; want item 20x1 (text fits on one line at its 50%% width) in a 1-tall row",
			row.Rect, item.Rect, next.Rect)
	}
}

// A row's auto height is measured with each item at the width it is laid out at, also when items
// are laid out narrower than their natural width without any shrinking (flex-basis 0 + flex-grow
// equal columns, which split 40 cells 20/20 although the right text is 30 wide). Measured at its
// natural width, the row was one line tall and the 30-cell text lost its second line.
func TestRowMeasuresGrownItemsAtFlexedWidth(t *testing.T) {
	build := func(rowStyle style.Style) (*Node, *Node, *Node, *Node) {
		root := testBox(style.Style{Width: style.Cells(40), Height: style.Cells(10)})
		row := testBox(rowStyle)
		a := testText("short", style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)})
		b := testText("this text is thirty chars long", style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)})
		row.AppendChild(a)
		row.AppendChild(b)
		next := testText("NEXT", style.Style{})
		root.AppendChild(row)
		root.AppendChild(next)
		ComputeLayout(root, 40, 10)
		return row, a, b, next
	}
	for name, rs := range map[string]style.Style{
		"stretched row":      {FlexDirection: style.Row},
		"explicit-width row": {FlexDirection: style.Row, Width: style.Cells(40)},
	} {
		row, a, b, next := build(rs)
		if a.Rect.W != 20 || b.Rect.W != 20 || b.Rect.H != 2 || row.Rect.H != 2 || next.Rect.Y != 2 {
			t.Fatalf("%s: row %+v a %+v b %+v next %+v; want both items 20 wide and the 30-cell text on 2 lines in a 2-tall row",
				name, row.Rect, a.Rect, b.Rect, next.Rect)
		}
	}
}

// A wrapping row's auto height now counts its lines, but each line's items were measured at their
// natural widths although layoutChildren flexes every line on its own: a 20-wide card alone on
// the first line of a 14-wide row is shrunk to 14 and wraps onto 2 lines there. The row was
// measured 2 tall for 3 rows of content, so its last line overlapped the next sibling.
func TestWrapRowMeasuresLinesAtFlexedWidths(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(14), Height: style.Cells(10)})
	row := testBox(style.Style{FlexDirection: style.Row, FlexWrap: style.Wrap})
	card := testText("aaaa bbbb cccc dddd", style.Style{Width: style.Cells(20)})
	tag := testText("x", style.Style{})
	row.AppendChild(card)
	row.AppendChild(tag)
	next := testText("NEXT", style.Style{})
	root.AppendChild(row)
	root.AppendChild(next)
	ComputeLayout(root, 14, 10)
	if card.Rect.W != 14 || card.Rect.H != 2 || tag.Rect.Y != 2 || row.Rect.H != 3 || next.Rect.Y != 3 {
		t.Fatalf("row %+v card %+v tag %+v next %+v; want the card 14x2, the tag on line 2 (y=2), a 3-tall row and NEXT at y=3",
			row.Rect, card.Rect, tag.Rect, next.Rect)
	}
}

// Integer rounding of flexed sizes must keep every item within half a cell of where its edges
// fall exactly (the line is still filled exactly). The leftover cell went to the first item that
// lost any fraction: grow factors 1:2 in 10 cells (3.33 + 6.67) gave 4 + 6 instead of 3 + 7, and a
// label whose share is 0.3 cells next to a 119.7-cell sibling got a whole cell from it.
func TestFlexRoundingFollowsLargestRemainder(t *testing.T) {
	a := testBox(style.Style{FlexGrow: 1})
	b := testBox(style.Style{FlexGrow: 2})
	ComputeLayout(testRow(10, a, b), 10, 3)
	if got, want := testWidths(a, b), []int{3, 7}; !testEqualInts(got, want) {
		t.Fatalf("grow 1:2 in 10 cells: widths = %v, want %v (3.33 / 6.67)", got, want)
	}
	c := testBox(style.Style{FlexGrow: 2})
	d := testBox(style.Style{FlexGrow: 1})
	e := testBox(style.Style{FlexGrow: 2})
	ComputeLayout(testRow(11, c, d, e), 11, 3)
	if got, want := testWidths(c, d, e), []int{4, 2, 5}; !testEqualInts(got, want) && !testEqualInts(got, []int{5, 2, 4}) {
		t.Fatalf("grow 2:1:2 in 11 cells: widths = %v, want 4/2/5 or 5/2/4 (4.4 / 2.2 / 4.4)", got)
	}
}

// An auto-height column is as tall as its items' flex base sizes (CSS Flexbox §9.9.1: the flex
// container's max-content size is the size at which every item reaches its max-content
// contribution as far as its flexibility allows). The measurement summed the items' content
// heights and ignored FlexBasis, so a FlexBasis: 3 label made the column 2 rows tall for 4 rows
// of flex bases and layout shrank its sibling to nothing. Grow-only items (basis 0) must still get
// their content height, and an inflexible item whose basis is below its content keeps its basis.
func TestColumnMeasuresFlexBasis(t *testing.T) {
	cases := []struct {
		name  string
		items []style.Style
		texts []string
		want  []int // item heights; the column is their sum
	}{
		{"basis above content", []style.Style{{FlexBasis: style.Cells(3)}, {}}, []string{"x", "y"}, []int{3, 1}},
		{"grow from basis 0", []style.Style{{FlexBasis: style.Cells(0), FlexGrow: 1}, {FlexBasis: style.Cells(0), FlexGrow: 1}},
			[]string{"a\nb\nc", "d"}, []int{3, 3}},
		{"inflexible basis below content", []style.Style{{FlexBasis: style.Cells(1), NoShrink: true}, {}}, []string{"a\nb\nc", "d"}, []int{1, 1}},
	}
	for _, c := range cases {
		root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(20)})
		col := testBox(style.Style{})
		var items []*Node
		for i, s := range c.items {
			it := testText(c.texts[i], s)
			items = append(items, it)
			col.AppendChild(it)
		}
		next := testText("NEXT", style.Style{})
		root.AppendChild(col)
		root.AppendChild(next)
		ComputeLayout(root, 20, 20)
		sum := 0
		for i, it := range items {
			if it.Rect.H != c.want[i] {
				t.Fatalf("%s: item %d height %d, want %v (column %+v)", c.name, i, it.Rect.H, c.want, col.Rect)
			}
			sum += c.want[i]
		}
		if col.Rect.H != sum || next.Rect.Y != sum {
			t.Fatalf("%s: column %+v next %+v; want column height %d", c.name, col.Rect, next.Rect, sum)
		}
	}
}

// A stretched item of a single-line flex container takes the container's inner cross size (CSS
// Flexbox §9.8), also when that is 0. Inside a 0-wide column the items were instead stretched to
// the widest item after their heights had been measured at their own natural widths: a 4-line
// "a b c d" (measured 1 wide) was laid out 10 wide and 4 tall, its text drawn on one line above
// three blank rows, while the column's content spilled 10 cells out of its 0-wide box.
func TestZeroWidthColumnStretchesItemsToZero(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(10), FlexDirection: style.Row, AlignItems: style.AlignStart})
	col := testBox(style.Style{Width: style.Cells(0)})
	chars := testText("a b c d", style.Style{})
	rigid := testText("aaaa bbbb", style.Style{Width: style.Cells(10)})
	col.AppendChild(chars)
	col.AppendChild(rigid)
	root.AppendChild(col)
	ComputeLayout(root, 20, 10)
	if chars.Rect.W != 0 || chars.Rect.H != 4 || rigid.Rect.Y != 4 || rigid.Rect.W != 10 || col.Rect.H != 5 {
		t.Fatalf("col %+v chars %+v rigid %+v; want the stretched text 0 wide (the column's width) and 4 tall, the 10-wide item below it, column 5 tall",
			col.Rect, chars.Rect, rigid.Rect)
	}
}

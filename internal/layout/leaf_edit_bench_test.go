package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
)

func testPerfSubtree(depth int) *Node {
	if depth == 0 {
		return testText("leaf text that is long enough to wrap", style.Style{})
	}
	n := testBox(style.Style{})
	for range 3 {
		n.AppendChild(testPerfSubtree(depth - 1))
	}
	return n
}

// testPerfTree is a toolbar-style row of four 121-node column panels (486 nodes in total).
func testPerfTree(align style.AlignItems) (*Node, *Node) {
	root := testBox(style.Style{Width: style.Cells(160), Height: style.Cells(50)})
	row := testBox(style.Style{FlexDirection: style.Row, AlignItems: align})
	root.AppendChild(row)
	for range 4 {
		row.AppendChild(testPerfSubtree(4))
	}
	leaf := row.Children[0]
	for len(leaf.Children) > 0 {
		leaf = leaf.Children[0]
	}
	return root, leaf
}

// Editing one leaf (same width, so no geometry changes) must cost work proportional to the dirty
// path, not to the size of the panels: with a single-entry intrinsic cache, the keys used by a
// parent's measurement and by its layout evicted each other every frame, so every clean node under
// the edited panel was re-measured on every frame.
func benchmarkLeafEdit(b *testing.B, align style.AlignItems) {
	root, leaf := testPerfTree(align)
	texts := [2]string{"leaf text that is long enough to wrap", "LEAF TEXT THAT IS LONG ENOUGH TO WRAP"}
	ComputeLayout(root, 160, 50)
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		i++
		leaf.Text = texts[i&1]
		leaf.MarkDirty()
		ComputeLayout(root, 160, 50)
	}
}

func BenchmarkLeafEditStretchRow(b *testing.B) { benchmarkLeafEdit(b, style.AlignStretch) }
func BenchmarkLeafEditStartRow(b *testing.B)   { benchmarkLeafEdit(b, style.AlignStart) }

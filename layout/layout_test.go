package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestFlexGrowRemainderAndDirtySubtreeCache(t *testing.T) {
	root := NewNode(KindBox, "root")
	root.Style = style.Style{FlexDirection: style.Row, Width: style.Cells(100), Height: style.Cells(20)}

	// 3 equal FlexGrow children in width 100 -> 34 + 33 + 33 = 100 (zero gap!).
	c1 := NewNode(KindBox, "c1")
	c1.Style = style.Style{FlexGrow: 1}
	c2 := NewNode(KindBox, "c2")
	c2.Style = style.Style{FlexGrow: 1}
	c3 := NewNode(KindBox, "c3")
	c3.Style = style.Style{FlexGrow: 1}
	root.AppendChild(c1)
	root.AppendChild(c2)
	root.AppendChild(c3)

	st1 := ComputeLayout(root, 100, 20)
	if c1.Rect.W+c2.Rect.W+c3.Rect.W != 100 {
		t.Fatalf("expected sum of 3 flex children == 100, got %d+%d+%d", c1.Rect.W, c2.Rect.W, c3.Rect.W)
	}
	if st1.NodesVisited != 4 {
		t.Fatalf("expected 4 visited nodes on initial pass, got %d", st1.NodesVisited)
	}

	// Second pass with zero changes must skip the entire root in O(1)!
	st2 := ComputeLayout(root, 100, 20)
	if st2.NodesVisited != 0 || st2.NodesSkipped != 1 {
		t.Fatalf("expected full cache hit (0 visited, 1 skipped), got %+v", st2)
	}

	// Dirtying ONLY c2 must skip clean siblings c1 and c3!
	c2.MarkDirty()
	st3 := ComputeLayout(root, 100, 20)
	if st3.NodesSkipped != 2 {
		t.Fatalf("expected 2 clean sibling subtrees skipped, got %+v", st3)
	}
}

func TestPortalAndZIndexHitTesting(t *testing.T) {
	root := NewNode(KindBox, "root")
	root.Style = style.Style{Width: style.Cells(80), Height: style.Cells(24)}
	bgBtn := NewNode(KindBox, "bg-btn")
	bgBtn.Style = style.Style{Width: style.Cells(80), Height: style.Cells(24)}
	root.AppendChild(bgBtn)

	portal := NewNode(KindBox, "portal")
	portal.Style = style.Style{Width: style.Cells(80), Height: style.Cells(24), ZIndex: 500}
	modal := NewNode(KindBox, "modal")
	modal.Style = style.Style{
		Position: style.PositionAbsolute,
		Left:     style.IntPtr(20),
		Top:      style.IntPtr(5),
		Width:    style.Cells(30),
		Height:   style.Cells(10),
	}
	portal.AppendChild(modal)

	ComputeLayout(root, 80, 24)
	ComputePortalLayout(portal, 80, 24)

	if hit := HitTest(root, []*Node{portal}, 25, 8); hit != modal {
		t.Fatalf("expected hit inside portal modal, got %v", hit)
	}
	if hit := HitTest(root, []*Node{portal}, 2, 2); hit != portal {
		t.Fatalf("expected portal backdrop to capture click at (2,2), got %v", hit)
	}
	if hit := HitTest(root, nil, 25, 8); hit != bgBtn {
		t.Fatalf("expected bgBtn when portal is absent, got %v", hit)
	}
}

func buildDeepLayoutTree(depth, breadth int) *Node {
	n := NewNode(KindBox, "box")
	if depth%2 == 0 {
		n.Style = style.Style{FlexDirection: style.Row, FlexGrow: 1}
	} else {
		n.Style = style.Style{FlexDirection: style.Column, FlexGrow: 1}
	}
	if depth == 0 {
		t := NewNode(KindText, "text")
		t.Text = "leaf node"
		n.AppendChild(t)
		return n
	}
	for i := 0; i < breadth; i++ {
		n.AppendChild(buildDeepLayoutTree(depth-1, breadth))
	}
	return n
}

func BenchmarkLayoutDeepTreeFull(b *testing.B) {
	root := buildDeepLayoutTree(4, 3) // ~121 containers + 81 leaves
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		root.MarkDirty()
		// Force full recompute by alternating width slightly
		ComputeLayout(root, 160+(i%2), 60)
	}
}

func BenchmarkLayoutDeepTreeCached(b *testing.B) {
	root := buildDeepLayoutTree(4, 3)
	ComputeLayout(root, 160, 60)
	leaf := root.Children[0].Children[0].Children[0].Children[0]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		leaf.MarkDirty()
		ComputeLayout(root, 160, 60)
	}
}

var _ = term.Rect{}

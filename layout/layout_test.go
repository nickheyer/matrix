package layout

import (
	"math"
	"math/rand"
	"slices"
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

	for i := 0; b.Loop(); i++ {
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

	for b.Loop() {
		leaf.MarkDirty()
		ComputeLayout(root, 160, 60)
	}
}

var _ = term.Rect{}

// cssFlexItem is one item of a flex line for cssResolveFlexibleLengths, in cells.
type cssFlexItem struct {
	base, minSize, maxSize float64 // maxSize 0 = none
	grow, shrink           float64
	margins                float64
}

func cssClamp(v, minSize, maxSize float64) float64 {
	if maxSize > 0 && v > maxSize {
		v = maxSize
	}
	return max(v, minSize, 0) // min beats max
}

// cssResolveFlexibleLengths is a direct transcription of CSS Flexbox §9.7 (Resolving Flexible
// Lengths) in real numbers: the oracle for the engine's whole-cell flex distribution.
func cssResolveFlexibleLengths(items []cssFlexItem, inner float64) []float64 {
	target := make([]float64, len(items))
	frozen := make([]bool, len(items))
	sumHyp, margins := 0.0, 0.0
	for _, it := range items {
		sumHyp += cssClamp(it.base, it.minSize, it.maxSize) + it.margins
		margins += it.margins
	}
	growing := sumHyp < inner
	factor := func(it cssFlexItem) float64 {
		if growing {
			return it.grow
		}
		return it.shrink
	}
	for i, it := range items {
		hyp := cssClamp(it.base, it.minSize, it.maxSize)
		target[i] = it.base
		if factor(it) == 0 || (growing && it.base > hyp) || (!growing && it.base < hyp) {
			frozen[i], target[i] = true, hyp
		}
	}
	free := func() float64 {
		s := inner - margins
		for i, it := range items {
			if frozen[i] {
				s -= target[i]
			} else {
				s -= it.base
			}
		}
		return s
	}
	initialFree := free()
	for slices.Contains(frozen, false) {
		remaining, sumFactors, sumScaled := free(), 0.0, 0.0
		for i, it := range items {
			if !frozen[i] {
				sumFactors += factor(it)
				sumScaled += it.shrink * it.base
			}
		}
		if sumFactors < 1 && math.Abs(initialFree*sumFactors) < math.Abs(remaining) {
			remaining = initialFree * sumFactors
		}
		violation := make([]float64, len(items))
		total := 0.0
		for i, it := range items {
			if frozen[i] {
				continue
			}
			t := it.base
			switch {
			case growing:
				t += remaining * it.grow / sumFactors
			case sumScaled > 0:
				t += remaining * it.shrink * it.base / sumScaled
			}
			target[i] = cssClamp(t, it.minSize, it.maxSize)
			violation[i] = target[i] - t
			total += violation[i]
		}
		for i := range items {
			if !frozen[i] {
				frozen[i] = math.Abs(total) < 1e-9 || (total > 0 && violation[i] > 1e-9) || (total < 0 && violation[i] < -1e-9)
			}
		}
	}
	return target
}

// Grow and shrink distribution against an independent transcription of CSS Flexbox §9.7 over
// random lines (flex bases, grow and shrink factors including sums below 1, min/max bounds that
// freeze items, margins, gaps, both axes): every item is within one cell of its CSS size, an item
// whose CSS size is whole has exactly that size, the line's cells add up, the leftover cells go to
// the largest remainders, and items are placed edge to edge.
func TestFlexLengthsFollowCSSResolution(t *testing.T) {
	t.Parallel() // randomized oracle over its own trees: runs alongside the others
	grows := []float64{0, 0, 0.25, 0.5, 1, 1, 2, 3}
	for seed := int64(0); seed < 20000; seed++ {
		r := rand.New(rand.NewSource(seed))
		w, gap, isRow := 1+r.Intn(60), r.Intn(3), r.Intn(2) == 0
		box := testBox(style.Style{Width: style.Cells(w), Height: style.Cells(w), Gap: gap})
		if isRow {
			box.Style.FlexDirection = style.Row
		}
		var items []cssFlexItem
		for range 1 + r.Intn(6) {
			s := style.Style{FlexBasis: style.Cells(r.Intn(25)), FlexGrow: grows[r.Intn(len(grows))]}
			switch r.Intn(5) {
			case 0:
				s.NoShrink = true
			case 1:
				s.FlexShrink = 2
			case 2:
				s.FlexShrink = 0.5
			}
			minSize, maxSize := 0, 0
			if r.Intn(3) == 0 {
				minSize = r.Intn(15)
			}
			if r.Intn(3) == 0 {
				maxSize = r.Intn(20)
			}
			if isRow {
				s.MinWidth, s.MaxWidth = minSize, maxSize
			} else {
				s.MinHeight, s.MaxHeight = minSize, maxSize
			}
			m := 0
			if r.Intn(4) == 0 {
				m = r.Intn(3)
				s.Margin = style.Pad(m)
			}
			items = append(items, cssFlexItem{base: s.FlexBasis.Value, minSize: float64(minSize), maxSize: float64(maxSize),
				grow: s.FlexGrow, shrink: s.EffectiveShrink(), margins: float64(2 * m)})
			box.AppendChild(testBox(s))
		}
		ComputeLayout(box, w, w)

		want := cssResolveFlexibleLengths(items, float64(w-gap*(len(items)-1)))
		got := make([]int, len(items))
		sumWant, sumGot, next := 0.0, 0, 0
		minUp, maxDown := math.Inf(1), math.Inf(-1) // remainders of items rounded up / down
		for i, c := range box.Children {
			size, pos, m0 := c.Rect.W, c.Rect.X, c.Style.Margin.Left
			if !isRow {
				size, pos, m0 = c.Rect.H, c.Rect.Y, c.Style.Margin.Top
			}
			got[i] = size
			sumWant += want[i]
			sumGot += size
			frac := want[i] - math.Floor(want[i]+1e-9)
			whole := math.Abs(want[i]-math.Round(want[i])) < 1e-9
			if math.Abs(float64(size)-want[i]) >= 1-1e-9 || (whole && size != int(math.Round(want[i]))) {
				t.Fatalf("seed %d (row %v, %d cells, gap %d) %+v: sizes %v, CSS %v", seed, isRow, w, gap, items, got[:i+1], want)
			}
			if !whole && float64(size) > want[i] {
				minUp = min(minUp, frac)
			} else if !whole {
				maxDown = max(maxDown, frac)
			}
			if pos != next+m0 {
				t.Fatalf("seed %d: item %d at %d, want %d (packed from the start)", seed, i, pos, next+m0)
			}
			next = pos + size + int(items[i].margins) - m0 + gap
		}
		if sumGot != int(math.Round(sumWant)) || minUp < maxDown-1e-6 {
			t.Fatalf("seed %d (row %v, %d cells, gap %d) %+v: sizes %v (sum %d), CSS %v (sum %.3f)", seed, isRow, w, gap, items, got, sumGot, want, sumWant)
		}
	}
}

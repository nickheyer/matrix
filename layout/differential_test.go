package layout

import (
	"math/rand"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Differential checks of the two incremental caches against from-scratch results: the layout
// cache (constraints/origin/clip/scroll keyed, dirty-subtree invalidated, plus intrinsic
// measurements and sticky offsets) and the paint path (root layer restored only under last
// frame's overlay rects, offscreen Layer surfaces). Each seed builds a random tree, applies a few
// mutations the way the reconciler does (style/text/scroll change + MarkDirty, resize, append,
// remove, move), and compares every node / cell with a freshly built copy.

func testRandStyle(r *rand.Rand) style.Style {
	var s style.Style
	dim := func() style.Dimension {
		switch r.Intn(4) {
		case 0:
			return style.Cells(r.Intn(20))
		case 1:
			return style.Pct(float64(r.Intn(101)))
		default:
			return style.Auto()
		}
	}
	s.Width, s.Height = dim(), dim()
	if r.Intn(4) == 0 {
		s.MinWidth = r.Intn(6)
	}
	if r.Intn(4) == 0 {
		s.MaxWidth = r.Intn(30)
	}
	if r.Intn(4) == 0 {
		s.MinHeight = r.Intn(4)
	}
	if r.Intn(4) == 0 {
		s.MaxHeight = r.Intn(10)
	}
	s.FlexDirection = style.FlexDirection(r.Intn(4))
	if r.Intn(3) == 0 {
		s.FlexWrap = style.Wrap
	}
	s.JustifyContent = style.JustifyContent(r.Intn(6))
	s.AlignItems = style.AlignItems(r.Intn(4))
	if r.Intn(3) == 0 {
		s.HasAlignSelf = true
		s.AlignSelf = style.AlignItems(r.Intn(4))
	}
	if r.Intn(2) == 0 {
		s.FlexGrow = float64(r.Intn(3))
	}
	if r.Intn(4) == 0 {
		s.NoShrink = true
	}
	if r.Intn(4) == 0 {
		s.FlexBasis = dim()
	}
	s.Gap = r.Intn(3)
	if r.Intn(4) == 0 {
		s.Padding = style.Pad(r.Intn(2))
	}
	if r.Intn(4) == 0 {
		s.Margin = style.Pad(r.Intn(2))
	}
	if r.Intn(4) == 0 {
		s.Border = style.BorderSingle
	}
	switch r.Intn(8) {
	case 0:
		s.Position = style.PositionAbsolute
		if r.Intn(2) == 0 {
			s.Left = style.IntPtr(r.Intn(10))
		}
		if r.Intn(2) == 0 {
			s.Top = style.IntPtr(r.Intn(10))
		}
		if r.Intn(3) == 0 {
			s.Right = style.IntPtr(r.Intn(10))
		}
		if r.Intn(3) == 0 {
			s.Bottom = style.IntPtr(r.Intn(10))
		}
		if r.Intn(3) == 0 {
			s.ZIndex = 1
		}
	case 1:
		s.Position = style.PositionSticky
		s.Top = style.IntPtr(0)
		if r.Intn(2) == 0 {
			s.Left = style.IntPtr(0)
		}
	}
	switch r.Intn(4) {
	case 0:
		s.Overflow = style.OverflowHidden
	case 1:
		s.Overflow = style.OverflowScroll
	}
	if r.Intn(5) == 0 {
		s.Display = style.DisplayGrid
		for range r.Intn(4) {
			switch r.Intn(4) {
			case 0:
				s.GridTemplateColumns = append(s.GridTemplateColumns, style.Fr(1))
			case 1:
				s.GridTemplateColumns = append(s.GridTemplateColumns, style.TrackCells(r.Intn(8)))
			case 2:
				s.GridTemplateColumns = append(s.GridTemplateColumns, style.TrackPct(float64(r.Intn(60))))
			default:
				s.GridTemplateColumns = append(s.GridTemplateColumns, style.TrackAuto())
			}
		}
		if r.Intn(2) == 0 {
			s.GridTemplateRows = append(s.GridTemplateRows, style.TrackPct(30), style.Fr(1))
		}
	}
	if r.Intn(4) == 0 {
		s.ColSpan = r.Intn(3)
	}
	s.TextWrap = style.TextWrap(r.Intn(4))
	return s
}

var testWords = []string{"hello", "world wide web", "a b c d e f g", "longwordwithoutspaces", "x", "line1\nline2", ""}

func testRandTree(r *rand.Rand, depth int, all *[]*Node) *Node {
	if depth == 0 || r.Intn(4) == 0 {
		n := testText(testWords[r.Intn(len(testWords))], testRandStyle(r))
		*all = append(*all, n)
		return n
	}
	n := testBox(testRandStyle(r))
	if n.Style.Overflow == style.OverflowScroll {
		n.ScrollY = r.Intn(4)
	}
	*all = append(*all, n)
	for range r.Intn(4) {
		n.AppendChild(testRandTree(r, depth-1, all))
	}
	return n
}

func TestIncrementalLayoutMatchesFromScratch(t *testing.T) {
	t.Parallel() // randomized oracle over its own trees: runs alongside the others
	for seed := int64(0); seed < 4000; seed++ {
		r := rand.New(rand.NewSource(seed))
		var all []*Node
		W, H := 10+r.Intn(60), 5+r.Intn(30)
		root := testBox(testRandStyle(r))
		root.Style.Position = style.PositionRelative
		root.Style.Width, root.Style.Height = style.Cells(W), style.Cells(H)
		for range 1 + r.Intn(4) {
			root.AppendChild(testRandTree(r, 3, &all))
		}
		ComputeLayout(root, W, H)
		for range 1 + r.Intn(4) {
			n := all[r.Intn(len(all))]
			switch r.Intn(9) {
			case 0: // terminal resize: the engine marks only the container dirty
				if r.Intn(2) == 0 {
					H = 5 + r.Intn(30)
				} else {
					W = 10 + r.Intn(60)
				}
				root.Style.Width, root.Style.Height = style.Cells(W), style.Cells(H)
				root.MarkDirty()
			case 1:
				n.Style = testRandStyle(r)
				n.MarkDirty()
			case 2:
				if n.Kind == KindText {
					n.Text = testWords[r.Intn(len(testWords))]
				}
				n.MarkDirty()
			case 3:
				n.ScrollY, n.ScrollX = r.Intn(5), r.Intn(3)
				n.MarkDirty()
			case 4:
				n.Style.BG = style.RGB(1, 2, 3)
				n.MarkDirty()
			case 5:
				if n.Kind == KindBox {
					c := testText("new text here", style.Style{})
					n.AppendChild(c)
					all = append(all, c)
				}
			case 6:
				n.Style.Overflow = style.Overflow(r.Intn(3))
				n.MarkDirty()
			case 7:
				if n.Parent != nil && n.Parent != root {
					n.Parent.RemoveChild(n)
				}
			case 8:
				dst := all[r.Intn(len(all))]
				ok := dst.Kind == KindBox && n.Parent != nil
				for p := dst; p != nil && ok; p = p.Parent {
					ok = p != n
				}
				if ok {
					dst.AppendChild(n)
				}
			}
			ComputeLayout(root, W, H)
		}
		fresh := testClone(root)
		ComputeLayout(fresh, W, H)
		if d := testGeomDiff(root, fresh, "root"); d != "" {
			t.Fatalf("seed %d: stale incremental layout: %s", seed, d)
		}
	}
}

func testRandPaint(r *rand.Rand, n *Node) {
	if r.Intn(2) == 0 {
		n.Style.BG = style.RGB(uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)))
	} else if r.Intn(4) == 0 {
		n.Style.BG = style.RGBA(uint8(r.Intn(256)), 0, 0, uint8(r.Intn(256)))
	}
	n.Style.Shadow = r.Intn(5) == 0
	n.Style.Layer = r.Intn(6) == 0
	n.Style.FG = style.RGB(uint8(r.Intn(256)), 1, 1)
	for _, c := range n.Children {
		testRandPaint(r, c)
	}
}

func TestIncrementalPaintMatchesFromScratch(t *testing.T) {
	t.Parallel() // randomized oracle over its own trees: runs alongside the others
	markAll := func(n *Node) {
		var walk func(m *Node)
		walk = func(m *Node) {
			m.MarkDirty()
			for _, c := range m.Children {
				walk(c)
			}
		}
		walk(n)
	}
	for seed := int64(0); seed < 4000; seed++ {
		r := rand.New(rand.NewSource(seed))
		var all, overlay []*Node
		W, H := 10+r.Intn(40), 5+r.Intn(20)
		root := testBox(style.Style{Width: style.Cells(W), Height: style.Cells(H)})
		for range 1 + r.Intn(3) {
			root.AppendChild(testRandTree(r, 3, &all))
		}
		testRandPaint(r, root)
		root.Style.Layer = false
		root.Style.BG = style.RGB(0, 0, 50)
		portal := testBox(style.Style{Width: style.Cells(W), Height: style.Cells(H)})
		win := testBox(testRandStyle(r))
		win.Style.Position = style.PositionAbsolute
		win.Style.Left, win.Style.Top = style.IntPtr(r.Intn(W)), style.IntPtr(r.Intn(H))
		portal.AppendChild(win)
		for range r.Intn(3) {
			win.AppendChild(testRandTree(r, 2, &overlay))
		}
		testRandPaint(r, win)

		buf := term.NewBuffer(W, H)
		frame := func() {
			ComputeLayout(root, W, H)
			ComputePortalLayout(portal, W, H)
			Paint(root, []*Node{portal}, buf, style.Default, nil)
		}
		frame()
		for range 1 + r.Intn(4) {
			switch r.Intn(4) {
			case 0, 1: // drag the overlay window
				win.Style.Left, win.Style.Top = style.IntPtr(r.Intn(W)), style.IntPtr(r.Intn(H))
				win.MarkDirty()
			case 2:
				if len(all) > 0 {
					n := all[r.Intn(len(all))]
					n.Style.BG = style.RGB(9, 9, 9)
					n.MarkDirty()
				}
			case 3:
				if len(overlay) > 0 {
					n := overlay[r.Intn(len(overlay))]
					n.Style = testRandStyle(r)
					testRandPaint(r, n)
					markAll(n)
				}
			}
			frame()
		}

		freshRoot, freshPortal := testClone(root), testClone(portal)
		ComputeLayout(freshRoot, W, H)
		ComputePortalLayout(freshPortal, W, H)
		fresh := term.NewBuffer(W, H)
		Paint(freshRoot, []*Node{freshPortal}, fresh, style.Default, nil)
		if d := testBufDiff(buf, fresh); d != "" {
			t.Fatalf("seed %d: stale incremental paint: %s", seed, d)
		}
	}
}

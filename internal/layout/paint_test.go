package layout

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"strconv"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// scenePath returns the child-index path of n below root ("" when n is root, "nil" when n is nil).
func scenePath(root, n *Node) string {
	if n == nil {
		return "nil"
	}
	s := ""
	for cur := n; cur != nil && cur != root; cur = cur.Parent {
		p := cur.Parent
		idx := -1
		if p != nil {
			for i, c := range p.Children {
				if c == cur {
					idx = i
				}
			}
		}
		s = fmt.Sprintf("/%d", idx) + s
	}
	return s
}

func sceneRandStyle(r *rand.Rand) style.Style {
	var s style.Style
	dim := func() style.Dimension {
		switch r.Intn(4) {
		case 0:
			return style.Cells(r.Intn(14))
		case 1:
			return style.Pct(float64(r.Intn(101)))
		default:
			return style.Auto()
		}
	}
	s.Width, s.Height = dim(), dim()
	s.FlexDirection = style.FlexDirection(r.Intn(4))
	if r.Intn(4) == 0 {
		s.FlexWrap = style.Wrap
	}
	s.JustifyContent = style.JustifyContent(r.Intn(6))
	s.AlignItems = style.AlignItems(r.Intn(4))
	if r.Intn(2) == 0 {
		s.FlexGrow = float64(r.Intn(3))
	}
	if r.Intn(4) == 0 {
		s.NoShrink = true
	}
	s.Gap = r.Intn(2)
	if r.Intn(4) == 0 {
		s.Padding = style.Pad(r.Intn(2))
	}
	if r.Intn(5) == 0 {
		s.Margin = style.Pad(r.Intn(2))
	}
	if r.Intn(4) == 0 {
		s.Border = style.BorderSingle
		if r.Intn(2) == 0 {
			s.BorderTitle = "Title"
		}
	}
	switch r.Intn(7) {
	case 0, 1:
		s.Position = style.PositionAbsolute
		if r.Intn(2) == 0 {
			s.Left = style.IntPtr(r.Intn(14) - 4)
		}
		if r.Intn(2) == 0 {
			s.Top = style.IntPtr(r.Intn(10) - 3)
		}
		if r.Intn(4) == 0 {
			s.Right = style.IntPtr(r.Intn(8) - 2)
		}
		if r.Intn(4) == 0 {
			s.Bottom = style.IntPtr(r.Intn(8) - 2)
		}
		if r.Intn(5) == 0 {
			s.Width, s.Height = style.Cells(0), style.Cells(0) // zero-size anchor
		}
		if r.Intn(3) == 0 {
			s.ZIndex = r.Intn(3) - 1
		}
	case 2:
		s.Position = style.PositionSticky
		switch r.Intn(4) {
		case 0:
			s.Top = style.IntPtr(r.Intn(2))
		case 1:
			s.Bottom = style.IntPtr(0)
		case 2:
			s.Left = style.IntPtr(0)
		default:
			s.Top = style.IntPtr(0)
			s.Left = style.IntPtr(0)
		}
	}
	switch r.Intn(4) {
	case 0:
		s.Overflow = style.OverflowHidden
	case 1:
		s.Overflow = style.OverflowScroll
	}
	if r.Intn(6) == 0 {
		s.Display = style.DisplayGrid
		for range r.Intn(3) {
			if r.Intn(2) == 0 {
				s.GridTemplateColumns = append(s.GridTemplateColumns, style.Fr(1))
			} else {
				s.GridTemplateColumns = append(s.GridTemplateColumns, style.TrackCells(r.Intn(8)))
			}
		}
	}
	s.TextWrap = style.TextWrap(r.Intn(4))
	return s
}

func sceneRandPaint(r *rand.Rand, s *style.Style) {
	switch r.Intn(4) {
	case 0, 1:
		s.BG = style.RGB(uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)))
	case 2:
		s.BG = style.RGBA(uint8(r.Intn(256)), 0, 0, uint8(r.Intn(256)))
	}
	s.Shadow = r.Intn(4) == 0
	s.Layer = r.Intn(6) == 0
	s.FG = style.RGB(uint8(r.Intn(256)), 1, 1)
}

var sceneWords = []string{"hello", "world wide web", "a b c d e f g", "longwordwithoutspaces", "x", "line1\nline2", "ab"}

func sceneRandTree(r *rand.Rand, depth int, all *[]*Node) *Node {
	var n *Node
	if r.Intn(10) == 0 {
		n = NewNode(KindCanvas, "canvas")
		n.Style = sceneRandStyle(r)
		ink := style.RGB(uint8(r.Intn(256)), 7, 7)
		n.CanvasDraw = func(buf *term.Buffer, rect term.Rect) {
			// Deliberately draws past its rect: paint must clip it.
			buf.FillRect(term.Rect{X: rect.X - 1, Y: rect.Y, W: rect.W + 2, H: rect.H + 1}, ink, 'c')
		}
	} else if depth == 0 || r.Intn(4) == 0 {
		n = NewNode(KindText, "text")
		n.Text = sceneWords[r.Intn(len(sceneWords))]
		n.Style = sceneRandStyle(r)
	} else {
		n = NewNode(KindBox, "box")
		n.Style = sceneRandStyle(r)
		if r.Intn(3) == 0 {
			n.ScrollY = r.Intn(4)
		}
		for range r.Intn(4) {
			n.AppendChild(sceneRandTree(r, depth-1, all))
		}
	}
	sceneRandPaint(r, &n.Style)
	*all = append(*all, n)
	return n
}

type paintHitScene struct {
	W, H    int
	root    *Node
	portals []*Node
	wins    []*Node
	all     []*Node // every node below root and portals
}

func newPaintHitScene(r *rand.Rand) *paintHitScene {
	sc := &paintHitScene{W: 10 + r.Intn(40), H: 5 + r.Intn(20)}
	sc.root = NewNode(KindBox, "root")
	sc.root.Style = style.Style{Width: style.Cells(sc.W), Height: style.Cells(sc.H), BG: style.RGB(0, 0, 50)}
	if r.Intn(3) == 0 {
		sc.root.Style.Overflow = style.OverflowScroll
		sc.root.ScrollY = r.Intn(3)
	}
	for range 1 + r.Intn(3) {
		sc.root.AppendChild(sceneRandTree(r, 3, &sc.all))
	}
	for range r.Intn(3) {
		p := NewNode(KindBox, "portal")
		p.Style = style.Style{Width: style.Cells(sc.W), Height: style.Cells(sc.H), ZIndex: r.Intn(3), PointerEvents: style.PointerNone}
		win := NewNode(KindBox, "win")
		win.Style = sceneRandStyle(r)
		win.Style.Position = style.PositionAbsolute
		win.Style.Left, win.Style.Top = style.IntPtr(r.Intn(sc.W)-2), style.IntPtr(r.Intn(sc.H)-2)
		sceneRandPaint(r, &win.Style)
		p.AppendChild(win)
		sc.all = append(sc.all, win)
		for range r.Intn(3) {
			win.AppendChild(sceneRandTree(r, 2, &sc.all))
		}
		sc.portals = append(sc.portals, p)
		sc.wins = append(sc.wins, win)
	}
	return sc
}

func (sc *paintHitScene) layout(root *Node, portals []*Node) {
	ComputeLayout(root, sc.W, sc.H)
	for _, p := range portals {
		ComputePortalLayout(p, sc.W, sc.H)
	}
}

func (sc *paintHitScene) mutate(r *rand.Rand) {
	n := sc.all[r.Intn(len(sc.all))]
	switch r.Intn(10) {
	case 0, 1: // drag an overlay window
		if len(sc.wins) > 0 {
			w := sc.wins[r.Intn(len(sc.wins))]
			w.Style.Left, w.Style.Top = style.IntPtr(r.Intn(sc.W)-2), style.IntPtr(r.Intn(sc.H)-2)
			w.MarkDirty()
		}
	case 2: // scroll (the reconciler re-commits ScrollX/ScrollY as a prop update)
		n.ScrollY, n.ScrollX = r.Intn(6), r.Intn(3)
		n.MarkDirty()
	case 3:
		sceneRandPaint(r, &n.Style)
		n.MarkDirty()
	case 4:
		ps := n.Style
		n.Style = sceneRandStyle(r)
		n.Style.BG, n.Style.FG, n.Style.Shadow, n.Style.Layer = ps.BG, ps.FG, ps.Shadow, ps.Layer
		n.MarkDirty()
	case 5:
		if n.Kind == KindText {
			n.Text = sceneWords[r.Intn(len(sceneWords))]
		}
		n.MarkDirty()
	case 6:
		if n.Kind == KindBox {
			c := NewNode(KindText, "text")
			c.Text = "new text here"
			c.Style.BG = style.RGB(5, 200, 5)
			n.AppendChild(c)
			sc.all = append(sc.all, c)
		}
	case 7:
		if n.Parent != nil && n.Parent != sc.root && n.Parent.Tag != "portal" {
			n.Parent.RemoveChild(n)
		}
	case 8:
		dst := sc.all[r.Intn(len(sc.all))]
		ok := dst.Kind == KindBox && n.Parent != nil && n.Parent.Tag != "portal"
		for p := dst; p != nil && ok; p = p.Parent {
			ok = p != n
		}
		if ok {
			dst.AppendChild(n)
		}
	case 9: // root scroll / terminal-level change
		sc.root.ScrollY = r.Intn(3)
		sc.root.MarkDirty()
	}
}

// Incremental frames (layout cache, root layer restored only under last frame's overlay rects,
// offscreen layer surfaces) must lay out and paint exactly what a from-scratch frame does, and
// hit-testing must resolve every cell to the same node, over random trees with sticky nodes,
// scrolling, shadows, overflowing absolute children, zero-size anchors, z-indices, layers and
// several portals.
func TestIncrementalPaintAndHitTestMatchFromScratch(t *testing.T) {
	t.Parallel() // randomized oracle over its own trees: runs alongside the others
	same := map[*Node]*Node{}
	for seed := sceneSeedStart(); seed < sceneSeedStart()+sceneSeeds(3000); seed++ {
		r := rand.New(rand.NewSource(seed))
		sc := newPaintHitScene(r)
		buf := term.NewBuffer(sc.W, sc.H)
		steps := 1 + r.Intn(5)
		for step := 0; step <= steps; step++ {
			if step > 0 {
				sc.mutate(r)
			}
			sc.layout(sc.root, sc.portals)
			Paint(sc.root, sc.portals, buf, style.Default, nil)

			freshRoot := testClone(sc.root)
			var freshPortals []*Node
			for _, p := range sc.portals {
				freshPortals = append(freshPortals, testClone(p))
			}
			sc.layout(freshRoot, freshPortals)
			if d := testGeomDiff(sc.root, freshRoot, "root"); d != "" {
				t.Fatalf("seed %d step %d: stale incremental layout: %s", seed, step, d)
			}
			clear(same)
			scenePair(same, sc.root, freshRoot)
			for i := range freshPortals {
				if d := testGeomDiff(sc.portals[i], freshPortals[i], fmt.Sprintf("portal%d", i)); d != "" {
					t.Fatalf("seed %d step %d: stale incremental layout: %s", seed, step, d)
				}
				scenePair(same, sc.portals[i], freshPortals[i])
			}
			fresh := term.NewBuffer(sc.W, sc.H)
			Paint(freshRoot, freshPortals, fresh, style.Default, nil)
			if d := testBufDiff(buf, fresh); d != "" {
				t.Fatalf("seed %d step %d: stale incremental paint: %s", seed, step, d)
			}
			for y := range sc.H {
				for x := range sc.W {
					a := HitTest(sc.root, sc.portals, x, y)
					if b := HitTest(freshRoot, freshPortals, x, y); same[a] != b {
						t.Fatalf("seed %d step %d: hit (%d,%d): incremental %s, from scratch %s", seed, step, x, y,
							sceneHitID(sc.root, sc.portals, a), sceneHitID(freshRoot, freshPortals, b))
					}
				}
			}
		}
	}
}

// scenePair maps every node of a to the node at the same position in b, a tree of identical shape
// (and nil to nil).
func scenePair(same map[*Node]*Node, a, b *Node) {
	same[nil] = nil
	same[a] = b
	for i := range a.Children {
		scenePair(same, a.Children[i], b.Children[i])
	}
}

func sceneHitID(root *Node, portals []*Node, n *Node) string {
	if n == nil {
		return "nil"
	}
	top := n
	for top.Parent != nil {
		top = top.Parent
	}
	if top == root {
		return "root" + scenePath(root, n)
	}
	for i, p := range portals {
		if top == p {
			return fmt.Sprintf("portal%d%s", i, scenePath(p, n))
		}
	}
	return "detached"
}

// sceneSeeds lets a long randomized run be requested with REVIEW_SEEDS (default n).
func sceneSeeds(n int64) int64 {
	if v, err := strconv.ParseInt(os.Getenv("REVIEW_SEEDS"), 10, 64); err == nil && v > 0 {
		return v
	}
	return n
}

func sceneSeedStart() int64 {
	v, _ := strconv.ParseInt(os.Getenv("REVIEW_SEED_START"), 10, 64)
	return v
}

// Terminals composite Kitty images above the cell grid, so every cell an overlay draws opaquely
// (an opaque fill or a glyph) must be cut out of the image placements beneath it.
func TestOverlayOccludesImagesUnderEveryDrawnCell(t *testing.T) {
	sentinel := style.RGB(1, 2, 3)
	pix := term.NewPixelBuffer(8, 8)
	for seed := sceneSeedStart(); seed < sceneSeedStart()+sceneSeeds(3000); seed++ {
		r := rand.New(rand.NewSource(seed))
		sc := newPaintHitScene(r)
		if len(sc.portals) == 0 {
			continue
		}
		var opaque func(n *Node)
		opaque = func(n *Node) {
			if n.Style.BG.IsSet() && !n.Style.BG.IsOpaque() {
				n.Style.BG = style.RGB(n.Style.BG.R, 9, 9)
			}
			n.Style.Shadow = false
			for _, c := range n.Children {
				opaque(c)
			}
		}
		for _, p := range sc.portals {
			opaque(p)
		}
		bg := NewNode(KindCanvas, "image")
		bg.Style = style.Style{Position: style.PositionAbsolute, Left: style.IntPtr(0), Top: style.IntPtr(0), Width: style.Cells(sc.W), Height: style.Cells(sc.H)}
		bg.CanvasDraw = func(buf *term.Buffer, rect term.Rect) { buf.DrawImage(rect, pix, term.GraphicsKitty) }
		sc.root.InsertBefore(bg, sc.root.Children[0]) // painted first, under everything
		sc.layout(sc.root, sc.portals)

		buf := term.NewBuffer(sc.W, sc.H)
		buf.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 2, CellHeightPx: 2}
		Paint(sc.root, sc.portals, buf, style.Default, nil)
		only := term.NewBuffer(sc.W, sc.H)
		Paint(nil, sc.portals, only, sentinel, nil)
		for y := range sc.H {
			for x := range sc.W {
				c := only.At(x, y)
				if c.BG == sentinel && c.Rune == ' ' {
					continue
				}
				for _, img := range buf.Images {
					if img.Rect.Contains(x, y) {
						t.Fatalf("seed %d: overlay draws %q bg=%v at (%d,%d) but the image beneath is not cut there", seed, c.Rune, c.BG, x, y)
					}
				}
			}
		}
	}
}

// testBufDiff reports the first cell whose glyph or colors differ between two buffers.
func testBufDiff(a, b *term.Buffer) string {
	if a.Width != b.Width || a.Height != b.Height {
		return fmt.Sprintf("size %dx%d vs %dx%d", a.Width, a.Height, b.Width, b.Height)
	}
	for y := range a.Height {
		for x := range a.Width {
			ca, cb := a.At(x, y), b.At(x, y)
			if ca.Rune != cb.Rune || ca.BG != cb.BG || ca.FG != cb.FG {
				return fmt.Sprintf("cell (%d,%d): incremental %q fg=%v bg=%v, from scratch %q fg=%v bg=%v",
					x, y, ca.Rune, ca.FG, ca.BG, cb.Rune, cb.FG, cb.BG)
			}
		}
	}
	return ""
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

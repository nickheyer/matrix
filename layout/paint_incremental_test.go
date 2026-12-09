package layout

import (
	"fmt"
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

// A sticky offset moves a node relative to its ancestors without marking any of them dirty, so
// an ancestor's cached offscreen layer (Style.Layer) kept painting the sticky header where it
// was before the scroll: here at its flow position, scrolled out of view, instead of pinned to
// the top of the viewport.
func TestLayerRepaintsWhenStickyDescendantShifts(t *testing.T) {
	build := func(scrollY int, overflow style.Overflow) *Node {
		port := NewNode(KindBox, "port")
		port.Style = style.Style{Width: style.Cells(10), Height: style.Cells(4), Overflow: overflow, BG: style.RGB(0, 0, 50)}
		port.ScrollY = scrollY
		card := NewNode(KindBox, "card")
		card.Style = style.Style{Height: style.Cells(12), NoShrink: true, Layer: true, BG: style.RGB(0, 90, 0)}
		hdr := NewNode(KindText, "hdr")
		hdr.Text = "HEADER"
		hdr.Style = style.Style{Position: style.PositionSticky, Top: style.IntPtr(0), BG: style.RGB(200, 0, 0)}
		card.AppendChild(hdr)
		port.AppendChild(card)
		return port
	}
	steps := []struct {
		name     string
		scrollY  int
		overflow style.Overflow
	}{
		{"initial", 0, style.OverflowScroll},
		{"scrolled: the header sticks", 3, style.OverflowScroll},
		{"scrolled back: the header returns to flow", 0, style.OverflowScroll},
		{"scrolled again", 2, style.OverflowScroll},
		{"no longer a scroll container: the header is released", 2, style.OverflowVisible},
	}
	port := build(0, style.OverflowScroll)
	buf := term.NewBuffer(10, 4)
	for _, st := range steps {
		// The reconciler re-commits the scroll container's props.
		port.ScrollY, port.Style.Overflow = st.scrollY, st.overflow
		port.MarkDirty()
		ComputeLayout(port, 10, 4)
		Paint(port, nil, buf, style.Default, nil)

		fresh := build(st.scrollY, st.overflow)
		ComputeLayout(fresh, 10, 4)
		want := term.NewBuffer(10, 4)
		Paint(fresh, nil, want, style.Default, nil)
		if d := testBufDiff(buf, want); d != "" {
			t.Fatalf("%s: %s", st.name, d)
		}
	}
}

// Layout computes childOverflow before the scrollport applies sticky offsets. A parent re-laid
// out while its stuck sticky child was served from the layout cache saw the child's shifted
// rect, a from-scratch layout saw its flow rect, so whether the sticky child's drop shadow was
// painted below its scrolled-away parent depended on the cache history.
func TestStickyShadowPaintIndependentOfCacheHistory(t *testing.T) {
	build := func() (*Node, *Node) {
		port := NewNode(KindBox, "port")
		port.Style = style.Style{Width: style.Cells(10), Height: style.Cells(4), Overflow: style.OverflowScroll, BG: style.RGB(0, 0, 50)}
		port.ScrollY = 3
		section := NewNode(KindBox, "section")
		section.Style = style.Style{Width: style.Cells(6), Height: style.Cells(3), NoShrink: true}
		hdr := NewNode(KindBox, "hdr")
		hdr.Style = style.Style{
			Width: style.Cells(4), Height: style.Cells(1), Position: style.PositionSticky, Top: style.IntPtr(0),
			Shadow: true, BG: style.RGB(200, 0, 0),
		}
		section.AppendChild(hdr)
		port.AppendChild(section)
		for range 6 {
			row := NewNode(KindText, "row")
			row.Text = "row"
			port.AppendChild(row)
		}
		return port, section
	}
	port, section := build()
	ComputeLayout(port, 10, 4)
	first := term.NewBuffer(10, 4)
	Paint(port, nil, first, style.Default, nil)
	hdr := section.Children[0]
	if hdr.Rect.Y != -1 {
		t.Fatalf("precondition: the header is held at the bottom of its scrolled-away section (y=-1), got %+v", hdr.Rect)
	}
	// Its shadow row (y=0) is inside the viewport.
	if bg := first.At(1, 0).BG; bg == port.Style.BG {
		t.Fatalf("the sticky header's shadow at (1,0) is not painted")
	}

	section.Style.FG = style.RGB(1, 1, 1) // any prop change re-lays out the section
	section.MarkDirty()
	ComputeLayout(port, 10, 4)
	again := term.NewBuffer(10, 4)
	Paint(port, nil, again, style.Default, nil)
	if d := testBufDiff(again, first); d != "" {
		t.Fatalf("re-laid-out section paints differently: %s", d)
	}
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

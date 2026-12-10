package layout

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// cloneForPaint builds an independent copy of a tree: same content, none of the layout, layer
// or paint state. Laying it out and painting it into a fresh buffer is the reference every
// incrementally painted frame is compared with.
func cloneForPaint(n *Node) *Node {
	c := NewNode(n.Kind, n.Tag)
	c.Style = n.Style
	c.Text = n.Text
	c.ScrollX, c.ScrollY = n.ScrollX, n.ScrollY
	c.Cursor = n.Cursor
	c.CanvasDraw = n.CanvasDraw
	for _, ch := range n.Children {
		c.AppendChild(cloneForPaint(ch))
	}
	return c
}

// frameDiff reports the first cell in which two buffers differ, comparing everything a
// terminal shows (hyperlinks by target, since ids are per buffer), or "".
func frameDiff(got, want *term.Buffer) string {
	if got.Width != want.Width || got.Height != want.Height {
		return fmt.Sprintf("size %dx%d, want %dx%d", got.Width, got.Height, want.Width, want.Height)
	}
	for i := range want.Cells {
		a, b := got.Cells[i], want.Cells[i]
		la, lb := got.LinkURL(a.LinkID), want.LinkURL(b.LinkID)
		a.LinkID, b.LinkID = 0, 0
		if !a.Equal(b) || la != lb {
			return fmt.Sprintf("cell (%d,%d): have %q w=%d fg=%v bg=%v attrs=%b link=%q, want %q w=%d fg=%v bg=%v attrs=%b link=%q",
				i%want.Width, i/want.Width, cellText(a), a.Width, a.FG, a.BG, a.Attrs, la, cellText(b), b.Width, b.FG, b.BG, b.Attrs, lb)
		}
	}
	return ""
}

func cellText(c term.Cell) string {
	if c.Grapheme != "" {
		return c.Grapheme
	}
	return string(c.Rune)
}

var damageTexts = []string{
	"hello", "world wide web", "a b c d e f g", "longwordwithoutspaces", "x", "line1\nline2", "",
	"世界你好", "ab世界cd", "👍 thumbs up", "ｱｲｳｴｵ", "éäo", "│─┼─│ box", "⣿⣾⣽ braille", "tab\there",
}

// damageScene is a random tree with overlays that is edited the way an application edits its
// host tree, and painted into one retained buffer frame after frame.
type damageScene struct {
	r       *rand.Rand
	w, h    int
	root    *Node
	portals []*Node
	nodes   []*Node // every node below the root or an overlay, attached or parked
	parked  []*Node // detached subtrees waiting to be attached again
	hl      *term.Rect
	tick    int // what the canvases draw
	buf     *term.Buffer
	prev    []term.Cell
}

func (s *damageScene) paintOf(n *Node) {
	r := s.r
	n.Style.BG = style.NoColor
	switch r.Intn(4) {
	case 0, 1:
		n.Style.BG = style.RGB(uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)))
	case 2:
		n.Style.BG = style.RGBA(uint8(r.Intn(256)), 0, 0, uint8(r.Intn(256)))
	}
	n.Style.Shadow = r.Intn(5) == 0
	n.Style.Layer = r.Intn(7) == 0
	n.Style.FG = style.RGB(uint8(r.Intn(256)), 1, 1)
	if r.Intn(6) == 0 {
		n.Style.ZIndex = r.Intn(3) - 1
	}
	if r.Intn(8) == 0 {
		n.Style.LinkURL = "https://example.com/" + string(rune('a'+r.Intn(3)))
	}
}

func (s *damageScene) newTree(depth int) *Node {
	r := s.r
	var n *Node
	switch {
	case depth == 0 || r.Intn(4) == 0:
		n = testText(damageTexts[r.Intn(len(damageTexts))], testRandStyle(r))
	case r.Intn(8) == 0:
		n = NewNode(KindCanvas, "canvas")
		n.Style = testRandStyle(r)
		n.Style.Width, n.Style.Height = style.Cells(2+r.Intn(8)), style.Cells(1+r.Intn(3))
		seed := r.Intn(26)
		n.CanvasDraw = func(buf *term.Buffer, rect term.Rect) {
			for y := 0; y < rect.H; y++ {
				for x := 0; x < rect.W; x++ {
					ch := rune('a' + (seed+s.tick+x+y)%26)
					buf.SetCell(rect.X+x, rect.Y+y, term.Cell{Rune: ch, Width: 1, FG: style.RGB(250, 250, 0), BG: style.NoColor})
				}
			}
		}
	default:
		n = testBox(testRandStyle(r))
		if n.Style.Overflow == style.OverflowScroll {
			n.ScrollY = r.Intn(4)
		}
		for range r.Intn(4) {
			n.AppendChild(s.newTree(depth - 1))
		}
	}
	s.paintOf(n)
	s.nodes = append(s.nodes, n)
	return n
}

func (s *damageScene) newPortal() *Node {
	portal := testBox(style.Style{Width: style.Cells(s.w), Height: style.Cells(s.h), ZIndex: s.r.Intn(4)})
	win := testBox(testRandStyle(s.r))
	win.Style.Position = style.PositionAbsolute
	win.Style.Left, win.Style.Top = style.IntPtr(s.r.Intn(s.w)), style.IntPtr(s.r.Intn(s.h))
	s.paintOf(win)
	win.Style.ZIndex = 0
	for range s.r.Intn(3) {
		win.AppendChild(s.newTree(2))
	}
	portal.AppendChild(win)
	s.nodes = append(s.nodes, win)
	return portal
}

func (s *damageScene) attached(n *Node) bool {
	for p := n; p != nil; p = p.Parent {
		if p == s.root || contains(s.portals, p) {
			return true
		}
	}
	return false
}

func contains(nodes []*Node, n *Node) bool {
	for _, m := range nodes {
		if m == n {
			return true
		}
	}
	return false
}

func isAncestor(a, n *Node) bool {
	for p := n; p != nil; p = p.Parent {
		if p == a {
			return true
		}
	}
	return false
}

// edit applies one random change.
func (s *damageScene) edit() {
	r := s.r
	n := s.nodes[r.Intn(len(s.nodes))]
	switch r.Intn(20) {
	case 0:
		keepKind := n.Style
		n.Style = testRandStyle(r)
		if n.Kind == KindCanvas {
			n.Style.Width, n.Style.Height = keepKind.Width, keepKind.Height
		}
		if n.Parent != nil && contains(s.portals, n.Parent) {
			n.Style.Position = style.PositionAbsolute
			n.Style.Left, n.Style.Top = style.IntPtr(r.Intn(s.w)), style.IntPtr(r.Intn(s.h))
		}
		s.paintOf(n)
		n.MarkDirty()
	case 1, 2:
		if n.Kind == KindText {
			n.Text = damageTexts[r.Intn(len(damageTexts))]
			n.MarkDirty()
		}
	case 3:
		n.ScrollY, n.ScrollX = r.Intn(5), r.Intn(3)
		n.MarkDirty()
	case 4:
		if n.Kind == KindBox {
			n.AppendChild(s.newTree(2))
		}
	case 5: // remove for good
		if n.Parent != nil && n.Parent != s.root && !contains(s.portals, n.Parent) {
			n.Parent.RemoveChild(n)
		}
	case 6: // move under another box
		dst := s.nodes[r.Intn(len(s.nodes))]
		if dst.Kind == KindBox && n.Parent != nil && !contains(s.portals, n.Parent) && !isAncestor(n, dst) && s.attached(dst) {
			dst.AppendChild(n)
		}
	case 7: // reorder children the way the reconciler commits a keyed move
		if n.Kind == KindBox && len(n.Children) > 1 {
			kids := append([]*Node(nil), n.Children...)
			r.Shuffle(len(kids), func(i, j int) { kids[i], kids[j] = kids[j], kids[i] })
			n.SetChildren(kids)
		}
	case 8: // hide some children (they keep their state), as a hidden Activity does
		if n.Kind == KindBox && len(n.Children) > 0 && !contains(s.portals, n.Parent) && n.Parent != nil {
			var kept []*Node
			for _, ch := range n.Children {
				if r.Intn(2) == 0 {
					kept = append(kept, ch)
				} else {
					s.parked = append(s.parked, ch)
				}
			}
			n.SetChildren(kept)
		}
	case 9: // show a hidden subtree again
		if len(s.parked) > 0 && n.Kind == KindBox && s.attached(n) {
			i := r.Intn(len(s.parked))
			if p := s.parked[i]; p.Parent == nil && !isAncestor(p, n) {
				s.parked = append(s.parked[:i], s.parked[i+1:]...)
				n.SetChildren(append(append([]*Node(nil), n.Children...), p))
			}
		}
	case 10: // overlays come and go
		if len(s.portals) < 3 && r.Intn(2) == 0 {
			s.portals = append(s.portals, s.newPortal())
		} else if len(s.portals) > 0 {
			i := r.Intn(len(s.portals))
			s.portals = append(s.portals[:i:i], s.portals[i+1:]...)
		}
	case 11: // restack an overlay
		if len(s.portals) > 0 {
			p := s.portals[r.Intn(len(s.portals))]
			p.Style.ZIndex = r.Intn(4)
			p.MarkDirty()
		}
	case 12, 13: // drag an overlay window
		if len(s.portals) > 0 {
			win := s.portals[r.Intn(len(s.portals))].Children[0]
			win.Style.Left, win.Style.Top = style.IntPtr(r.Intn(s.w)), style.IntPtr(r.Intn(s.h))
			if win.Style.Layer && r.Intn(2) == 0 {
				win.MarkLayoutOnlyDirty()
			} else {
				win.MarkDirty()
			}
		}
	case 14: // the hardware cursor moves between nodes
		n.Cursor = CursorRequest{Active: r.Intn(3) > 0, X: r.Intn(3), Y: 0}
		n.MarkDirty()
	case 15:
		if r.Intn(2) == 0 {
			s.hl = nil
		} else {
			s.hl = &term.Rect{X: r.Intn(s.w), Y: r.Intn(s.h), W: 1 + r.Intn(12), H: 1 + r.Intn(5)}
		}
	case 16: // canvases have something new to draw
		s.tick++
		for _, c := range s.nodes {
			if c.Kind == KindCanvas {
				c.MarkPaintDirty()
			}
		}
	case 17: // terminal resize
		if r.Intn(3) == 0 {
			s.w, s.h = 10+r.Intn(40), 5+r.Intn(20)
			s.root.Style.Width, s.root.Style.Height = style.Cells(s.w), style.Cells(s.h)
			s.root.MarkDirty()
			s.buf.Resize(s.w, s.h)
			s.prev = nil
		}
	case 18: // something else draws into the buffer and says so
		if r.Intn(3) == 0 {
			s.buf.DrawText(r.Intn(s.w), r.Intn(s.h), 8, "TOOLTIP", style.RGB(255, 255, 255), style.RGB(90, 0, 90), style.NoColor, 0, "")
			s.buf.ExternalDirty = true
			s.prev = nil
		}
	default: // nothing changes at all
	}
}

// frame lays the scene out, paints it into the retained buffer and checks the result: against
// an independent copy painted from scratch, and against the previous frame for every row that
// was not marked dirty (the diff renderer never looks at those again).
func (s *damageScene) frame() (PaintResult, string) {
	ComputeLayout(s.root, s.w, s.h)
	for _, p := range s.portals {
		ComputePortalLayout(p, s.w, s.h)
	}
	for y := range s.buf.DirtyRows {
		s.buf.DirtyRows[y] = false
	}
	res := Paint(s.root, s.portals, s.buf, style.RGB(0, 0, 40), s.hl)

	freshRoot := cloneForPaint(s.root)
	ComputeLayout(freshRoot, s.w, s.h)
	freshPortals := make([]*Node, len(s.portals))
	for i, p := range s.portals {
		freshPortals[i] = cloneForPaint(p)
		ComputePortalLayout(freshPortals[i], s.w, s.h)
	}
	fresh := term.NewBuffer(s.w, s.h)
	want := Paint(freshRoot, freshPortals, fresh, style.RGB(0, 0, 40), s.hl)

	if d := frameDiff(s.buf, fresh); d != "" {
		return res, d
	}
	if res.Cursor != want.Cursor {
		return res, fmt.Sprintf("cursor %+v, want %+v", res.Cursor, want.Cursor)
	}
	if s.prev != nil {
		for y := 0; y < s.h; y++ {
			if s.buf.DirtyRows[y] {
				continue
			}
			for x := 0; x < s.w; x++ {
				if i := y*s.w + x; !s.buf.Cells[i].Equal(s.prev[i]) {
					return res, fmt.Sprintf("cell (%d,%d) changed but its row is not marked dirty", x, y)
				}
			}
		}
	}
	s.prev = append(s.prev[:0], s.buf.Cells...)
	return res, ""
}

// Painting a retained frame incrementally must always give the frame a paint from scratch
// gives, whatever was edited in between: styles, text (with wide glyphs), scroll offsets,
// children added, removed, moved, reordered, hidden and shown again, overlays opened, closed,
// restacked and dragged, layers, cursor requests, canvases, the DevTools highlight, resizes and
// foreign writes to the buffer.
func TestIncrementalPaintMatchesPaintFromScratch(t *testing.T) {
	t.Parallel() // randomized oracle over its own trees: runs alongside the others
	seeds := 1200
	if testing.Short() {
		seeds = 200
	}
	frames, incremental := 0, 0
	for seed := 0; seed < seeds; seed++ {
		r := rand.New(rand.NewSource(int64(seed)))
		s := &damageScene{r: r, w: 10 + r.Intn(40), h: 5 + r.Intn(20)}
		s.root = testBox(style.Style{Width: style.Cells(s.w), Height: style.Cells(s.h), BG: style.RGB(0, 0, 50)})
		for range 1 + r.Intn(3) {
			s.root.AppendChild(s.newTree(3))
		}
		for range r.Intn(3) {
			s.portals = append(s.portals, s.newPortal())
		}
		s.buf = term.NewBuffer(s.w, s.h)
		if _, d := s.frame(); d != "" {
			t.Fatalf("seed %d first frame: %s", seed, d)
		}
		for step := 0; step < 14; step++ {
			for range 1 + r.Intn(2) {
				s.edit()
			}
			res, d := s.frame()
			if d != "" {
				t.Fatalf("seed %d step %d (incremental=%v, %d cells painted): %s", seed, step, res.Incremental, res.CellsPainted, d)
			}
			frames++
			if res.Incremental {
				incremental++
			}
		}
	}
	if incremental*3 < frames {
		t.Fatalf("only %d of %d frames were painted incrementally: the test no longer exercises the incremental path", incremental, frames)
	}
}

func dashboardScene() (root, label *Node) {
	root = testBox(style.Style{Width: style.Cells(60), Height: style.Cells(20), BG: style.RGB(10, 10, 20)})
	for i := 0; i < 18; i++ {
		row := testText(fmt.Sprintf("row %02d %s", i, strings.Repeat("·", 30)), style.Style{FG: style.RGB(200, 200, 200)})
		if i == 7 {
			label = row
		}
		root.AppendChild(row)
	}
	return root, label
}

func cleanRows(buf *term.Buffer) {
	for y := range buf.DirtyRows {
		buf.DirtyRows[y] = false
	}
}

func dirtyRows(buf *term.Buffer) []int {
	var rows []int
	for y, d := range buf.DirtyRows {
		if d {
			rows = append(rows, y)
		}
	}
	return rows
}

func TestPaintRepaintsOnlyWhatChanged(t *testing.T) {
	root, label := dashboardScene()
	buf := term.NewBuffer(60, 20)
	bg := style.RGB(10, 10, 20)
	ComputeLayout(root, 60, 20)
	if res := Paint(root, nil, buf, bg, nil); res.Incremental || res.CellsPainted != 60*20 {
		t.Fatalf("first frame: incremental=%v cells=%d, want a paint from scratch of 1200 cells", res.Incremental, res.CellsPainted)
	}

	// Nothing changed: nothing is painted and no row is handed to the diff.
	cleanRows(buf)
	ComputeLayout(root, 60, 20)
	if res := Paint(root, nil, buf, bg, nil); !res.Incremental || res.CellsPainted != 0 || len(dirtyRows(buf)) != 0 {
		t.Fatalf("unchanged frame: incremental=%v cells=%d dirty rows=%v, want an incremental frame that touches nothing", res.Incremental, res.CellsPainted, dirtyRows(buf))
	}

	// One label changes: its row is repainted, and only its row.
	label.Text = "row 07 changed"
	label.MarkDirty()
	ComputeLayout(root, 60, 20)
	res := Paint(root, nil, buf, bg, nil)
	if !res.Incremental || res.CellsPainted != 60 {
		t.Fatalf("label frame: incremental=%v cells=%d, want one row of 60 cells", res.Incremental, res.CellsPainted)
	}
	if rows := dirtyRows(buf); len(rows) != 1 || rows[0] != 7 {
		t.Fatalf("label frame: dirty rows %v, want [7]", rows)
	}
	if got := strings.TrimRight(strings.Split(buf.PlainText(), "\n")[7], " "); got != "row 07 changed" {
		t.Fatalf("label frame: row 7 shows %q", got)
	}
}

func TestPaintFallsBackToScratchWhenTheBufferWasDisturbed(t *testing.T) {
	bg := style.RGB(10, 10, 20)
	for name, disturb := range map[string]func(buf *term.Buffer){
		"cleared":        func(buf *term.Buffer) { buf.Clear(style.Default) },
		"resized":        func(buf *term.Buffer) { buf.Resize(60, 20) },
		"foreign writes": func(buf *term.Buffer) { buf.ExternalDirty = true },
		"another painter": func(buf *term.Buffer) {
			other := testBox(style.Style{Width: style.Cells(60), Height: style.Cells(20), BG: style.RGB(200, 0, 0)})
			ComputeLayout(other, 60, 20)
			Paint(other, nil, buf, bg, nil)
		},
	} {
		root, _ := dashboardScene()
		buf := term.NewBuffer(60, 20)
		ComputeLayout(root, 60, 20)
		Paint(root, nil, buf, bg, nil)
		want := buf.PlainText()

		disturb(buf)
		ComputeLayout(root, 60, 20)
		if res := Paint(root, nil, buf, bg, nil); res.Incremental {
			t.Fatalf("%s: the frame was painted incrementally on top of a buffer that no longer holds the last frame", name)
		}
		if got := buf.PlainText(); got != want {
			t.Fatalf("%s: frame after the disturbance:\n%s\nwant:\n%s", name, got, want)
		}
		if got := buf.At(0, 0).BG; got != bg {
			t.Fatalf("%s: background %v, want %v", name, got, bg)
		}
	}
}

// A change next to a wide glyph must not leave half of it behind: the repainted region grows to
// take in the whole glyph, whether the glyph was there before or is drawn across the edge now.
// The overflow tooltip is drawn over a finished frame. The next frame paints over it: only
// where it was, and including the half of a wide glyph that the card's edge cut off.
func TestPaintRepaintsWhatTheOverflowTooltipCovered(t *testing.T) {
	bg := style.RGB(10, 10, 20)
	root := testBox(style.Style{Width: style.Cells(60), Height: style.Cells(20), BG: bg})
	for i := 0; i < 18; i++ {
		// Wide glyphs from column 1 on: one of them lies across the card's left edge (column 10).
		root.AppendChild(testText(" "+strings.Repeat("界", 29), style.Style{FG: style.RGB(200, 200, 200)}))
	}
	buf := term.NewBuffer(60, 20)
	ComputeLayout(root, 60, 20)
	Paint(root, nil, buf, bg, nil)
	want := term.NewBuffer(60, 20)
	want.Blit(buf, 0, 0)

	anchor := term.Rect{X: 10, Y: 3, W: 8, H: 1}
	PaintOverflowTooltip(buf, anchor, "the whole text of a truncated line", nil)
	if !strings.Contains(buf.PlainText(), "Full Text") {
		t.Fatalf("the tooltip was not drawn:\n%s", buf.PlainText())
	}
	if buf.At(9, 5).Width == 2 {
		t.Fatal("the card's left edge does not cut a wide glyph; the scene no longer tests that")
	}

	cleanRows(buf)
	res := Paint(root, nil, buf, bg, nil)
	if !res.Incremental {
		t.Fatal("the frame after the tooltip was painted from scratch")
	}
	if diff := frameDiff(buf, want); diff != "" {
		t.Fatalf("the frame after the tooltip differs from the frame before it: %s", diff)
	}
	if rows := dirtyRows(buf); len(rows) == 0 || rows[0] < 4 || rows[len(rows)-1] > 8 {
		t.Fatalf("rows %v were repainted; the card and its shadow covered rows 4 to 7 or 8", rows)
	}
	if res.CellsPainted >= 60*20/2 {
		t.Fatalf("%d cells were repainted for a card of about 40x4", res.CellsPainted)
	}

	// With nothing drawn over the frame, the next one repaints nothing.
	cleanRows(buf)
	if res := Paint(root, nil, buf, bg, nil); !res.Incremental || res.CellsPainted != 0 || len(dirtyRows(buf)) != 0 {
		t.Fatalf("an unchanged frame repainted %d cells (rows %v)", res.CellsPainted, dirtyRows(buf))
	}
}

func TestIncrementalPaintKeepsWideGlyphsWholeAtRegionEdges(t *testing.T) {
	bg := style.RGB(10, 10, 20)
	root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(3), BG: bg, FlexDirection: style.Row})
	wide := testText("世界世界", style.Style{Width: style.Cells(8)})
	root.AppendChild(wide)
	// A narrow overlay box that starts in the middle of the second glyph.
	portal := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(3)})
	box := testBox(style.Style{Position: style.PositionAbsolute, Left: style.IntPtr(3), Top: style.IntPtr(0), Width: style.Cells(2), Height: style.Cells(1), BG: style.RGB(200, 0, 0)})
	portal.AppendChild(box)

	buf := term.NewBuffer(20, 3)
	frame := func(portals ...*Node) PaintResult {
		ComputeLayout(root, 20, 3)
		for _, p := range portals {
			ComputePortalLayout(p, 20, 3)
		}
		return Paint(root, portals, buf, bg, nil)
	}
	rowText := func() string { return strings.TrimRight(strings.Split(buf.PlainText(), "\n")[0], " ") }

	frame()
	if rowText() != "世界世界" {
		t.Fatalf("first frame shows %q", rowText())
	}
	// The overlay appears over cells 3-4: it covers the right half of the second glyph and the
	// left half of the third, which both go blank; the first and fourth stay whole.
	if res := frame(portal); !res.Incremental {
		t.Fatal("opening the overlay was not painted incrementally")
	}
	if got := rowText(); got != "世    界" {
		t.Fatalf("with the overlay the row shows %q, want %q", got, "世    界")
	}
	// The overlay goes away again: both glyphs it cut come back whole, although only the
	// overlay's two cells changed.
	if res := frame(); !res.Incremental {
		t.Fatal("closing the overlay was not painted incrementally")
	}
	if got := rowText(); got != "世界世界" {
		t.Fatalf("after the overlay closed the row shows %q, want %q", got, "世界世界")
	}
}

// What a detached subtree drew is erased even where it drew outside its parent, and a subtree
// that is hidden and shown again at the same place is drawn again.
func TestIncrementalPaintFollowsDetachedSubtrees(t *testing.T) {
	bg := style.RGB(10, 10, 20)
	root := testBox(style.Style{Width: style.Cells(30), Height: style.Cells(6), BG: bg})
	holder := testBox(style.Style{Width: style.Cells(4), Height: style.Cells(1)})
	// A popup positioned outside its one-row parent.
	popup := testText("POPUP", style.Style{Position: style.PositionAbsolute, Left: style.IntPtr(10), Top: style.IntPtr(3), Width: style.Cells(5), Height: style.Cells(1)})
	holder.AppendChild(popup)
	root.AppendChild(holder)

	buf := term.NewBuffer(30, 6)
	frame := func() PaintResult {
		ComputeLayout(root, 30, 6)
		return Paint(root, nil, buf, bg, nil)
	}
	frame()
	if !strings.Contains(buf.PlainText(), "POPUP") {
		t.Fatalf("the popup is not drawn:\n%s", buf.PlainText())
	}

	holder.SetChildren(nil)
	if res := frame(); !res.Incremental {
		t.Fatal("hiding the popup was not painted incrementally")
	}
	if strings.Contains(buf.PlainText(), "POPUP") {
		t.Fatalf("the hidden popup is still on screen:\n%s", buf.PlainText())
	}

	holder.SetChildren([]*Node{popup})
	if res := frame(); !res.Incremental {
		t.Fatal("showing the popup again was not painted incrementally")
	}
	if !strings.Contains(buf.PlainText(), "POPUP") {
		t.Fatalf("the popup did not come back:\n%s", buf.PlainText())
	}
}

// A canvas is drawn again when it is told to (MarkPaintDirty), not because something else on
// screen changed.
func TestIncrementalPaintCallsOnlyTheCanvasesItRepaints(t *testing.T) {
	if paintVerify {
		t.Skip("MATRIX_PAINT=verify paints every frame a second time, which this test's counting canvas would see")
	}
	bg := style.RGB(10, 10, 20)
	root := testBox(style.Style{Width: style.Cells(30), Height: style.Cells(6), BG: bg})
	draws := 0
	canvas := NewNode(KindCanvas, "canvas")
	canvas.Style = style.Style{Width: style.Cells(10), Height: style.Cells(2)}
	canvas.CanvasDraw = func(buf *term.Buffer, r term.Rect) {
		draws++
		buf.DrawText(r.X, r.Y, r.W, fmt.Sprintf("draw %d", draws), style.RGB(255, 255, 255), style.NoColor, style.NoColor, 0, "")
	}
	label := testText("label", style.Style{})
	root.AppendChild(canvas)
	root.AppendChild(label)

	buf := term.NewBuffer(30, 6)
	frame := func() {
		ComputeLayout(root, 30, 6)
		Paint(root, nil, buf, bg, nil)
	}
	frame()
	label.Text = "another label"
	label.MarkDirty()
	frame()
	if draws != 1 {
		t.Fatalf("the canvas was drawn %d times; a label below it changing must not redraw it", draws)
	}
	canvas.MarkPaintDirty()
	frame()
	if draws != 2 || !strings.Contains(buf.PlainText(), "draw 2") {
		t.Fatalf("after MarkPaintDirty the canvas was drawn %d times and the screen shows:\n%s", draws, buf.PlainText())
	}
}

// A canvas that samples what lies beneath it (to blend with it, to pick an edge colour) reads
// cells of its rect that a small damage region does not cover. There the buffer holds the last
// finished frame, the canvas's own output included, so the region grows until everything the
// canvas reads was painted first.
func TestIncrementalPaintGrowsOverBackdropACanvasReads(t *testing.T) {
	bg := style.RGB(10, 10, 20)
	root := testBox(style.Style{Width: style.Cells(30), Height: style.Cells(4), BG: bg})
	backdrop := testBox(style.Style{Position: style.PositionAbsolute, Left: style.IntPtr(0), Top: style.IntPtr(0), Width: style.Cells(30), Height: style.Cells(1), BG: style.RGB(200, 0, 0)})
	// The canvas paints every cell with the average red of the backdrop it finds in its rect.
	canvas := NewNode(KindCanvas, "canvas")
	canvas.Style = style.Style{Position: style.PositionAbsolute, Left: style.IntPtr(0), Top: style.IntPtr(0), Width: style.Cells(30), Height: style.Cells(1)}
	canvas.CanvasDraw = func(buf *term.Buffer, r term.Rect) {
		sum := 0
		for x := r.X; x < r.X+r.W; x++ {
			sum += int(buf.At(x, r.Y).BG.R)
		}
		avg := style.RGB(uint8(sum/r.W), 0, 0)
		for x := r.X; x < r.X+r.W; x++ {
			buf.SetCell(x, r.Y, term.Cell{Rune: ' ', Width: 1, FG: style.Default, BG: avg})
		}
	}
	// A one-cell marker on top of the canvas is all that changes.
	marker := testText("a", style.Style{Position: style.PositionAbsolute, Left: style.IntPtr(4), Top: style.IntPtr(0), Width: style.Cells(1)})
	root.AppendChild(backdrop)
	root.AppendChild(canvas)
	root.AppendChild(marker)

	buf := term.NewBuffer(30, 4)
	ComputeLayout(root, 30, 4)
	Paint(root, nil, buf, bg, nil)
	if got := buf.At(20, 0).BG; got != style.RGB(200, 0, 0) {
		t.Fatalf("first frame: canvas cell is %v, want the backdrop's red", got)
	}

	marker.Text = "b"
	marker.MarkDirty()
	ComputeLayout(root, 30, 4)
	res := Paint(root, nil, buf, bg, nil)
	if !res.Incremental || res.CellsPainted != 30 {
		t.Fatalf("marker frame: incremental=%v cells=%d, want the canvas row (30 cells) repainted incrementally", res.Incremental, res.CellsPainted)
	}
	for x := 0; x < 30; x++ {
		if got := buf.At(x, 0).BG; got != style.RGB(200, 0, 0) {
			t.Fatalf("marker frame: canvas cell %d is %v; the canvas blended with its own previous output", x, got)
		}
	}
	if got := buf.At(4, 0).Rune; got != 'b' {
		t.Fatalf("marker frame: the marker shows %q", got)
	}
}

func TestSetChildrenReplacesTheChildList(t *testing.T) {
	parent, other := testBox(style.Style{}), testBox(style.Style{})
	a, b, c := testText("a", style.Style{}), testText("b", style.Style{}), testText("c", style.Style{})
	if !parent.SetChildren([]*Node{a, b}) || a.Parent != parent || b.Parent != parent {
		t.Fatal("SetChildren did not adopt its children")
	}
	ComputeLayout(parent, 10, 3)
	if parent.SetChildren([]*Node{a, b}) || parent.Dirty {
		t.Fatal("setting the same list again must report no change and leave the layout cache alone")
	}
	list := []*Node{c, a}
	if !parent.SetChildren(list) || !parent.Dirty {
		t.Fatal("a different list must report the change and invalidate the layout")
	}
	list[0] = nil // the caller's slice is not kept
	if len(parent.Children) != 2 || parent.Children[0] != c || parent.Children[1] != a || b.Parent != nil {
		t.Fatalf("children %v (b.Parent=%v), want [c a] with b detached", parent.Children, b.Parent)
	}
	// A child adopted by another parent is not claimed back by its old parent's update.
	other.SetChildren([]*Node{a})
	parent.SetChildren([]*Node{c})
	if a.Parent != other {
		t.Fatal("a child that moved to another parent lost that parent")
	}
}

func BenchmarkPaintSmallChange(b *testing.B) {
	root := testBox(style.Style{Width: style.Cells(240), Height: style.Cells(67), BG: style.RGB(10, 10, 20)})
	var label *Node
	for i := 0; i < 65; i++ {
		row := testBox(style.Style{FlexDirection: style.Row, Gap: 2})
		for c := 0; c < 6; c++ {
			cell := testText(fmt.Sprintf("cell-%02d-%d some text", i, c), style.Style{Width: style.Cells(30), FG: style.RGB(200, 200, 200)})
			if i == 30 && c == 2 {
				label = cell
			}
			row.AppendChild(cell)
		}
		root.AppendChild(row)
	}
	buf := term.NewBuffer(240, 67)
	bg := style.RGB(10, 10, 20)
	texts := [2]string{"cell-30-2 some text", "cell-30-2 other text"}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		label.Text = texts[i&1]
		label.MarkDirty()
		ComputeLayout(root, 240, 67)
		Paint(root, nil, buf, bg, nil)
	}
}

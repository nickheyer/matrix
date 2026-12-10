package layout

import (
	"math/rand"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// rvhColor gives node i a unique opaque background.
func rvhColor(i int) style.Color {
	return style.RGB(uint8(i>>16), uint8(i>>8), uint8(i))
}

// A click must land on the node that is painted on top at the clicked cell. With every node
// filling its rect in a unique opaque colour, the colour painted at each cell names the topmost
// drawn node there, and HitTest must return exactly that node (overflowing children, zero-size
// anchors, z-indices, sticky nodes, scroll containers and portals included).
func TestHitTestMatchesPaintedOwner(t *testing.T) {
	t.Parallel() // randomized oracle over its own trees: runs alongside the others
	for seed := sceneSeedStart(); seed < sceneSeedStart()+sceneSeeds(3000); seed++ {
		r := rand.New(rand.NewSource(seed))
		sc := newPaintHitScene(r)
		owner := map[style.Color]*Node{}
		var paintAll func(n *Node)
		paintAll = func(n *Node) {
			n.Style.Shadow = false
			n.Style.Layer = r.Intn(5) == 0
			n.PaintDirty = true // recoloured: cached layer surfaces are stale
			n.Style.PointerEvents = style.PointerAuto
			n.Style.BG = rvhColor(len(owner) + 1)
			n.Style.FG = n.Style.BG
			n.Style.BorderColor = n.Style.BG
			n.CanvasDraw = nil
			owner[n.Style.BG] = n
			for _, c := range n.Children {
				paintAll(c)
			}
		}
		paintAll(sc.root)
		for _, p := range sc.portals {
			for _, c := range p.Children {
				paintAll(c)
			}
		}
		steps := r.Intn(3)
		for step := 0; step <= steps; step++ {
			if step > 0 {
				sc.mutate(r)
				// Mutations may add nodes or change paint: re-assign the unique colours.
				clear(owner)
				paintAll(sc.root)
				for _, p := range sc.portals {
					for _, c := range p.Children {
						paintAll(c)
					}
				}
				sc.root.MarkDirty()
			}
			sc.layout(sc.root, sc.portals)
			buf := term.NewBuffer(sc.W, sc.H)
			Paint(sc.root, sc.portals, buf, style.Default, nil)
			for y := range sc.H {
				for x := range sc.W {
					painted := owner[buf.At(x, y).BG]
					hit := HitTest(sc.root, sc.portals, x, y)
					if painted != hit {
						t.Fatalf("seed %d step %d: cell (%d,%d) shows %s %+v (clip %+v) but a click hits %s",
							seed, step, x, y, rvhDesc(painted), rvhRect(painted), rvhClip(painted), rvhDesc(hit))
					}
				}
			}
		}
	}
}

func rvhDesc(n *Node) string {
	if n == nil {
		return "nothing"
	}
	top := n
	for top.Parent != nil {
		top = top.Parent
	}
	return top.Tag + scenePath(top, n) + "(" + n.Tag + ")"
}

func rvhRect(n *Node) term.Rect {
	if n == nil {
		return term.Rect{}
	}
	return n.Rect
}

func rvhClip(n *Node) term.Rect {
	if n == nil {
		return term.Rect{}
	}
	return n.ClipRect
}

// A Style.Layer node is painted through an offscreen surface the size of its own rect, so a
// child overflowing it (an absolutely positioned menu under a one-row trigger) is not drawn.
// Hit-testing must not deliver clicks to that invisible child: the click on the visible root
// background below the trigger hit the clipped-away menu.
func TestHitTestSkipsChildrenClippedAwayByLayer(t *testing.T) {
	root := NewNode(KindBox, "root")
	root.Style = style.Style{Width: style.Cells(20), Height: style.Cells(10), BG: style.RGB(0, 0, 50)}
	trigger := NewNode(KindBox, "trigger")
	trigger.Style = style.Style{Width: style.Cells(8), Height: style.Cells(1), BG: style.RGB(50, 50, 50), Layer: true}
	menu := NewNode(KindBox, "menu")
	menu.Style = style.Style{
		Position: style.PositionAbsolute, Left: style.IntPtr(0), Top: style.IntPtr(1),
		Width: style.Cells(8), Height: style.Cells(3), BG: style.RGB(0, 200, 0),
	}
	trigger.AppendChild(menu)
	root.AppendChild(trigger)
	ComputeLayout(root, 20, 10)
	buf := term.NewBuffer(20, 10)
	Paint(root, nil, buf, style.Default, nil)
	if bg := buf.At(3, 2).BG; bg != root.Style.BG {
		t.Fatalf("precondition: the layer clips the menu away, so (3,2) shows the root background; got %v", bg)
	}
	if hit := HitTest(root, nil, 3, 2); hit != root {
		t.Fatalf("click on the visible root background at (3,2) hit %q, which is not painted there", hit.Tag)
	}
	if hit := HitTest(root, nil, 3, 0); hit != trigger {
		t.Fatalf("click on the trigger hit %q", hit.Tag)
	}
}

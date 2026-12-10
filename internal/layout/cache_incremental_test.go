package layout

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// testWalk visits n and its descendants.
func testWalk(n *Node, fn func(*Node)) {
	fn(n)
	for _, c := range n.Children {
		testWalk(c, fn)
	}
}

// Incremental layout must match a from-scratch layout after every pass (a transient staleness can
// be masked by a later mutation), under the mutations the reconciler and engine make: sticky
// offsets changing with scroll, position/sticky toggles, viewport changes without touching the
// root, scroll changes on sticky scrollports, layout-only invalidation, insert-before reorders and
// moves into other scroll containers. It also checks the OnLayout contract: after each pass every
// attached callback's last report equals its node's current Rect.
func TestIncrementalLayoutMatchesFromScratchSteps(t *testing.T) {
	t.Parallel() // randomized oracle over its own trees: runs alongside the others
	for seed := int64(0); seed < 3000; seed++ {
		r := rand.New(rand.NewSource(seed))
		var all []*Node
		W, H := 10+r.Intn(60), 5+r.Intn(30)
		root := testBox(testRandStyle(r))
		root.Style.Position = style.PositionRelative
		autoRoot := r.Intn(2) == 0
		if autoRoot {
			root.Style.Width, root.Style.Height = style.Auto(), style.Auto()
		} else {
			root.Style.Width, root.Style.Height = style.Cells(W), style.Cells(H)
		}
		for range 1 + r.Intn(4) {
			root.AppendChild(testRandTree(r, 3, &all))
		}
		reported := map[*Node]term.Rect{}
		attach := func(n *Node) {
			n.OnLayout = func(rc term.Rect) { reported[n] = rc }
			n.MarkDirty() // the reconciler re-commits a node whose OnLayout is newly attached
		}
		testWalk(root, attach)
		ComputeLayout(root, W, H)
		for step := range 1 + r.Intn(6) {
			n := all[r.Intn(len(all))]
			what := r.Intn(13)
			switch what {
			case 0: // terminal resize the way runtime/engine.go does it
				W, H = 10+r.Intn(60), 5+r.Intn(30)
				if !autoRoot {
					root.Style.Width, root.Style.Height = style.Cells(W), style.Cells(H)
				}
				root.MarkDirty()
			case 1: // viewport change with nothing marked dirty
				if r.Intn(2) == 0 {
					H = 5 + r.Intn(30)
				} else {
					W = 10 + r.Intn(60)
				}
				if !autoRoot {
					root.Style.Width, root.Style.Height = style.Cells(W), style.Cells(H)
				}
			case 2:
				n.Style = testRandStyle(r)
				n.MarkDirty()
			case 3:
				if n.Kind == KindText {
					n.Text = testWords[r.Intn(len(testWords))]
				}
				n.MarkDirty()
			case 4: // scroll a scroll container (sticky descendants re-clamp)
				for p := n; p != nil; p = p.Parent {
					if p.Style.Overflow == style.OverflowScroll {
						p.ScrollY, p.ScrollX = r.Intn(10), r.Intn(3)
						p.MarkDirty()
						break
					}
				}
			case 5:
				n.ScrollY = r.Intn(8)
				n.MarkDirty()
			case 6: // toggle sticky
				if n.Style.Position == style.PositionSticky {
					n.Style.Position = style.PositionRelative
				} else {
					n.Style.Position = style.PositionSticky
					n.Style.Top = style.IntPtr(r.Intn(2))
					if r.Intn(2) == 0 {
						n.Style.Bottom = style.IntPtr(0)
					}
				}
				n.MarkDirty()
			case 7: // layout-only invalidation (a Layer that only moved)
				n.Style.Margin.Left = r.Intn(3)
				n.MarkLayoutOnlyDirty()
			case 8:
				if n.Kind == KindBox {
					c := testText("new text here", testRandStyle(r))
					c.Style.Position = style.PositionRelative
					if len(n.Children) > 0 && r.Intn(2) == 0 {
						n.InsertBefore(c, n.Children[r.Intn(len(n.Children))])
					} else {
						n.AppendChild(c)
					}
					attach(c)
					all = append(all, c)
				}
			case 9:
				if n.Parent != nil && n.Parent != root {
					n.Parent.RemoveChild(n)
				}
			case 10: // move (possibly into another scroll container / reorder within its parent)
				dst := all[r.Intn(len(all))]
				ok := dst.Kind == KindBox && n.Parent != nil
				for p := dst; p != nil && ok; p = p.Parent {
					ok = p != n
				}
				if ok {
					if len(dst.Children) > 0 && r.Intn(2) == 0 {
						anchor := dst.Children[r.Intn(len(dst.Children))]
						if anchor != n {
							dst.InsertBefore(n, anchor)
						}
					} else {
						dst.AppendChild(n)
					}
				}
			case 11:
				n.Style.Overflow = style.Overflow(r.Intn(3))
				n.MarkDirty()
			case 12: // a child's intrinsic size changes, its parent's constraints do not
				if n.Kind == KindText {
					n.Text += " more words appended"
					n.MarkDirty()
				}
			}
			ComputeLayout(root, W, H)

			fresh := testClone(root)
			ComputeLayout(fresh, W, H)
			if d := testGeomDiff(root, fresh, "root"); d != "" {
				t.Fatalf("seed %d step %d (mutation %d): stale incremental layout: %s", seed, step, what, d)
			}
			var bad string
			testWalk(root, func(m *Node) {
				if got, ok := reported[m]; bad == "" && (!ok || got != m.Rect) {
					bad = fmt.Sprintf("%s: OnLayout last reported %+v (reported=%v), node is at %+v", m.Tag, got, ok, m.Rect)
				}
			})
			if bad != "" {
				t.Fatalf("seed %d step %d (mutation %d): %s", seed, step, what, bad)
			}
		}
	}
}

// A sticky offset translates the stuck node's whole subtree, while the layout cache keys of the
// descendants keep their untranslated flow position. A descendant moved out of the stuck header
// that lands at that same flow position (same constraints and clip) was served from the cache
// with the header's translation still baked into its Rect.
func TestNodeMovedOutOfStuckHeaderIsNotServedTranslated(t *testing.T) {
	port := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(5), Overflow: style.OverflowScroll})
	port.ScrollY = 3
	hdr := testBox(style.Style{Position: style.PositionSticky, Top: style.IntPtr(0)})
	label := testText("label", style.Style{})
	hdr.AppendChild(label)
	port.AppendChild(hdr)
	for range 10 {
		port.AppendChild(testText("row", style.Style{}))
	}
	ComputeLayout(port, 20, 5)
	if hdr.Rect.Y != 0 || label.Rect.Y != 0 {
		t.Fatalf("precondition: header (flow y=-3) must stick to y=0, got hdr %+v label %+v", hdr.Rect, label.Rect)
	}

	// Move the label out of the header to the top of the list: its flow position (0,-3), width
	// and clip are exactly the ones it had inside the header.
	port.InsertBefore(label, hdr)
	ComputeLayout(port, 20, 5)
	testRequireFresh(t, port, 20, 5)
}

// A stuck sticky node keeps its own offset in its Rect while its cache key holds the flow
// position. Moved out of its scrollport to a tree that does not clamp it (here an overlay root
// scrolled by the same amount), landing at that same flow position with the same width and clip,
// it was served from the layout cache still stuck.
func TestStickyNodeMovedOutOfItsScrollportIsReleased(t *testing.T) {
	port := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(10), Overflow: style.OverflowScroll})
	port.ScrollY = 3
	hdr := testText("header", style.Style{Position: style.PositionSticky, Top: style.IntPtr(0)})
	port.AppendChild(hdr)
	for range 12 {
		port.AppendChild(testText("row", style.Style{}))
	}
	ComputeLayout(port, 20, 10)
	if hdr.Rect.Y != 0 {
		t.Fatalf("precondition: the header (flow y=-3) must stick to y=0, got %+v", hdr.Rect)
	}

	overlay := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(10)})
	overlay.ScrollY = 3
	overlay.AppendChild(hdr) // flow position (0,-3), width 20, clip = the screen: as before
	ComputeLayout(port, 20, 10)
	ComputeLayout(overlay, 20, 10)
	testRequireFresh(t, overlay, 20, 10)
}

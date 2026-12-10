package layout

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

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

type testOverlayScene struct {
	root, portal, window *Node
}

func newTestOverlayScene(decorate func(window *Node)) testOverlayScene {
	root := testBox(style.Style{Width: style.Cells(30), Height: style.Cells(10), BG: style.RGB(0, 0, 200)})
	portal := testBox(style.Style{Width: style.Cells(30), Height: style.Cells(10), ZIndex: 100})
	window := testBox(style.Style{
		Position: style.PositionAbsolute, Left: style.IntPtr(2), Top: style.IntPtr(1),
		Width: style.Cells(8), Height: style.Cells(3), BG: style.RGB(200, 0, 0),
	})
	decorate(window)
	portal.AppendChild(window)
	return testOverlayScene{root: root, portal: portal, window: window}
}

func (s testOverlayScene) frame(buf *term.Buffer) {
	ComputeLayout(s.root, 30, 10)
	ComputePortalLayout(s.portal, 30, 10)
	Paint(s.root, []*Node{s.portal}, buf, style.Default, nil)
}

// When a Portal overlay moves, the primary tree is restored only under the rects the overlay
// covered last frame. Those rects stopped at the first painted node of each branch, so anything
// it painted outside its own box (a drop shadow on a nested node, a badge hanging off the edge)
// stayed on screen as a ghost after the overlay moved away.
func TestOverlayDamageCoversPaintOutsideOverlayBox(t *testing.T) {
	cases := map[string]func(window *Node){
		"absolute badge outside the window": func(window *Node) {
			badge := testBox(style.Style{
				Position: style.PositionAbsolute, Left: style.IntPtr(9), Top: style.IntPtr(0),
				Width: style.Cells(3), Height: style.Cells(1), BG: style.RGB(0, 200, 0),
			})
			window.AppendChild(badge)
		},
		"drop shadow of a nested card": func(window *Node) {
			card := testBox(style.Style{Width: style.Cells(8), Height: style.Cells(3), BG: style.RGB(0, 200, 0), Shadow: true})
			window.AppendChild(card)
		},
		"overflowing text": func(window *Node) {
			window.AppendChild(testText("this label is wider than its window", style.Style{TextWrap: style.WrapNone, Width: style.Cells(30)}))
		},
	}
	for name, decorate := range cases {
		t.Run(name, func(t *testing.T) {
			scene := newTestOverlayScene(decorate)
			buf := term.NewBuffer(30, 10)
			scene.frame(buf)

			// Drag the window down: the next frame restores the root only where the overlay was.
			scene.window.Style.Top = style.IntPtr(5)
			scene.window.MarkDirty()
			scene.frame(buf)

			fresh := term.NewBuffer(30, 10)
			Paint(scene.root, []*Node{scene.portal}, fresh, style.Default, nil)
			if d := testBufDiff(buf, fresh); d != "" {
				t.Fatalf("stale overlay pixels after the overlay moved: %s", d)
			}
		})
	}
}

// Style.Layer is a caching hint and must not change pixels. A layer without its own background
// is cleared to transparent cells; translucent paint inside it has to stay translucent until the
// layer is blitted over the real backdrop, instead of being composited over a stand-in colour
// (or, for a translucent fill, being dropped) when it is drawn into the layer.
func TestLayerHintDoesNotChangeTranslucentPixels(t *testing.T) {
	render := func(layer bool) *term.Buffer {
		root := testBox(style.Style{Width: style.Cells(10), Height: style.Cells(3), BG: style.RGB(255, 255, 255)})
		group := testBox(style.Style{Layer: layer})
		tint := testBox(style.Style{Width: style.Cells(4), Height: style.Cells(1), BG: style.RGBA(255, 0, 0, 128)})
		label := testText("hi", style.Style{FG: style.RGBA(0, 0, 255, 128)})
		group.AppendChild(tint)
		group.AppendChild(label)
		root.AppendChild(group)
		ComputeLayout(root, 10, 3)
		buf := term.NewBuffer(10, 3)
		Paint(root, nil, buf, style.Default, nil)
		return buf
	}
	if d := testBufDiff(render(true), render(false)); d != "" {
		t.Fatalf("Layer changed the output: %s", d)
	}
}

// paintNode returned early when a node's own rect was empty or outside the clip, so children that
// overflow it into view were never drawn: a zero-size positioning anchor with an absolutely
// positioned popover, or a row just outside a scroll viewport whose menu opens into it.
func TestPaintDrawsChildrenOverflowingAnInvisibleParent(t *testing.T) {
	green := style.RGB(0, 200, 0)
	cases := map[string]func() (*Node, *Node){
		"zero-size anchor": func() (*Node, *Node) {
			root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(6)})
			anchor := testBox(style.Style{Position: style.PositionAbsolute, Left: style.IntPtr(2), Top: style.IntPtr(1), Width: style.Cells(0), Height: style.Cells(0)})
			pop := testBox(style.Style{Position: style.PositionAbsolute, Left: style.IntPtr(0), Top: style.IntPtr(0), Width: style.Cells(6), Height: style.Cells(2), BG: green})
			anchor.AppendChild(pop)
			root.AppendChild(anchor)
			return root, pop
		},
		"parent scrolled out of view": func() (*Node, *Node) {
			// The last row of a scroll view sits just below the viewport; its menu opens upward
			// into view.
			root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(6), Overflow: style.OverflowScroll})
			for range 6 {
				root.AppendChild(testText("row", style.Style{}))
			}
			trigger := testBox(style.Style{Height: style.Cells(1), NoShrink: true})
			pop := testBox(style.Style{Position: style.PositionAbsolute, Left: style.IntPtr(0), Top: style.IntPtr(-3), Width: style.Cells(6), Height: style.Cells(2), BG: green})
			trigger.AppendChild(pop)
			root.AppendChild(trigger)
			return root, pop
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			root, pop := build()
			ComputeLayout(root, 20, 6)
			buf := term.NewBuffer(20, 6)
			Paint(root, nil, buf, style.Default, nil)
			x, y := pop.Rect.X+1, pop.Rect.Y+1
			if bg := buf.At(x, y).BG; bg != green {
				t.Fatalf("popover %+v not painted: cell (%d,%d) bg %v", pop.Rect, x, y, bg)
			}
			if hit := HitTest(root, nil, x, y); hit != pop {
				t.Fatalf("click on the popover at (%d,%d) did not hit it", x, y)
			}
		})
	}
}

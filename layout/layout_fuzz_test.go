package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func verifyLayoutTreeInvariants(t *testing.T, n *Node, vpW, vpH int, elevated bool) {
	t.Helper()
	if n == nil {
		return
	}
	if n.Rect.W < 0 || n.Rect.H < 0 {
		t.Fatalf("negative Rect dims on %q: %+v", n.Tag, n.Rect)
	}
	if n.ContentRect.W < 0 || n.ContentRect.H < 0 {
		t.Fatalf("negative ContentRect dims on %q: %+v", n.Tag, n.ContentRect)
	}
	if n.ClipRect.W < 0 || n.ClipRect.H < 0 {
		t.Fatalf("negative ClipRect dims on %q: %+v", n.Tag, n.ClipRect)
	}
	if !n.ClipRect.Empty() {
		if n.Rect.Intersect(n.ClipRect) != n.ClipRect {
			t.Fatalf("ClipRect %+v exceeds node Rect %+v", n.ClipRect, n.Rect)
		}
		if !elevated {
			vp := term.Rect{X: 0, Y: 0, W: vpW, H: vpH}
			if vp.Intersect(n.ClipRect) != n.ClipRect {
				t.Fatalf("ClipRect %+v exceeds viewport %+v on non-elevated node %q", n.ClipRect, vp, n.Tag)
			}
		}
	}
	for _, ch := range n.Children {
		childElevated := elevated || (ch != nil && ch.Style.Position == style.PositionAbsolute && ch.Style.ZIndex > 0)
		verifyLayoutTreeInvariants(t, ch, vpW, vpH, childElevated)
	}
}

func FuzzFlexAndGridLayout(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, uint8(60), uint8(24), uint8(10), uint8(5))
	f.Add([]byte{0xff, 0x00, 0x80, 0x55, 0xaa, 0x11, 0x22, 0x33, 0x44}, uint8(1), uint8(1), uint8(0), uint8(0))
	f.Add([]byte{7, 13, 29, 31, 41, 53, 61, 71, 83, 97, 101, 109, 113, 127}, uint8(100), uint8(40), uint8(50), uint8(20))

	f.Fuzz(func(t *testing.T, spec []byte, vpWRaw, vpHRaw, hxRaw, hyRaw uint8) {
		vpW := int(vpWRaw%100) + 1
		vpH := int(vpHRaw%50) + 1

		byteAt := func(i int) byte {
			if len(spec) == 0 {
				return byte(i)
			}
			return spec[i%len(spec)]
		}

		root := NewNode(KindBox, "root")
		root.Style = style.Style{
			Width:    style.Cells(vpW),
			Height:   style.Cells(vpH),
			Overflow: style.Overflow(byteAt(0) % 3),
			Layer:    byteAt(1)%2 == 0,
		}
		if byteAt(2)%2 == 1 {
			root.Style.Display = style.DisplayGrid
			root.Style.GridTemplateColumns = []style.GridTrack{
				style.TrackCells(int(byteAt(3)%15) + 1),
				style.Fr(float64(byteAt(4)%3 + 1)),
				style.TrackAuto(),
			}
			root.Style.GridTemplateRows = []style.GridTrack{
				style.TrackAuto(),
				style.MinMax(style.TrackCells(1), style.Fr(1)),
			}
			root.Style.GridAutoFlow = style.GridAutoFlow(byteAt(5) % 4)
			root.Style.ColGap = int(byteAt(6) % 3)
			root.Style.RowGap = int(byteAt(7) % 3)
		} else {
			root.Style.FlexDirection = style.FlexDirection(byteAt(3) % 4)
			root.Style.FlexWrap = style.FlexWrap(byteAt(4) % 2)
			root.Style.JustifyContent = style.JustifyContent(byteAt(5) % 6)
			root.Style.AlignItems = style.AlignItems(byteAt(6) % 4)
			root.Style.Gap = int(byteAt(7) % 3)
		}

		root.ScrollX = int(byteAt(8) % 5)
		root.ScrollY = int(byteAt(9) % 5)

		childCount := int(byteAt(10)%10) + 1
		for i := 0; i < childCount; i++ {
			b0 := byteAt(11 + i*5)
			b1 := byteAt(12 + i*5)
			b2 := byteAt(13 + i*5)
			b3 := byteAt(14 + i*5)
			b4 := byteAt(15 + i*5)

			var ch *Node
			switch b0 % 3 {
			case 0:
				ch = NewNode(KindText, "txt")
				ch.Text = "alpha beta gamma\nsecond line"
			case 1:
				ch = NewNode(KindCanvas, "cvs")
			default:
				ch = NewNode(KindBox, "box")
				if b1%2 == 0 {
					ch.Style.Display = style.DisplayGrid
					ch.Style.GridTemplateColumns = style.Repeat(2, style.Fr(1))
				}
				leaf := NewNode(KindText, "leaf")
				leaf.Text = "inner"
				ch.AppendChild(leaf)
			}

			ch.Style.FlexGrow = float64(b1 % 3)
			ch.Style.NoShrink = b1%4 == 0
			ch.Style.Padding = style.Pad(int(b2 % 2))
			ch.Style.Margin = style.Pad(int(b3 % 2))
			if b2%3 == 0 {
				ch.Style.Width = style.Cells(int(b3%20) + 1)
			} else if b2%3 == 1 {
				ch.Style.Width = style.Pct(float64(b3 % 101))
			}
			if b3%3 == 0 {
				ch.Style.Height = style.Cells(int(b4%10) + 1)
			}
			ch.Style.Border = style.BorderKind(b4 % 4)
			ch.Style.Overflow = style.Overflow(b0 % 3)
			if b4%4 == 1 {
				ch.Style.Position = style.PositionSticky
				ch.Style.Top = style.IntPtr(int(b1 % 3))
			} else if b4%4 == 2 {
				ch.Style.Position = style.PositionAbsolute
				ch.Style.Left = style.IntPtr(int(b1 % 10))
				ch.Style.Top = style.IntPtr(int(b2 % 10))
				ch.Style.ZIndex = int(b3 % 4)
			}
			if b0%5 == 0 {
				ch.Style.PointerEvents = style.PointerNone
			}
			if root.Style.Display == style.DisplayGrid {
				ch.Style.ColSpan = int(b1%3) + 1
				ch.Style.RowSpan = int(b2%2) + 1
				if b3%4 == 0 {
					ch.Style.GridColumn = int(b4%3) + 1
				}
			}
			root.AppendChild(ch)
		}

		ComputeLayout(root, vpW, vpH)
		verifyLayoutTreeInvariants(t, root, vpW, vpH, false)

		// Dirty-cache second pass should skip root in O(1).
		st2 := ComputeLayout(root, vpW, vpH)
		if st2.NodesVisited != 0 || st2.NodesSkipped != 1 {
			t.Fatalf("clean second ComputeLayout did not skip root: %+v", st2)
		}

		// HitTest consistency: returned node must contain (hx, hy) in ClipRect and not be PointerNone.
		hx := int(hxRaw) % vpW
		hy := int(hyRaw) % vpH
		if hit := HitTest(root, nil, hx, hy); hit != nil {
			if !hit.ClipRect.Contains(hx, hy) {
				t.Fatalf("HitTest(%d,%d) returned node %q whose ClipRect %+v does not contain point", hx, hy, hit.Tag, hit.ClipRect)
			}
			if hit.Style.PointerEvents == style.PointerNone {
				t.Fatalf("HitTest(%d,%d) returned PointerNone node %q", hx, hy, hit.Tag)
			}
		}

		// Paint smoke check (must never panic).
		buf := term.NewBuffer(vpW, vpH)
		Paint(root, nil, buf, style.RGB(10, 12, 18), nil)
	})
}

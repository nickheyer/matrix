package layout

import (
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

var _ = term.Rect{}

// testClone deep-copies the layout and paint inputs of a tree into brand-new (dirty, uncached)
// nodes.
func testClone(n *Node) *Node {
	c := NewNode(n.Kind, n.Tag)
	c.Style = n.Style
	c.Text = n.Text
	c.ScrollX = n.ScrollX
	c.ScrollY = n.ScrollY
	c.CanvasDraw = n.CanvasDraw
	c.Cursor = n.Cursor
	for _, ch := range n.Children {
		c.AppendChild(testClone(ch))
	}
	return c
}

// testGeomDiff reports the first node whose computed geometry differs between two trees of
// identical shape, or "" when every node matches.
func testGeomDiff(a, b *Node, path string) string {
	if a.Rect != b.Rect || a.ContentRect != b.ContentRect || a.ClipRect != b.ClipRect ||
		a.ContentW != b.ContentW || a.ContentH != b.ContentH {
		return fmt.Sprintf("%s(%s): incremental Rect=%+v Content=%+v Clip=%+v CW=%d CH=%d; from scratch Rect=%+v Content=%+v Clip=%+v CW=%d CH=%d",
			path, a.Tag, a.Rect, a.ContentRect, a.ClipRect, a.ContentW, a.ContentH,
			b.Rect, b.ContentRect, b.ClipRect, b.ContentW, b.ContentH)
	}
	if len(a.Children) != len(b.Children) {
		return fmt.Sprintf("%s: child count differs", path)
	}
	for i := range a.Children {
		if d := testGeomDiff(a.Children[i], b.Children[i], fmt.Sprintf("%s/%d", path, i)); d != "" {
			return d
		}
	}
	return ""
}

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

func testBox(s style.Style) *Node {
	n := NewNode(KindBox, "box")
	n.Style = s
	return n
}

func testText(text string, s style.Style) *Node {
	n := NewNode(KindText, "text")
	n.Text = text
	n.Style = s
	return n
}

// perfWithin runs f and fails if it has not returned after limit (the goroutine is abandoned).
func perfWithin(t *testing.T, limit time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	start := time.Now()
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("%s did not finish within %v", what, limit)
	}
	t.Logf("%s took %v", what, time.Since(start))
}

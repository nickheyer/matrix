package layout

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/nickheyer/matrix/style"
)

// forgetMeasurements drops every cached intrinsic measurement in n's subtree, so the next
// measurement is computed from scratch.
func forgetMeasurements(n *Node) {
	n.intrinsicValid = false
	n.measureSpill = nil
	for _, c := range n.Children {
		forgetMeasurements(c)
	}
}

var measureWords = []string{
	"hello", "world wide web", "a b c d e f g", "longwordwithoutspaces", "x", "line1\nline2", "",
	"aa bbb cccc ddddd eeeeee", "one two\nthree four five", "wide 世界 text", "q w",
}

// measureRandStyle returns a random style biased toward what intrinsic measurement branches on:
// mostly content-sized boxes, flex bases, growing and non-shrinking items, wrapping, min/max
// bounds, margins and nested rows and columns.
func measureRandStyle(r *rand.Rand) style.Style {
	var s style.Style
	dim := func(cells, pct int) style.Dimension {
		switch k := r.Intn(12); {
		case k < cells:
			return style.Cells(r.Intn(20))
		case k < cells+pct:
			return style.Pct(float64(r.Intn(101)))
		default:
			return style.Auto()
		}
	}
	s.Width, s.Height = dim(2, 1), dim(1, 1)
	if r.Intn(6) == 0 {
		s.MinWidth = r.Intn(8)
	}
	if r.Intn(6) == 0 {
		s.MaxWidth = r.Intn(30)
	}
	if r.Intn(6) == 0 {
		s.MinHeight = r.Intn(4)
	}
	if r.Intn(6) == 0 {
		s.MaxHeight = r.Intn(10)
	}
	s.FlexDirection = style.FlexDirection(r.Intn(4))
	if r.Intn(4) == 0 {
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
	switch r.Intn(8) {
	case 0, 1:
		s.NoShrink = true
	case 2:
		s.FlexShrink = 2
	}
	if r.Intn(3) == 0 {
		s.FlexBasis = dim(10, 1)
	}
	s.Gap = r.Intn(3)
	if r.Intn(4) == 0 {
		s.Padding = style.Pad(r.Intn(2))
	}
	if r.Intn(4) == 0 {
		s.Margin = style.PadXY(r.Intn(2), r.Intn(2))
	}
	if r.Intn(4) == 0 {
		s.Border = style.BorderSingle
	}
	switch r.Intn(12) {
	case 0:
		s.Position = style.PositionAbsolute
		s.Left, s.Top = style.IntPtr(r.Intn(5)), style.IntPtr(r.Intn(5))
		if r.Intn(2) == 0 {
			s.Right = style.IntPtr(r.Intn(5))
		}
	case 1:
		s.Position = style.PositionSticky
		s.Top = style.IntPtr(0)
	}
	if r.Intn(4) == 0 {
		s.Overflow = style.Overflow(1 + r.Intn(2))
	}
	if r.Intn(8) == 0 {
		s.Display = style.DisplayGrid
		for range r.Intn(4) {
			tracks := []style.GridTrack{style.Fr(1), style.TrackCells(r.Intn(8)), style.TrackPct(float64(r.Intn(60))), style.TrackAuto(),
				style.MinMax(style.TrackCells(r.Intn(4)), style.TrackAuto())}
			s.GridTemplateColumns = append(s.GridTemplateColumns, tracks[r.Intn(len(tracks))])
		}
		switch r.Intn(3) {
		case 0:
			s.GridTemplateRows = style.Tracks(style.TrackAuto(), style.TrackPct(30))
		case 1:
			s.GridTemplateRows = style.Tracks(style.Fr(1), style.TrackCells(1), style.Fr(2))
		}
	}
	if r.Intn(5) == 0 {
		s.ColSpan = 1 + r.Intn(2)
	}
	s.TextWrap = style.TextWrap(r.Intn(4))
	return s
}

// measureRandTree builds a random tree of up to depth levels with up to five children per box.
func measureRandTree(r *rand.Rand, depth int, all *[]*Node) *Node {
	if depth == 0 || r.Intn(4) == 0 {
		n := testText(measureWords[r.Intn(len(measureWords))], measureRandStyle(r))
		*all = append(*all, n)
		return n
	}
	n := testBox(measureRandStyle(r))
	*all = append(*all, n)
	for range r.Intn(6) {
		n.AppendChild(measureRandTree(r, depth-1, all))
	}
	return n
}

// An intrinsic measurement is cached for the whole range of available widths it reports (and for
// every available height unless it reports reading it), and is served from the cache for any
// width in that range, in this pass or a later one. Measuring afresh anywhere inside the range
// must therefore give the same size. A row whose items are flexed only when it fits the space
// (a flex basis, growing or shrinking items) claimed its narrow-space size for all wider spaces.
func TestMeasurementHoldsAcrossItsCachedRange(t *testing.T) {
	t.Parallel() // randomized oracle over its own trees: runs alongside the others
	type result struct {
		w, h     int
		dependsH bool
		rng      widthRange
	}
	widths := []int{200}
	for w := range 40 {
		widths = append(widths, w)
	}
	at := make([]result, len(widths))
	for seed := int64(0); seed < 300; seed++ {
		r := rand.New(rand.NewSource(seed))
		var all []*Node
		measureRandTree(r, 2+r.Intn(3), &all)
		for k := range 2 * len(all) {
			n := all[k/2]
			maxH, exact := r.Intn(4), r.Intn(4) == 0 // short: percentage heights hide less
			if k%2 == 1 {
				maxH = 4 + r.Intn(30)
			}
			for i, w := range widths {
				forgetMeasurements(n)
				res := &at[i]
				res.w, res.h, res.dependsH, res.rng = cachedMeasure(n, w, maxH, exact)
				if res.rng.lo > w || res.rng.hi < w {
					t.Fatalf("seed %d: measured at width %d, but the cached range [%d, %d] excludes it", seed, w, res.rng.lo, res.rng.hi)
				}
			}
			for i, a := range at {
				for j, b := range at {
					if w := widths[j]; w >= a.rng.lo && w <= a.rng.hi && (a.w != b.w || a.h != b.h) {
						t.Fatalf("seed %d: %s measured within width %d (exact %v) is %dx%d, cached for widths [%d, %d]; within %d it is %dx%d\n%s",
							seed, n.Tag, widths[i], exact, a.w, a.h, a.rng.lo, a.rng.hi, w, b.w, b.h, describeTree(n, ""))
					}
				}
				if !a.dependsH && i%4 == 0 {
					h2 := r.Intn(40)
					forgetMeasurements(n)
					if gw, gh, _, _ := cachedMeasure(n, widths[i], h2, exact); gw != a.w || gh != a.h {
						t.Fatalf("seed %d: %s measured at %dx%d is %dx%d and reported not to read the height; at height %d it is %dx%d\n%s",
							seed, n.Tag, widths[i], maxH, a.w, a.h, h2, gw, gh, describeTree(n, ""))
					}
				}
			}
		}
	}
}

// describeTree renders the layout inputs of a subtree for failure messages.
func describeTree(n *Node, indent string) string {
	s := n.Style
	out := fmt.Sprintf("%s%s %q W=%v H=%v min=%dx%d max=%dx%d dir=%d wrap=%d align=%d grow=%v noshrink=%v basis=%v gap=%d pad=%v margin=%v border=%d pos=%d overflow=%d display=%d textwrap=%d\n",
		indent, n.Tag, n.Text, s.Width, s.Height, s.MinWidth, s.MinHeight, s.MaxWidth, s.MaxHeight, s.FlexDirection, s.FlexWrap,
		s.AlignItems, s.FlexGrow, s.NoShrink, s.FlexBasis, s.Gap, s.Padding, s.Margin, s.Border, s.Position, s.Overflow, s.Display, s.TextWrap)
	for _, c := range n.Children {
		out += describeTree(c, indent+"  ")
	}
	return out
}

// A row whose item has a flex basis below its content width measures its height at the flexed
// width only when it fits the space it is measured in. Laid out first in a viewport too narrow
// for it, its narrow-space height was cached for every wider space, so after the terminal grew
// the item stayed one line tall and its second line was cut off.
func TestRowWithFlexBasisReflowsWhenViewportWidens(t *testing.T) {
	root := testBox(style.Style{AlignItems: style.AlignStart})
	row := testBox(style.Style{FlexDirection: style.Row})
	item := testText("abcd efg", style.Style{Width: style.Cells(8), FlexBasis: style.Cells(4)})
	row.AppendChild(item)
	root.AppendChild(row)
	ComputeLayout(root, 5, 10)

	// What runtime/engine.go does on a resize: only the root is marked dirty.
	root.MarkDirty()
	ComputeLayout(root, 20, 10)
	if item.Rect.W != 4 || item.Rect.H != 2 {
		t.Fatalf("item flexed to its 4-cell basis must wrap onto 2 lines, got %+v", item.Rect)
	}
	testRequireFresh(t, root, 20, 10)
}

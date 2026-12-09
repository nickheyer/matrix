package layout

import (
	"fmt"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/nickheyer/matrix/style"
)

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

// Nested overflowing rows ask each node for a number of distinct widths that doubles with every
// row above it. Measurements evicted from a node's fixed-size cache within one pass must not be
// recomputed (recursively), or a single layout is exponential in nesting depth (here, a 100-level
// row/column tree takes about 2ms; exponential, depth 52 alone took 2.5s and x5 per 8 levels).
func TestPerfNestedRowColumnLayoutNotExponential(t *testing.T) {
	root, _ := testPerfNested(100, 120, false, style.AlignStretch)
	perfWithin(t, 5*time.Second, "depth-100 nested row/column layout", func() {
		ComputeLayout(root, 120, 60)
	})
}

// The same tree in a narrow viewport, where every row is wider than the space it is given
// (a few milliseconds).
func TestPerfNestedRowColumnNarrowViewport(t *testing.T) {
	root, _ := testPerfNested(200, 40, false, style.AlignStretch)
	perfWithin(t, 2*time.Second, "depth-200 nested row/column layout 40 cells wide", func() {
		ComputeLayout(root, 40, 60)
	})
}

// A flex container takes its item list from a pool sized to its children instead of growing it
// by append from a small stack buffer, which reallocated it a dozen times per pass in a list of
// thousands of rows (1.64 MB per scroll step of a 3000-row list instead of 0.39 MB).
func TestPerfLargeFlexContainerBytesPerFrame(t *testing.T) {
	const rows = 3000
	root := NewNode(KindBox, "root")
	root.Style = style.Style{Width: style.Cells(100), Height: style.Cells(40)}
	list := NewNode(KindBox, "list")
	list.Style = style.Style{FlexGrow: 1, Overflow: style.OverflowScroll}
	root.AppendChild(list)
	for range rows {
		row := NewNode(KindText, "row")
		row.Text = "row"
		list.AppendChild(row)
	}
	ComputeLayout(root, 100, 40)

	best := uint64(1 << 62)
	var ms runtime.MemStats
	for i := range 5 {
		list.ScrollY = i + 1
		list.MarkDirty()
		runtime.ReadMemStats(&ms)
		before := ms.TotalAlloc
		ComputeLayout(root, 100, 40)
		runtime.ReadMemStats(&ms)
		best = min(best, ms.TotalAlloc-before)
	}
	limit := uint64(3 * rows * unsafe.Sizeof(flexItem{}) / 2)
	if best > limit {
		t.Fatalf("scrolling a %d-row list allocated %d bytes per pass; want <= %d (one flex item array)", rows, best, limit)
	}
}

// maxGridTracks bounds each axis, but placement still probed for a free area one track at a time
// and rescanned the whole candidate area on every probe: an item spanning both axes up to the
// limit, auto-placed around one explicitly placed item (or after another such item), took ~10^12
// steps (a hang). Auto-placed areas were also never clamped into the limited grid, so each further
// huge item pushed the occupancy grid another 10000 tracks out (100 MB per item).
func TestPerfGridHugeTwoAxisSpanPlacementTerminates(t *testing.T) {
	cases := map[string]func(g *Node){
		"around a pinned item": func(g *Node) {
			pinned := NewNode(KindBox, "pinned")
			pinned.Style = style.Style{GridColumn: 1 << 30, GridRow: 1 << 30}
			g.AppendChild(pinned)
			huge := NewNode(KindBox, "huge")
			huge.Style = style.Style{ColSpan: 1 << 30, RowSpan: 1 << 30}
			g.AppendChild(huge)
		},
		"several huge items": func(g *Node) {
			for range 3 {
				huge := NewNode(KindBox, "huge")
				huge.Style = style.Style{ColSpan: 1 << 30, RowSpan: 1 << 30}
				g.AppendChild(huge)
			}
		},
		"column flow": func(g *Node) {
			g.Style.GridAutoFlow = style.GridFlowColumn
			pinned := NewNode(KindBox, "pinned")
			pinned.Style = style.Style{GridColumn: 1 << 30, GridRow: 1 << 30}
			g.AppendChild(pinned)
			for range 2 {
				huge := NewNode(KindBox, "huge")
				huge.Style = style.Style{ColSpan: 1 << 30, RowSpan: 1 << 30}
				g.AppendChild(huge)
			}
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			g := NewNode(KindBox, "grid")
			g.Style = style.Style{Display: style.DisplayGrid, Width: style.Cells(80), Height: style.Cells(24)}
			build(g)
			perfWithin(t, 5*time.Second, "grid placement", func() {
				placements, cols, rows := placeGridItems(g, g.Children)
				if cols > maxGridTracks || rows > maxGridTracks {
					t.Errorf("implicit grid is %dx%d tracks, want at most %d per axis", cols, rows, maxGridTracks)
				}
				for _, p := range placements {
					if p.col+p.colSpan > maxGridTracks || p.row+p.rowSpan > maxGridTracks {
						t.Errorf("area at col %d+%d row %d+%d ends past the %d-track limit", p.col, p.colSpan, p.row, p.rowSpan, maxGridTracks)
					}
				}
			})
		})
	}
}

const testPerfLeafA = "leaf text that is long enough to wrap"
const testPerfLeafB = "LEAF TEXT THAT IS LONG ENOUGH TO WRAP"

// testPerfEdit alternates the leaf's text and invalidates it, as a re-render does.
func testPerfEdit(leaf *Node, i int) {
	if i&1 == 0 {
		leaf.Text = testPerfLeafA
	} else {
		leaf.Text = testPerfLeafB
	}
	leaf.MarkDirty()
}

// testPerfNested nests depth auto-sized boxes, each holding a label next to the next level:
// alternating row/column (a property inspector) or rows only (every row overflows its parent).
func testPerfNested(depth, w int, rowsOnly bool, align style.AlignItems) (*Node, *Node) {
	root := testBox(style.Style{Width: style.Cells(w), Height: style.Cells(60)})
	cur := root
	for d := range depth {
		b := testBox(style.Style{AlignItems: align})
		if rowsOnly || d%2 == 0 {
			b.Style.FlexDirection = style.Row
		}
		b.AppendChild(testText(testPerfLeafA, style.Style{}))
		cur.AppendChild(b)
		cur = b
	}
	leaf := testText(testPerfLeafA, style.Style{})
	cur.AppendChild(leaf)
	return root, leaf
}

// testPerfWrap is a wrapping row of n short tags.
func testPerfWrap(n int) (*Node, *Node) {
	root := testBox(style.Style{Width: style.Cells(120), Height: style.Cells(60)})
	w := testBox(style.Style{FlexDirection: style.Row, FlexWrap: style.Wrap, Gap: 1})
	root.AppendChild(w)
	var leaf *Node
	for i := range n {
		t := testText(fmt.Sprintf("item-%d", i), style.Style{})
		w.AppendChild(t)
		if i == n/2 {
			leaf = t
		}
	}
	return root, leaf
}

type testPerfScenario struct {
	name  string
	w, h  int
	build func() (*Node, *Node)
}

func testPerfScenarios() []testPerfScenario {
	return []testPerfScenario{
		{"alternating-20-stretch", 120, 60, func() (*Node, *Node) { return testPerfNested(20, 120, false, style.AlignStretch) }},
		{"alternating-20-start", 120, 60, func() (*Node, *Node) { return testPerfNested(20, 120, false, style.AlignStart) }},
		{"wrap-300", 120, 60, func() (*Node, *Node) { return testPerfWrap(300) }},
		{"rows-400", 120, 60, func() (*Node, *Node) { return testPerfNested(400, 120, true, style.AlignStretch) }},
	}
}

// testPerfChainMeasurements returns how many intrinsic measurements the nodes on the path from
// root to leaf (the ones a leaf edit invalidates) hold, i.e. computed in the last pass, and the
// measurements held by all other nodes.
func testPerfChainMeasurements(root, leaf *Node) (chain, others int) {
	onChain := map[*Node]bool{}
	for n := leaf; n != nil; n = n.Parent {
		onChain[n] = true
	}
	testWalk(root, func(n *Node) {
		k := 0
		if n.intrinsicValid {
			k = int(n.measureN) + len(n.measureSpill)
		}
		if onChain[n] {
			chain += k
		} else {
			others += k
		}
	})
	return chain, others
}

// After a leaf edit only the edited leaf's ancestors are invalid; each must be measured under a
// handful of constraints, not under every width some chain of ancestors offers it (which asked
// the nodes of a 20-level row/column inspector for up to 108 widths each, re-ran the flex
// algorithm for every item of a 300-tag wrapping row on each pass, and cascaded through 400
// nested rows: 11.8k measurements, 24 ms per edit). Deterministic bounds: measurements computed
// in the edit pass, cached measurements of untouched nodes (unchanged by the pass), nodes visited
// and allocations per edit.
func TestPerfLeafEditMeasuresEachAncestorAFewTimes(t *testing.T) {
	limits := map[string]struct {
		visited      int // the edited leaf's path, plus the siblings its new width reflows
		perChainNode float64
		allocs       float64
	}{
		"alternating-20-stretch": {22, 3, 40},
		"alternating-20-start":   {22, 2, 0},
		"wrap-300":               {152, 1, 4},
		"rows-400":               {402, 6, 600},
	}
	for _, sc := range testPerfScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			lim := limits[sc.name]
			root, leaf := sc.build()
			ComputeLayout(root, sc.w, sc.h)
			_, othersBefore := testPerfChainMeasurements(root, leaf)
			testPerfEdit(leaf, 1)
			st := ComputeLayout(root, sc.w, sc.h)
			chain, others := testPerfChainMeasurements(root, leaf)
			depth := 0
			for n := leaf; n != nil; n = n.Parent {
				depth++
			}
			if st.NodesVisited != lim.visited {
				t.Errorf("visited %d nodes for one leaf edit, want %d", st.NodesVisited, lim.visited)
			}
			if limit := int(lim.perChainNode * float64(depth)); chain > limit {
				t.Errorf("one leaf edit computed %d measurements on its %d-node path; want <= %d", chain, depth, limit)
			}
			if others != othersBefore {
				t.Errorf("untouched nodes went from %d to %d cached measurements in a leaf-edit pass", othersBefore, others)
			}
			i := 0
			if allocs := testing.AllocsPerRun(10, func() {
				i++
				testPerfEdit(leaf, i)
				ComputeLayout(root, sc.w, sc.h)
			}); allocs > lim.allocs {
				t.Errorf("%.0f allocations per leaf edit; want <= %.0f", allocs, lim.allocs)
			}
		})
	}
}

func benchmarkPerfLeafEdit(b *testing.B, sc testPerfScenario) {
	root, leaf := sc.build()
	ComputeLayout(root, sc.w, sc.h)
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		i++
		testPerfEdit(leaf, i)
		ComputeLayout(root, sc.w, sc.h)
	}
}

func BenchmarkPerfLeafEdit(b *testing.B) {
	for _, sc := range testPerfScenarios() {
		b.Run(sc.name, func(b *testing.B) { benchmarkPerfLeafEdit(b, sc) })
	}
}

// A first layout of 400 nested rows lays every label out at its own share of the shrunk rows.
func BenchmarkPerfNestedRows400Fresh(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		root, _ := testPerfNested(400, 120, true, style.AlignStretch)
		b.StartTimer()
		ComputeLayout(root, 120, 60)
	}
}

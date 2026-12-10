package layout

import (
	"math/rand"
	"runtime"
	"testing"
	"time"

	"github.com/nickheyer/matrix/style"
)

// One mistyped span (ColSpan: 1 << 30) must not make a layout pass allocate and fill a cell map
// of the whole clamped grid: 10,000 x 10,000 tracks is 100 MB per item, on every pass.
func TestGridHugeSpanPlacementMemoryIsBounded(t *testing.T) {
	g := NewNode(KindBox, "grid")
	g.Style = style.Style{Display: style.DisplayGrid, Width: style.Cells(80), Height: style.Cells(24)}
	for range 3 {
		huge := NewNode(KindBox, "huge")
		huge.Style = style.Style{ColSpan: 1 << 30, RowSpan: 1 << 30}
		g.AppendChild(huge)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	placements, cols, rows := placeGridItems(g, g.Children)
	runtime.ReadMemStats(&after)
	if len(placements) != 3 || cols > maxGridTracks || rows > maxGridTracks {
		t.Fatalf("placement: %d items in %dx%d tracks", len(placements), cols, rows)
	}
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 16<<20 {
		t.Fatalf("placing three items with huge spans allocated %d MiB", grown>>20)
	}
}

// The occupancy structure must answer exactly like a plain cell map.
func TestGridOccupancyMatchesCellMap(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	for round := 0; round < 300; round++ {
		const w, h = 24, 18
		occ := newOccupancyGrid(1+rng.Intn(4), rng.Intn(3))
		var ref [h * 2][w * 2]bool
		for step := 0; step < 40; step++ {
			c, r := rng.Intn(w), rng.Intn(h)
			cs, rs := 1+rng.Intn(6), 1+rng.Intn(5)
			// Reference answer: the occupied cell of the area with the last row, and in that
			// row the last column.
			wantC, wantR, wantOK := 0, 0, false
			for rr := r + rs - 1; rr >= r && !wantOK; rr-- {
				for cc := c + cs - 1; cc >= c; cc-- {
					if ref[rr][cc] {
						wantC, wantR, wantOK = cc, rr, true
						break
					}
				}
			}
			gotC, gotR, gotOK := occ.blocker(c, r, cs, rs)
			if gotOK != wantOK || (wantOK && (gotC != wantC || gotR != wantR)) {
				t.Fatalf("round %d step %d: blocker(%d,%d,%d,%d) = (%d,%d,%v), want (%d,%d,%v)", round, step, c, r, cs, rs, gotC, gotR, gotOK, wantC, wantR, wantOK)
			}
			if !gotOK || rng.Intn(4) == 0 {
				occ.mark(c, r, cs, rs)
				for rr := r; rr < r+rs; rr++ {
					for cc := c; cc < c+cs; cc++ {
						ref[rr][cc] = true
					}
				}
				if occ.cols < c+cs || occ.rows < r+rs {
					t.Fatalf("round %d: grid is %dx%d after marking up to (%d,%d)", round, occ.cols, occ.rows, c+cs, r+rs)
				}
			}
		}
	}
}

// An explicit grid line or span is a plain int in Style, and placement sized its occupancy rows and
// track arrays from it: GridColumn: 1<<40 died with "fatal error: runtime: out of memory" (not even
// a recoverable panic). CSS Grid §9.3 lets UAs clamp the implicit grid (lines within ±10000) and
// clamp areas into it; placement now does exactly that.
func TestGridHugeLineAndSpanAreClamped(t *testing.T) {
	g := testBox(style.Style{Display: style.DisplayGrid, Width: style.Cells(20), Height: style.Cells(5)})
	far := testBox(style.Style{GridColumn: 1 << 40, GridRow: 1})
	wide := testBox(style.Style{GridRow: 2, ColSpan: 1 << 40})
	tall := testBox(style.Style{GridColumn: 1, GridRow: 3, RowSpan: 1 << 40})
	g.AppendChild(far)
	g.AppendChild(wide)
	g.AppendChild(tall)

	placements, cols, rows := placeGridItems(g, g.Children)
	if cols > maxGridTracks || rows > maxGridTracks {
		t.Fatalf("implicit grid is %dx%d tracks, want at most %d per axis", cols, rows, maxGridTracks)
	}
	if p := placements[0]; p.col != maxGridTracks-1 || p.colSpan != 1 {
		t.Fatalf("item past the limit placed at col %d span %d, want the last track (%d) with span 1", p.col, p.colSpan, maxGridTracks-1)
	}
	if p := placements[1]; p.col+p.colSpan > maxGridTracks {
		t.Fatalf("huge ColSpan ends at track %d, past the %d-track limit", p.col+p.colSpan, maxGridTracks)
	}
	if p := placements[2]; p.row+p.rowSpan > maxGridTracks {
		t.Fatalf("huge RowSpan ends at track %d, past the %d-track limit", p.row+p.rowSpan, maxGridTracks)
	}
	ComputeLayout(g, 20, 5)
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

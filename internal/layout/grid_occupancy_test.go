package layout

import (
	"math/rand"
	"runtime"
	"testing"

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

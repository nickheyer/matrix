package ui

import (
	"fmt"
	"math/rand"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/style"
)

// checkHeightTree verifies every heightTree invariant against a naive prefix sum.
func checkHeightTree(t *testing.T, ht *heightTree, want []int) {
	t.Helper()
	if ht.n != len(want) {
		t.Fatalf("size mismatch: n=%d want %d", ht.n, len(want))
	}
	if !ht.isLazy() {
		prevIdx := -1
		for _, e := range ht.sparse {
			if e.idx <= prevIdx || e.idx >= ht.n {
				t.Fatalf("sparse entry out of order or bounds: idx=%d prev=%d n=%d", e.idx, prevIdx, ht.n)
			}
			if e.h <= 0 || e.h == ht.est {
				t.Fatalf("sparse entry at %d has invalid/default height %d (est=%d)", e.idx, e.h, ht.est)
			}
			prevIdx = e.idx
		}
	}
	sum := 0
	for i, h := range want {
		if ht.rowHeight(i) != h {
			t.Fatalf("row %d height %d want %d", i, ht.rowHeight(i), h)
		}
		if got := ht.offsetOf(i); got != sum {
			t.Fatalf("offsetOf(%d)=%d want %d", i, got, sum)
		}
		for y := sum; y < sum+h; y++ {
			if idx, top := ht.indexAtOffset(y); idx != i || top != sum {
				t.Fatalf("indexAtOffset(%d)=(%d,%d) want (%d,%d)", y, idx, top, i, sum)
			}
		}
		sum += h
	}
	if ht.isLazy() && (len(ht.heights) != ht.measured || len(ht.bit) != ht.measured+1 || ht.measured != len(want)) {
		t.Fatalf("lazy Fenwick size mismatch: measured=%d heights=%d bit=%d want=%d", ht.measured, len(ht.heights), len(ht.bit), len(want))
	}
	if ht.totalHeight() != sum || ht.offsetOf(len(want)) != sum {
		t.Fatalf("total=%d want %d", ht.totalHeight(), sum)
	}
}

// resize must keep the tree identical to one built from scratch with the same heights.
func TestHeightTreeResizePreservesInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	ht := newHeightTree(0, 1, nil)
	var want []int
	for step := 0; step < 400; step++ {
		switch rng.Intn(3) {
		case 0: // grow
			n := len(want) + rng.Intn(40)
			ht.resize(n, 2)
			for len(want) < n {
				want = append(want, 2)
			}
		case 1: // shrink
			n := rng.Intn(len(want) + 1)
			ht.resize(n, 2)
			want = want[:n]
		default: // measure some rows
			for k := 0; k < 5 && len(want) > 0; k++ {
				i, h := rng.Intn(len(want)), 1+rng.Intn(6)
				ht.setHeight(i, h)
				want[i] = h
			}
		}
		checkHeightTree(t, ht, want)
	}
}

// at returns the entry whose height is applied to row i, or nil.
func (k *vlKeyed) at(i int) *vlHeight {
	if p, ok := k.slotOf(i); ok {
		return k.slots[p]
	}
	return nil
}

// checkKeyedTree verifies that every row of ht holding a remembered height is the row of that
// height's item (keys[i]) and holds exactly that height, and that every other row is at est.
func checkKeyedTree(t *testing.T, k *vlKeyed, ht *heightTree, keys []string, est int) {
	t.Helper()
	want := make([]int, len(keys))
	for i := range want {
		want[i] = est
	}
	if !slices.IsSortedFunc(k.slots, vlByRow) {
		t.Fatalf("slots out of row order")
	}
	for p, e := range k.slots {
		if e.idx < 0 || keys[e.idx] != e.key || k.heights[e.key] != e || (p > 0 && k.slots[p-1].idx == e.idx) {
			t.Fatalf("row %d holds the height of %q", e.idx, e.key)
		}
		want[e.idx] = e.h
	}
	for _, e := range k.heights {
		if e.idx >= 0 && k.at(e.idx) != e {
			t.Fatalf("%q claims row %d, which holds another height", e.key, e.idx)
		}
	}
	checkHeightTree(t, ht, want)
}

// Remembered heights move with their items when rows are inserted or removed anywhere (a
// uniform shift from the change point on), and a reorder that relocate cannot follow leaves no
// row with another item's height; showing the rows puts every height back on its item.
func TestKeyedHeightsFollowTheirItems(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	const est = 1
	next := 0
	newKey := func() string { next++; return fmt.Sprintf("k%d", next) }
	keys := make([]string, 300)
	for i := range keys {
		keys[i] = newKey()
	}
	k := newVLKeyed()
	ht := newHeightTree(len(keys), est, nil)
	k.count = len(keys)
	measure := func(start, end int) {
		k.frame++
		for i := start; i < end; i++ {
			k.measured(ht, keys[i], i, 2+len(keys[i])%5, est)
		}
	}
	measure(0, len(keys))
	keyAt := func(i int) string { return keys[i] }
	for step := 0; step < 300; step++ {
		prev := len(keys)
		placed := map[string]bool{}
		for _, e := range k.slots {
			placed[e.key] = true
		}
		uniform := true
		switch op := rng.Intn(3); {
		case op == 0 || len(keys) < 20: // insert a block
			at, n := rng.Intn(len(keys)+1), 1+rng.Intn(8)
			block := make([]string, n)
			for i := range block {
				block[i] = newKey()
			}
			keys = slices.Insert(keys, at, block...)
		case op == 1: // remove a block
			at := rng.Intn(len(keys))
			keys = slices.Delete(keys, at, min(len(keys), at+1+rng.Intn(8)))
		default: // move one item
			from, to := rng.Intn(len(keys)), rng.Intn(len(keys)-1)
			key := keys[from]
			keys = slices.Insert(slices.Delete(keys, from, from+1), to, key)
			uniform = false
		}
		k.relocate(ht, keyAt, len(keys), est, vlShifts(len(keys)-prev, len(keys)-prev))
		k.count = len(keys)
		checkKeyedTree(t, k, ht, keys, est)
		if uniform {
			for i, key := range keys {
				if e := k.heights[key]; placed[key] && e.idx != i {
					t.Fatalf("step %d: %q is at row %d but its height is applied to row %d", step, key, i, e.idx)
				}
			}
		}
		if step%10 == 0 {
			k.frame++
			k.applyWindow(ht, keyAt, 0, len(keys), est)
			checkKeyedTree(t, k, ht, keys, est)
			for i, key := range keys {
				if e := k.heights[key]; e != nil && e.idx != i {
					t.Fatalf("step %d: after showing every row, %q (row %d) has its height on row %d", step, key, i, e.idx)
				}
			}
			measure(0, len(keys)) // rows inserted since are measured once shown
		}
	}
}

// Showing every row of a million-row list once, a window at a time, never leaves more than
// vlKeyedMaxHeights heights remembered after a render (plus the rows measured since), keeps the
// most recently shown ones, and puts the forgotten rows back at the estimate.
func TestKeyedHeightsStayBoundedOverAMillionRows(t *testing.T) {
	const (
		n      = 1_000_000
		window = 250
		est    = 1
	)
	keyAt := func(i int) string { return strconv.Itoa(i) }
	k := newVLKeyed()
	ht := newHeightTree(n, est, nil)
	most := 0
	for start := 0; start < n; start += window {
		// A render gives the rows it shows their remembered heights, then forgets the oldest;
		// the layout that follows measures the rows.
		end := min(n, start+window)
		k.frame++
		k.applyWindow(ht, keyAt, start, end, est)
		k.evict(ht, est)
		if len(k.heights) > vlKeyedMaxHeights {
			t.Fatalf("at row %d: %d heights remembered after the render, want at most %d", start, len(k.heights), vlKeyedMaxHeights)
		}
		for i := start; i < end; i++ {
			k.measured(ht, keyAt(i), i, 2+i%3, est)
		}
		most = max(most, len(k.heights))
	}
	if most > vlKeyedMaxHeights+window {
		t.Fatalf("up to %d heights remembered, want at most %d", most, vlKeyedMaxHeights+window)
	}
	oldest := n
	for _, e := range k.heights {
		oldest = min(oldest, e.idx)
	}
	if oldest < n-vlKeyedMaxHeights-window {
		t.Fatalf("row %d is still remembered after a million rows were shown", oldest)
	}
	measured := 0
	for i := 0; i < n; i++ {
		if ht.rowHeight(i) != est {
			measured++
			if k.at(i) == nil {
				t.Fatalf("row %d keeps a measured height that is not remembered", i)
			}
		}
	}
	if measured != len(k.slots) {
		t.Fatalf("%d rows have a measured height, %d are remembered", measured, len(k.slots))
	}
}

// anchor finds the row that was at the top of the viewport where a uniform shift or a block
// move put it, and otherwise the nearest row of the previous render that kept its place.
func TestKeyedAnchorFindsTheRowThatStayedInPlace(t *testing.T) {
	prev := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	for _, tc := range []struct {
		name     string
		now      []string
		top      int // index of the top row in prev; the previous render built prev[2:8]
		was, idx int
		ok       bool
	}{
		{"inserted above", []string{"x", "y", "a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}, 4, 4, 6, true},
		{"removed below", []string{"a", "b", "c", "d", "e", "g", "h", "i", "j"}, 4, 4, 4, true},
		{"block moved down by a row from below", []string{"a", "i", "b", "c", "d", "e", "f", "g", "h", "j"}, 4, 4, 5, true},
		{"top row moved on its own", []string{"a", "b", "c", "f", "g", "e", "d", "h", "i", "j"}, 4, 7, 7, true},
		{"top row and everything below it removed", []string{"a", "b", "c", "d", "x", "y", "z", "w", "v", "u"}, 4, 3, 3, true},
		{"nothing of the window left", []string{"u", "v", "w", "x", "y", "z", "s", "t", "q", "r"}, 4, 0, 0, false},
		{"top outside the window", prev, 9, 0, 0, false},
	} {
		k := newVLKeyed()
		k.winKeys, k.winStart, k.count = prev[2:8], 2, len(prev)
		was, idx, ok := k.anchor(func(i int) string { return tc.now[i] }, len(tc.now), tc.top)
		if was != tc.was || idx != tc.idx || ok != tc.ok {
			t.Errorf("%s: anchor = (%d, %d, %v), want (%d, %d, %v)", tc.name, was, idx, ok, tc.was, tc.idx, tc.ok)
		}
	}
}

// Heights found at different shifts that cross each other end up in row order, and a row whose
// remembered height belongs to an item that is no longer there goes back to the estimate when
// it is shown.
func TestKeyedHeightsAfterCrossingMovesAndReplacedItems(t *testing.T) {
	const est = 1
	keys := []string{"a", "b", "c", "d", "e", "f"}
	k := newVLKeyed()
	ht := newHeightTree(len(keys), est, nil)
	k.frame++
	for i, key := range keys {
		k.measured(ht, key, i, 2+i, est)
	}
	// "b" moves two rows down while "e" moves one up, both found by the shifts tried.
	keys = []string{"a", "c", "e", "b", "d", "f"}
	keyAt := func(i int) string { return keys[i] }
	k.relocate(ht, keyAt, len(keys), est, []int{2, -2, 0})
	checkKeyedTree(t, k, ht, keys, est)
	if e := k.heights["b"]; e.idx != 3 {
		t.Fatalf("b's height is on row %d, want 3", e.idx)
	}
	// "c" and "d" moved by a shift not tried: showing the rows puts their heights back.
	k.frame++
	k.applyWindow(ht, keyAt, 0, len(keys), est)
	checkKeyedTree(t, k, ht, keys, est)
	if ht.rowHeight(4) != 5 {
		t.Fatalf("row 4 (d) has height %d, want 5", ht.rowHeight(4))
	}
	// "d" is then replaced by a new item at the same index, which nothing tells the list about.
	keys[4] = "n"
	k.frame++
	if !k.applyWindow(ht, keyAt, 0, len(keys), est) {
		t.Fatal("showing the rows changed no height")
	}
	checkKeyedTree(t, k, ht, keys, est)
	if ht.rowHeight(4) != est || k.heights["d"].idx != -1 {
		t.Fatalf("row 4 (new item) has height %d, d's height applied to row %d", ht.rowHeight(4), k.heights["d"].idx)
	}
}

// Rolling back an uncommitted render's vlUndo restores the heightTree, slots, heights map
// (including evicted entries), and per-entry idx/seen fields identically across both grows
// and shrinks.
func TestKeyedPendingUndoRollbackRestoresExactTreeAndHeights(t *testing.T) {
	const est = 1
	// Seed > vlKeyedMaxHeights entries so evictAt runs too.
	n0 := vlKeyedMaxHeights + 60
	keys := make([]string, n0)
	for i := range keys {
		keys[i] = fmt.Sprintf("k%d", i)
	}
	k := newVLKeyed()
	ht := newHeightTree(n0, est, nil)
	k.frame = 5
	for i := 0; i < n0; i++ {
		k.frame++
		k.measured(ht, keys[i], i, 2+(i%4), est)
	}
	k.count = n0

	snapSparse := slices.Clone(ht.sparse)
	snapTotal := ht.totalHeight()
	snapSlots := slices.Clone(k.slots)
	snapSeen := make(map[string]uint64, len(k.heights))
	snapIdx := make(map[string]int, len(k.heights))
	for key, e := range k.heights {
		snapSeen[key] = e.seen
		snapIdx[key] = e.idx
	}

	// Simulate an aborted render that shrinks (deletes prefix + tail), relocates, applies window, and evicts.
	abortedKeys := append([]string(nil), keys[10:n0-20]...)
	keyAt := func(i int) string { return abortedKeys[i] }
	k.pendingUndo = k.beginUndo(ht)
	k.relocateAt(ht, keyAt, len(abortedKeys), est, vlShifts(-10, -30), k.pendingUndo)
	k.applyWindowAt(ht, keyAt, 0, 20, est, k.frame+1, k.pendingUndo)
	k.evictAt(ht, est, k.frame+1, k.pendingUndo)
	if len(k.heights) >= n0 || ht.n != len(abortedKeys) {
		t.Fatalf("test setup: expected mutated tree/heights before rollback")
	}

	k.rollback()
	if k.pendingUndo != nil {
		t.Fatalf("expected pendingUndo cleared after rollback")
	}
	if len(k.heights) != n0 {
		t.Fatalf("len(heights) = %d after rollback, want %d", len(k.heights), n0)
	}
	if !slices.Equal(k.slots, snapSlots) {
		t.Fatalf("slots mismatch after shrink rollback")
	}
	for key, e := range k.heights {
		if e.seen != snapSeen[key] || e.idx != snapIdx[key] {
			t.Fatalf("entry %q after rollback = (idx=%d, seen=%d), want (idx=%d, seen=%d)",
				key, e.idx, e.seen, snapIdx[key], snapSeen[key])
		}
	}
	if ht.totalHeight() != snapTotal {
		t.Fatalf("ht.totalHeight = %d, want %d", ht.totalHeight(), snapTotal)
	}
	checkKeyedTree(t, k, ht, keys, est)

	// Now test an aborted grow render (prepends 15 rows).
	grownKeys := append(make([]string, 15), keys...)
	for i := 0; i < 15; i++ {
		grownKeys[i] = fmt.Sprintf("new%d", i)
	}
	k.pendingUndo = k.beginUndo(ht)
	k.relocateAt(ht, func(i int) string { return grownKeys[i] }, len(grownKeys), est, vlShifts(15, 15), k.pendingUndo)
	k.applyWindowAt(ht, func(i int) string { return grownKeys[i] }, 0, 25, est, k.frame+1, k.pendingUndo)
	k.rollback()
	if !slices.Equal(k.slots, snapSlots) || !slices.Equal(ht.sparse, snapSparse) || ht.totalHeight() != snapTotal {
		t.Fatalf("grow rollback did not restore exact state")
	}
	checkKeyedTree(t, k, ht, keys, est)
}

// Deterministic reconciler-level test: a TransitionLane render of a keyed VariableHeight
// VirtualList yields mid-tree right after VirtualList records pendingUndo, an urgent SyncLane
// update preempts it (invoking layout & onRowLayout on the committed tree before the transition
// resumes), and remembered heights + anchor + frame/gen remain completely uncorrupted.
func TestVirtualListYieldedTransitionPreemptedBySyncLaneRollsBackCleanly(t *testing.T) {
	rows := make([]keyedRowForTree, 40)
	for i := range rows {
		rows[i] = keyedRowForTree{id: fmt.Sprintf("r%d", i), lines: 1 + (i*3)%4}
	}
	inserted := append([]keyedRowForTree{{"n1", 2}, {"n2", 3}, {"n3", 1}, {"n4", 2}}, rows...)

	rec := fiber.NewReconciler(nil, nil)
	var setRows func([]keyedRowForTree)
	var setBanner func(string)
	rowHits := 0
	sibHits := 0
	sibling := func(c *matrix.Ctx, text string) matrix.Node {
		sibHits++
		return matrix.Text(text)
	}
	app := func(c *matrix.Ctx) matrix.Node {
		rs, sr := matrix.UseState(c, rows)
		banner, sb := matrix.UseState(c, "b0")
		setRows = sr
		setBanner = sb
		return matrix.Col(matrix.HostProps{},
			matrix.Text(banner, style.Style{NoShrink: true}),
			VirtualList(VirtualListProps{
				ItemCount:      len(rs),
				ItemKey:        func(i int) string { return rs[i].id },
				VariableHeight: true,
				Selected:       -1,
				Style:          style.Style{Height: style.Cells(10), NoShrink: true},
				RenderRow: func(i int, _ bool) matrix.Node {
					rowHits++
					ch := make([]matrix.Node, rs[i].lines)
					for k := range ch {
						ch[k] = matrix.Text(fmt.Sprintf("%s.%d", rs[i].id, k))
					}
					return matrix.Col(matrix.HostProps{}, ch...)
				},
			}),
			matrix.FC(sibling, banner+"-s1"),
			matrix.FC(sibling, banner+"-s2"),
		)
	}

	rec.Render(matrix.FC0(app))
	for i := 0; i < 4 || rec.HasPendingWork(); i++ {
		rec.PerformWork(0)
		layout.ComputeLayout(rec.Container(), 40, 14)
	}

	rec.StartTransition(func() {
		setRows(inserted)
	})
	baseRowHits := rowHits
	baseSibHits := sibHits
	yielded := false
	rec.SetShouldYield(func() bool {
		if rowHits > baseRowHits && sibHits == baseSibHits && !yielded {
			yielded = true
			rec.RunWithUrgentLane(func() {
				// Changing banner from 1 line to 2 lines moves VirtualList in layout while bailing out VirtualList itself.
				setBanner("b1\nb1-line2")
			})
			return true
		}
		return false
	})

	committed, more := rec.PerformWork(50 * time.Millisecond)
	if committed || !more || !yielded {
		t.Fatalf("expected transition to yield after VirtualList (committed=%v more=%v yielded=%v rowHits=%d/%d sibHits=%d/%d)",
			committed, more, yielded, rowHits, baseRowHits, sibHits, baseSibHits)
	}

	// Preempt with urgent SyncLane! SyncLane must commit "b1\nb1-line2" cleanly with original rows.
	rec.SetShouldYield(nil)
	committed2, more2 := rec.PerformWork(50 * time.Millisecond)
	if !committed2 || !more2 {
		t.Fatalf("expected SyncLane commit with transition still pending (committed=%v more=%v)", committed2, more2)
	}
	layout.ComputeLayout(rec.Container(), 40, 14)
	header := rec.Container().Children[0].Children[0].Text
	if header != "b1\nb1-line2" {
		t.Fatalf("expected urgent header b1\\nb1-line2, got %q", header)
	}
	// Original first row must still be r0 (transition has not committed yet).
	listNode := rec.Container().Children[0].Children[1]
	firstRowText := listNode.Children[0].Children[0].Children[0].Children[0].Text
	if firstRowText != "r0.0" {
		t.Fatalf("expected original row r0.0 while transition yielded/preempted, got %q", firstRowText)
	}

	// Finish the transition and lay out; first rendered row in VirtualList must remain r0.0 (anchored) at index 4!
	for rec.HasPendingWork() {
		rec.PerformWork(0)
		layout.ComputeLayout(rec.Container(), 40, 14)
	}
	listAfter := rec.Container().Children[0].Children[1]
	if got := listAfter.Children[0].Children[0].Children[0].Children[0].Text; !slices.Contains([]string{"n1.0", "n2.0", "n3.0", "n4.0", "r0.0"}, got) {
		t.Fatalf("unexpected first rendered row after transition settled: %q", got)
	}
	rec.Unmount()
}

type keyedRowForTree struct {
	id    string
	lines int
}

// Sparse heightTree allocates O(1) memory and resizes in O(1) at 1,000,000 rows.
func TestHeightTreeSparseMillionRowMemoryAndResize(t *testing.T) {
	allocs := testing.AllocsPerRun(20, func() {
		ht := newHeightTree(1_000_000, 1, nil)
		if ht.totalHeight() != 1_000_000 {
			t.Fatalf("totalHeight = %d", ht.totalHeight())
		}
	})
	if allocs > 2 {
		t.Fatalf("newHeightTree(1_000_000, 1, nil) took %.0f allocs, want <= 2", allocs)
	}

	ht := newHeightTree(1_000_000, 2, nil)
	if len(ht.sparse) != 0 || ht.totalHeight() != 2_000_000 {
		t.Fatalf("initial sparse=%d total=%d", len(ht.sparse), ht.totalHeight())
	}
	ht.setHeight(5, 4)
	ht.setHeight(500_000, 3)
	if len(ht.sparse) != 2 || ht.totalHeight() != 2_000_003 {
		t.Fatalf("after 2 updates sparse=%d total=%d", len(ht.sparse), ht.totalHeight())
	}
	if off := ht.offsetOf(500_001); off != 500_001*2+2+1 {
		t.Fatalf("offsetOf(500_001) = %d, want %d", off, 500_001*2+3)
	}
	if idx, top := ht.indexAtOffset(500_000*2 + 2); idx != 500_000 || top != 500_000*2+2 {
		t.Fatalf("indexAtOffset = (%d, %d), want (500000, %d)", idx, top, 500_000*2+2)
	}

	growAllocs := testing.AllocsPerRun(20, func() {
		ht.resize(1_000_005, 2)
		ht.resize(1_000_000, 2)
	})
	if growAllocs != 0 {
		t.Fatalf("sparse grow/shrink above overrides took %.0f allocs, want 0", growAllocs)
	}

	ht.resize(500_000, 2)
	if len(ht.sparse) != 1 || ht.totalHeight() != 1_000_002 {
		t.Fatalf("after shrink sparse=%d total=%d", len(ht.sparse), ht.totalHeight())
	}
}

// Lazy heightTree only calls heightAt up to the furthest queried row or offset.
func TestHeightTreeLazyCallbackQueriesOnlyOnDemand(t *testing.T) {
	calls := 0
	fn := func(i int) int {
		calls++
		return 1 + (i % 4)
	}
	ht := newHeightTree(1_000_000, 1, fn)
	if calls != 0 {
		t.Fatalf("newHeightTree called heightAt %d times on mount, want 0", calls)
	}
	if h := ht.rowHeight(24); h != 1 {
		t.Fatalf("rowHeight(24) = %d, want 1", h)
	}
	if calls != 25 {
		t.Fatalf("querying row 24 called heightAt %d times, want 25", calls)
	}
	// Querying within already-measured prefix adds 0 calls.
	before := calls
	_ = ht.offsetOf(20)
	idx, top := ht.indexAtOffset(15)
	if calls != before {
		t.Fatalf("cached query made %d extra calls", calls-before)
	}
	wantSum := 0
	for i := 0; i <= idx; i++ {
		if wantSum+fn(i) > 15 {
			break
		}
		wantSum += fn(i)
	}
	if top != wantSum {
		t.Fatalf("indexAtOffset(15) top=%d want %d", top, wantSum)
	}

	// Jumping to row 1000 measures only up to 1000.
	calls = 0
	off := ht.offsetOf(1000)
	if calls != 1000-25 {
		t.Fatalf("offsetOf(1000) made %d calls, want %d", calls, 1000-25)
	}
	wantOff := 0
	for i := 0; i < 1000; i++ {
		wantOff += 1 + (i % 4)
	}
	if off != wantOff {
		t.Fatalf("offsetOf(1000) = %d, want %d", off, wantOff)
	}

	// Resizing keeps prefix and adjusts n.
	ht.resize(500, 1)
	if ht.measured != 500 || ht.n != 500 {
		t.Fatalf("after shrink measured=%d n=%d", ht.measured, ht.n)
	}
	calls = 0
	ht.resize(1_000_000, 1)
	if calls != 0 {
		t.Fatalf("grow resize called heightAt %d times, want 0", calls)
	}
}

// A lazy tree (heights from a function, read on demand) estimates the rows it has not read
// yet at the default height - the one it was last resized with, not the one it was made with.
func TestHeightTreeLazyResizeAdoptsNewDefaultHeight(t *testing.T) {
	// Rows 0..4 report a height; the rest report none (0) and fall back to the default.
	heightAt := func(i int) int {
		if i < 5 {
			return 2
		}
		return 0
	}
	tree := newHeightTree(10, 1, heightAt)
	tree.ensureIndex(2) // rows 0..2 read: 6 cells
	if got, want := tree.totalHeight(), 6+7*1; got != want {
		t.Fatalf("total before resize = %d, want %d", got, want)
	}

	tree.resize(20, 4)
	if got, want := tree.totalHeight(), 6+17*4; got != want {
		t.Fatalf("total after resize(20, 4) = %d, want %d: unread rows must be estimated at the new default", got, want)
	}
	// Rows read from now on that report no height of their own take the new default too.
	if got := tree.rowHeight(7); got != 4 {
		t.Fatalf("row 7 (no height of its own) = %d cells, want the new default 4", got)
	}
	if got, want := tree.offsetOf(8), 5*2+3*4; got != want {
		t.Fatalf("offsetOf(8) = %d, want %d", got, want)
	}
	// Everything read: the total is exact, and equal to a tree built with the new default.
	tree.ensureIndex(19)
	fresh := newHeightTree(20, 4, heightAt)
	fresh.ensureIndex(19)
	if tree.totalHeight() != fresh.totalHeight() || tree.totalHeight() != 5*2+15*4 {
		t.Fatalf("total = %d, a tree built with the new default has %d, want %d", tree.totalHeight(), fresh.totalHeight(), 5*2+15*4)
	}

	// Shrinking below what was read and changing the default again.
	tree.resize(3, 9)
	if got := tree.totalHeight(); got != 6 {
		t.Fatalf("total after shrinking to the 3 read rows = %d, want 6", got)
	}
	tree.resize(6, 9)
	if got, want := tree.totalHeight(), 6+3*9; got != want {
		t.Fatalf("total after growing again with default 9 = %d, want %d", got, want)
	}
	// A default that is not positive is taken as 1, as everywhere else.
	tree.resize(6, 0)
	if got, want := tree.totalHeight(), 6+3*1; got != want {
		t.Fatalf("total with default 0 = %d, want %d", got, want)
	}
}

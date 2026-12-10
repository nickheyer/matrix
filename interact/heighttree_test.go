package interact

import (
	"math/rand"
	"testing"
)

func checkHeightTree(t *testing.T, ht *HeightTree, want []int) {
	t.Helper()
	if ht.Len() != len(want) {
		t.Fatalf("size mismatch: n=%d want %d", ht.Len(), len(want))
	}
	if !ht.IsLazy() {
		prevIdx := -1
		for _, e := range ht.sparse {
			if e.Idx <= prevIdx || e.Idx >= ht.n {
				t.Fatalf("sparse entry out of order or bounds: idx=%d prev=%d n=%d", e.Idx, prevIdx, ht.n)
			}
			if e.H <= 0 || e.H == ht.est {
				t.Fatalf("sparse entry at %d has invalid/default height %d (est=%d)", e.Idx, e.H, ht.est)
			}
			prevIdx = e.Idx
		}
	}
	sum := 0
	for i, h := range want {
		if ht.RowHeight(i) != h {
			t.Fatalf("row %d height %d want %d", i, ht.RowHeight(i), h)
		}
		if got := ht.OffsetOf(i); got != sum {
			t.Fatalf("OffsetOf(%d)=%d want %d", i, got, sum)
		}
		for y := sum; y < sum+h; y++ {
			if idx, top := ht.IndexAtOffset(y); idx != i || top != sum {
				t.Fatalf("IndexAtOffset(%d)=(%d,%d) want (%d,%d)", y, idx, top, i, sum)
			}
		}
		sum += h
	}
	if ht.IsLazy() && (len(ht.heights) != ht.measured || len(ht.bit) != ht.measured+1 || ht.measured != len(want)) {
		t.Fatalf("lazy Fenwick size mismatch: measured=%d heights=%d bit=%d want=%d", ht.measured, len(ht.heights), len(ht.bit), len(want))
	}
	if ht.TotalHeight() != sum || ht.OffsetOf(len(want)) != sum {
		t.Fatalf("total=%d want %d", ht.TotalHeight(), sum)
	}
}

func TestHeightTreeEdgeAndSparseResize(t *testing.T) {
	var nilHT *HeightTree
	if nilHT.Len() != 0 || nilHT.TotalHeight() != 0 || nilHT.RowHeight(0) != 1 || nilHT.SetHeight(0, 3) || nilHT.OffsetOf(1) != 0 {
		t.Fatal("nil HeightTree invariants failed")
	}
	if idx, off := nilHT.IndexAtOffset(10); idx != 0 || off != 0 {
		t.Fatalf("nil HeightTree IndexAtOffset = (%d,%d)", idx, off)
	}

	ht := NewHeightTree(4, 0, nil)
	if ht.SetHeight(-1, 2) || !ht.SetHeight(1, 3) || ht.SetHeight(1, 3) || !ht.SetHeight(1, 0) {
		t.Fatal("HeightTree.SetHeight edge cases failed")
	}
	if ht.OffsetOf(0) != 0 || ht.OffsetOf(99) != ht.TotalHeight() {
		t.Fatal("HeightTree.OffsetOf bounds failed")
	}
	if idx, _ := ht.IndexAtOffset(0); idx != 0 {
		t.Fatalf("IndexAtOffset(0) = %d", idx)
	}
	if idx, _ := ht.IndexAtOffset(999); idx != 3 {
		t.Fatalf("IndexAtOffset(999) = %d", idx)
	}

	rng := rand.New(rand.NewSource(1))
	ht = NewHeightTree(0, 1, nil)
	var want []int
	for step := 0; step < 300; step++ {
		switch rng.Intn(3) {
		case 0:
			n := len(want) + rng.Intn(40)
			ht.Resize(n, 2)
			for len(want) < n {
				want = append(want, 2)
			}
		case 1:
			n := rng.Intn(len(want) + 1)
			ht.Resize(n, 2)
			want = want[:n]
		default:
			for k := 0; k < 5 && len(want) > 0; k++ {
				i, h := rng.Intn(len(want)), 1+rng.Intn(6)
				ht.SetHeight(i, h)
				want[i] = h
			}
		}
		checkHeightTree(t, ht, want)
	}

	snap := ht.SparseSnapshot()
	rebuilt := NewHeightTree(len(want), 2, nil)
	rebuilt.RestoreSparse(len(want), snap)
	checkHeightTree(t, rebuilt, want)

	slots := []HeightSlot{{Idx: 0, H: 4}, {Idx: 2, H: 5}}
	synced := NewHeightTree(5, 2, nil)
	synced.SyncSparse(5, slots)
	checkHeightTree(t, synced, []int{4, 2, 5, 2, 2})
}

func TestHeightTreeLazyCallback(t *testing.T) {
	calls := 0
	ht := NewHeightTree(100, 1, func(i int) int {
		calls++
		if i%3 == 0 {
			return 3
		}
		return 1
	})
	if !ht.IsLazy() {
		t.Fatal("expected lazy HeightTree")
	}
	if got := ht.OffsetOf(4); got != 8 {
		t.Fatalf("OffsetOf(4) = %d, want 8", got)
	}
	if calls > 10 {
		t.Fatalf("expected lazy evaluation without measuring all 100 rows, got %d calls", calls)
	}
	if idx, top := ht.IndexAtOffset(4); idx != 2 || top != 4 {
		t.Fatalf("IndexAtOffset(4) = (%d, %d), want (2, 4)", idx, top)
	}
	if idx, top := ht.IndexAtOffset(5); idx != 3 || top != 5 {
		t.Fatalf("IndexAtOffset(5) = (%d, %d), want (3, 5)", idx, top)
	}
	ht.Resize(3, 1)
	if ht.Len() != 3 || ht.TotalHeight() != 5 {
		t.Fatalf("after Resize(3): len=%d total=%d", ht.Len(), ht.TotalHeight())
	}
}

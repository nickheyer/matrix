package interact

import (
	"slices"
)

// SparseEntry records a single row whose measured height differs from the tree's estimate.
type SparseEntry struct {
	Idx int // 0-based row index, strictly increasing within HeightTree.sparse
	H   int // measured height in cells (> 0, != est)
}

// HeightSlot carries a row index and measured height for bulk sparse rebuilds.
type HeightSlot struct {
	Idx int
	H   int
}

// HeightTree stores per-row heights for O(log N) prefix-sum offset queries and
// row lookups.
//
// In auto-measured mode (heightAt == nil) it stores only rows whose height
// differs from the default estimate (sparse prefix sums), using O(1) memory on
// mount and O(1) time to append rows even at 1,000,000+ rows.
//
// In callback mode (heightAt != nil) it caches queried row heights and Fenwick
// tree sums lazily up to the furthest accessed row or offset.
type HeightTree struct {
	n   int
	est int

	// Sparse mode (heightAt == nil): rows not in sparse have height est.
	sparse      []SparseEntry
	prefixDelta []int // len == len(sparse)+1; prefixDelta[k] = sum_{j<k} (sparse[j].H - est)
	prefixDirty bool
	deltaSum    int

	// Lazy callback mode (heightAt != nil): heights[0..measured-1] and bit[0..measured].
	heightAt      func(int) int
	measured      int
	measuredTotal int
	heights       []int
	bit           []int
}

// NewHeightTree builds a [HeightTree] for n rows with fallback estimate defaultHeight.
func NewHeightTree(n, defaultHeight int, heightAt func(int) int) *HeightTree {
	if n < 0 {
		n = 0
	}
	if defaultHeight <= 0 {
		defaultHeight = 1
	}
	if heightAt != nil {
		return &HeightTree{
			n:        n,
			est:      defaultHeight,
			heightAt: heightAt,
			bit:      []int{0},
		}
	}
	return &HeightTree{
		n:   n,
		est: defaultHeight,
	}
}

// IsLazy reports whether t uses a lazy measurement callback.
func (t *HeightTree) IsLazy() bool {
	return t != nil && t.heightAt != nil
}

// Len returns the number of rows tracked by t.
func (t *HeightTree) Len() int {
	if t == nil {
		return 0
	}
	return t.n
}

// SetHeightAt updates the lazy height callback when non-nil.
func (t *HeightTree) SetHeightAt(fn func(int) int) {
	if t != nil && fn != nil {
		t.heightAt = fn
	}
}

// TotalHeight returns the sum of all row heights in cells.
func (t *HeightTree) TotalHeight() int {
	if t == nil {
		return 0
	}
	if t.heightAt != nil {
		return t.measuredTotal + (t.n-t.measured)*t.est
	}
	return t.n*t.est + t.deltaSum
}

// RowHeight returns the height in cells of row i.
func (t *HeightTree) RowHeight(i int) int {
	if t == nil || i < 0 || i >= t.n {
		return 1
	}
	if t.heightAt != nil {
		t.ensureIndex(i)
		return t.heights[i]
	}
	if p, ok := t.sparseSearch(i); ok {
		return t.sparse[p].H
	}
	return t.est
}

// SetHeight updates row i's height and reports whether the height changed.
func (t *HeightTree) SetHeight(i, h int) bool {
	if t == nil || i < 0 || i >= t.n {
		return false
	}
	if h <= 0 {
		h = 1
	}
	if t.heightAt != nil {
		t.ensureIndex(i)
		delta := h - t.heights[i]
		if delta == 0 {
			return false
		}
		t.heights[i] = h
		t.measuredTotal += delta
		for idx := i + 1; idx <= t.measured; idx += idx & -idx {
			t.bit[idx] += delta
		}
		return true
	}

	p, found := t.sparseSearch(i)
	if found {
		prev := t.sparse[p].H
		if prev == h {
			return false
		}
		t.deltaSum += h - prev
		if h == t.est {
			t.sparse = slices.Delete(t.sparse, p, p+1)
		} else {
			t.sparse[p].H = h
		}
		t.prefixDirty = true
		return true
	}
	if h == t.est {
		return false
	}
	t.sparse = slices.Insert(t.sparse, p, SparseEntry{Idx: i, H: h})
	t.deltaSum += h - t.est
	t.prefixDirty = true
	return true
}

// Resize changes the row count to n, preserving the heights of remaining rows.
func (t *HeightTree) Resize(n, defaultHeight int) {
	if t == nil {
		return
	}
	n = max(0, n)
	if defaultHeight <= 0 {
		defaultHeight = 1
	}
	if t.heightAt != nil {
		if n < t.measured {
			t.heights = t.heights[:n]
			t.bit = t.bit[:n+1]
			t.measured = n
			t.measuredTotal = t.bitPrefix(n)
		}
		t.est = defaultHeight
		t.n = n
		return
	}

	if t.n == 0 && len(t.sparse) == 0 {
		t.est = defaultHeight
		t.n = n
		return
	}
	if n >= t.n {
		if defaultHeight != t.est {
			for i := t.n; i < n; i++ {
				t.sparse = append(t.sparse, SparseEntry{Idx: i, H: defaultHeight})
			}
			t.deltaSum += (n - t.n) * (defaultHeight - t.est)
			t.prefixDirty = true
		}
		t.n = n
		return
	}
	cut, _ := t.sparseSearch(n)
	if cut < len(t.sparse) {
		for j := cut; j < len(t.sparse); j++ {
			t.deltaSum -= t.sparse[j].H - t.est
		}
		t.sparse = t.sparse[:cut]
		t.prefixDirty = true
	}
	t.n = n
}

// OffsetOf returns the sum of heights of rows [0..i).
func (t *HeightTree) OffsetOf(i int) int {
	if t == nil || i <= 0 {
		return 0
	}
	if i >= t.n {
		return t.TotalHeight()
	}
	if t.heightAt != nil {
		t.ensureIndex(i - 1)
		return t.bitPrefix(i)
	}
	t.ensurePrefix()
	p, _ := t.sparseSearch(i)
	return i*t.est + t.prefixDelta[p]
}

// IndexAtOffset finds the largest row index whose top offset <= y, returning (idx, rowTop).
func (t *HeightTree) IndexAtOffset(y int) (int, int) {
	if t == nil || t.n == 0 || y <= 0 {
		return 0, 0
	}
	if t.heightAt != nil {
		t.ensureOffset(y)
		if y >= t.measuredTotal {
			last := t.n - 1
			return last, t.measuredTotal - t.heights[last]
		}
		bitMask := 1
		for bitMask<<1 <= t.measured {
			bitMask <<= 1
		}
		pos := 0
		acc := 0
		for step := bitMask; step > 0; step >>= 1 {
			next := pos + step
			if next <= t.measured && acc+t.bit[next] <= y {
				pos = next
				acc += t.bit[next]
			}
		}
		if pos >= t.measured {
			pos = t.measured - 1
			acc = t.measuredTotal - t.heights[pos]
		}
		return pos, acc
	}

	total := t.n*t.est + t.deltaSum
	if y >= total {
		last := t.n - 1
		return last, total - t.RowHeight(last)
	}
	t.ensurePrefix()
	lo, hi := 0, len(t.sparse)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if t.sparse[m].Idx*t.est+t.prefixDelta[m] <= y {
			lo = m + 1
		} else {
			hi = m
		}
	}
	j := lo - 1
	if j < 0 {
		row := y / t.est
		return row, row * t.est
	}
	e := t.sparse[j]
	top := e.Idx*t.est + t.prefixDelta[j]
	end := top + e.H
	if y < end {
		return e.Idx, top
	}
	steps := (y - end) / t.est
	return e.Idx + 1 + steps, end + steps*t.est
}

// SparseSnapshot returns a copy of non-default sparse entries (nil for lazy trees).
func (t *HeightTree) SparseSnapshot() []SparseEntry {
	if t == nil || t.heightAt != nil || len(t.sparse) == 0 {
		return nil
	}
	cp := make([]SparseEntry, len(t.sparse))
	copy(cp, t.sparse)
	return cp
}

// SyncSparse rebuilds sparse entries and prefix sums directly from sorted slots in O(len(slots)).
func (t *HeightTree) SyncSparse(n int, slots []HeightSlot) {
	if t == nil || t.heightAt != nil {
		return
	}
	t.n = max(0, n)
	t.sparse = t.sparse[:0]
	for _, e := range slots {
		if e.Idx < 0 || e.Idx >= t.n {
			continue
		}
		h := max(1, e.H)
		if h != t.est {
			t.sparse = append(t.sparse, SparseEntry{Idx: e.Idx, H: h})
		}
	}
	t.prefixDirty = true
	t.ensurePrefix()
}

// RestoreSparse restores sparse entries from snap (previously captured with [HeightTree.SparseSnapshot]).
func (t *HeightTree) RestoreSparse(n int, snap []SparseEntry) {
	if t == nil || t.heightAt != nil {
		return
	}
	t.n = max(0, n)
	if cap(t.sparse) < len(snap) {
		t.sparse = make([]SparseEntry, len(snap))
	} else {
		t.sparse = t.sparse[:len(snap)]
	}
	copy(t.sparse, snap)
	t.prefixDirty = true
	t.ensurePrefix()
}

func (t *HeightTree) sparseSearch(i int) (int, bool) {
	lo, hi := 0, len(t.sparse)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if t.sparse[m].Idx < i {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo, lo < len(t.sparse) && t.sparse[lo].Idx == i
}

func (t *HeightTree) ensurePrefix() {
	need := len(t.sparse) + 1
	if !t.prefixDirty && len(t.prefixDelta) == need {
		return
	}
	if cap(t.prefixDelta) < need {
		t.prefixDelta = make([]int, need)
	} else {
		t.prefixDelta = t.prefixDelta[:need]
	}
	t.prefixDelta[0] = 0
	acc := 0
	for i, e := range t.sparse {
		acc += e.H - t.est
		t.prefixDelta[i+1] = acc
	}
	t.deltaSum = acc
	t.prefixDirty = false
}

func (t *HeightTree) bitPrefix(i int) int {
	sum := 0
	for idx := i; idx > 0; idx -= idx & -idx {
		sum += t.bit[idx]
	}
	return sum
}

func (t *HeightTree) ensureIndex(i int) {
	for t.measured <= i && t.measured < t.n {
		t.appendMeasured()
	}
}

func (t *HeightTree) ensureOffset(y int) {
	for t.measured < t.n && t.measuredTotal <= y {
		t.appendMeasured()
	}
}

func (t *HeightTree) appendMeasured() {
	h := t.est
	if v := t.heightAt(t.measured); v > 0 {
		h = v
	}
	j := t.measured + 1
	lo := j - (j & -j)
	t.heights = append(t.heights, h)
	t.bit = append(t.bit, h+t.bitPrefix(t.measured)-t.bitPrefix(lo))
	t.measuredTotal += h
	t.measured = j
}

package ui

import (
	"slices"
)

// sparseEntry records a single row whose measured height differs from the tree's estimate.
type sparseEntry struct {
	idx int // 0-based row index, strictly increasing within heightTree.sparse
	h   int // measured height in cells (> 0, != est)
}

// heightTree stores per-row heights for O(log N) prefix-sum offset queries and row lookups.
//
// In auto-measured mode (heightAt == nil) it stores only rows whose height differs from the
// default estimate (sparse prefix sums), using O(1) memory on mount and O(1) time to append
// rows even at 1,000,000+ rows.
//
// In callback mode (heightAt != nil) it caches queried row heights and Fenwick tree sums lazily
// up to the furthest accessed row/offset, avoiding calling heightAt across 1,000,000 rows on
// mount or tail appends.
type heightTree struct {
	n   int
	est int

	// Sparse mode (heightAt == nil): rows not in sparse have height est.
	sparse      []sparseEntry
	prefixDelta []int // len == len(sparse)+1; prefixDelta[k] = sum_{j<k} (sparse[j].h - est)
	prefixDirty bool
	deltaSum    int

	// Lazy callback mode (heightAt != nil): heights[0..measured-1] and bit[0..measured].
	heightAt      func(int) int
	measured      int
	measuredTotal int
	heights       []int
	bit           []int
}

func newHeightTree(n, defaultHeight int, heightAt func(int) int) *heightTree {
	if n < 0 {
		n = 0
	}
	if defaultHeight <= 0 {
		defaultHeight = 1
	}
	if heightAt != nil {
		return &heightTree{
			n:        n,
			est:      defaultHeight,
			heightAt: heightAt,
			bit:      []int{0},
		}
	}
	return &heightTree{
		n:   n,
		est: defaultHeight,
	}
}

func (t *heightTree) isLazy() bool {
	return t != nil && t.heightAt != nil
}

func (t *heightTree) setHeightAt(fn func(int) int) {
	if t != nil && fn != nil {
		t.heightAt = fn
	}
}

func (t *heightTree) totalHeight() int {
	if t == nil {
		return 0
	}
	if t.heightAt != nil {
		return t.measuredTotal + (t.n-t.measured)*t.est
	}
	return t.n*t.est + t.deltaSum
}

func (t *heightTree) rowHeight(i int) int {
	if t == nil || i < 0 || i >= t.n {
		return 1
	}
	if t.heightAt != nil {
		t.ensureIndex(i)
		return t.heights[i]
	}
	if p, ok := t.sparseSearch(i); ok {
		return t.sparse[p].h
	}
	return t.est
}

// setHeight updates row i's height and reports whether the height changed.
func (t *heightTree) setHeight(i, h int) bool {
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
		prev := t.sparse[p].h
		if prev == h {
			return false
		}
		t.deltaSum += h - prev
		if h == t.est {
			t.sparse = slices.Delete(t.sparse, p, p+1)
		} else {
			t.sparse[p].h = h
		}
		t.prefixDirty = true
		return true
	}
	if h == t.est {
		return false
	}
	t.sparse = slices.Insert(t.sparse, p, sparseEntry{idx: i, h: h})
	t.deltaSum += h - t.est
	t.prefixDirty = true
	return true
}

// resize changes the row count to n, preserving the heights of the rows that remain.
func (t *heightTree) resize(n, defaultHeight int) {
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
		// Rows not read yet are estimated at the default height, and rows whose heightAt
		// reports none take it when they are read: both from now on at the default asked for
		// here. Rows already read keep the height they were read with.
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
				t.sparse = append(t.sparse, sparseEntry{idx: i, h: defaultHeight})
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
			t.deltaSum -= t.sparse[j].h - t.est
		}
		t.sparse = t.sparse[:cut]
		t.prefixDirty = true
	}
	t.n = n
}

// offsetOf returns the sum of heights of rows [0..i).
func (t *heightTree) offsetOf(i int) int {
	if t == nil || i <= 0 {
		return 0
	}
	if i >= t.n {
		return t.totalHeight()
	}
	if t.heightAt != nil {
		t.ensureIndex(i - 1)
		return t.bitPrefix(i)
	}
	t.ensurePrefix()
	p, _ := t.sparseSearch(i)
	return i*t.est + t.prefixDelta[p]
}

// indexAtOffset finds the largest row index whose top offset <= y, returning (idx, rowTop).
func (t *heightTree) indexAtOffset(y int) (int, int) {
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
		return last, total - t.rowHeight(last)
	}
	t.ensurePrefix()
	lo, hi := 0, len(t.sparse)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if t.sparse[m].idx*t.est+t.prefixDelta[m] <= y {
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
	top := e.idx*t.est + t.prefixDelta[j]
	end := top + e.h
	if y < end {
		return e.idx, top
	}
	steps := (y - end) / t.est
	return e.idx + 1 + steps, end + steps*t.est
}

// sparseSearch returns the position in t.sparse of the first entry with idx >= i, and whether
// that entry has idx == i.
func (t *heightTree) sparseSearch(i int) (int, bool) {
	lo, hi := 0, len(t.sparse)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if t.sparse[m].idx < i {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo, lo < len(t.sparse) && t.sparse[lo].idx == i
}

func (t *heightTree) ensurePrefix() {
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
		acc += e.h - t.est
		t.prefixDelta[i+1] = acc
	}
	t.deltaSum = acc
	t.prefixDirty = false
}

// syncSparse rebuilds the sparse entries and prefix sums directly from slots (sorted by row)
// in one O(len(slots)) pass.
func (t *heightTree) syncSparse(n int, slots []*vlHeight) {
	if t == nil || t.heightAt != nil {
		return
	}
	t.n = max(0, n)
	t.sparse = t.sparse[:0]
	for _, e := range slots {
		if e.idx < 0 || e.idx >= t.n {
			continue
		}
		h := max(1, e.h)
		if h != t.est {
			t.sparse = append(t.sparse, sparseEntry{idx: e.idx, h: h})
		}
	}
	t.prefixDirty = true
	t.ensurePrefix()
}

func (t *heightTree) restoreSparse(n int, snap []sparseEntry) {
	if t == nil || t.heightAt != nil {
		return
	}
	t.n = max(0, n)
	if cap(t.sparse) < len(snap) {
		t.sparse = make([]sparseEntry, len(snap))
	} else {
		t.sparse = t.sparse[:len(snap)]
	}
	copy(t.sparse, snap)
	t.prefixDirty = true
	t.ensurePrefix()
}

func (t *heightTree) bitPrefix(i int) int {
	sum := 0
	for idx := i; idx > 0; idx -= idx & -idx {
		sum += t.bit[idx]
	}
	return sum
}

func (t *heightTree) ensureIndex(i int) {
	for t.measured <= i && t.measured < t.n {
		t.appendMeasured()
	}
}

func (t *heightTree) ensureOffset(y int) {
	for t.measured < t.n && t.measuredTotal <= y {
		t.appendMeasured()
	}
}

func (t *heightTree) appendMeasured() {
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

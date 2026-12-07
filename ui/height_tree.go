package ui

// heightTree is a Binary Indexed Tree (Fenwick tree) storing per-row heights for O(log N)
// prefix-sum offset queries and O(log N) binary-lifting row lookup from a scroll Y offset.
type heightTree struct {
	n       int
	heights []int // 0-based individual row heights
	bit     []int // 1-based Fenwick tree sums
	total   int
}

func newHeightTree(n, defaultHeight int, heightAt func(int) int) *heightTree {
	if n < 0 {
		n = 0
	}
	if defaultHeight <= 0 {
		defaultHeight = 1
	}
	t := &heightTree{
		n:       n,
		heights: make([]int, n),
		bit:     make([]int, n+1),
	}
	for i := 0; i < n; i++ {
		h := defaultHeight
		if heightAt != nil {
			if v := heightAt(i); v > 0 {
				h = v
			}
		}
		t.heights[i] = h
		t.bit[i+1] += h
		t.total += h
		if p := (i + 1) + ((i + 1) & -(i + 1)); p <= n {
			t.bit[p] += t.bit[i+1]
		}
	}
	return t
}

func (t *heightTree) totalHeight() int {
	if t == nil {
		return 0
	}
	return t.total
}

func (t *heightTree) rowHeight(i int) int {
	if t == nil || i < 0 || i >= t.n {
		return 1
	}
	return t.heights[i]
}

// setHeight updates row i's height in O(log N) and returns true if the height changed.
func (t *heightTree) setHeight(i, h int) bool {
	if t == nil || i < 0 || i >= t.n {
		return false
	}
	if h <= 0 {
		h = 1
	}
	delta := h - t.heights[i]
	if delta == 0 {
		return false
	}
	t.heights[i] = h
	t.total += delta
	for idx := i + 1; idx <= t.n; idx += idx & -idx {
		t.bit[idx] += delta
	}
	return true
}

// offsetOf returns the sum of heights of rows [0..i) in O(log N).
func (t *heightTree) offsetOf(i int) int {
	if t == nil || i <= 0 {
		return 0
	}
	if i >= t.n {
		return t.total
	}
	sum := 0
	for idx := i; idx > 0; idx -= idx & -idx {
		sum += t.bit[idx]
	}
	return sum
}

// indexAtOffset finds the largest row index whose top offset <= y, returning (idx, rowTop) in O(log N).
func (t *heightTree) indexAtOffset(y int) (int, int) {
	if t == nil || t.n == 0 {
		return 0, 0
	}
	if y <= 0 {
		return 0, 0
	}
	if y >= t.total {
		last := t.n - 1
		return last, t.total - t.heights[last]
	}

	// Highest power of two <= t.n
	bitMask := 1
	for bitMask<<1 <= t.n {
		bitMask <<= 1
	}
	pos := 0
	acc := 0
	for step := bitMask; step > 0; step >>= 1 {
		next := pos + step
		if next <= t.n && acc+t.bit[next] <= y {
			pos = next
			acc += t.bit[next]
		}
	}
	if pos >= t.n {
		pos = t.n - 1
		acc = t.total - t.heights[pos]
	}
	return pos, acc
}

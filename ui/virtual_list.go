package ui

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// VirtualListProps configures an O(viewport) virtualized list capable of 1,000,000+ rows at 60fps.
// Supports both uniform fixed-height rows (RowHeight) and O(log N) variable-height rows
// via RowHeightAt or automatic post-layout measurement (VariableHeight).
type VirtualListProps struct {
	ItemCount int
	// ItemKey optionally names the item at index: unique among the items, and the same for as
	// long as the item exists. With it the list follows items rather than indexes when items are
	// inserted, removed or reordered: the row at the top of the viewport (and the offset into it)
	// stays where it is on screen, also when the list is scrolled to its start; each row node
	// (and any state inside it) stays with its item; and in VariableHeight mode measured heights
	// are remembered per key and applied wherever the item is now, so no row is laid out with
	// another item's height. Up to 4096 heights are remembered; past that the least recently
	// shown half is forgotten. A render costs O(rendered rows) key lookups, plus O(remembered
	// heights) when ItemCount changes or the top row's item does. Selected, OnSelect and
	// OnActivate remain indexes.
	ItemKey        func(index int) string
	RowHeight      int                 // Default / estimated height per row in cells (default 1)
	RowHeightAt    func(index int) int // Optional variable row height callback (O(log N) Fenwick tree)
	VariableHeight bool                // Measure dynamic row heights automatically via OnLayout
	HeightVersion  int                 // Bump to rebuild cached heights when RowHeightAt values change
	Overscan       int                 // Extra rows rendered outside viewport in variable-height mode (default 2)
	Selected       int
	FocusID        string
	AutoFocus      bool
	ShowScroll     bool
	TestID         string
	Style          style.Style
	RenderRow      func(index int, selected bool) matrix.Node
	OnSelect       func(index int)
	OnActivate     func(index int)
}

// VirtualList renders only the visible slice of items + scrollbar, achieving O(viewport) performance
// for both fixed-height and variable-height lists.
func VirtualList(props VirtualListProps) matrix.Node {
	return matrix.FC(virtualListComponent, props)
}

type vlTreeCache struct {
	tree    *heightTree
	count   int
	estH    int
	version int
	hasFn   bool
	keyed   bool
}

// vlKeyedMaxHeights is how many measured heights a keyed VariableHeight VirtualList remembers.
// A render that finds more forgets the least recently shown ones down to half of that (the
// policy of the renderer's tint cache), and the rows they were applied to go back to the height
// estimate until they are shown and measured again.
const vlKeyedMaxHeights = 4096

// vlKeyed is the state of a VirtualList or VirtualTable whose rows are named (ItemKey, RowKey).
type vlKeyed struct {
	// The keys of the rows the last render built (indexes winStart, winStart+1, ...) and the
	// row count it saw: the next render finds where those rows went by their keys.
	winKeys   []string
	winStart  int
	count     int
	maxScroll int // the largest scroll offset the last render allowed

	// VariableHeight lists only. heights remembers measured heights by key; slots lists, by row,
	// the entries whose height is applied to a row of the height tree: a row none of them is
	// applied to is at the estimate.
	heights map[string]*vlHeight
	slots   []*vlHeight
	frame   uint64 // render counter, for recency
	gen     uint64 // bumped when rows change index: measurements made for older renders are dropped

	moves       []vlMove // scratch for relocate
	undoSeq     uint64
	undoBuf     vlUndo
	pendingUndo *vlUndo // rollback log while an uncommitted render mutated htree/slots/heights
}

// vlHeight is a remembered row height.
type vlHeight struct {
	key     string
	h       int    // measured height in cells
	idx     int    // height-tree row the height is applied to, or -1
	seen    uint64 // last render that showed the row
	undoSeq uint64 // render pass that last logged this entry in vlUndo
}

type vlHeightChange struct {
	idx   int
	prevH int
}

type vlEntryUndo struct {
	e        *vlHeight
	prevIdx  int
	prevSeen uint64
}

// vlUndo logs in-place render mutations on htree, slots and heights so an aborted or preempted
// render can roll them back in O(touched) without cloning a million-row heightTree.
type vlUndo struct {
	tree          *heightTree
	seq           uint64
	prevN         int
	newN          int
	prevEst       int
	resized       bool
	slotsSaved    bool
	hasSparseSnap bool
	prevTreeN     int
	prevSparse    []sparseEntry
	preSets       []vlHeightChange
	postSets      []vlHeightChange
	entries       []vlEntryUndo
	deleted       []*vlHeight
	prevSlots     []*vlHeight
}

func (u *vlUndo) clear() {
	u.tree = nil
	u.prevN = 0
	u.newN = 0
	u.prevEst = 0
	u.resized = false
	u.slotsSaved = false
	u.hasSparseSnap = false
	u.prevTreeN = 0
	u.prevSparse = u.prevSparse[:0]
	clear(u.entries)
	u.entries = u.entries[:0]
	clear(u.deleted)
	u.deleted = u.deleted[:0]
	clear(u.prevSlots)
	u.prevSlots = u.prevSlots[:0]
	u.preSets = u.preSets[:0]
	u.postSets = u.postSets[:0]
}

func (u *vlUndo) hasChanges() bool {
	return u.resized || u.slotsSaved || u.hasSparseSnap || len(u.preSets) > 0 || len(u.postSets) > 0 || len(u.entries) > 0 || len(u.deleted) > 0
}

// captureSparse snapshots t.sparse before any heightTree mutations when t is in sparse mode
// and no individual preSets/postSets/resize entries have been recorded yet.
func (u *vlUndo) captureSparse(t *heightTree) bool {
	if u == nil || t == nil || t.isLazy() {
		return false
	}
	if u.hasSparseSnap {
		return true
	}
	if u.resized || len(u.preSets) > 0 || len(u.postSets) > 0 {
		return false
	}
	u.hasSparseSnap = true
	u.prevTreeN = t.n
	u.prevSparse = append(u.prevSparse[:0], t.sparse...)
	return true
}

func (u *vlUndo) saveSlots(slots []*vlHeight) {
	if u == nil || u.slotsSaved {
		return
	}
	u.slotsSaved = true
	u.prevSlots = append(u.prevSlots[:0], slots...)
}

func (u *vlUndo) recordEntry(e *vlHeight) {
	if u == nil || e == nil || e.undoSeq == u.seq {
		return
	}
	e.undoSeq = u.seq
	u.entries = append(u.entries, vlEntryUndo{e: e, prevIdx: e.idx, prevSeen: e.seen})
}

func (u *vlUndo) recordDelete(e *vlHeight) {
	if u == nil || e == nil {
		return
	}
	u.deleted = append(u.deleted, e)
}

func (u *vlUndo) setHeight(t *heightTree, i, h int, pre bool) bool {
	if u == nil || u.hasSparseSnap {
		return t.setHeight(i, h)
	}
	prevH := t.rowHeight(i)
	if !t.setHeight(i, h) {
		return false
	}
	if pre {
		u.preSets = append(u.preSets, vlHeightChange{idx: i, prevH: prevH})
	} else {
		u.postSets = append(u.postSets, vlHeightChange{idx: i, prevH: prevH})
	}
	return true
}

func (u *vlUndo) resize(t *heightTree, n, est int) {
	targetN := max(0, n)
	if u != nil && !u.hasSparseSnap && t != nil && t.n != targetN {
		if targetN < t.n && u.captureSparse(t) {
			t.resize(n, est)
			return
		}
		if !u.resized {
			u.resized = true
			u.prevN = t.n
			u.newN = targetN
			u.prevEst = est
		}
	}
	t.resize(n, est)
}

type vlMove struct {
	e        *vlHeight
	from, to int
}

func newVLKeyed() *vlKeyed {
	return &vlKeyed{heights: map[string]*vlHeight{}}
}

func (k *vlKeyed) beginUndo(t *heightTree) *vlUndo {
	k.undoSeq++
	if k.undoSeq == 0 {
		k.undoSeq = 1
		for _, e := range k.heights {
			e.undoSeq = 0
		}
	}
	u := &k.undoBuf
	u.clear()
	u.tree = t
	u.seq = k.undoSeq
	return u
}

func (k *vlKeyed) rollback() {
	u := k.pendingUndo
	if u == nil {
		return
	}
	t := u.tree
	if t != nil {
		if u.hasSparseSnap {
			t.restoreSparse(u.prevTreeN, u.prevSparse)
		} else {
			for i := len(u.postSets) - 1; i >= 0; i-- {
				c := u.postSets[i]
				t.setHeight(c.idx, c.prevH)
			}
			if u.resized {
				t.resize(u.prevN, u.prevEst)
			}
			for i := len(u.preSets) - 1; i >= 0; i-- {
				c := u.preSets[i]
				t.setHeight(c.idx, c.prevH)
			}
		}
	}
	for _, e := range u.deleted {
		k.heights[e.key] = e
	}
	for _, eu := range u.entries {
		eu.e.idx = eu.prevIdx
		eu.e.seen = eu.prevSeen
	}
	if u.slotsSaved {
		k.slots = append(k.slots[:0], u.prevSlots...)
	}
	u.clear()
	k.pendingUndo = nil
}

type vlTreeResizeUndo struct {
	tree    *heightTree
	prevN   int
	newN    int
	prevEst int
	tail    []sparseEntry
}

func newVLTreeResizeUndo(t *heightTree, newN, prevEst int) *vlTreeResizeUndo {
	u := &vlTreeResizeUndo{
		tree:    t,
		prevN:   t.n,
		newN:    newN,
		prevEst: prevEst,
	}
	if newN < t.n && !t.isLazy() {
		cut, _ := t.sparseSearch(newN)
		if cut < len(t.sparse) {
			u.tail = slices.Clone(t.sparse[cut:])
		}
	}
	return u
}

func (u *vlTreeResizeUndo) rollback() {
	if u == nil || u.tree == nil {
		return
	}
	t := u.tree
	if u.prevN < u.newN {
		t.resize(u.prevN, u.prevEst)
	} else if u.prevN > u.newN {
		if t.isLazy() {
			t.n = u.prevN
			return
		}
		t.n = u.prevN
		if len(u.tail) > 0 {
			t.sparse = append(t.sparse, u.tail...)
			t.prefixDirty = true
			t.ensurePrefix()
		}
	}
}

func vlByRow(a, b *vlHeight) int { return cmp.Compare(a.idx, b.idx) }

// slotOf returns the position in slots of the entry applied to row i, and whether there is one
// (else the position it would take).
func (k *vlKeyed) slotOf(i int) (int, bool) {
	lo, hi := 0, len(k.slots)
	for lo < hi {
		if m := int(uint(lo+hi) >> 1); k.slots[m].idx < i {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo, lo < len(k.slots) && k.slots[lo].idx == i
}

// vlShifts returns the index shifts to try, in this order, when looking for where an item went:
// first, the change in item count d, and no shift, without repeats.
func vlShifts(first, d int) []int {
	shifts := []int{first}
	if d != first {
		shifts = append(shifts, d)
	}
	if first != 0 && d != 0 {
		shifts = append(shifts, 0)
	}
	return shifts
}

// vlKeyIs reports whether index i of n items is the item named key.
func vlKeyIs(keyAt func(int) string, n, i int, key string) bool {
	return i >= 0 && i < n && keyAt(i) == key
}

// vlLocate returns the index the item named key, which was at index was, is at now (of n items),
// trying was shifted by each of shifts, or -1 if it is at none of them.
func vlLocate(keyAt func(int) string, n int, key string, was int, shifts []int) int {
	for _, s := range shifts {
		if vlKeyIs(keyAt, n, was+s, key) {
			return was + s
		}
	}
	return -1
}

// anchor finds a row of the previous render among the n items there are now, to keep it where
// it was on screen: the row that was at the top of the viewport (index top) if it is where a
// uniform shift by the change in item count, or no shift, puts it, or within one rendered window
// of rows of either together with the row after it; otherwise (it was removed, or moved on its
// own) the nearest row of the previous render below, then above, it that is where a uniform
// shift puts it. It returns the row's previous and current index.
func (k *vlKeyed) anchor(keyAt func(int) string, n, top int) (was, now int, ok bool) {
	end := k.winStart + len(k.winKeys)
	if top < k.winStart || top >= end {
		return 0, 0, false
	}
	d := n - k.count
	shifts := vlShifts(d, d)
	key := k.winKeys[top-k.winStart]
	if i := vlLocate(keyAt, n, key, top, shifts); i >= 0 {
		return top, i, true
	}
search:
	for r := 1; r <= len(k.winKeys); r++ {
		for _, i := range [4]int{top + d - r, top + d + r, top - r, top + r} {
			if !vlKeyIs(keyAt, n, i, key) {
				continue
			}
			if top+1 == end || vlKeyIs(keyAt, n, i+1, k.winKeys[top+1-k.winStart]) {
				return top, i, true
			}
			break search // it moved without the row below it
		}
	}
	for c := top + 1; c < end; c++ {
		if i := vlLocate(keyAt, n, k.winKeys[c-k.winStart], c, shifts); i >= 0 {
			return c, i, true
		}
	}
	for c := top - 1; c >= k.winStart; c-- {
		if i := vlLocate(keyAt, n, k.winKeys[c-k.winStart], c, shifts); i >= 0 {
			return c, i, true
		}
	}
	return 0, 0, false
}

// relocate moves every remembered height that is applied to a row of t to the index its item
// is at now (looked for at its previous index shifted by each of shifts, in order), puts the
// rows whose item is not found back to the estimate, and resizes t to n rows. It costs
// O(remembered) key lookups and one O(log N) tree update per row whose height changes.
func (k *vlKeyed) relocate(t *heightTree, keyAt func(int) string, n, est int, shifts []int) {
	k.relocateAt(t, keyAt, n, est, shifts, nil)
	k.gen++
}

func (k *vlKeyed) relocateAt(t *heightTree, keyAt func(int) string, n, est int, shifts []int, u *vlUndo) {
	moves := k.moves[:0]
	for _, e := range k.slots {
		if to := vlLocate(keyAt, n, e.key, e.idx, shifts); to != e.idx {
			u.recordEntry(e)
			moves = append(moves, vlMove{e: e, from: e.idx, to: to})
			e.idx = to
		}
	}
	if len(moves) > 0 {
		u.saveSlots(k.slots)
		k.slots = slices.DeleteFunc(k.slots, func(e *vlHeight) bool { return e.idx < 0 })
		if !slices.IsSortedFunc(k.slots, vlByRow) { // items were reordered, not only shifted
			slices.SortFunc(k.slots, vlByRow)
		}
		if t != nil && !t.isLazy() && u.captureSparse(t) {
			t.syncSparse(n, k.slots)
			clear(moves)
			k.moves = moves[:0]
			return
		}
		// A row left by its height takes the height that moved in, if any, else the estimate;
		// rows past the new end are dropped by resize, rows past the old end are added by it.
		// moves are in row order (slots was), so one pass over slots finds what moved in.
		j := 0
		for _, m := range moves {
			if m.from >= n {
				break
			}
			for j < len(k.slots) && k.slots[j].idx < m.from {
				j++
			}
			h := est
			if j < len(k.slots) && k.slots[j].idx == m.from {
				h = k.slots[j].h
			}
			u.setHeight(t, m.from, h, true)
		}
	}
	u.resize(t, n, est)
	for _, m := range moves {
		if m.to >= 0 {
			u.setHeight(t, m.to, m.e.h, false)
		}
	}
	clear(moves)
	k.moves = moves[:0]
}

// place applies e's height to row i of t, taking it off the row it was applied to before and
// taking row i from the entry that held it. It reports whether a row height changed.
func (k *vlKeyed) place(t *heightTree, e *vlHeight, i, est int) bool {
	return k.placeAt(t, e, i, est, nil)
}

func (k *vlKeyed) placeAt(t *heightTree, e *vlHeight, i, est int, u *vlUndo) bool {
	changed := false
	if e.idx != i {
		u.saveSlots(k.slots)
		u.recordEntry(e)
		if p, ok := k.slotOf(e.idx); ok && k.slots[p] == e {
			k.slots = slices.Delete(k.slots, p, p+1)
			changed = u.setHeight(t, e.idx, est, false)
		}
		if p, ok := k.slotOf(i); ok {
			u.recordEntry(k.slots[p])
			k.slots[p].idx = -1
			k.slots[p] = e
		} else {
			k.slots = slices.Insert(k.slots, p, e)
		}
		e.idx = i
	}
	return u.setHeight(t, i, e.h, false) || changed
}

// measured remembers that the row at index i, the item named key, was laid out h cells tall
// and applies that height to t. It reports whether a row height changed.
func (k *vlKeyed) measured(t *heightTree, key string, i, h, est int) bool {
	e := k.heights[key]
	if e == nil {
		e = &vlHeight{key: key, idx: -1}
		k.heights[key] = e
	}
	e.h, e.seen = h, k.frame
	return k.place(t, e, i, est)
}

// applyWindow gives rows [start, end) of t the heights remembered for their items and marks
// them shown; a row whose remembered height belongs to an item that is no longer there goes
// back to the estimate. Only the first of several rows with the same key gets its height. It
// reports whether a row height changed.
func (k *vlKeyed) applyWindow(t *heightTree, keyAt func(int) string, start, end, est int) bool {
	return k.applyWindowAt(t, keyAt, start, end, est, k.frame, nil)
}

func (k *vlKeyed) applyWindowAt(t *heightTree, keyAt func(int) string, start, end, est int, frame uint64, u *vlUndo) bool {
	changed := false
	for i := start; i < end; i++ {
		if e := k.heights[keyAt(i)]; e != nil {
			if e.seen == frame && e.idx >= start && e.idx < i {
				continue // a duplicate key: this render already placed the height above
			}
			u.recordEntry(e)
			e.seen = frame
			changed = k.placeAt(t, e, i, est, u) || changed
		} else if p, ok := k.slotOf(i); ok {
			u.saveSlots(k.slots)
			u.recordEntry(k.slots[p])
			k.slots[p].idx = -1
			k.slots = slices.Delete(k.slots, p, p+1)
			changed = u.setHeight(t, i, est, false) || changed
		}
	}
	return changed
}

// evict forgets the least recently shown remembered heights once there are more than
// vlKeyedMaxHeights, down to half of that, and puts the rows they were applied to back to the
// estimate. Heights of rows shown by the current render are kept. It reports whether a row
// height changed.
func (k *vlKeyed) evict(t *heightTree, est int) bool {
	return k.evictAt(t, est, k.frame, nil)
}

func (k *vlKeyed) evictAt(t *heightTree, est int, frame uint64, u *vlUndo) bool {
	if len(k.heights) <= vlKeyedMaxHeights {
		return false
	}
	old := make([]*vlHeight, 0, len(k.heights))
	for _, e := range k.heights {
		if e.seen != frame {
			old = append(old, e)
		}
	}
	slices.SortFunc(old, func(a, b *vlHeight) int { return cmp.Compare(a.seen, b.seen) })
	changed := false
	savedSlots := false
	for _, e := range old[:max(0, min(len(old), len(k.heights)-vlKeyedMaxHeights/2))] {
		if !savedSlots && e.idx >= 0 {
			u.saveSlots(k.slots)
			u.captureSparse(t)
			savedSlots = true
		}
		u.recordEntry(e)
		if e.idx >= 0 {
			changed = u.setHeight(t, e.idx, est, false) || changed
			e.idx = -1
		}
		u.recordDelete(e)
		delete(k.heights, e.key)
	}
	if savedSlots {
		k.slots = slices.DeleteFunc(k.slots, func(e *vlHeight) bool { return e.idx < 0 })
	}
	return changed
}

// reset forgets every remembered height (the height tree was rebuilt at the estimate).
func (k *vlKeyed) reset() {
	clear(k.heights)
	clear(k.slots)
	k.slots = k.slots[:0]
	k.gen++
}

// vlFollow is how the rows of a keyed list or table moved since its previous render, and the
// row its viewport stays anchored on.
type vlFollow struct {
	moved  bool // rows changed index: the row count changed, or the top row is another one
	anchor bool // the viewport is anchored on the row at index now
	exact  bool // the anchor is a row of the previous render (else only its index)
	now    int  // the anchor row's index now
	inner  int  // offset of the viewport top from the anchor row's top
	shift  int  // how far the anchor row moved
	count  int  // change in the row count
}

// follow works out how the rows moved since the previous render: there are n rows now, named by
// keyAt, and scroll is the scroll offset (as far as the last render allowed it). With fixed row
// heights the offset counts rows; otherwise it counts cells of old, the previous render's height
// tree.
func (k *vlKeyed) follow(keyAt func(int) string, n, scroll int, fixed bool, old *heightTree) vlFollow {
	f := vlFollow{count: n - k.count}
	top, prevScroll := -1, max(0, min(scroll, k.maxScroll))
	var offsetBefore func(int) int
	switch {
	case fixed:
		top = prevScroll
		offsetBefore = func(i int) int { return i }
	case old != nil && old.n == k.count:
		top, _ = old.indexAtOffset(prevScroll)
		offsetBefore = old.offsetOf
	}
	f.moved = n != k.count
	if win := top - k.winStart; !f.moved && win >= 0 && win < len(k.winKeys) {
		f.moved = keyAt(top) != k.winKeys[win]
	}
	if !f.moved || offsetBefore == nil || n == 0 {
		return f
	}
	was, now, ok := k.anchor(keyAt, n, top)
	if ok {
		f.shift = now - was
	} else {
		was, now = top, min(top, n-1) // none of the previous rows is found: keep the top index
	}
	f.anchor, f.exact, f.now = true, ok, now
	f.inner = prevScroll - offsetBefore(was)
	return f
}

// shifts returns the index shifts to try, in order, when looking for where a row went.
func (f vlFollow) shifts() []int { return vlShifts(f.shift, f.count) }

// scroll returns the scroll offset that keeps the anchor row where it was on screen: in rows
// with fixed row heights (t nil), else in cells of t.
func (f vlFollow) scroll(t *heightTree) int {
	if t == nil {
		return f.now + f.inner
	}
	inner := f.inner
	if !f.exact {
		inner = min(inner, t.rowHeight(f.now)-1) // another row is there now
	}
	return t.offsetOf(f.now) + inner
}

// remap returns the index now of the row the previous render built at index row, or -1 if it
// did not build it or the row is not found where it could have gone.
func (k *vlKeyed) remap(keyAt func(int) string, n, row int, f vlFollow) int {
	if win := row - k.winStart; win >= 0 && win < len(k.winKeys) {
		return vlLocate(keyAt, n, k.winKeys[win], row, f.shifts())
	}
	return -1
}

// find returns the index of the row named key among the n rows there are now: where the row at
// index hint in the previous render could have gone, else wherever it is (O(n)); -1 if there is
// no such row.
func (k *vlKeyed) find(keyAt func(int) string, n int, key string, hint int, f vlFollow) int {
	if i := vlLocate(keyAt, n, key, hint, f.shifts()); i >= 0 {
		return i
	}
	for i := 0; i < n; i++ {
		if keyAt(i) == key {
			return i
		}
	}
	return -1
}

// vlRowKey records that the render builds the row named key next into winKeys and returns
// the key for its node, or "" if an earlier row of this render already used the same key.
func vlRowKey(used map[string]bool, winKeys *[]string, key string) string {
	*winKeys = append(*winKeys, key)
	if used[key] {
		return ""
	}
	used[key] = true
	return "k:" + key
}

// vlKeep is what a VirtualList or VirtualTable keeps across renders for named rows (one hook).
type vlKeep struct {
	shift       int               // scroll correction made while rendering, added to the scroll state
	keyed       *vlKeyed          // state of the named rows; nil without ItemKey / RowKey
	editRow     int               // VirtualTable: index of the edited row in the last render (keyed tables)
	unkeyedUndo *vlTreeResizeUndo // rollback log if an unkeyed autoMeasured render resized htree before commit
}

// keyedState returns the keyed state to use: k (or a new one) when the rows are named, else nil.
func keyedState(k *vlKeyed, hasKey bool) *vlKeyed {
	switch {
	case !hasKey:
		return nil
	case k == nil:
		return newVLKeyed()
	}
	return k
}

// runtimeNow returns the Now of the runtime Clock (a FakeClock in headless tests), else time.Now.
func runtimeNow(c *matrix.Ctx) func() time.Time {
	if svc := c.Services(); svc != nil {
		if clk := svc.Clock(); clk != nil {
			return clk.Now
		}
	}
	return time.Now
}

// letterKey reports whether ev is the letter r typed on its own (Shift apart, which some
// terminals report with an upper-case letter). With Ctrl, Alt or Super it is another key, which
// a widget's single-letter shortcuts must not take from the application's key bindings.
func letterKey(ev *matrix.SyntheticKeyEvent, r rune) bool {
	return ev.Key == term.KeyRune && ev.Rune == r && ev.Mod&^term.ModShift == 0
}

// vlWindow returns the rows [start, end) a variable-height list renders at scroll offset scroll:
// the rows that intersect the viewport plus overscan rows on either side.
func vlWindow(t *heightTree, scroll, viewH, overscan int) (start, end int) {
	if t.n == 0 {
		return 0, 0
	}
	first, _ := t.indexAtOffset(scroll)
	last, _ := t.indexAtOffset(scroll + viewH - 1)
	return max(0, first-overscan), min(t.n, last+1+overscan)
}

func virtualListComponent(c *matrix.Ctx, p VirtualListProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})
	// Row index in fixed mode; cell Y offset in variable mode. Always updated functionally so
	// several wheel notches (or measurement adjustments) in one burst all apply. The offset shown
	// is the state plus keep.shift: the corrections a keyed list makes while rendering, to keep
	// its top row in place when items move, live there (they stay 0 for a list without ItemKey).
	// Relative updates therefore apply on top of every correction whatever order they are
	// processed in; an absolute update subtracts the correction its render saw.
	scrollState, setScrollPos := matrix.UseStateFunc(c, 0)
	keep := matrix.UseRef(c, vlKeep{})
	prevSelectedRef := matrix.UseRef(c, p.Selected)
	mountRevealedRef := matrix.UseRef(c, false) // the selection the list mounted with has been revealed
	_, setMeasureVer := matrix.UseStateFunc(c, 0)
	// Auto-measured mode bookkeeping: the first visible row of the previous render (rows above
	// it that change height shift the scroll offset so visible content stays put) and the row
	// that keyboard/selection navigation asked to keep fully visible while rows get measured.
	anchorRef := matrix.UseRef(c, 0)
	revealRef := matrix.UseRef(c, -1)

	// VirtualList only depends on viewport height; ignore horizontal-only resizes (e.g. SplitPane drags)
	// so dragging a sidebar divider never triggers a redundant full-tree re-render!
	measuredH, setMeasuredH := matrix.UseState(c, 0)
	measuredHRef := matrix.UseRef(c, 0)
	onMeasure := func(r term.Rect) {
		if r.H != measuredHRef.Current {
			measuredHRef.Current = r.H
			setMeasuredH(r.H)
		}
	}

	rowH := p.RowHeight
	if rowH <= 0 {
		rowH = 1
	}
	insetH := p.Style.BorderInsets().Vertical() + p.Style.Padding.Vertical()
	viewH := max(1, measuredH-insetH)

	isVariable := p.RowHeightAt != nil || p.VariableHeight
	autoMeasured := isVariable && p.RowHeightAt == nil
	treeCacheRef := matrix.UseRef(c, vlTreeCache{})

	// Roll back any in-place mutations from a previously aborted/preempted render before reading
	// committed keyed/tree state.
	if keep.Current.keyed != nil && keep.Current.keyed.pendingUndo != nil {
		keep.Current.keyed.rollback()
	}
	if keep.Current.unkeyedUndo != nil {
		keep.Current.unkeyedUndo.rollback()
		keep.Current.unkeyedUndo = nil
	}

	committedShift := keep.Current.shift
	committedKeyed := keep.Current.keyed
	committedTreeCache := treeCacheRef.Current
	scrollPos := scrollState + committedShift
	nextKeyed := keyedState(committedKeyed, p.ItemKey != nil)
	// Rows measured during this render's layout compare against the previous render's top row.
	layoutAnchor := anchorRef.Current
	nextAnchor := anchorRef.Current
	nextReveal := revealRef.Current

	// A keyed list first works out whether the items changed index since the previous render
	// and, if so, where the row that was at the top went: that decides the scroll offset below.
	var moved vlFollow
	var nextFrame, nextGen uint64
	if nextKeyed != nil {
		nextFrame = nextKeyed.frame + 1
		nextGen = nextKeyed.gen
		moved = nextKeyed.follow(p.ItemKey, p.ItemCount, scrollPos, !isVariable, committedTreeCache.tree)
	}

	var htree *heightTree
	var nextTreeCache vlTreeCache
	var nextGenBump bool
	var resetHeights bool
	var renderUndo *vlUndo
	htree, nextTreeCache, resetHeights, nextGenBump, renderUndo = vlPrepareTree(
		&keep.Current,
		committedTreeCache,
		p.ItemCount,
		rowH,
		p.HeightVersion,
		p.RowHeightAt,
		p.ItemKey,
		isVariable,
		autoMeasured,
		nextKeyed,
		moved,
	)
	if nextGenBump {
		nextGen++
	}

	overscan := p.Overscan
	if overscan <= 0 {
		overscan = 2
	}
	if moved.moved {
		// Keep the anchor row where it was on screen, and a pending reveal on its item.
		switch {
		case moved.anchor && isVariable:
			scrollPos = moved.scroll(htree)
			layoutAnchor = moved.now
		case moved.anchor:
			scrollPos = moved.scroll(nil)
		case isVariable: // nothing to anchor on
			layoutAnchor, _ = htree.indexAtOffset(scrollPos)
		}
		if nextReveal >= 0 {
			nextReveal = nextKeyed.remap(p.ItemKey, p.ItemCount, nextReveal, moved)
		}
	}
	if nextKeyed != nil && autoMeasured && p.ItemCount > 0 {
		scrollPos, renderUndo = vlApplyAutoMeasuredWindow(
			htree, nextKeyed, p.ItemKey, p.ItemCount, rowH, viewH, overscan,
			nextFrame, resetHeights, renderUndo, layoutAnchor, scrollPos, nextReveal,
		)
	}
	if nextKeyed != nil && renderUndo != nil && renderUndo.hasChanges() {
		nextKeyed.pendingUndo = renderUndo
	}

	// Fixed-height fast path vs variable-height Fenwick path.
	var maxScroll int
	var scrollVisible int
	var scrollTotal int
	if !isVariable {
		visibleCount := max(1, viewH/rowH)
		maxScroll = max(0, p.ItemCount-visibleCount)
		scrollVisible = visibleCount
		scrollTotal = p.ItemCount
	} else {
		totalH := htree.totalHeight()
		maxScroll = max(0, totalH-viewH)
		scrollVisible = viewH
		scrollTotal = totalH
	}

	if scrollPos > maxScroll {
		scrollPos = maxScroll
	}
	if scrollPos < 0 {
		scrollPos = 0
	}

	nextShift := committedShift
	if nextKeyed != nil {
		nextShift = scrollPos - scrollState
	}
	shift := nextShift

	var nextWinKeys []string
	var nextWinStart, nextCount, nextMaxScroll int

	committed := false
	commitRender := func() {
		if committed {
			return
		}
		committed = true
		keep.Current.shift = nextShift
		keep.Current.keyed = nextKeyed
		keep.Current.unkeyedUndo = nil
		anchorRef.Current = nextAnchor
		revealRef.Current = nextReveal
		treeCacheRef.Current = nextTreeCache
		if nextKeyed != nil {
			if resetHeights {
				nextKeyed.reset()
			}
			nextKeyed.pendingUndo = nil
			nextKeyed.undoBuf.clear()
			nextKeyed.frame = nextFrame
			nextKeyed.gen = nextGen
			nextKeyed.winKeys = nextWinKeys
			nextKeyed.winStart = nextWinStart
			nextKeyed.count = nextCount
			nextKeyed.maxScroll = nextMaxScroll
		}
	}

	scrollForIndex := func(idx int, curScroll int) int {
		if p.ItemCount <= 0 {
			return 0
		}
		idx = max(0, min(p.ItemCount-1, idx))
		if !isVariable {
			visibleCount := max(1, viewH/rowH)
			if idx < curScroll {
				return idx
			}
			if idx >= curScroll+visibleCount {
				return min(maxScroll, idx-visibleCount+1)
			}
			return curScroll
		}
		return revealOffset(htree, idx, curScroll, viewH)
	}

	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		commitRender()
		return nil
	})

	// When Selected jumps externally (e.g. via keymap "g g" or "G"), keep it scrolled into view
	// without fighting independent mouse-wheel scrolling. The selection the list mounts with is
	// revealed the same way, once: when the viewport has been measured, which the first render
	// does not know the height of.
	measured := measuredH > 0
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		mountReveal := measured && !mountRevealedRef.Current
		if measured {
			mountRevealedRef.Current = true
		}
		if p.Selected == prevSelectedRef.Current && !mountReveal {
			return nil
		}
		prevSelectedRef.Current = p.Selected
		if p.Selected < 0 {
			return nil // no selection: nothing to reveal
		}
		if autoMeasured {
			revealRef.Current = p.Selected
		}
		nextScroll := scrollForIndex(p.Selected, scrollPos)
		if nextScroll != scrollPos {
			setScrollPos(func(int) int { return nextScroll - shift })
		}
		return nil
	}, p.Selected, viewH, isVariable, measured)

	// setScrollBy / setScrollTo are user-driven scrolls: they end any pending reveal.
	setScrollBy := func(delta int) {
		revealRef.Current = -1
		setScrollPos(func(prev int) int {
			s := keep.Current.shift
			curMax := vlScrollMaxForStep(htree, prev+s, delta, viewH, maxScroll)
			return max(0, min(curMax, max(0, min(curMax, prev+s))+delta)) - s
		})
	}
	setScrollTo := func(next int) {
		revealRef.Current = -1
		setScrollPos(func(int) int { return next - shift })
	}

	// pageStepRows is how many rows PageUp (dir < 0) or PageDown (dir > 0) move: a viewport's
	// worth of rows in that direction.
	pageStepRows := func(dir int) int {
		if !isVariable {
			return max(1, viewH/rowH)
		}
		if p.ItemCount == 0 {
			return 1
		}
		cur := max(0, min(p.ItemCount-1, p.Selected))
		if dir < 0 {
			prevIdx, _ := htree.indexAtOffset(max(0, htree.offsetOf(cur)-viewH))
			return max(1, cur-prevIdx)
		}
		nextIdx, _ := htree.indexAtOffset(htree.offsetOf(cur) + viewH)
		return max(1, nextIdx-cur)
	}

	moveSelection := func(next int) {
		if p.ItemCount <= 0 {
			return
		}
		next = max(0, min(p.ItemCount-1, next))
		if autoMeasured {
			revealRef.Current = next
		}
		nextScroll := scrollForIndex(next, scrollPos)
		if nextScroll != scrollPos {
			setScrollPos(func(int) int { return nextScroll - shift })
		}
		if p.OnSelect != nil {
			p.OnSelect(next)
		}
	}

	handleKey := func(ev *matrix.SyntheticKeyEvent) {
		switch {
		case ev.Key == term.KeyUp || letterKey(ev, 'k'):
			ev.StopPropagation()
			moveSelection(p.Selected - 1)
		case ev.Key == term.KeyDown || letterKey(ev, 'j'):
			ev.StopPropagation()
			moveSelection(p.Selected + 1)
		case ev.Key == term.KeyPageUp || ev.Matches("ctrl+u"):
			ev.StopPropagation()
			moveSelection(p.Selected - pageStepRows(-1))
		case ev.Key == term.KeyPageDown || ev.Matches("ctrl+d"):
			ev.StopPropagation()
			moveSelection(p.Selected + pageStepRows(1))
		case ev.Key == term.KeyHome:
			ev.StopPropagation()
			moveSelection(0)
		case ev.Key == term.KeyEnd || letterKey(ev, 'G'):
			ev.StopPropagation()
			moveSelection(p.ItemCount - 1)
		case ev.Key == term.KeyEnter:
			ev.StopPropagation()
			// Only a row that exists can be activated (Selected may be stale after rows were removed).
			if p.OnActivate != nil && p.Selected >= 0 && p.Selected < p.ItemCount {
				p.OnActivate(p.Selected)
			}
		}
	}

	var startIdx, endIdx, innerScrollY int
	if !isVariable {
		visibleCount := max(1, viewH/rowH)
		startIdx = scrollPos
		endIdx = min(p.ItemCount, scrollPos+visibleCount)
	} else if p.ItemCount > 0 {
		startIdx, endIdx = vlWindow(htree, scrollPos, viewH, overscan)
		firstRenderedTop := htree.offsetOf(startIdx)
		innerScrollY = max(0, scrollPos-firstRenderedTop)
	}
	if isVariable && p.ItemCount > 0 {
		nextAnchor, _ = htree.indexAtOffset(scrollPos)
	}
	var used map[string]bool
	if nextKeyed != nil {
		nVis := max(0, endIdx-startIdx)
		nextWinKeys = make([]string, 0, nVis)
		used = make(map[string]bool, nVis)
	}
	nextWinStart = startIdx
	nextCount = p.ItemCount
	nextMaxScroll = maxScroll
	rowAnchor := layoutAnchor // rows measured below compare against it

	rows := make([]matrix.Node, 0, max(0, endIdx-startIdx))
	for i := startIdx; i < endIdx; i++ {
		idx := i
		isSel := idx == p.Selected
		var content matrix.Node
		if p.RenderRow != nil {
			content = p.RenderRow(idx, isSel)
		}
		// A keyed row node is keyed by its item, so it (and any state inside it) follows the item.
		// Of several rows with the same key only the first is: the others are keyed by index.
		nodeKey, itemKey := "", ""
		if nextKeyed != nil {
			itemKey = p.ItemKey(idx)
			nodeKey = vlRowKey(used, &nextWinKeys, itemKey)
		}
		ownKey := nodeKey != ""
		if nodeKey == "" {
			nodeKey = fmt.Sprintf("vl-%d", idx)
		}
		rowStyle := style.Style{NoShrink: true}
		var onRowLayout func(term.Rect)
		if !isVariable {
			rowStyle.Height = style.Cells(rowH)
		} else if p.RowHeightAt != nil {
			rowStyle.Height = style.Cells(htree.rowHeight(idx))
		} else {
			// Dynamic auto-measured row height via OnLayout (remembered per item when ownKey).
			rowStyle.Height = style.Auto()
			onRowLayout = vlRowMeasureHandler(
				commitRender, keep, treeCacheRef, revealRef, setScrollPos, setMeasureVer,
				htree, idx, rowH, rowAnchor, viewH, itemKey, ownKey, nextKeyed != nil, nextGen,
			)
		}
		rows = append(rows, matrix.Box(
			matrix.HostProps{
				Style:    rowStyle,
				OnLayout: onRowLayout,
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if p.OnSelect != nil {
							p.OnSelect(idx)
						}
					},
				},
			},
			content,
		).WithKey(nodeKey))
	}

	var scrollbar matrix.Node
	if p.ShowScroll && scrollTotal > scrollVisible {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:   scrollPos,
			Visible:  scrollVisible,
			Total:    scrollTotal,
			Focused:  focus.Focused,
			OnScroll: setScrollTo,
		})
	}

	st := p.Style
	st.FlexDirection = style.Row
	st.Overflow = style.OverflowHidden
	if focus.Focused && st.Border != style.BorderNone {
		st.BorderColor = th.BorderFocused
	}

	wheelStep := 3
	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style:     st,
			OnLayout:  onMeasure,
			Handlers: matrix.EventHandlers{
				OnKeyDown: handleKey,
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch ev.Action {
					case term.MouseWheelUp:
						setScrollBy(-wheelStep)
					case term.MouseWheelDown:
						setScrollBy(wheelStep)
					}
				},
			},
		},
		matrix.Col(matrix.HostProps{
			ScrollY: innerScrollY,
			Style:   style.Style{FlexGrow: 1, Overflow: style.OverflowHidden},
		}, rows...),
		scrollbar,
	)
}

// revealOffset returns the scroll offset (cells) closest to cur that shows row idx entirely,
// or its top when the row is taller than the viewport.
func revealOffset(t *heightTree, idx, cur, viewH int) int {
	if t == nil || idx < 0 || idx >= t.n {
		maxS := max(0, t.totalHeight()-viewH)
		return max(0, min(maxS, cur))
	}
	top := t.offsetOf(idx)
	h := t.rowHeight(idx)
	maxS := max(0, t.totalHeight()-viewH)
	cur = max(0, min(maxS, cur))
	if top < cur || h >= viewH {
		return min(maxS, top)
	}
	if top+h > cur+viewH {
		return min(maxS, top+h-viewH)
	}
	return cur
}

func vlPrepareTree(
	keep *vlKeep,
	cache vlTreeCache,
	count, rowH, version int,
	heightAt func(int) int,
	keyAt func(int) string,
	isVariable, autoMeasured bool,
	nextKeyed *vlKeyed,
	moved vlFollow,
) (htree *heightTree, nextCache vlTreeCache, resetHeights bool, nextGenBump bool, renderUndo *vlUndo) {
	nextCache = cache
	if !isVariable {
		return nil, nextCache, false, false, nil
	}
	hasFn := heightAt != nil
	isKeyed := nextKeyed != nil
	switch {
	case cache.tree != nil && autoMeasured && !cache.hasFn && cache.estH == rowH && cache.version == version && cache.keyed == isKeyed:
		// Measured heights are real layout results: keep them when rows are appended or
		// removed instead of resetting every row to the estimate. A keyed list moves them
		// to where their items are now.
		htree = cache.tree
		if nextKeyed != nil {
			if moved.moved {
				renderUndo = nextKeyed.beginUndo(htree)
				nextKeyed.relocateAt(htree, keyAt, count, rowH, moved.shifts(), renderUndo)
				nextGenBump = true
			} else if cache.count != count {
				renderUndo = nextKeyed.beginUndo(htree)
				renderUndo.resize(htree, count, rowH)
			}
		} else if cache.count != count {
			targetN := max(0, count)
			if htree.n != targetN {
				keep.unkeyedUndo = newVLTreeResizeUndo(htree, targetN, rowH)
			}
			htree.resize(count, rowH)
		}
		nextCache.count = count
	case cache.tree == nil || cache.count != count || cache.estH != rowH || cache.version != version || cache.hasFn != hasFn || cache.keyed != isKeyed:
		htree = newHeightTree(count, rowH, heightAt)
		nextCache = vlTreeCache{
			tree:    htree,
			count:   count,
			estH:    rowH,
			version: version,
			hasFn:   hasFn,
			keyed:   isKeyed,
		}
		if isKeyed {
			resetHeights = true
			nextGenBump = true
		}
	default:
		htree = cache.tree
		htree.setHeightAt(heightAt)
	}
	return htree, nextCache, resetHeights, nextGenBump, renderUndo
}

func vlApplyAutoMeasuredWindow(
	htree *heightTree,
	nextKeyed *vlKeyed,
	keyAt func(int) string,
	count, rowH, viewH, overscan int,
	nextFrame uint64,
	resetHeights bool,
	renderUndo *vlUndo,
	layoutAnchor, scrollPos, nextReveal int,
) (int, *vlUndo) {
	// Give the rows about to be rendered their remembered heights before they are laid out,
	// keeping the previous top row where it is when rows above it change height, and keep
	// a row the keyboard asked for fully visible.
	anchor := max(0, min(count, layoutAnchor))
	anchorTop := htree.offsetOf(anchor)
	target := func() int {
		s := scrollPos + htree.offsetOf(anchor) - anchorTop
		if nextReveal >= 0 {
			s = revealOffset(htree, nextReveal, s, viewH)
		}
		return s
	}
	if !resetHeights {
		if renderUndo == nil {
			renderUndo = nextKeyed.beginUndo(htree)
		}
		for pass := 0; pass < 4; pass++ {
			start, end := vlWindow(htree, max(0, min(max(0, htree.totalHeight()-viewH), target())), viewH, overscan)
			if !nextKeyed.applyWindowAt(htree, keyAt, start, end, rowH, nextFrame, renderUndo) {
				break
			}
		}
		nextKeyed.evictAt(htree, rowH, nextFrame, renderUndo)
	}
	return target(), renderUndo
}

func vlScrollMaxForStep(htree *heightTree, curScroll, delta, viewH, maxScroll int) int {
	if delta > 0 && htree != nil && htree.isLazy() {
		htree.ensureOffset(max(0, curScroll) + delta + viewH)
		return max(0, htree.totalHeight()-viewH)
	}
	return maxScroll
}

func vlRowMeasureHandler(
	commitRender func(),
	keep *matrix.Ref[vlKeep],
	treeCacheRef *matrix.Ref[vlTreeCache],
	revealRef *matrix.Ref[int],
	setScrollPos func(func(int) int),
	setMeasureVer func(func(int) int),
	rowTree *heightTree,
	idx, rowH, rowAnchor, viewH int,
	itemKey string,
	ownKey, hasKeyed bool,
	gen uint64,
) func(term.Rect) {
	return func(r term.Rect) {
		commitRender()
		k := keep.Current.keyed
		if k != nil && k.pendingUndo != nil {
			k.rollback()
		}
		if keep.Current.unkeyedUndo != nil {
			keep.Current.unkeyedUndo.rollback()
			keep.Current.unkeyedUndo = nil
		}
		tree := treeCacheRef.Current.tree
		if r.H <= 0 || tree == nil || tree != rowTree {
			return
		}
		if hasKeyed && (k == nil || k.gen != gen) {
			return
		}
		if ownKey {
			if k == nil {
				return
			}
			anchor := max(0, min(tree.n, rowAnchor))
			anchorTop := tree.offsetOf(anchor)
			if !k.measured(tree, itemKey, idx, r.H, rowH) {
				return
			}
			if adjust := tree.offsetOf(anchor) - anchorTop; adjust != 0 {
				setScrollPos(func(prev int) int { return prev + adjust })
			}
			setMeasureVer(func(v int) int { return v + 1 })
			return
		}
		delta := r.H - tree.rowHeight(idx)
		if !tree.setHeight(idx, r.H) {
			return
		}
		above := idx < rowAnchor
		reveal := revealRef.Current
		setScrollPos(func(prev int) int {
			if above {
				prev += delta // scroll anchoring: rows above the viewport grew/shrank
			}
			if reveal >= 0 {
				s := keep.Current.shift
				prev = revealOffset(tree, reveal, prev+s, viewH) - s
			}
			return prev
		})
		setMeasureVer(func(v int) int { return v + 1 })
	}
}

